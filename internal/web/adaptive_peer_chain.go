package web

import (
	"net/http"
	"net/netip"
	"net/url"
	"regexp"
	"slices"
	"strings"

	"github.com/valcryst/birdy-ng/internal/birdcfg"
	"github.com/valcryst/birdy-ng/internal/configmap"
)

type peerChainReader struct {
	catalog bgpTemplateCatalog
	localAS string
	file    string
	peerAS  string
	symbols map[string]bool
}

type peerChainPage struct {
	reader peerChainReader
	parsed *birdcfg.ParsedConfig
}

func (r peerChainReader) codec(family, direction string) chainRulesCodec {
	return chainRulesCodec{
		catalog: r.catalog, localAS: r.localAS, file: r.file, peerSymbols: r.symbols,
		family: family, direction: direction,
		field: builderChannelInput(family, direction) + "_chain_box",
	}
}

func (r peerChainReader) chainBody(family, direction string, d bgpTemplateDirection, errs map[string]string) (string, bool) {
	codec := r.codec(family, direction)
	body, ok := codec.render(d.Rules)
	for _, problem := range codec.problems {
		addFieldError(errs, problem.Field, problem.Message)
	}
	if !ok {
		return "", false
	}
	return strings.Join(body, "\n"), true
}

func (r peerChainReader) chainRules(req chainRulesRequest) chainRulesView {
	if req.Functions == nil {
		req.Functions = r.visible(r.functionChoices(req.Family))
	}
	if req.Calls == nil {
		req.Calls = r.visible(r.callChoices(req.Family))
	}
	if req.Communities == nil {
		req.Communities = r.visible(r.communityChoices())
	}
	if req.Operands == nil {
		req.Operands = r.visible(r.operandChoices(req.Family))
	}
	if req.PrefixSets == nil {
		for _, set := range r.catalog.prefixSetsFor(req.Family) {
			if r.symbols[set.Name] {
				req.PrefixSets = append(req.PrefixSets, builderChoiceView{Value: set.Name, Label: set.Name})
			}
		}
	}
	if req.ASSets == nil {
		req.ASSets = r.symbolChoices(r.catalog.ASSets)
	}
	if req.ASNDefines == nil {
		req.ASNDefines = r.symbolChoices(r.catalog.ASNDefines)
	}
	req.PeerAS = r.peerAS
	return newChainRulesView(req)
}

func (r peerChainReader) functionChoices(family string) []builderChoiceView {
	var choices []builderChoiceView
	for _, function := range r.catalog.functionsFor(family) {
		choices = append(choices, builderChoiceView{Value: function.Name, Label: function.Name + "()"})
	}
	return choices
}

func (r peerChainReader) callChoices(family string) []builderChoiceView {
	var choices []builderChoiceView
	for _, function := range functionsFitting(r.catalog.Calls, family) {
		choices = append(choices, builderChoiceView{Value: function.Name, Label: function.choice().Label})
	}
	return choices
}

func (r peerChainReader) communityChoices() []builderChoiceView {
	var choices []builderChoiceView
	for _, community := range r.catalog.Communities {
		choices = append(choices, builderChoiceView{Value: community.Name, Label: community.Value, Attribute: community.Attribute})
	}
	return choices
}

// operandChoices without a family offers functions of both, for forms that pick it later.
func (r peerChainReader) operandChoices(family string) []builderChoiceView {
	var choices []builderChoiceView
	for _, operand := range r.catalog.Operands {
		if family == "" || configmap.PolicyFamilyFits(operand.Family, family) {
			choices = append(choices, operand.choice())
		}
	}
	return choices
}

// visible drops what BIRD has not read yet at this place of the config.
func (r peerChainReader) visible(choices []builderChoiceView) []builderChoiceView {
	if r.symbols == nil {
		return choices
	}
	return slices.DeleteFunc(choices, func(choice builderChoiceView) bool { return !r.symbols[choice.Value] })
}

func (r peerChainReader) symbolChoices(symbols []bgpTemplateASSymbol) []builderChoiceView {
	var choices []builderChoiceView
	for _, symbol := range symbols {
		if r.symbols[symbol.Name] {
			choices = append(choices, builderChoiceView{Value: symbol.Name, Label: symbol.Name})
		}
	}
	return choices
}

