package web

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"sort"
	"strings"

	"github.com/valcryst/birdy-ng/internal/birdcfg"
	"github.com/valcryst/birdy-ng/internal/configmap"
	birdconf "github.com/valcryst/birdy-ng/internal/render"
)

type functionRules struct {
	Digest string
	Body   functionRuleList
	Bool   bool
	functionRuleScope
	Scope        map[string]functionRuleScope `json:",omitempty"`
	RouteSources []string
}

type functionRuleScope struct {
	Tables        []string
	ASPATables    []string
	Symbols       []string
	PrefixSets    []string
	ASSets        []string
	Conditions    []functionRuleName
	Calls         []functionRuleName
	Communities   []functionRuleName
	CommunitySets []functionRuleName
	Numbers       []functionRuleName
	Addresses     []functionRuleName
}

type functionRuleName struct {
	Name      string
	Detail    string `json:",omitempty"`
	Attribute string `json:",omitempty"`
}

type functionRuleList struct {
	Rows              []functionRule
	Open, Tail, Close string
	Braced            bool
}

type functionRule struct {
	Kind, Before, Trailing string
	Fields                 *functionRuleFields  `json:",omitempty"`
	Terms                  []functionRuleFields `json:",omitempty"`
	Join                   string               `json:",omitempty"`
	Body, Else             *functionRuleList    `json:",omitempty"`
	ElsePrefix             string               `json:",omitempty"`
	CasePrefix             string               `json:",omitempty"`
}

// Parts surround editable operands, keeping spelling and comments outside them.
type functionRuleFields struct {
	Kind          string
	Values, Parts []string
	Not           bool   `json:",omitempty"`
	Open, Close   string `json:",omitempty"`
}

func (e functionRules) JSON() (string, error) {
	e.RouteSources = chainRouteSources[:]
	data, err := json.Marshal(e)
	return string(data), err
}

func functionBodyDigest(body string) string {
	sum := sha256.Sum256([]byte(body))
	return hex.EncodeToString(sum[:])
}

func (e functionRules) postedBody(form url.Values, original string) (string, error) {
	if form.Get("functionDigest") != e.Digest {
		return "", errors.New("The function body changed. Reload the page before editing.")
	}
	return readFunctionBody(form, original)
}

func readFunctionBody(form url.Values, original string) (string, error) {
	if !form.Has("functionBody") {
		return "", errors.New("The function builder did not submit a body. Reload the page before editing.")
	}
	body := strings.ReplaceAll(form.Get("functionBody"), "\r\n", "\n")
	if body == strings.ReplaceAll(original, "\r\n", "\n") {
		return original, nil
	}
	if len(body) > maxRawConfig {
		return "", errors.New("The generated function exceeds the config editor’s size limit.")
	}
	return configmap.TrimFilterBody(body), nil
}

func projectFunctionRules(body string) (functionRuleList, error) {
	const head = "function builder_body() {\n"
	src := head + body + "\n}"
	file, diagnostics := birdcfg.ParseFile("function body", src)
	if len(diagnostics) != 0 {
		return functionRuleList{}, fmt.Errorf("%s", diagnostics[0])
	}
	if len(file.Nodes) != 1 || file.Nodes[0].Kind != birdcfg.NodeFunction {
		return functionRuleList{}, errors.New("expected one function body")
	}
	tokens, _ := birdcfg.LexConfigText("function body", src)
	// The rows show one file, so reordering them would move commands the editor cannot see.
	if birdcfg.ContainsInclude(file.Nodes) {
		return functionRuleList{}, errors.New("function body with an include")
	}
	p := functionRuleProjector{src, tokens}
	return p.list(file.Nodes[0].Body, len(head), len(head)+len(body)), nil
}

