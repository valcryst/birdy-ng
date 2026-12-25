package web

import (
	"fmt"
	"net/netip"
	"regexp"
	"slices"
	"strconv"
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
	return chainActionChoiceView{Value: string(a.kind()), Label: label + " " + a.label + " communities", Community: a.method != "empty", OperandHint: a.example() + " or BIRD expression"}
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
	operand, problem := a.operand(text)
	if problem != "" {
		return "", problem
	}
	return a.attribute + "." + a.method + "(" + operand + ");", ""
}

func (a filterCommunityAction) example() string {
	switch a.attribute {
	case communityExtendedAttribute:
		return "rt:64500:100"
	case communityLargeAttribute:
		return "64500:100:200"
	default:
		return "64500:100"
	}
}

var communityDecimal = regexp.MustCompile(`^[0-9]+$`)
var communityExtendedKind = regexp.MustCompile(`^[a-zA-Z_][a-zA-Z_0-9]*$`)

func (a filterCommunityAction) operand(text string) (string, string) {
	inner := strings.TrimSpace(text)
	if strings.HasPrefix(inner, "(") && strings.HasSuffix(inner, ")") {
		inner = strings.TrimSpace(inner[1 : len(inner)-1])
	}
	// Only normalize literal shorthand, not BIRD expressions, list operands, or sets.
	if strings.ContainsAny(inner, "()[]{}\"") {
		return text, ""
	}
	separator := ","
	if strings.Contains(inner, ":") {
		separator = ":"
	} else if !strings.Contains(inner, ",") {
		return text, ""
	}
	parts := strings.Split(inner, separator)
	decimalBits, count := 32, 3
	if a.attribute == communityAttribute {
		decimalBits, count = 16, 2
	}
	bad := "enter a community like " + a.example() + " or a valid BIRD expression."
	for i, part := range parts {
		part = strings.TrimSpace(part)
		if a.attribute == communityExtendedAttribute {
			if i == 0 && communityExtendedKind.MatchString(part) {
				parts[i] = part
				continue
			}
			if i == 1 {
				if ip, err := netip.ParseAddr(part); err == nil && ip.Is4() {
					parts[i] = part
					continue
				}
			}
		}
		if !communityDecimal.MatchString(part) {
			if separator == "," && part != "" {
				return text, ""
			}
			return "", bad
		}
		if _, err := strconv.ParseUint(part, 10, decimalBits); err != nil {
			return "", fmt.Sprintf("use numbers from 0 to %d for this community.", (uint64(1)<<decimalBits)-1)
		}
		parts[i] = part
	}
	if len(parts) != count || a.attribute == communityExtendedAttribute && !communityExtendedKind.MatchString(parts[0]) {
		return "", bad
	}
	literal := "(" + strings.Join(parts, ", ") + ")"
	if a.method == "filter" {
		return "[" + literal + "]", ""
	}
	return literal, ""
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
			action, ok = readCallAction(line)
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

func readCallAction(line string) (chainAction, bool) {
	text := strings.TrimSuffix(line, ";")
	_, problem := callActionLine(text)
	return chainAction{Kind: chainActionCall, Text: text}, problem == ""
}
