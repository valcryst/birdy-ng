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
	Scope map[string]functionRuleScope `json:",omitempty"`
}

type functionRuleScope struct {
	Tables  []string
	Symbols []string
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
}

func (e functionRules) JSON() (string, error) {
	data, err := json.Marshal(e)
	return string(data), err
}

func functionBodyDigest(body string) string {
	sum := sha256.Sum256([]byte(body))
	return hex.EncodeToString(sum[:])
}

func (e functionRules) postedBody(form url.Values, original, kind string) (string, error) {
	if form.Get("functionDigest") != e.Digest {
		return "", errors.New("The " + kind + " body changed. Reload the page before editing.")
	}
	return readPolicyRuleBody(form, original, kind)
}

func readPolicyRuleBody(form url.Values, original, kind string) (string, error) {
	if !form.Has("functionBody") {
		return "", errors.New("The " + kind + " builder did not submit a body. Reload the page before editing.")
	}
	body := strings.ReplaceAll(form.Get("functionBody"), "\r\n", "\n")
	if body == strings.ReplaceAll(original, "\r\n", "\n") {
		return original, nil
	}
	if len(body) > maxRawConfig {
		return "", errors.New("The generated " + kind + " exceeds the config editor’s size limit.")
	}
	return configmap.TrimFilterBody(body), nil
}

func projectFunctionRules(body string) (functionRuleList, error) {
	return projectPolicyRules(body, "function builder_body() {\n", birdcfg.NodeFunction)
}

func projectFilterRules(body string) (functionRuleList, error) {
	return projectPolicyRules(body, adaptivePolicyRuleWrapHead, birdcfg.NodeFilter)
}

func projectPolicyRules(body, head string, kind birdcfg.NodeKind) (functionRuleList, error) {
	src := head + body + "\n}"
	file, diagnostics := birdcfg.ParseFile("policy body", src)
	if len(diagnostics) != 0 {
		return functionRuleList{}, fmt.Errorf("%s", diagnostics[0])
	}
	if len(file.Nodes) != 1 || file.Nodes[0].Kind != kind {
		return functionRuleList{}, errors.New("expected one policy body")
	}
	tokens, _ := birdcfg.LexConfigText("policy body", src)
	// The rows show one file, so reordering them would move commands the editor cannot see.
	if birdcfg.ContainsInclude(file.Nodes) {
		return functionRuleList{}, errors.New("policy body with an include")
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
		v.Notice = "This function could not be opened in the builder. Use BIRD code to edit it."
		return
	}
	signature, _ := (configmap.Function{Signature: v.block.Signature}).ParsedSignature()
	v.Rule = &functionRules{Digest: functionBodyDigest(v.block.Body), Body: body, Bool: signature.ReturnType == "bool"}
}

type functionRuleCatalog struct {
	projection *configmap.Projection
	tables     []configmap.TableDeclaration
	order      *readOrder
}

func newFunctionRuleCatalog(parsed *birdcfg.ParsedConfig) functionRuleCatalog {
	return functionRuleCatalog{configmap.ProjectConfig(parsed), configmap.TableDeclarations(parsed), newReadOrder(parsed.Files)}
}

func (c functionRuleCatalog) before(span birdcfg.Span) (scope functionRuleScope) {
	pos, ok := c.order.at(span)
	if !ok {
		return scope
	}
	for _, table := range c.tables {
		if (table.Family == "roa4" || table.Family == "roa6") && c.order.before(table.Span, pos) {
			scope.Tables = append(scope.Tables, table.Name)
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
	return scope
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
		if call, ok := n.Expr.(*birdcfg.ExprCall); ok && (len(call.Args) == 1 || len(call.Args) == 3) {
			if name, ok := call.Callee.(*birdcfg.ExprIdent); ok && name.Name == "roa_check" {
				spans := make([]birdcfg.Span, len(call.Args))
				for i, arg := range call.Args {
					spans[i] = arg.ExprSpan()
				}
				r.Fields = p.fields("roa", lo, expr.End.Offset, spans...)
			}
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
	if binary, ok := n.Expr.(*birdcfg.ExprBinary); ok && binary.Op == "=" {
		return "assign", p.fields("assign", lo, hi, binary.Left.ExprSpan(), binary.Right.ExprSpan())
	}
	if call, ok := n.Expr.(*birdcfg.ExprCall); ok && len(call.Args) == 1 {
		arg := call.Args[0].ExprSpan()
		if name, ok := call.Callee.(*birdcfg.ExprIdent); ok && name.Name == "unset" {
			return "unset", p.fields("unset", lo, hi, arg)
		}
		if method, ok := call.Callee.(*birdcfg.ExprMember); ok {
			if attr, ok := method.Object.(*birdcfg.ExprIdent); ok {
				if attr.Name == "bgp_path" && method.Name == "prepend" {
					return "prepend", p.fields("prepend", lo, hi, arg)
				}
				kind := map[string]string{"bgp_community": "standard", "bgp_ext_community": "extended", "bgp_large_community": "large"}[attr.Name]
				if kind != "" && (method.Name == "add" || method.Name == "delete") {
					kind = method.Name + "-" + kind
					return kind, p.fields(kind, lo, hi, call.Args[0].ExprSpan())
				}
			}
		}
	}
	return "custom", p.fields("custom", lo, hi, n.Span)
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
		termSpan := term.ExprSpan()
		if b, ok := term.(*birdcfg.ExprBinary); ok && b.Op == "=" {
			l, ident := b.Left.(*birdcfg.ExprIdent)
			r, literal := b.Right.(*birdcfg.ExprLiteral)
			if ident && l.Name == "net" && literal && r.Kind == birdcfg.TokenPrefix {
				terms = append(terms, *p.fields("prefix", termSpan.Start.Offset, termSpan.End.Offset, r.ExprSpan()))
				return
			}
		}
		terms = append(terms, *p.fields("expression", termSpan.Start.Offset, termSpan.End.Offset, termSpan))
	}
	// Keep comments between operands or around groups attached to their full expression.
	if text := p.src[span.Start.Offset:span.End.Offset]; strings.Contains(text, "/*") || strings.Contains(text, "#") {
		root, join = expr, ""
	}
	visit(root)
	return terms, join
}
