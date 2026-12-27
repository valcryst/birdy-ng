package web

import (
	"net/url"
	"slices"
	"strconv"
	"strings"
)

// parseChainFields reads one direction's rules out of a posted form. The names carry the
// positions the page's script writes, so the scan sorts by number instead of trusting
// the order the browser sent.
func parseChainFields(form url.Values, prefix string) chainSpec {
	posted := chainFieldBuilder{
		rules:      make(map[int]*chainRule),
		conditions: make(map[int]map[int]chainCondition),
		actions:    make(map[int]map[int]chainPostedAction),
	}
	for key, values := range form {
		split, ok := splitChainFieldKey(key, prefix)
		if !ok {
			continue
		}
		if split.condition >= 0 {
			posted.readCondition(split, values)
			continue
		}
		value := form.Get(key)
		if split.name != "log" {
			value = strings.TrimSpace(value)
		}
		posted.read(split, value)
	}
	return posted.spec()
}

// chainFieldKey names the place one posted field belongs to. A rule of -1 is the
// default, a condition of -1 is no condition, and an action of -1 is no action.
type chainFieldKey struct {
	rule      int
	condition int
	action    int
	name      string
}

// splitChainFieldKey reads the rules wire format: P_rule_<i>_action, P_rule_<i>_match,
// P_rule_<i>_cond_<j>_kind|not|op|position|mode|text, P_rule_<i>_act_<k>_kind|text|number,
// P_default_action and P_default_act_<k>_kind|text|number.
func splitChainFieldKey(key, prefix string) (chainFieldKey, bool) {
	rest, found := strings.CutPrefix(key, prefix+"_")
	if !found {
		return chainFieldKey{}, false
	}
	parts := strings.Split(rest, "_")
	switch {
	case len(parts) == 2 && parts[0] == "default" && (parts[1] == "action" || parts[1] == "message" || parts[1] == "log"):
		return chainFieldKey{rule: -1, condition: -1, action: -1, name: parts[1]}, true
	case len(parts) == 4 && slices.Equal(parts[:2], []string{"default", "act"}):
		return chainActionFieldKey(-1, parts[2], parts[3])
	case len(parts) == 3 && parts[0] == "rule" && (parts[2] == "action" || parts[2] == "match" || parts[2] == "message" || parts[2] == "log"):
		index, ok := chainFieldIndex(parts[1])
		if !ok {
			return chainFieldKey{}, false
		}
		return chainFieldKey{rule: index, condition: -1, action: -1, name: parts[2]}, true
	case len(parts) == 5 && parts[0] == "rule" && parts[2] == "cond":
		rule, ok := chainFieldIndex(parts[1])
		return chainPlaceFieldKey(rule, ok, parts[3], parts[4], true)
	case len(parts) == 5 && parts[0] == "rule" && parts[2] == "act":
		rule, ok := chainFieldIndex(parts[1])
		return chainPlaceFieldKey(rule, ok, parts[3], parts[4], false)
	}
	return chainFieldKey{}, false
}

func chainPlaceFieldKey(rule int, known bool, number, name string, condition bool) (chainFieldKey, bool) {
	allowed := []string{"kind", "text", "number"}
	if condition {
		allowed = []string{"kind", "not", "op", "position", "mode", "text"}
	}
	if !known || !slices.Contains(allowed, name) {
		return chainFieldKey{}, false
	}
	index, ok := chainFieldIndex(number)
	if !ok {
		return chainFieldKey{}, false
	}
	if condition {
		return chainFieldKey{rule: rule, condition: index, action: -1, name: name}, true
	}
	return chainFieldKey{rule: rule, condition: -1, action: index, name: name}, true
}

func chainActionFieldKey(rule int, number, name string) (chainFieldKey, bool) {
	if !slices.Contains([]string{"kind", "text", "number"}, name) {
		return chainFieldKey{}, false
	}
	index, ok := chainFieldIndex(number)
	if !ok {
		return chainFieldKey{}, false
	}
	return chainFieldKey{rule: rule, condition: -1, action: index, name: name}, true
}

func chainFieldIndex(text string) (int, bool) {
	index, err := strconv.Atoi(text)
	if err != nil || index < 0 {
		return 0, false
	}
	return index, true
}

// chainFieldBuilder collects the posted fields of one direction before they are
// assembled in numeric order.
type chainFieldBuilder struct {
	rules          map[int]*chainRule
	conditions     map[int]map[int]chainCondition
	actions        map[int]map[int]chainPostedAction
	defaultRule    chainDefault
	defaultActions map[int]chainPostedAction
}

func (b *chainFieldBuilder) read(key chainFieldKey, value string) {
	switch {
	case key.action >= 0:
		b.readAction(key, value)
	case key.name == "match":
		b.rule(key.rule).Match = chainMatch(value)
	case key.name == "log" && key.rule < 0:
		b.defaultRule.LogText = &value
	case key.name == "log":
		b.rule(key.rule).LogText = &value
	case key.name == "message" && key.rule < 0:
		b.defaultRule.Message = value
	case key.name == "message":
		b.rule(key.rule).Message = value
	case key.rule < 0:
		b.defaultRule.Decision = chainRuleDecision(value)
	default:
		b.rule(key.rule).Decision = chainRuleDecision(value)
	}
}

