package web

import (
	"errors"
	"net/url"
	"slices"
	"strings"

	"github.com/valcryst/birdy-ng/internal/birdcfg"
	"github.com/valcryst/birdy-ng/internal/configmap"
	birdconf "github.com/valcryst/birdy-ng/internal/render"
)

const (
	filterRulesPrefix          = "filter"
	adaptivePolicyRuleWrapHead = "filter rule_body {\n"
	adaptivePolicyRuleWrapTail = "\n}\n"
)

type filterLogView struct {
	Field      string
	Value      string
	Expression bool
}

func filterLogViewOf(expression string, text *string) filterLogView {
	if text != nil {
		return filterLogView{Field: "log", Value: *text}
	}
	if expression == "" {
		return filterLogView{Field: "log"}
	}
	// Keep an explicit empty literal or a computed value distinct from no log.
	if inner, ok := strings.CutPrefix(expression, "\""); ok {
		if value, ok := strings.CutSuffix(inner, "\""); ok && value != "" && !strings.Contains(value, "\"") {
			return filterLogView{Field: "log", Value: value}
		}
	}
	return filterLogView{Field: "message", Value: expression, Expression: true}
}

type adaptiveFilterEdit struct {
	Rules  chainRulesView
	Error  string
	Fields map[string]string

	body   string
	codec  chainRulesCodec
	reader peerChainReader
	base   filterChainLayout
	locked bool
	create bool
}

type filterChainLayout struct {
	spec          chainSpec
	rules         []filterRuleSource
	fallback      filterRuleSource
	bracedDefault bool
}

type filterRuleSource struct {
	start, end int
	original   []string
	comments   bool
	boundElse  bool
	condition  birdcfg.Span
	terms      []birdcfg.Span
	plan       chainRulePlan
	commands   []*birdcfg.Node
}

func (s *Server) loadFilterEditor(v *adaptivePolicyEditView, source adaptivePolicyEditSource) {
	v.Preview = birdconf.MaskPasswords(v.Preview)
	v.ExistingCode = v.Preview
	parsed := source.config.parsed
	if !draftStagesNothing(source.pending) {
		candidate, blockers, err := s.adaptiveEdits(parsed, source.pending)
		if err != nil || len(blockers) != 0 {
			v.Notice = "The pending draft could not be projected. Use BIRD block to inspect the filter."
			return
		}
		parsed = &birdcfg.ParsedConfig{Files: candidate.parsed.Files, Root: candidate.parsed.Files[0]}
	}
	projection := configmap.ProjectConfig(parsed)
	at := slices.IndexFunc(projection.Policies, func(p configmap.Policy) bool { return p.Name == v.FilterName })
	if at < 0 {
		return
	}
	policy := projection.Policies[at]
	v.File = policy.Span.File
	v.block.Body = policy.Text
	if block := filterCodeAt(parsed, policy.Span); block != "" {
		v.Preview, v.ExistingCode = block, block
	}
	if policy.Text != birdconf.MaskPasswords(policy.Text) {
		v.Notice = "This filter contains masked values and cannot be edited in the builder."
		return
	}
	label := v.File
	if i := slices.IndexFunc(v.Files, func(f adaptivePolicyFile) bool { return f.Path == v.File }); i >= 0 {
		label = v.Files[i].Label
	}
	v.PreviewFile = label
	order := newReadOrder(parsed.Files)
	position, ok := order.at(policy.Span)
	if !ok {
		return
	}
	names := declaredBeforePosition(projection, order, position)
	catalog := newBGPTemplateCatalog(parsed.Files)
	catalog.keepFunctions(names)
	catalog.Communities = slices.DeleteFunc(catalog.Communities, func(c bgpTemplateCommunity) bool { return !names[c.Name] })
	reader := peerChainReader{catalog: catalog, symbols: catalog.chainSymbolsBefore(order, position), file: v.File}
	codec := reader.codec("", "")
	codec.namedFilter = true
	for _, table := range configmap.TableDeclarations(parsed) {
		if (table.Family == "roa4" || table.Family == "roa6" || table.Family == "aspa") && order.before(table.Span, position) {
			codec.validationTables = append(codec.validationTables, table)
		}
	}
	base, ok := readFilterChain(v.block.Body, codec)
	if !ok {
		if !v.Structured && v.CanSave {
			v.Notice = "This filter cannot be represented as numbered rules without changing its control flow or statements. Use BIRD block to edit it."
		}
		return
	}
	v.Filter = &adaptiveFilterEdit{body: v.block.Body, reader: reader, codec: codec, base: base, locked: !v.CanSave}
	v.Filter.show(base.spec)
}

