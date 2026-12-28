package web

import (
	"slices"
	"strings"

	"github.com/valcryst/birdy-ng/internal/birdcfg"
)

var (
	functionEqualityOps   = []string{"=", "!="}
	functionMembershipOps = []string{"=", "!=", "~"}
	functionCommunityList = []string{communityAttribute, communityExtendedAttribute, communityLargeAttribute}
)

func (p functionRuleProjector) text(expr birdcfg.Expr) string {
	span := expr.ExprSpan()
	return p.src[span.Start.Offset:span.End.Offset]
}

// condition types one term. What the fields do not show stays in Open, Close and Parts, so
// an untouched term is written back byte for byte.
func (p functionRuleProjector) condition(term birdcfg.Expr) functionRuleFields {
	outer := term.ExprSpan()
	inner, negated := ungroupTemplateExpression(term), false
	if unary, ok := inner.(*birdcfg.ExprUnary); ok && unary.Op == "!" {
		negated, inner = true, ungroupTemplateExpression(unary.Operand)
	}
	f := p.typedCondition(inner)
	if f == nil {
		// Parentheses around an untyped expression may carry meaning for whoever wrote them.
		if !negated {
			inner = term
		}
		span := inner.ExprSpan()
		f = p.fields("expression", span.Start.Offset, span.End.Offset, span)
	}
	span := inner.ExprSpan()
	f.Not = negated
	f.Open = p.src[outer.Start.Offset:span.Start.Offset]
	f.Close = p.src[span.End.Offset:outer.End.Offset]
	return *f
}

func (p functionRuleProjector) typedCondition(expr birdcfg.Expr) *functionRuleFields {
	lo, hi := expr.ExprSpan().Start.Offset, expr.ExprSpan().End.Offset
	if call, ok := expr.(*birdcfg.ExprCall); ok {
		if name, ok := call.Callee.(*birdcfg.ExprIdent); ok && name.Name != "defined" {
			return p.fields("function", lo, hi, expr.ExprSpan())
		}
		return nil
	}
	binary, ok := expr.(*birdcfg.ExprBinary)
	if !ok {
		return nil
	}
	kind, spans := p.comparison(binary)
	if kind == "" {
		return nil
	}
	return p.fields(kind, lo, hi, spans...)
}

func (p functionRuleProjector) comparison(b *birdcfg.ExprBinary) (string, []birdcfg.Span) {
	left, right := b.Left.ExprSpan(), b.Right.ExprSpan()
	op := p.tokens[p.token(left.End.Offset)].Span
	_, named := b.Right.(*birdcfg.ExprIdent)
	_, set := b.Right.(*birdcfg.ExprSet)
	equality := slices.Contains(functionEqualityOps, b.Op)
	matches := b.Op == "~" && (named || set)

	switch attribute := p.text(b.Left); attribute {
	case "net":
		literal, ok := b.Right.(*birdcfg.ExprLiteral)
		if equality && (named || ok && literal.Kind == birdcfg.TokenPrefix) {
			return "prefix", []birdcfg.Span{op, right}
		}
		if matches {
			return "prefix-set", []birdcfg.Span{right}
		}
	case "net.len", "bgp_path.len":
		if slices.Contains(chainConditionOpChoices(), b.Op) {
			kind := chainConditionPrefixLength
			if attribute == "bgp_path.len" {
				kind = chainConditionPathLength
			}
			return string(kind), []birdcfg.Span{op, right}
		}
	case "net.type":
		if equality && named && strings.HasPrefix(p.text(b.Right), "NET_") {
			return "net-type", []birdcfg.Span{op, right}
		}
	case "source":
		if equality && named && slices.Contains(chainRouteSources[:], p.text(b.Right)) || b.Op == "~" && p.routeSources(b.Right) {
			return "source", []birdcfg.Span{op, right}
		}
	case "bgp_path":
		if mask, ok := p.pathMask(b.Right); ok && b.Op == "~" {
			return "path-pattern", []birdcfg.Span{mask}
		}
		if matches {
			return "path-set", []birdcfg.Span{right}
		}
	case "bgp_path.first", "bgp_path.last", "bgp_path.last_nonaggregated":
		if slices.Contains(functionMembershipOps, b.Op) {
			return "as-position", []birdcfg.Span{left, op, right}
		}
	case communityAttribute, communityExtendedAttribute, communityLargeAttribute:
		if matches {
			return "community-set", []birdcfg.Span{left, right}
		}
	}
	if b.Op == "~" && slices.Contains(functionCommunityList, p.text(b.Right)) {
		return "community", []birdcfg.Span{left, right}
	}
	if kind, spans := p.validation(b.Left); kind != "" && equality && slices.Contains(validationResults(chainConditionKind(kind)), "= "+p.text(b.Right)) {
		return kind, append(spans, op, right)
	}
	return "", nil
}

func (p functionRuleProjector) routeSources(expr birdcfg.Expr) bool {
	set, ok := expr.(*birdcfg.ExprSet)
	if !ok || len(set.Items) == 0 || strings.ContainsAny(p.text(expr), "#/") {
		return false
	}
	return !slices.ContainsFunc(set.Items, func(item birdcfg.Expr) bool {
		return !slices.Contains(chainRouteSources[:], p.text(item))
	})
}

func (p functionRuleProjector) pathMask(expr birdcfg.Expr) (birdcfg.Span, bool) {
	span := expr.ExprSpan()
	mask, ok := strings.CutPrefix(p.text(expr), "[=")
	if !ok {
		return span, false
	}
	mask = strings.TrimSuffix(mask, "=]")
	span.Start.Offset += len("[=") + len(mask) - len(strings.TrimLeft(mask, " \t\r\n"))
	span.End.Offset = span.Start.Offset + len(strings.TrimSpace(mask))
	return span, true
}

// validation reads the call that a comparison or a case checks against a table.
func (p functionRuleProjector) validation(expr birdcfg.Expr) (string, []birdcfg.Span) {
	call, ok := expr.(*birdcfg.ExprCall)
	if !ok {
		return "", nil
	}
	args := make([]birdcfg.Span, len(call.Args))
	for i, arg := range call.Args {
		args[i] = arg.ExprSpan()
	}
	switch name := p.text(call.Callee); {
	case name == "roa_check" && (len(args) == 1 || len(args) == 3):
		return "roa", args
	case (name == "aspa_check_upstream" || name == "aspa_check_downstream") && len(args) == 1:
		return "aspa", []birdcfg.Span{call.Callee.ExprSpan(), args[0]}
	}
	return "", nil
}