// read builds the rules a canonical chain body states. Order, layout, duplicates and
// spelling are the renderer's call: a body it would write differently is not a chain.
func (c chainRulesCodec) read(body string) (chainSpec, bool) {
	lines := strings.Split(canonicalChainBody(body), "\n")
	spec := chainSpec{}
	at := 0
	for at < len(lines) && strings.HasPrefix(lines[at], "if ") {
		rule, next, ok := c.readRule(lines, at)
		if !ok {
			return chainSpec{}, false
		}
		spec.Rules = append(spec.Rules, rule)
		at = next
	}
	defaultRule, ok := c.readDefault(lines[at:])
	if !ok {
		return chainSpec{}, false
	}
	spec.Default = defaultRule
	return spec, c.rendersBack(spec, body)
}

// chainRuleClause splits a rule line at its first `then` outside every delimiter and
// string, so quoted text does not end the condition.
func chainRuleClause(line string) (string, string, bool) {
	tokens, diagnostics := birdcfg.LexConfigText("chain rule", line)
	if len(diagnostics) != 0 || len(tokens) < 4 || tokens[0].Text != "if" {
		return "", "", false
	}
	tokens = tokens[:len(tokens)-1]
	var open []string
	for index, token := range tokens {
		if index == 0 {
			continue
		}
		var ok bool
		open, ok = chainDelimiterStep(open, token.Text)
		if !ok {
			return "", "", false
		}
		if len(open) != 0 || token.Text != "then" {
			continue
		}
		condition := strings.TrimSpace(line[tokens[1].Span.Start.Offset:token.Span.Start.Offset])
		tail := strings.TrimSpace(line[token.Span.End.Offset:])
		if condition == "" || tail == "" {
			return "", "", false
		}
		return condition, tail, true
	}
	return "", "", false
}

func (c chainRulesCodec) readRule(lines []string, at int) (chainRule, int, bool) {
	condition, tail, found := chainRuleClause(lines[at])
	if !found {
		return chainRule{}, 0, false
	}
	rule := chainRule{Match: chainMatchAll}
	next := at + 1
	switch tail {
	case "{":
		inner, after, ok := chainRuleBlock(lines, next)
		if !ok || len(inner) < 2 {
			return chainRule{}, 0, false
		}
		decision, ok := chainDecisionLine(inner[len(inner)-1])
		if !ok {
			return chainRule{}, 0, false
		}
		actions, ok := readActionLines(inner[:len(inner)-1])
		if !ok {
			return chainRule{}, 0, false
		}
		rule.Decision, rule.Actions, next = decision, actions, after
	default:
		decision, ok := chainDecisionLine(tail)
		if !ok {
			return chainRule{}, 0, false
		}
		rule.Decision = decision
	}
	conditions, match, ok := c.readConditionLines(condition)
	if !ok {
		return chainRule{}, 0, false
	}
	rule.Conditions, rule.Match = conditions, match
	return rule, next, true
}

func chainRuleBlock(lines []string, at int) ([]string, int, bool) {
	for end := at; end < len(lines); end++ {
		line := lines[end]
		if line == "}" {
			return withoutChainRuleIndent(lines[at:end]), end + 1, true
		}
		if strings.HasPrefix(line, "if ") || strings.HasSuffix(line, "{") {
			return nil, 0, false
		}
	}
	return nil, 0, false
}

func withoutChainRuleIndent(lines []string) []string {
	inner := make([]string, 0, len(lines))
	for _, line := range lines {
		if !strings.HasPrefix(line, chainRuleIndent) {
			return nil
		}
		inner = append(inner, line[len(chainRuleIndent):])
	}
	return inner
}

func (c chainRulesCodec) readConditionLines(text string) ([]chainCondition, chainMatch, bool) {
	terms, match, ok := splitChainConditions(text)
	if !ok || len(terms) == 0 {
		return nil, "", false
	}
	conditions := make([]chainCondition, 0, len(terms))
	for _, term := range terms {
		condition, ok := c.readCondition(term)
		if !ok {
			return nil, "", false
		}
		conditions = append(conditions, condition)
	}
	return conditions, match, true
}

