package web

import (
	"slices"
	"strings"
)

const (
	chainASFirst             = "first"
	chainASLast              = "last"
	chainASLastNonaggregated = "last_nonaggregated"
	chainASModeNumber        = "asn"
	chainASModeSet           = "set"
	chainPathMaskOpen        = "bgp_path ~ [= "
	chainPathMaskEnd         = " =]"
)

var chainASPositions = []string{chainASFirst, chainASLast, chainASLastNonaggregated}

func pathPatternCondition(mask string) (string, string) {
	if problem := chainExpressionProblem(mask, "path mask"); problem != "" {
		return "", problem
	}
	return chainPathMaskOpen + mask + chainPathMaskEnd, ""
}

func (c chainRulesCodec) pathSetCondition(attribute, name string) (string, string) {
	if !slices.ContainsFunc(c.catalog.ASSets, func(set bgpTemplateASSymbol) bool { return set.Name == name }) {
		return "", "choose a declared AS set."
	}
	if !c.chainSymbolReadable(name) {
		return "", name + " is not declared before this block."
	}
	return attribute + " ~ " + name, ""
}

func (c chainRulesCodec) asPositionCondition(condition chainCondition) (string, string) {
	if !slices.Contains(chainASPositions, condition.Position) {
		return "", "choose an AS path position."
	}
	attribute := "bgp_path." + condition.Position
	switch condition.Mode {
	case chainASModeNumber:
		if problem := builderASProblem(condition.Text); problem != "" {
			return "", problem
		}
		return attribute + " = " + condition.Text, ""
	case chainASModeSet:
		return c.pathSetCondition(attribute, condition.Text)
	}
	return "", "choose an AS number or an AS set."
}

func (c chainRulesCodec) readPathCondition(text string) (chainCondition, bool) {
	if mask, ok := strings.CutPrefix(text, chainPathMaskOpen); ok {
		if mask, ok := strings.CutSuffix(mask, chainPathMaskEnd); ok && chainExpressionProblem(mask, "path mask") == "" {
			return chainCondition{Kind: chainConditionPathPattern, Text: mask}, true
		}
	}
	attribute, comparison, _ := strings.Cut(text, " ")
	operator, operand, ok := strings.Cut(comparison, " ")
	if !ok {
		return chainCondition{}, false
	}
	condition := chainASPathOperand(attribute, operator, operand)
	if condition.Kind == "" {
		return chainCondition{}, false
	}
	term, problem := c.conditionTerm(condition)
	return condition, problem == "" && term == text
}

func chainASPathOperand(attribute, operator, operand string) chainCondition {
	if attribute == "bgp_path" && operator == "~" {
		return chainCondition{Kind: chainConditionPathSet, Text: operand}
	}
	position, ok := strings.CutPrefix(attribute, "bgp_path.")
	if !ok || !slices.Contains(chainASPositions, position) {
		return chainCondition{}
	}
	condition := chainCondition{Kind: chainConditionASPosition, Position: position, Text: operand}
	switch operator {
	case "=":
		condition.Mode = chainASModeNumber
	case "~":
		condition.Mode = chainASModeSet
	default:
		return chainCondition{}
	}
	return condition
}
