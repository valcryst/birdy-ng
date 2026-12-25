package web

import (
	"strings"

	"github.com/valcryst/birdy-ng/internal/birdcfg"
)

func (c chainRulesCodec) templateChain(src string, node *birdcfg.Node) (bgpTemplateDirection, bool) {
	var spec chainSpec
	if node.Expr != nil && !node.Braced {
		rule, ok := c.templateRule(src, node.Expr, chainDefault{Decision: chainAccept})
		if !ok {
			return bgpTemplateDirection{}, false
		}
		spec.Rules = []chainRule{rule}
		spec.Default.Decision = chainReject
	} else if !node.Braced || !c.templateChainBody(src, node.Body, &spec) {
		return bgpTemplateDirection{}, false
	}
	if _, ok := c.render(spec); !ok {
		return bgpTemplateDirection{}, false
	}
	return bgpTemplateDirection{Mode: directionModeChain, Rules: spec}, true
}

func (c chainRulesCodec) templateChainBody(src string, nodes []*birdcfg.Node, spec *chainSpec) bool {
	for i, node := range nodes {
		if node.Kind != birdcfg.NodeIf {
			terminal, ok := c.templateTerminal(src, nodes[i:])
			spec.Default = terminal
			return ok
		}
		terminal, ok := c.templateTerminal(src, node.Body)
		if !ok {
			return false
		}
		rule, ok := c.templateRule(src, node.Expr, terminal)
		if !ok {
			return false
		}
		spec.Rules = append(spec.Rules, rule)
		if len(node.Else) != 0 {
			// With a terminal then branch, the tail runs only after the else branch.
			return c.templateChainBody(src, append(append([]*birdcfg.Node(nil), node.Else...), nodes[i+1:]...), spec)
		}
	}
	// Falling off a BIRD filter is a runtime error, not an explicit reject.
	return false
}

func (c chainRulesCodec) templateTerminal(src string, nodes []*birdcfg.Node) (chainDefault, bool) {
	if len(nodes) == 1 && nodes[0].Braced && len(nodes[0].Head) == 0 {
		return c.templateTerminal(src, nodes[0].Body)
	}
	if len(nodes) == 0 {
		return chainDefault{}, false
	}
	last := nodes[len(nodes)-1]
	if last.Kind != birdcfg.NodeStatement || len(last.Head) != 1 || last.Expr != nil && !c.namedFilter {
		return chainDefault{}, false
	}
	decision, ok := chainDecisionLine(last.Head[0].Text + ";")
	if !ok {
		return chainDefault{}, false
	}
	var message string
	if last.Expr != nil {
		message = templateExpressionText(src, last.Expr)
		if builderExpressionProblem(message) != "" {
			return chainDefault{}, false
		}
	}
	actions, ok := c.templateActions(src, nodes[:len(nodes)-1])
	return chainDefault{Decision: decision, Message: message, Actions: actions}, ok
}

func (c chainRulesCodec) templateActions(src string, nodes []*birdcfg.Node) ([]chainAction, bool) {
	var lines []string
	for _, node := range nodes {
		if node.Kind != birdcfg.NodeStatement || node.Expr == nil || len(node.Head) != 0 {
			return nil, false
		}
		lines = append(lines, templateExpressionText(src, node.Expr)+";")
	}
	actions, ok := c.readTemplateActions(lines)
	if !ok {
		return nil, false
	}
	for i := range actions {
		if actions[i].Kind.communityMethod() != "" {
			actions[i].Text = canonicalCommunityText(actions[i].Text)
		}
	}
	var rendered []string
	for _, action := range actions {
		statement, problem := c.actionStatement(action)
		if problem != "" {
			return nil, false
		}
		rendered = append(rendered, statement.expand()...)
	}
	// A community operand must not change which attribute the original action modified.
	if len(lines) != len(rendered) {
		return nil, false
	}
	for i, line := range lines {
		attribute, _, _ := strings.Cut(line, ".")
		renderedAttribute, _, _ := strings.Cut(rendered[i], ".")
		if attribute != renderedAttribute {
			return nil, false
		}
	}
	return actions, true
}