// splitChainConditions cuts a rule's condition at the connectors outside every pair of
// delimiters, so a mask, a quoted bracket or a nested expression protects its own
// operators. A closer has to match the innermost opener.
func splitChainConditions(text string) ([]string, chainMatch, bool) {
	tokens, diagnostics := birdcfg.LexConfigText("chain conditions", text)
	if len(diagnostics) != 0 || len(tokens) < 2 {
		return nil, "", false
	}
	tokens = tokens[:len(tokens)-1]
	match := chainMatchAll
	var terms []string
	var open []string
	start := tokens[0].Span.Start.Offset
	connected := false
	for _, token := range tokens {
		var ok bool
		open, ok = chainDelimiterStep(open, token.Text)
		if !ok {
			return nil, "", false
		}
		if len(open) != 0 {
			continue
		}
		connector, found := chainConnectorToken(token.Text)
		if !found {
			continue
		}
		if connected && connector != match {
			return nil, "", false
		}
		terms = append(terms, strings.TrimSpace(text[start:token.Span.Start.Offset]))
		match = connector
		connected = true
		start = token.Span.End.Offset
	}
	if len(open) != 0 {
		return nil, "", false
	}
	return append(terms, strings.TrimSpace(text[start:])), match, true
}

func chainConnectorToken(text string) (chainMatch, bool) {
	switch text {
	case "&&":
		return chainMatchAll, true
	case "||":
		return chainMatchAny, true
	}
	return "", false
}

func chainDelimiterStep(open []string, token string) ([]string, bool) {
	switch token {
	case "(":
		return append(open, ")"), true
	case "[":
		return append(open, "]"), true
	case "[=":
		return append(open, "=]"), true
	case "{":
		return append(open, "}"), true
	}
	if len(open) == 0 {
		return open, !chainDelimiterCloses(token)
	}
	if token == open[len(open)-1] {
		return open[:len(open)-1], true
	}
	if chainDelimiterCloses(token) {
		return open, false
	}
	return open, true
}

func chainDelimiterCloses(token string) bool {
	switch token {
	case ")", "]", "=]", "}":
		return true
	}
	return false
}

func (c chainRulesCodec) readCondition(text string) (chainCondition, bool) {
	negated := strings.HasPrefix(text, "!")
	if negated {
		text = strings.TrimSpace(text[1:])
	}
	inner, ok := chainParens(text)
	if !ok {
		return chainCondition{}, false
	}
	condition, ok := c.parseCondition(inner)
	if !ok {
		return chainCondition{}, false
	}
	condition.Not = negated
	return condition, true
}

func (c chainRulesCodec) parseCondition(text string) (chainCondition, bool) {
	if c.namedFilter {
		if condition, ok := c.readFilterCondition(text); ok {
			return condition, true
		}
	}
	if c.pipe || c.namedFilter {
		parts := strings.Fields(text)
		if len(parts) == 3 && parts[0] == "net" && (parts[1] == "=" || parts[1] == "!=") {
			if _, err := netip.ParsePrefix(parts[2]); err == nil && pipePrefixProblem(parts[2], c.family) == nil {
				return chainCondition{Kind: chainConditionPrefix, Op: parts[1], Text: parts[2]}, true
			}
		}
	}

	if name, ok := strings.CutSuffix(text, "()"); ok && builderSymbolPattern.MatchString(name) {
		if function, declared := c.catalog.function(name); declared && (c.namedFilter || configmap.PolicyFamilyFits(function.Family, c.family)) {
			return chainCondition{Kind: chainConditionFunction, Text: name}, true
		}
	}
	if match := chainPrefixSetPattern.FindStringSubmatch(text); match != nil {
		if set, declared := c.catalog.prefixSet(match[1]); declared && (c.namedFilter || set.Family == c.family) && c.chainSymbolReadable(set.Name) {
			return chainCondition{Kind: chainConditionPrefixSet, Text: set.Name}, true
		}
	}
	if condition, ok := c.readPathCondition(text); ok {
		return condition, true
	}
	if condition, ok := c.readLengthCondition(chainConditionPrefixLength, chainPrefixLengthPattern, text); ok {
		return condition, true
	}
	if condition, ok := c.readLengthCondition(chainConditionPathLength, chainPathLengthPattern, text); ok {
		return condition, true
	}
	return c.readCommunitySourceOrExpression(text)
}