func (s *Server) loadFunctionRules(v *adaptivePolicyEditView, source adaptivePolicyEditSource) {
	v.ExistingCode = birdconf.MaskPasswords(v.ExistingCode)
	v.Preview = v.ExistingCode
	if !v.CanSave {
		return
	}
	v.loadFunctionRuleBody()
	if v.Rule == nil {
		return
	}
	parsed := source.config.parsed
	if !draftStagesNothing(source.pending) {
		candidate, blockers, err := s.adaptiveEdits(parsed, source.pending)
		if err == nil && len(blockers) == 0 {
			parsed = &birdcfg.ParsedConfig{Files: candidate.parsed.Files, Root: candidate.parsed.Files[0]}
		}
	}
	catalog := newFunctionRuleCatalog(parsed)
	for _, f := range catalog.projection.Functions {
		if f.Name == v.BlockName {
			v.Rule.functionRuleScope = catalog.before(f.Span)
			break
		}
	}
}

func (v *adaptivePolicyEditView) loadFunctionRuleBody() {
	if v.block.Body != birdconf.MaskPasswords(v.block.Body) {
		v.Notice = "This function contains masked values and cannot be edited in the builder."
		return
	}
	body, err := projectFunctionRules(v.block.Body)
	if err != nil {
		v.Notice = "This function could not be opened in the builder. Use BIRD block to edit it."
		return
	}
	signature, _ := (configmap.Function{Signature: v.block.Signature}).ParsedSignature()
	v.Rule = &functionRules{Digest: functionBodyDigest(v.block.Body), Body: body, Bool: signature.ReturnType == "bool"}
}

type functionRuleCatalog struct {
	projection *configmap.Projection
	tables     []configmap.TableDeclaration
	names      bgpTemplateCatalog
	order      *readOrder
}

func newFunctionRuleCatalog(parsed *birdcfg.ParsedConfig) functionRuleCatalog {
	return functionRuleCatalog{configmap.ProjectConfig(parsed), configmap.TableDeclarations(parsed), newBGPTemplateCatalog(parsed.Files), newReadOrder(parsed.Files)}
}

func (c functionRuleCatalog) before(span birdcfg.Span) (scope functionRuleScope) {
	pos, ok := c.order.at(span)
	if !ok {
		return scope
	}
	for _, table := range c.tables {
		if !c.order.before(table.Span, pos) {
			continue
		}
		switch {
		case validationTableFits(chainConditionROA, table.Family):
			scope.Tables = append(scope.Tables, table.Name)
		case validationTableFits(chainConditionASPA, table.Family):
			scope.ASPATables = append(scope.ASPATables, table.Name)
		}
	}
	for _, f := range c.projection.Functions {
		if f.CallableBool() && c.order.before(f.Span, pos) {
			scope.Symbols = append(scope.Symbols, f.Name+"()")
		}
	}
	for _, set := range c.projection.PrefixSets {
		if c.order.before(set.Span, pos) {
			scope.Symbols = append(scope.Symbols, "net ~ "+set.Name)
		}
	}
	sort.Strings(scope.Symbols)
	c.addNames(&scope, pos)
	return scope
}

func (c functionRuleCatalog) addNames(scope *functionRuleScope, pos int) {
	for _, functions := range [][]bgpTemplateFunction{c.names.Functions, c.names.Calls} {
		for _, f := range functions {
			if c.order.before(f.span, pos) {
				scope.Conditions = append(scope.Conditions, functionRuleName{Name: f.Name, Detail: f.Params})
			}
		}
	}
	for _, set := range c.names.PrefixSets {
		if c.order.before(set.span, pos) {
			scope.PrefixSets = append(scope.PrefixSets, set.Name)
		}
	}
	for _, set := range c.names.ASSets {
		if c.order.before(set.span, pos) {
			scope.ASSets = append(scope.ASSets, set.Name)
		}
	}
	for _, community := range c.names.Communities {
		if c.order.before(community.span, pos) {
			scope.Communities = append(scope.Communities, functionRuleName{community.Name, community.Value, community.Attribute})
		}
	}
	for _, operand := range c.names.Operands {
		if !c.order.before(operand.span, pos) {
			continue
		}
		name := functionRuleName{operand.Name, operand.Detail, operand.Attribute}
		switch operand.Kind {
		case operandFunction:
			scope.Calls = append(scope.Calls, name)
		case operandCommunitySet:
			scope.CommunitySets = append(scope.CommunitySets, name)
		case operandNumber:
			scope.Numbers = append(scope.Numbers, name)
		case operandAddress:
			scope.Addresses = append(scope.Addresses, name)
		}
	}
}

