package web

import (
	"slices"
	"strings"
)

const communityExtendedAttribute = "bgp_ext_community"

type filterCommunityAction struct {
	attribute string
	label     string
	method    string
}

var filterCommunityActions = []filterCommunityAction{
	{communityAttribute, "standard", "add"}, {communityAttribute, "standard", "delete"}, {communityAttribute, "standard", "filter"}, {communityAttribute, "standard", "empty"},
	{communityExtendedAttribute, "extended", "add"}, {communityExtendedAttribute, "extended", "delete"}, {communityExtendedAttribute, "extended", "filter"}, {communityExtendedAttribute, "extended", "empty"},
	{communityLargeAttribute, "large", "add"}, {communityLargeAttribute, "large", "delete"}, {communityLargeAttribute, "large", "filter"}, {communityLargeAttribute, "large", "empty"},
}

func (a filterCommunityAction) kind() chainActionKind {
	return chainActionKind(a.method + "-" + a.label + "-community")
}

func (a filterCommunityAction) choice() chainActionChoiceView {
	label := a.method[:1]
	label = strings.ToUpper(label) + a.method[1:]
	if a.method == "empty" {
		label = "Clear"
	}
	return chainActionChoiceView{Value: string(a.kind()), Label: label + " " + a.label + " communities", Community: a.method != "empty", OperandHint: "BIRD value or symbol"}
}

func filterCommunityKind(kind chainActionKind) (filterCommunityAction, bool) {
	i := slices.IndexFunc(filterCommunityActions, func(a filterCommunityAction) bool { return a.kind() == kind })
	if i < 0 {
		return filterCommunityAction{}, false
	}
	return filterCommunityActions[i], true
}

func (a filterCommunityAction) statement(text string) (string, string) {
	if a.method == "empty" {
		return a.attribute + ".empty;", ""
	}
	if problem := builderExpressionProblem(text); problem != "" {
		return "", problem
	}
	return a.attribute + "." + a.method + "(" + text + ");", ""
}

func (c chainRulesCodec) readTemplateActions(lines []string) ([]chainAction, bool) {
	if !c.namedFilter {
		return readActionLines(lines)
	}
	var actions []chainAction
	for _, line := range lines {
		action, ok := readFilterCommunityAction(line)
		if !ok {
			action, ok = readActionLine(line)
		}
		if !ok {
			return nil, false
		}
		if action.Kind == chainActionPrepend && len(actions) > 0 {
			last := &actions[len(actions)-1]
			if last.Kind == action.Kind && last.Text == action.Text {
				last.Number++
				continue
			}
		}
		actions = append(actions, action)
	}
	return actions, true
}

func readFilterCommunityAction(line string) (chainAction, bool) {
	for _, action := range filterCommunityActions {
		head := action.attribute + "." + action.method
		if action.method == "empty" {
			if line == head+";" {
				return chainAction{Kind: action.kind()}, true
			}
			continue
		}
		if value, ok := strings.CutPrefix(line, head+"("); ok {
			if value, ok := strings.CutSuffix(value, ");"); ok {
				return chainAction{Kind: action.kind(), Text: value}, true
			}
		}
	}
	return chainAction{}, false
}