var (
	chainPrefixSetPattern    = regexp.MustCompile(`^net ~ ([A-Za-z_][A-Za-z0-9_]*)$`)
	chainPrefixLengthPattern = regexp.MustCompile(`^net[.]len (>=|<=|>|<|=|!=) ([0-9]+)$`)
	chainPathLengthPattern   = regexp.MustCompile(`^bgp_path[.]len (>=|<=|>|<|=|!=) ([0-9]+)$`)
)

// readLengthCondition types a length comparison only inside the family's editor range;
// a larger number BIRD accepts stays the plain expression it then is.
func (c chainRulesCodec) readLengthCondition(kind chainConditionKind, pattern *regexp.Regexp, text string) (chainCondition, bool) {
	match := pattern.FindStringSubmatch(text)
	if match == nil {
		return chainCondition{}, false
	}
	limit, ok := c.conditionLengthLimit(kind)
	if !ok || builderNumberProblem(match[2], 0, limit, true) != "" {
		return chainCondition{}, false
	}
	return chainCondition{Kind: kind, Op: match[1], Text: match[2]}, true
}

func (c chainRulesCodec) readDefault(lines []string) (chainDefault, bool) {
	if len(lines) == 0 {
		return chainDefault{}, false
	}
	decision, ok := chainDecisionLine(lines[len(lines)-1])
	if !ok {
		return chainDefault{}, false
	}
	actions, ok := readActionLines(lines[:len(lines)-1])
	if !ok {
		return chainDefault{}, false
	}
	return chainDefault{Decision: decision, Actions: actions}, true
}

func chainDecisionLine(line string) (chainRuleDecision, bool) {
	switch line {
	case "accept;":
		return chainAccept, true
	case "reject;":
		return chainReject, true
	}
	return "", false
}

// readActionLines reads the actions of one rule or default. Consecutive prepend lines
// are one action with the count they state.
func readActionLines(lines []string) ([]chainAction, bool) {
	actions := make([]chainAction, 0, len(lines))
	for _, line := range lines {
		action, ok := readActionLine(line)
		if !ok {
			return nil, false
		}
		if action.Kind == chainActionPrepend && len(actions) != 0 && actions[len(actions)-1].Kind == chainActionPrepend {
			if actions[len(actions)-1].Text != action.Text {
				return nil, false
			}
			actions[len(actions)-1].Number++
			continue
		}
		actions = append(actions, action)
	}
	return actions, true
}

func readActionLine(line string) (chainAction, bool) {
	if action, ok := readFilterCommunityAction(line); ok {
		return action, true
	}
	if action, ok := readAttributeAction(line); ok {
		return action, true
	}
	if as, ok := strings.CutPrefix(line, "bgp_path.prepend("); ok {
		as, closed := strings.CutSuffix(as, ");")
		if !closed || as == "" {
			return chainAction{}, false
		}
		return chainAction{Kind: chainActionPrepend, Text: as, Number: 1}, true
	}
	if address, ok := strings.CutPrefix(line, krtSourceAddress+" = "); ok {
		address, closed := strings.CutSuffix(address, ";")
		return chainAction{Kind: chainActionSourceAddress, Text: address}, closed
	}
	if action, ok := readScalarAction(line); ok {
		return action, true
	}
	return readCallAction(line)
}

func readScalarAction(line string) (chainAction, bool) {
	attribute, value, assigned := strings.Cut(line, " = ")
	text, terminated := strings.CutSuffix(value, ";")
	if !assigned || !terminated {
		return chainAction{}, false
	}
	for _, kind := range []chainActionKind{chainActionLocalPref, chainActionPreference, chainActionMED, chainActionIGPMetric} {
		if attribute == kind.scalarAttribute() {
			return scalarAction(kind, text), true
		}
	}
	return chainAction{}, false
}