func (c chainRulesCodec) templateRule(src string, expr birdcfg.Expr, terminal chainDefault) (chainRule, bool) {
	if expr == nil {
		return chainRule{}, false
	}
	expr = ungroupTemplateExpression(expr)
	rule := chainRule{Match: chainMatchAll, Decision: terminal.Decision, Message: terminal.Message, Actions: terminal.Actions}
	if binary, ok := expr.(*birdcfg.ExprBinary); ok {
		if match, ok := chainConnectorToken(binary.Op); ok {
			rule.Match = match
		}
	}
	var terms []birdcfg.Expr
	terms = templateChainTerms(terms, expr, rule.Match)
	for _, term := range terms {
		term = ungroupTemplateExpression(term)
		negated := false
		if unary, ok := term.(*birdcfg.ExprUnary); ok && unary.Op == "!" {
			negated = true
			term = ungroupTemplateExpression(unary.Operand)
		}
		text := templateExpressionText(src, term)
		condition, ok := c.parseCondition(text)
		if !ok {
			condition, ok = readChainExpression(text)
		}
		if !ok {
			return chainRule{}, false
		}
		if _, problem := c.conditionTerm(condition); problem != "" {
			condition, ok = readChainExpression(text)
			if !ok {
				return chainRule{}, false
			}
		}
		condition.Not = negated
		condition.Text = strings.TrimSpace(condition.Text)
		rule.Conditions = append(rule.Conditions, condition)
	}
	return rule, true
}

func templateChainTerms(terms []birdcfg.Expr, expr birdcfg.Expr, match chainMatch) []birdcfg.Expr {
	if binary, ok := ungroupTemplateExpression(expr).(*birdcfg.ExprBinary); ok {
		if connector, ok := chainConnectorToken(binary.Op); ok && connector == match {
			return templateChainTerms(templateChainTerms(terms, binary.Left, match), binary.Right, match)
		}
	}
	return append(terms, expr)
}

func ungroupTemplateExpression(expr birdcfg.Expr) birdcfg.Expr {
	for {
		group, ok := expr.(*birdcfg.ExprGroup)
		if !ok {
			return expr
		}
		expr = group.Inner
	}
}

func templateExpressionText(src string, expr birdcfg.Expr) string {
	span := expr.ExprSpan()
	switch e := expr.(type) {
	case *birdcfg.ExprAssign:
		return e.Target.Name + " = " + templateExpressionText(src, e.Value)
	case *birdcfg.ExprBinary:
		return templateExpressionText(src, e.Left) + " " + e.Op + " " + templateExpressionText(src, e.Right)
	case *birdcfg.ExprCall:
		args := make([]string, 0, len(e.Args))
		for _, arg := range e.Args {
			args = append(args, templateExpressionText(src, arg))
		}
		return templateExpressionText(src, e.Callee) + "(" + strings.Join(args, ", ") + ")"
	case *birdcfg.ExprMember:
		return templateExpressionText(src, e.Object) + "." + e.Name
	case *birdcfg.ExprGroup:
		return "(" + templateExpressionText(src, e.Inner) + ")"
	case *birdcfg.ExprUnary:
		return e.Op + templateExpressionText(src, e.Operand)
	}
	text := src[span.Start.Offset:span.End.Offset]
	if !strings.ContainsAny(text, "\r\n#/") {
		return text
	}
	tokens, _ := birdcfg.LexConfigText(span.File, text)
	var out strings.Builder
	for i, token := range tokens[:len(tokens)-1] {
		if i != 0 && len(token.Leading) != 0 {
			out.WriteByte(' ')
		}
		out.WriteString(token.Text)
	}
	return out.String()
}