func filterCandidateBlock(files []*birdcfg.File, name string) string {
	parsed := &birdcfg.ParsedConfig{Files: files}
	for _, policy := range configmap.ProjectConfig(parsed).Policies {
		if policy.Name == name {
			return filterCodeAt(parsed, policy.Span)
		}
	}
	return ""
}

func filterCodeAt(parsed *birdcfg.ParsedConfig, span birdcfg.Span) string {
	if src, node, ok := chainNodeAt(parsed, span); ok {
		return birdconf.MaskPasswords(src[node.Span.Start.Offset:node.Span.End.Offset])
	}
	return ""
}

func (e *adaptiveFilterEdit) show(spec chainSpec) {
	req := chainRulesRequest{
		Prefix: filterRulesPrefix, ActionContext: filterRulesPrefix, Spec: spec, Locked: e.locked,
		Functions: []builderChoiceView{}, Calls: []builderChoiceView{}, PrefixSets: []builderChoiceView{},
		Kinds: chainConditionKindChoicesView(), ValidationTables: e.codec.validationTables,
	}
	for _, kind := range []chainConditionKind{chainConditionPrefix, chainConditionROA, chainConditionASPA} {
		req.Kinds = append(req.Kinds, builderChoiceView{Value: string(kind), Label: chainConditionKindLabel(kind)})
	}
	for _, f := range e.reader.catalog.Functions {
		req.Functions = append(req.Functions, builderChoiceView{Value: f.Name, Label: f.Name + "()"})
	}
	for _, f := range e.reader.catalog.Calls {
		req.Calls = append(req.Calls, f.choice())
	}
	for _, set := range e.reader.catalog.PrefixSets {
		if e.reader.symbols[set.Name] {
			req.PrefixSets = append(req.PrefixSets, builderChoiceView{Value: set.Name, Label: set.Name + " (" + set.Family + ")"})
		}
	}
	e.Rules = e.reader.chainRules(req)
}

func (e *adaptiveFilterEdit) read(form url.Values) (string, error) {
	spec := parseChainFields(form, filterRulesPrefix)
	e.show(spec)
	codec := e.codec
	plans := make([]chainRulePlan, 0, len(spec.Rules))
	for i, rule := range spec.Rules {
		plans = append(plans, codec.renderRule(i+1, rule))
	}
	fallback := codec.renderDefault(spec.Default)
	if len(codec.problems) != 0 || !codec.withinActionLimit(plans, fallback) {
		var messages []string
		e.Fields = make(map[string]string)
		for _, p := range codec.problems {
			if p.Field == codec.field {
				messages = append(messages, p.Message)
			} else {
				e.Fields[p.Field] = p.Message
			}
		}
		e.Error = strings.Join(messages, "\n")
		for _, rule := range e.Rules.Rules {
			e.showActionErrors(rule.Actions)
		}
		e.showActionErrors(e.Rules.Default.Actions)
		if e.Error == "" {
			return "", errors.New("Check the marked fields.")
		}
		return "", errors.New(e.Error)
	}
	var body string
	var err error
	if e.create {
		lines := expandChainPlans(plans, fallback)
		body = chainRuleIndent + strings.Join(lines, "\n"+chainRuleIndent)
	} else {
		body, err = e.base.patch(e.body, plans, fallback)
		if errors.Is(err, errFilterRuleStructure) {
			if flat, layout, ok := e.base.withoutElse(e.body, e.codec); ok {
				body, err = layout.patch(flat, plans, fallback)
			}
		}
	}
	if err == nil && len(body) > maxRawConfig {
		err = errors.New("The generated filter exceeds the config editor’s size limit.")
	}
	if err != nil {
		e.Error = err.Error()
	}
	return configmap.TrimFilterBody(body), err
}

func (e *adaptiveFilterEdit) showActionErrors(actions []chainActionView) {
	for i := range actions {
		a := &actions[i]
		a.Error = e.Fields[chainActionOperandField(a.Prefix, a.Index)]
	}
}