// rendersBack requires the canonical body of the parsed rules to be the body that was
// read, so an order, layout, duplicate or spelling the renderer would change stays
// read-only.
func (c chainRulesCodec) rendersBack(spec chainSpec, body string) bool {
	c.problems = nil
	rendered, ok := c.render(spec)
	if !ok {
		return false
	}
	return canonicalChainBody(strings.Join(rendered, "\n")) == canonicalChainBody(body)
}

// canonicalChainBody removes the indentation the surrounding channel adds and the
// line endings and blank lines at the body's edges. Every byte inside stays as it is,
// so an extra blank line or a moved rule-block line is not normalized away.
func canonicalChainBody(body string) string {
	lines := strings.Split(strings.ReplaceAll(body, "\r\n", "\n"), "\n")
	first, last := 0, len(lines)
	for first < last && strings.TrimSpace(lines[first]) == "" {
		first++
	}
	for last > first && strings.TrimSpace(lines[last-1]) == "" {
		last--
	}
	lines = lines[first:last]
	if len(lines) == 0 {
		return ""
	}
	indent := lines[0][:len(lines[0])-len(strings.TrimLeft(lines[0], " \t"))]
	for at, line := range lines {
		if line == "" {
			continue
		}
		if !strings.HasPrefix(line, indent) {
			return strings.Join(lines, "\n")
		}
		lines[at] = line[len(indent):]
	}
	return strings.Join(lines, "\n")
}

// chainParens reports the text inside exactly one pair of outer parentheses, using the
// lexer's tokens so a quoted bracket stays text and every delimiter pairs.
func chainParens(text string) (string, bool) {
	tokens, diagnostics := birdcfg.LexConfigText("chain condition", text)
	if len(diagnostics) != 0 || len(tokens) < 3 || tokens[0].Text != "(" {
		return "", false
	}
	tokens = tokens[:len(tokens)-1]
	last := len(tokens) - 1
	if tokens[last].Text != ")" {
		return "", false
	}
	var open []string
	for at, token := range tokens {
		var ok bool
		open, ok = chainDelimiterStep(open, token.Text)
		if !ok {
			return "", false
		}
		if at != 0 && len(open) == 0 && at != last {
			return "", false
		}
	}
	if len(open) != 0 {
		return "", false
	}
	return text[tokens[0].Span.End.Offset:tokens[last].Span.Start.Offset], true
}

// peerChainUnreadable differs from the chain mode, so the page shows no empty rule list.
const peerChainUnreadable = "inline filter"

const peerChainReadOnly = "This inline filter cannot be represented as numbered rules. Use the BIRD block to change it."

func (p *peerChainPage) chainField(field *adaptiveChannelFilterField, filter configmap.ChannelFilter, staged *configmap.ChannelChainDraft) {
	if p == nil {
		return
	}
	var spec chainSpec
	if field.Value == directionModeChain {
		codec := p.reader.codec(field.Family, field.Direction)
		var ok bool
		if staged != nil {
			spec, ok = codec.read(staged.Body)
		} else if filter.Mode == configmap.FilterInline && filter.Origin == configmap.OriginLocal {
			spec, field.ChainBody, ok = p.readChain(codec, filter.Span)
		}
		if !ok {
			field.Value = peerChainUnreadable
			if field.Editable {
				field.Origin = peerChainReadOnly
				field.Editable = false
			}
		}
	}
	hidden := field.Value != directionModeChain
	field.Chain = p.reader.chainRules(chainRulesRequest{
		Prefix: builderChannelInput(field.Family, field.Direction), Family: field.Family, Direction: field.Direction, Spec: spec,
		Hidden: hidden, Locked: !field.Editable,
	})
	field.Chain.Off = field.ChannelOff
}

func (p *peerChainPage) readChain(codec chainRulesCodec, span birdcfg.Span) (chainSpec, string, bool) {
	src, node, ok := chainNodeAt(p.parsed, span)
	if !ok {
		return chainSpec{}, "", false
	}
	if body, ok := configmap.InlineChainBody(src, node); ok {
		if spec, ok := codec.read(body); ok {
			return spec, body, true
		}
	}
	direction, ok := codec.templateChain(src, node)
	if !ok {
		return chainSpec{}, "", false
	}
	// Compare form output so saving unchanged rules doesn't reformat handwritten filters.
	body, ok := codec.render(direction.Rules)
	return direction.Rules, strings.Join(body, "\n"), ok
}