type functionRuleProjector struct {
	src    string
	tokens []birdcfg.Token
}

func (p functionRuleProjector) token(at int) int {
	return sort.Search(len(p.tokens), func(i int) bool { return p.tokens[i].Span.Start.Offset >= at })
}

func (p functionRuleProjector) start(i int) int { return p.tokens[i].Span.Start.Offset }
func (p functionRuleProjector) end(i int) int   { return p.tokens[i].Span.End.Offset }

func (p functionRuleProjector) list(nodes []*birdcfg.Node, lo, hi int) functionRuleList {
	list := functionRuleList{Rows: make([]functionRule, 0, len(nodes))}
	for _, n := range nodes {
		r := p.rule(n)
		r.Before = list.afterPrevious(p.src[lo:n.Span.Start.Offset])
		lo = n.Span.End.Offset
		list.Rows = append(list.Rows, r)
	}
	list.Tail = list.afterPrevious(p.src[lo:hi])
	return list
}

func (l *functionRuleList) afterPrevious(gap string) string {
	if len(l.Rows) == 0 || !strings.HasPrefix(strings.TrimLeft(gap, " \t"), "#") {
		return gap
	}
	end := strings.IndexAny(gap, "\r\n")
	if end < 0 {
		end = len(gap)
	}
	l.Rows[len(l.Rows)-1].Trailing = gap[:end]
	return gap[end:]
}

func (p functionRuleProjector) branch(nodes []*birdcfg.Node, at int, braced bool) (*functionRuleList, int) {
	first := p.token(at)
	if !braced {
		if len(nodes) == 0 {
			return &functionRuleList{}, at
		}
		end := nodes[len(nodes)-1].Span.End.Offset
		list := p.list(nodes, p.start(first), end)
		list.Open = p.src[at:p.start(first)]
		return &list, end
	}
	lo := p.end(first)
	end := lo
	if len(nodes) > 0 {
		end = nodes[len(nodes)-1].Span.End.Offset
	}
	last := p.token(end)
	list := p.list(nodes, lo, p.start(last))
	list.Open, list.Close, list.Braced = p.src[at:lo], p.tokens[last].Text, true
	return &list, p.end(last)
}

func (p functionRuleProjector) fields(kind string, lo, hi int, spans ...birdcfg.Span) *functionRuleFields {
	f := &functionRuleFields{Kind: kind}
	for _, s := range spans {
		f.Parts = append(f.Parts, p.src[lo:s.Start.Offset])
		f.Values = append(f.Values, p.src[s.Start.Offset:s.End.Offset])
		lo = s.End.Offset
	}
	f.Parts = append(f.Parts, p.src[lo:hi])
	return f
}