func (b *chainFieldBuilder) readCondition(key chainFieldKey, values []string) {
	if len(values) == 0 {
		return
	}
	value := strings.TrimSpace(values[0])
	posted := b.conditions[key.rule]
	if posted == nil {
		posted = make(map[int]chainCondition)
		b.conditions[key.rule] = posted
	}
	condition := posted[key.condition]
	switch key.name {
	case "kind":
		condition.Kind = chainConditionKind(value)
	case "not":
		condition.Not = value == "1"
	case "op":
		condition.Op = value
	case "position":
		condition.Position = value
	case "mode":
		condition.Mode = value
	case "text":
		condition.Text = value
		condition.Sources = values
	default:
		return
	}
	posted[key.condition] = condition
}

func (b *chainFieldBuilder) readAction(key chainFieldKey, value string) {
	action := b.actionValue(key)
	switch key.name {
	case "kind":
		action.Kind = chainActionKind(value)
	case "text":
		action.Text = value
	case "number":
		action.numberText = value
	default:
		return
	}
	if key.rule < 0 {
		if b.defaultActions == nil {
			b.defaultActions = make(map[int]chainPostedAction)
		}
		b.defaultActions[key.action] = action
		return
	}
	posted := b.actions[key.rule]
	if posted == nil {
		posted = make(map[int]chainPostedAction)
		b.actions[key.rule] = posted
	}
	posted[key.action] = action
}

const chainMissingNumber = -1
const chainInvalidNumber = -2

func chainActionNumber(text string) int64 {
	if text == "" {
		return chainMissingNumber
	}
	number, err := strconv.ParseInt(text, 10, 64)
	if err != nil || !builderNumberPattern.MatchString(text) {
		return chainInvalidNumber
	}
	return number
}

func (b *chainFieldBuilder) rule(index int) *chainRule {
	rule, found := b.rules[index]
	if !found {
		rule = &chainRule{Match: chainMatchAll}
		b.rules[index] = rule
	}
	return rule
}

func (b *chainFieldBuilder) actionValue(key chainFieldKey) chainPostedAction {
	if key.rule < 0 {
		return b.defaultActions[key.action]
	}
	return b.actions[key.rule][key.action]
}

// spec assembles the posted fields in numeric order and spells a community tuple the
// way the canonical body writes it, so 65000:666 and (65000, 666) stage the same chain.
func (b *chainFieldBuilder) spec() chainSpec {
	spec := chainSpec{Default: chainDefault{
		Decision: b.defaultRule.Decision,
		Message:  b.defaultRule.Message,
		LogText:  b.defaultRule.LogText,
		Actions:  chainActionValues(b.defaultActions),
	}}
	for _, index := range sortedChainIndexes(b.rules) {
		rule := *b.rules[index]
		rule.Conditions = chainConditionValues(b.conditions[index])
		rule.Actions = chainActionValues(b.actions[index])
		spec.Rules = append(spec.Rules, rule)
	}
	return spec
}

func chainConditionValues(posted map[int]chainCondition) []chainCondition {
	conditions := make([]chainCondition, 0, len(posted))
	for _, index := range sortedChainIndexes(posted) {
		condition := posted[index]
		if condition.Kind != chainConditionPrefixLength && condition.Kind != chainConditionPathLength && condition.Kind != chainConditionPrefix &&
			condition.Kind != chainConditionROA && condition.Kind != chainConditionASPA {
			condition.Op = ""
		}
		if condition.Kind != chainConditionASPosition {
			condition.Position = ""
			if condition.Kind != chainConditionASPA {
				condition.Mode = ""
			}
		}
		if condition.Kind == chainConditionSource {
			condition.Text = ""
		} else {
			condition.Sources = nil
		}
		conditions = append(conditions, condition)
	}
	return conditions
}

// scalarAction keeps text that is no number, so a refused form shows it again.
func scalarAction(kind chainActionKind, text string) chainAction {
	action := chainAction{Kind: kind, Number: chainActionNumber(text)}
	if action.Number == chainInvalidNumber {
		action.Text = text
		if value, ok := relativeScalarValue(kind, text); ok {
			action.Text = value
		}
	}
	return action
}

type chainPostedAction struct {
	chainAction
	numberText string
}

func chainActionValues(posted map[int]chainPostedAction) []chainAction {
	actions := make([]chainAction, 0, len(posted))
	for _, index := range sortedChainIndexes(posted) {
		action := posted[index]
		if action.Kind == chainActionPrepend {
			action.Number = chainActionNumber(action.numberText)
		} else if action.Kind.scalarAttribute() != "" {
			action.chainAction = scalarAction(action.Kind, action.numberText)
		} else if _, ok := filterCommunityKind(action.Kind); ok {
			action.Text = canonicalCommunityText(action.Text)
		}
		actions = append(actions, action.chainAction)
	}
	return actions
}

// sortedChainIndexes puts the positions a form posted in the order the operator sees,
// not in the order a map hands them out.
func sortedChainIndexes[T any](posted map[int]T) []int {
	indexes := make([]int, 0, len(posted))
	for index := range posted {
		indexes = append(indexes, index)
	}
	slices.Sort(indexes)
	return indexes
}

func canonicalCommunityText(text string) string {
	value, problem := adaptiveCommunityLiteral(text)
	if problem != "" {
		return text
	}
	return value.BIRD()
}