func chainNodeAt(parsed *birdcfg.ParsedConfig, span birdcfg.Span) (string, *birdcfg.Node, bool) {
	for _, file := range parsed.Files {
		if file.Source.Path != span.File {
			continue
		}
		if node := nodeWithSpan(file.Nodes, span); node != nil {
			return file.Source.Text, node, true
		}
	}
	return "", nil, false
}

func nodeWithSpan(nodes []*birdcfg.Node, span birdcfg.Span) *birdcfg.Node {
	for _, node := range nodes {
		if node.Span == span {
			return node
		}
		if found := nodeWithSpan(node.Body, span); found != nil {
			return found
		}
	}
	return nil
}

func (s *Server) peerChainCatalog(saved *birdcfg.ParsedConfig, pending configmap.Draft) (bgpTemplateCatalog, *readOrder) {
	if draftStagesNothing(pending) {
		return newBGPTemplateCatalog(saved.Files), newReadOrder(saved.Files)
	}
	candidate, blockers, err := s.adaptiveEdits(saved, pending)
	if err != nil || len(blockers) != 0 {
		return newBGPTemplateCatalog(saved.Files), newReadOrder(nil)
	}
	files := candidate.parsed.Files
	return newBGPTemplateCatalog(files), newReadOrder(files)
}

func draftStagesNothing(draft configmap.Draft) bool {
	return draft.RouterID == nil && len(draft.Peers) == 0 && len(draft.BGPTemplates) == 0 &&
		len(draft.Policies) == 0 && len(draft.Functions) == 0 && len(draft.PrefixSets) == 0 &&
		len(draft.ASSets) == 0 && len(draft.Communities) == 0 && len(draft.StaticRoutes) == 0 &&
		len(draft.StaticBlocks) == 0 && len(draft.RPKIServers) == 0 && len(draft.BMPStations) == 0 && len(draft.Pipes) == 0 &&
		len(draft.Internal) == 0
}

func peerChainInputs(r *http.Request) map[string]bgpTemplateDirection {
	inputs := make(map[string]bgpTemplateDirection, 2*len(adaptiveNewPeerFamilies))
	for _, family := range adaptiveNewPeerFamilies {
		for _, direction := range adaptiveFilterDirections {
			inputs[builderChannelInput(family, direction)] = peerChainFromForm(r, family, direction)
		}
	}
	return inputs
}

func peerChainFromForm(r *http.Request, family, direction string) bgpTemplateDirection {
	if r.Form == nil {
		// A body the framework already refused yields no rules; the form's other fields
		// are read the same way, so the page still shows what it could decode.
		if err := r.ParseForm(); err != nil {
			return bgpTemplateDirection{Mode: directionModeChain}
		}
	}
	spec := parseBGPTemplateDirection(r.Form, family, direction)
	spec.Mode = directionModeChain
	return spec
}

func (r peerChainReader) chainDraft(form url.Values, family, direction, stated string, errs map[string]string) (*configmap.ChannelChainDraft, bool) {
	spec := parseBGPTemplateDirection(form, family, direction)
	spec.Mode = directionModeChain
	body, ok := r.chainBody(family, direction, spec, errs)
	if !ok {
		return nil, false
	}
	if canonicalChainBody(body) == canonicalChainBody(stated) {
		return nil, true
	}
	return &configmap.ChannelChainDraft{Body: body, Functions: chainFunctions(spec.Rules)}, true
}

func keepStagedChain(staged, change *configmap.ChannelChainDraft, replaced bool) *configmap.ChannelChainDraft {
	if replaced {
		return nil
	}
	return keepStagedValue(staged, change)
}

func chainFunctions(spec chainSpec) []string {
	var functions []string
	for _, rule := range spec.Rules {
		for _, condition := range rule.Conditions {
			if condition.Kind == chainConditionFunction {
				functions = append(functions, condition.Text)
			}
		}
	}
	return functions
}