func (p functionRuleProjector) rule(n *birdcfg.Node) functionRule {
	lo, hi := n.Span.Start.Offset, n.Span.End.Offset
	r := functionRule{}
	switch n.Kind {
	case birdcfg.NodeIf:
		r.Kind = "if"
		expr := n.Expr.ExprSpan()
		r.Fields = p.fields("expression", lo, p.end(p.token(expr.End.Offset)), expr)
		r.Terms, r.Join = p.conditions(n.Expr)
		var end int
		r.Body, end = p.branch(n.Body, p.end(p.token(expr.End.Offset)), n.Braced)
		if n.ElseBraced || len(n.Else) > 0 {
			keyword := p.end(p.token(end))
			r.ElsePrefix = p.src[end:keyword]
			r.Else, _ = p.branch(n.Else, keyword, n.ElseBraced)
		}
	case birdcfg.NodeCase:
		r.Kind = "case"
		expr := n.Expr.ExprSpan()
		r.CasePrefix = p.src[lo:expr.Start.Offset]
		r.Fields = p.fields("expression", lo, expr.End.Offset, expr)
		if kind, spans := p.validation(n.Expr); kind != "" {
			r.Fields = p.fields(kind, lo, expr.End.Offset, spans...)
		} else if text := p.text(n.Expr); text == "source" || text == "net.type" {
			r.Fields = p.fields(map[string]string{"source": "source", "net.type": "net-type"}[text], lo, expr.End.Offset)
		}
		r.Body, _ = p.branch(n.Body, expr.End.Offset, true)
	case birdcfg.NodeCaseArm:
		colon := n.Head[len(n.Head)-1].Span
		r.Kind = "else"
		if n.Expr != nil {
			r.Kind = "match"
			span := n.Head[0].Span
			span.End = n.Head[len(n.Head)-2].Span.End
			r.Fields = p.fields("match", lo, colon.End.Offset, span)
		} else {
			r.Fields = p.fields("else", lo, colon.End.Offset)
		}
		r.Body, _ = p.branch(n.Body, colon.End.Offset, n.Braced)
	case birdcfg.NodeFor:
		r.Kind = "for"
		iterator := n.Head[len(n.Head)-1].Span
		expr := n.Expr.ExprSpan()
		do := p.end(p.token(expr.End.Offset))
		spans := []birdcfg.Span{iterator, expr}
		if len(n.Head) > 2 {
			typ := n.Head[1].Span
			typ.End = n.Head[len(n.Head)-2].Span.End
			spans = append([]birdcfg.Span{typ}, spans...)
		}
		r.Fields = p.fields("for", lo, do, spans...)
		r.Body, _ = p.branch(n.Body, do, n.Braced)
	case birdcfg.NodeBlock:
		if len(n.Head) != 0 {
			r.Kind, r.Fields = p.action(n)
			break
		}
		r.Kind = "block"
		r.Body, _ = p.branch(n.Body, lo, true)
	case birdcfg.NodeReturn:
		r.Kind = "return"
		if n.Expr != nil {
			r.Fields = p.fields("return", lo, hi, n.Expr.ExprSpan())
			r.Terms, r.Join = p.conditions(n.Expr)
		} else {
			r.Fields = p.fields("return", lo, hi)
		}
	default:
		r.Kind, r.Fields = p.action(n)
	}
	return r
}

func (p functionRuleProjector) action(n *birdcfg.Node) (string, *functionRuleFields) {
	lo, hi := n.Span.Start.Offset, n.Span.End.Offset
	if len(n.Head) > 0 {
		switch kind := n.Head[0].Text; kind {
		case "print", "printn", "error", "accept", "reject":
			var spans []birdcfg.Span
			if n.Expr != nil {
				spans = append(spans, n.Expr.ExprSpan())
			} else if len(n.Head) > 1 {
				span := n.Head[1].Span
				span.End = n.Head[len(n.Head)-1].Span.End
				spans = append(spans, span)
			}
			return kind, p.fields(kind, lo, hi, spans...)
		}
	}
	if len(n.Head) > 1 {
		name := n.Head[len(n.Head)-1].Span
		typ := n.Head[0].Span
		typ.End = n.Head[len(n.Head)-2].Span.End
		spans := []birdcfg.Span{typ, name}
		if n.Expr != nil {
			spans = append(spans, n.Expr.ExprSpan())
		}
		return "declare", p.fields("declare", lo, hi, spans...)
	}
	switch expr := n.Expr.(type) {
	case *birdcfg.ExprAssign:
		if p.text(n.Expr) == strings.TrimSuffix(chainBlackholeLine, ";") {
			return "blackhole", p.fields("blackhole", lo, hi)
		}
		if kind, ok := functionAttributeKinds[expr.Target.Name]; ok {
			return kind, p.fields(kind, lo, hi, expr.Value.ExprSpan())
		}
		return "assign", p.fields("assign", lo, hi, expr.Target.ExprSpan(), expr.Value.ExprSpan())
	case *birdcfg.ExprMember:
		if size := functionCommunitySizes[p.text(expr.Object)]; size != "" && expr.Name == "empty" {
			return "empty-" + size, p.fields("empty-"+size, lo, hi)
		}
	case *birdcfg.ExprCall:
		if kind, span := p.callAction(expr); kind != "" {
			return kind, p.fields(kind, lo, hi, span)
		}
	}
	return "custom", p.fields("custom", lo, hi, n.Span)
}

