package web

import (
	"regexp"
	"slices"
	"strings"
)

func (c chainRulesCodec) communityCondition(text string) (string, string) {
	attribute, operand, problem := c.communityOperand(text, "The config has no community named "+text+".")
	if problem != "" {
		return "", problem
	}
	return operand + " ~ " + attribute, ""
}

func (c chainRulesCodec) communityOperand(text, unknownNameProblem string) (attribute, operand, problem string) {
	if builderSymbolPattern.MatchString(text) {
		community, declared := c.catalog.community(text)
		if !declared {
			return "", "", unknownNameProblem
		}
		return community.Attribute, text, c.readable(text)
	}
	if communityExtendedLiteral.MatchString(text) {
		operand, problem := filterCommunityAction{attribute: communityExtendedAttribute, method: "add"}.operand(text)
		return communityExtendedAttribute, operand, problem
	}
	value, problem := adaptiveCommunityLiteral(text)
	if problem != "" {
		return "", "", problem
	}
	attribute = communityAttribute
	if value.Large {
		attribute = communityLargeAttribute
	}
	return attribute, value.BIRD(), ""
}

func (c chainRulesCodec) readCommunitySourceOrExpression(text string) (chainCondition, bool) {
	for _, attribute := range []string{communityAttribute, communityExtendedAttribute, communityLargeAttribute} {
		if operand, ok := strings.CutSuffix(text, " ~ "+attribute); ok {
			return c.readCommunityCondition(text, operand, attribute)
		}
	}
	if match := chainRouteSourcePattern.FindStringSubmatch(text); match != nil {
		return readRouteSourceCondition(text, match[1])
	}
	return readChainExpression(text)
}

func readChainExpression(text string) (chainCondition, bool) {
	return chainCondition{Kind: chainConditionExpression, Text: text}, builderExpressionProblem(text) == ""
}

func (c chainRulesCodec) readCommunityCondition(text, operand, attribute string) (chainCondition, bool) {
	term, problem := c.communityCondition(operand)
	if problem == "" {
		if !strings.HasSuffix(term, " ~ "+attribute) {
			return chainCondition{}, false
		}
		if term == text {
			return chainCondition{Kind: chainConditionCommunity, Text: operand}, true
		}
	}
	// Keep valid raw expressions that the literal editor cannot spell byte for byte.
	return readChainExpression(text)
}

// Only BIRD 3.3.4's T_ENUM_RTS keywords are valid in filters; route.h has other values.
var chainRouteSources = [...]string{
	"RTS_STATIC", "RTS_INHERIT", "RTS_DEVICE", "RTS_STATIC_DEVICE", "RTS_REDIRECT",
	"RTS_RIP", "RTS_OSPF", "RTS_OSPF_IA", "RTS_OSPF_EXT1", "RTS_OSPF_EXT2",
	"RTS_BGP", "RTS_PIPE", "RTS_BABEL", "RTS_RPKI", "RTS_L3VPN", "RTS_AGGREGATED",
}

var chainRouteSourcePattern = regexp.MustCompile(`^source ~ \[ ([A-Z][A-Z0-9_]*(, [A-Z][A-Z0-9_]*)*) \]$`)

func routeSourceCondition(sources []string) (string, string) {
	if len(sources) == 0 {
		return "", "Choose at least one route source."
	}
	for _, source := range sources {
		if !slices.Contains(chainRouteSources[:], source) {
			return "", "Unknown route source " + source + "."
		}
	}
	ordered := make([]string, 0, len(chainRouteSources))
	for _, source := range chainRouteSources {
		if slices.Contains(sources, source) {
			ordered = append(ordered, source)
		}
	}
	return "source ~ [ " + strings.Join(ordered, ", ") + " ]", ""
}

func readRouteSourceCondition(text, members string) (chainCondition, bool) {
	sources := strings.Split(members, ", ")
	term, problem := routeSourceCondition(sources)
	// Reopening the editor must not reorder or deduplicate a saved set.
	if problem != "" || term != text {
		return chainCondition{}, false
	}
	return chainCondition{Kind: chainConditionSource, Sources: sources}, true
}
