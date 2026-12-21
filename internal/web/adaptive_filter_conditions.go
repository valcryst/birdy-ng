package web

import (
	"regexp"
	"slices"
	"strings"

	"github.com/valcryst/birdy-ng/internal/configmap"
)

var filterValidationPattern = regexp.MustCompile(`^(roa_check|aspa_check_upstream|aspa_check_downstream)\(([A-Za-z_][A-Za-z0-9_]*)\) (=|!=) ((?:ROA|ASPA)_(?:VALID|INVALID|UNKNOWN))$`)

func (c chainRulesCodec) conditionLengthLimit(kind chainConditionKind) (int64, bool) {
	if c.namedFilter && kind == chainConditionPrefixLength {
		return 128, true
	}
	return chainConditionLengthLimit(kind, c.family)
}

func (c chainRulesCodec) readFilterCondition(text string) (chainCondition, bool) {
	if source, ok := strings.CutPrefix(text, "source = "); ok && slices.Contains(chainRouteSources[:], source) {
		return chainCondition{Kind: chainConditionSource, Sources: []string{source}}, true
	}
	match := filterValidationPattern.FindStringSubmatch(text)
	if match == nil {
		return chainCondition{}, false
	}
	kind := chainConditionROA
	if match[1] != "roa_check" {
		kind = chainConditionASPA
	}
	condition := chainCondition{Kind: kind, Text: match[2], Op: match[3] + " " + match[4]}
	if kind == chainConditionASPA {
		condition.Mode = strings.TrimPrefix(match[1], "aspa_check_")
	}
	_, problem := c.validationCondition(condition)
	return condition, problem == ""
}

func (c chainRulesCodec) validationCondition(condition chainCondition) (string, string) {
	if !c.namedFilter {
		return "", "Choose a condition available for this channel."
	}
	call := "roa_check"
	if condition.Kind == chainConditionASPA {
		if condition.Mode != "upstream" && condition.Mode != "downstream" {
			return "", "Choose which direction of the AS path to check."
		}
		call = "aspa_check_" + condition.Mode
	}
	if !slices.ContainsFunc(c.validationTables, func(t configmap.TableDeclaration) bool {
		return t.Name == condition.Text && validationTableFits(condition.Kind, t.Family)
	}) {
		return "", "Choose a validation table declared before this filter."
	}
	if !slices.Contains(validationResults(condition.Kind), condition.Op) {
		return "", "Choose a validation result and comparison."
	}
	return call + "(" + condition.Text + ") " + condition.Op, ""
}

func validationTableFits(kind chainConditionKind, family string) bool {
	if kind == chainConditionROA {
		return family == "roa4" || family == "roa6"
	}
	return kind == chainConditionASPA && family == "aspa"
}

func validationResults(kind chainConditionKind) []string {
	prefix := "ROA_"
	if kind == chainConditionASPA {
		prefix = "ASPA_"
	}
	return []string{"= " + prefix + "VALID", "= " + prefix + "INVALID", "= " + prefix + "UNKNOWN",
		"!= " + prefix + "VALID", "!= " + prefix + "INVALID", "!= " + prefix + "UNKNOWN"}
}