var functionAttributeKinds = map[string]string{
	"bgp_local_pref": "local-pref", "preference": "preference", "bgp_med": "med", "igp_metric": "igp-metric",
	"bgp_next_hop": "next-hop", "bgp_origin": "origin",
}

var functionCommunitySizes = map[string]string{
	communityAttribute: "standard", communityExtendedAttribute: "extended", communityLargeAttribute: "large",
}

func (p functionRuleProjector) callAction(call *birdcfg.ExprCall) (string, birdcfg.Span) {
	if name, ok := call.Callee.(*birdcfg.ExprIdent); ok {
		if name.Name == "unset" && len(call.Args) == 1 {
			return "unset", call.Args[0].ExprSpan()
		}
		return "call", call.ExprSpan()
	}
	method, ok := call.Callee.(*birdcfg.ExprMember)
	if !ok || len(call.Args) != 1 {
		return "", birdcfg.Span{}
	}
	arg := call.Args[0].ExprSpan()
	object := p.text(method.Object)
	if object == "bgp_path" {
		return map[string]string{"prepend": "prepend", "delete": "path-delete"}[method.Name], arg
	}
	if size := functionCommunitySizes[object]; size != "" && (method.Name == "add" || method.Name == "delete" || method.Name == "filter") {
		return method.Name + "-" + size, arg
	}
	return "", birdcfg.Span{}
}

func (p functionRuleProjector) conditions(expr birdcfg.Expr) ([]functionRuleFields, string) {
	span := expr.ExprSpan()
	root := expr
	for group, ok := root.(*birdcfg.ExprGroup); ok; group, ok = root.(*birdcfg.ExprGroup) {
		root = group.Inner
	}
	join := ""
	if binary, ok := root.(*birdcfg.ExprBinary); ok && (binary.Op == "||" || binary.Op == "&&") {
		join = binary.Op
	}
	var terms []functionRuleFields
	var visit func(birdcfg.Expr)
	visit = func(term birdcfg.Expr) {
		if b, ok := term.(*birdcfg.ExprBinary); ok && b.Op == join {
			visit(b.Left)
			visit(b.Right)
			return
		}
		terms = append(terms, p.condition(term))
	}
	visit(root)
	// A rebuilt condition would lose comments between the operands or around a group.
	if text := p.src[span.Start.Offset:span.End.Offset]; strings.Contains(text, "/*") || strings.Contains(text, "#") {
		if len(terms) != 1 || terms[0].Kind == "expression" || !commentsInsideValues(text, terms[0].Values) {
			return []functionRuleFields{*p.fields("expression", span.Start.Offset, span.End.Offset, span)}, ""
		}
	}
	return terms, join
}

func commentsInsideValues(text string, values []string) bool {
	for _, value := range values {
		text = strings.Replace(text, value, "", 1)
	}
	return !strings.Contains(text, "/*") && !strings.Contains(text, "#")
}