func readFilterChain(body string, codec chainRulesCodec) (filterChainLayout, bool) {
	src := adaptivePolicyRuleWrapHead + body + adaptivePolicyRuleWrapTail
	file, diagnostics := birdcfg.ParseFile("filter rules", src)
	if len(diagnostics) != 0 || len(file.Nodes) != 1 || file.Nodes[0].Kind != birdcfg.NodeFilter {
		return filterChainLayout{}, false
	}
	nodes := file.Nodes[0].Body
	var layout filterChainLayout
	var plans []chainRulePlan
	for {
		at := slices.IndexFunc(nodes, func(n *birdcfg.Node) bool { return n.Kind == birdcfg.NodeIf })
		if at < 0 {
			break
		}
		if at > 0 {
			// Behind an else, the first of these statements could be its unbraced branch.
			if len(layout.rules) != 0 && layout.rules[len(layout.rules)-1].boundElse {
				return filterChainLayout{}, false
			}
			actions, ok := codec.templateActions(src, nodes[:at])
			if !ok {
				return filterChainLayout{}, false
			}
			rule := chainRule{Match: chainMatchAll, Decision: chainContinue, Actions: actions}
			slot := filterSource(nodes[0], nodes[at-1])
			slot.plan = codec.renderRule(len(layout.rules)+1, rule)
			slot.commands = nodes[:at]
			plans = append(plans, slot.plan)
			layout.spec.Rules = append(layout.spec.Rules, rule)
			layout.rules = append(layout.rules, slot)
			nodes = nodes[at:]
		}
		node := nodes[0]
		terminal, ok := codec.templateTerminal(src, node.Body)
		if !ok && len(node.Else) == 0 {
			terminal = chainDefault{Decision: chainContinue}
			terminal.Actions, ok = codec.templateActions(src, filterCommands(node.Body))
		}
		if !ok {
			return filterChainLayout{}, false
		}
		rule, ok := codec.templateRule(src, node.Expr, terminal)
		if !ok {
			return filterChainLayout{}, false
		}
		slot := filterSource(node, node)
		if len(node.Else) != 0 {
			// The then branch terminates, but removing or moving its rule could rebind the else.
			if node.Else[0].Kind == birdcfg.NodeIf || node.ElseBraced && len(nodes) > 1 {
				return filterChainLayout{}, false
			}
			end := node.Body[len(node.Body)-1].Span.End.Offset
			if node.Braced {
				tokens, _ := birdcfg.LexConfigText("filter else", src[end:node.Else[0].Span.Start.Offset])
				if tokens[0].Text != "}" {
					return filterChainLayout{}, false
				}
				end += tokens[0].Span.End.Offset
			}
			slot.end = end - len(adaptivePolicyRuleWrapHead)
			nodes = append(slices.Clone(node.Else), nodes[1:]...)
			if node.ElseBraced {
				layout.bracedDefault = true
			}
			slot.boundElse = true
		} else {
			nodes = nodes[1:]
		}
		slot.condition = node.Expr.ExprSpan()
		for _, term := range templateChainTerms(nil, node.Expr, rule.Match) {
			slot.terms = append(slot.terms, term.ExprSpan())
		}
		slot.plan = codec.renderRule(len(layout.rules)+1, rule)
		plans = append(plans, slot.plan)
		slot.commands = node.Body
		slot.commands = filterCommands(slot.commands)
		layout.spec.Rules = append(layout.spec.Rules, rule)
		layout.rules = append(layout.rules, slot)
	}
	if len(nodes) == 0 {
		return filterChainLayout{}, false
	}
	fallback, ok := codec.templateTerminal(src, nodes)
	if !ok {
		return filterChainLayout{}, false
	}
	layout.spec.Default = fallback
	layout.fallback = filterSource(nodes[0], nodes[len(nodes)-1])
	layout.fallback.plan = codec.renderDefault(fallback)
	if len(codec.problems) != 0 || !codec.withinActionLimit(plans, layout.fallback.plan) {
		return filterChainLayout{}, false
	}
	layout.fallback.original = expandChainPlans(nil, layout.fallback.plan)
	layout.fallback.commands = filterCommands(nodes)
	for i := range layout.rules {
		slot := &layout.rules[i]
		slot.original = expandChainRule(slot.plan)
		slot.comments = filterContainsComment(body[slot.start:slot.end])
	}
	layout.fallback.comments = filterContainsComment(body[layout.fallback.start:layout.fallback.end])
	return layout, true
}

func filterCommands(nodes []*birdcfg.Node) []*birdcfg.Node {
	for len(nodes) == 1 && nodes[0].Kind == birdcfg.NodeBlock && len(nodes[0].Head) == 0 {
		nodes = nodes[0].Body
	}
	return nodes
}

func filterSource(first, last *birdcfg.Node) filterRuleSource {
	return filterRuleSource{start: first.Span.Start.Offset - len(adaptivePolicyRuleWrapHead), end: last.Span.End.Offset - len(adaptivePolicyRuleWrapHead)}
}

func filterContainsComment(text string) bool {
	tokens, _ := birdcfg.LexConfigText("filter rule", text)
	return slices.ContainsFunc(tokens, birdcfg.Token.HasComment)
}
