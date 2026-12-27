package web

import (
	"slices"
	"strconv"
	"strings"

	"github.com/valcryst/birdy-ng/internal/configmap"
)

type chainRulesRequest struct {
	Prefix           string
	Family           string
	Direction        string
	ActionContext    string
	Spec             chainSpec
	Functions        []builderChoiceView
	Calls            []builderChoiceView
	PrefixSets       []builderChoiceView
	ASSets           []builderChoiceView
	ASNDefines       []builderChoiceView
	PeerAS           string
	Communities      []builderChoiceView
	Operands         []builderChoiceView
	Hidden           bool
	Locked           bool
	Kinds            []builderChoiceView
	ValidationTables []configmap.TableDeclaration
}

type chainRulesView struct {
	Prefix           string
	Family           string
	Direction        string
	NamedFilter      bool
	ValidationTables []configmap.TableDeclaration

	Rules   []chainRuleView
	Default chainDefaultView

	ConditionKinds []builderChoiceView
	ActionKinds    []chainActionChoiceView
	Functions      []builderChoiceView
	Calls          []builderChoiceView
	PrefixSets     []builderChoiceView
	ASSets         []builderChoiceView
	ASNDefines     []builderChoiceView
	PeerAS         string
	Communities    []builderChoiceView
	Operands       []builderChoiceView

	// Hidden reports an option that does not name a chain and Locked a chain the page may
	// not write; Off is a channel the family switch has turned off.
	Hidden bool
	Locked bool
	Off    bool
}

// GateDisabled is the state of the fieldset that shows the panel for a chain only. The
// lock sits on the rules fieldset inside, where the family switch cannot re-enable it.
func (v chainRulesView) GateDisabled() bool {
	return v.Hidden || v.Off
}

func newChainRulesView(req chainRulesRequest) chainRulesView {
	actions := req.ActionContext
	if actions == "" {
		actions = req.Direction
	}
	if req.Kinds == nil {
		req.Kinds = chainConditionKindChoicesView()
	}
	view := chainRulesView{
		Prefix: req.Prefix, Family: req.Family, Direction: req.Direction,
		NamedFilter: actions == filterRulesPrefix, ValidationTables: req.ValidationTables,
		Functions:      req.Functions,
		Calls:          req.Calls,
		Communities:    req.Communities,
		Operands:       req.Operands,
		Hidden:         req.Hidden,
		Locked:         req.Locked,
		ConditionKinds: req.Kinds,
		ActionKinds:    chainActionKindChoicesView(actions),
		PrefixSets:     req.PrefixSets,
		ASSets:         req.ASSets, ASNDefines: req.ASNDefines, PeerAS: req.PeerAS,
	}
	choices := chainRuleChoices{functions: req.Functions, prefixSets: req.PrefixSets, asSets: req.ASSets, actionKinds: view.ActionKinds, conditionKinds: req.Kinds, namedFilter: view.NamedFilter, validationTables: req.ValidationTables}
	for at, rule := range req.Spec.Rules {
		view.Rules = append(view.Rules, chainRuleViewOf(req.Prefix, at, rule, choices, req.Locked))
	}
	view.Default = chainDefaultViewOf(req.Prefix, req.Spec.Default, view.ActionKinds, req.Locked)
	view.Default.NamedFilter = view.NamedFilter
	return view
}

type chainRuleView struct {
	Prefix      string
	Number      int
	Decision    string
	Match       string
	Log         filterLogView
	Conditions  []chainConditionView
	Actions     []chainActionView
	Decisions   []builderChoiceView
	Matches     []builderChoiceView
	NamedFilter bool
	Disabled    bool
}

// MatchVisible hides the connector of a rule whose single condition makes it decide
// nothing.
func (r chainRuleView) MatchVisible() bool {
	return len(r.Conditions) > 1
}

type chainConditionView struct {
	Prefix           string
	Index            int
	Kind             string
	Not              bool
	Op               string
	Position         string
	Mode             string
	Text             string
	Sources          []string
	Kinds            []builderChoiceView
	Operators        []builderChoiceView
	Functions        []builderChoiceView
	PrefixSets       []builderChoiceView
	ASSets           []builderChoiceView
	ValidationTables []configmap.TableDeclaration
	CanRemove        bool
	Disabled         bool
}

// CommunityListID stays tied to the channel when its rule rows are renumbered.
func (v chainConditionView) CommunityListID() string {
	prefix, _, _ := strings.Cut(v.Prefix, "_rule_")
	return prefix + "-community-names"
}

type chainRouteSourceChoice struct {
	Name    string
	Checked bool
}

// RouteSourceChoices keeps the checkbox order independent of the submitted order.
func (v chainConditionView) RouteSourceChoices() []chainRouteSourceChoice {
	choices := make([]chainRouteSourceChoice, 0, len(chainRouteSources))
	for _, source := range chainRouteSources {
		choices = append(choices, chainRouteSourceChoice{Name: source, Checked: slices.Contains(v.Sources, source)})
	}
	return choices
}

func (v chainConditionView) ASNListID() string {
	prefix, _, _ := strings.Cut(v.Prefix, "_rule_")
	return prefix + "-asn-defines"
}

func (v chainConditionView) ASPositions() []builderChoiceView {
	return []builderChoiceView{
		{Value: chainASFirst, Label: "First AS"},
		{Value: chainASLast, Label: "Origin AS"},
		{Value: chainASLastNonaggregated, Label: "Last non-aggregated AS"},
	}
}

func (v chainConditionView) ExactPrefix() bool {
	return slices.ContainsFunc(v.Kinds, func(c builderChoiceView) bool { return c.Value == string(chainConditionPrefix) })
}

func (v chainConditionView) LengthKinds() []string {
	return []string{string(chainConditionPrefixLength), string(chainConditionPathLength)}
}

func (v chainConditionView) ValidationKinds() []string {
	var kinds []string
	for _, kind := range []chainConditionKind{chainConditionROA, chainConditionASPA} {
		if slices.ContainsFunc(v.Kinds, func(c builderChoiceView) bool { return c.Value == string(kind) }) {
			kinds = append(kinds, string(kind))
		}
	}
	return kinds
}

func (v chainConditionView) TablesFor(kind string) []builderChoiceView {
	var choices []builderChoiceView
	for _, t := range v.ValidationTables {
		if validationTableFits(chainConditionKind(kind), t.Family) {
			choices = append(choices, builderChoiceView{Value: t.Name, Label: t.Name + " (" + t.Family + ")"})
		}
	}
	return chainPostedChoice(choices, chainCondition{Kind: chainConditionKind(v.Kind), Text: v.Text}, chainConditionKind(kind), v.Text)
}

func (v chainConditionView) ResultsFor(kind string) []string {
	return validationResults(chainConditionKind(kind))
}

type chainActionView struct {
	Prefix   string
	Index    int
	Kind     string
	Text     string
	Number   string
	Error    string
	Kinds    []chainActionChoiceView
	Disabled bool
}

func chainActionOperandField(prefix string, index int) string {
	return prefix + "_act_" + strconv.Itoa(index) + "_text"
}

type chainDefaultView struct {
	Prefix      string
	Decision    string
	Log         filterLogView
	Actions     []chainActionView
	Decisions   []builderChoiceView
	NamedFilter bool
	Disabled    bool
}

// chainRulePrefix is the field prefix of rule at, which the wire format numbers from 0.
func chainRulePrefix(prefix string, at int) string {
	return prefix + "_rule_" + strconv.Itoa(at)
}

func chainRuleViewOf(prefix string, at int, rule chainRule, choices chainRuleChoices, disabled bool) chainRuleView {
	row := chainRulePrefix(prefix, at)
	view := chainRuleView{
		Prefix: row, Number: at + 1,
		Decision: string(rule.Decision), Match: string(rule.Match), Log: filterLogViewOf(rule.Message, rule.LogText),
		Decisions: chainRuleDecisionChoices(choices.namedFilter), Matches: chainMatchChoices(), Disabled: disabled, NamedFilter: choices.namedFilter,
	}
	for index, condition := range rule.Conditions {
		view.Conditions = append(view.Conditions, chainConditionViewOf(chainConditionViewRequest{
			RulePrefix: row, Index: index, Condition: condition,
			Functions: choices.functions, PrefixSets: choices.prefixSets, ASSets: choices.asSets, Kinds: choices.conditionKinds, ValidationTables: choices.validationTables,
			CanRemove: index > 0, Disabled: disabled,
		}))
	}
	for index, action := range rule.Actions {
		view.Actions = append(view.Actions, chainActionViewOf(row, index, action, choices.actionKinds, disabled))
	}
	return view
}

type chainRuleChoices struct {
	functions        []builderChoiceView
	prefixSets       []builderChoiceView
	asSets           []builderChoiceView
	actionKinds      []chainActionChoiceView
	conditionKinds   []builderChoiceView
	namedFilter      bool
	validationTables []configmap.TableDeclaration
}

type chainConditionViewRequest struct {
	RulePrefix       string
	Index            int
	Condition        chainCondition
	Functions        []builderChoiceView
	PrefixSets       []builderChoiceView
	ASSets           []builderChoiceView
	Kinds            []builderChoiceView
	ValidationTables []configmap.TableDeclaration
	CanRemove        bool
	Disabled         bool
}

func chainConditionViewOf(request chainConditionViewRequest) chainConditionView {
	condition := request.Condition
	return chainConditionView{
		Prefix: request.RulePrefix, Index: request.Index,
		Kind: string(condition.Kind), Not: condition.Not, Op: condition.Op, Text: condition.Text, Sources: condition.Sources,
		Position: condition.Position, Mode: condition.Mode,
		Kinds:            request.Kinds,
		Operators:        choiceViews(chainConditionOpChoices()),
		Functions:        chainPostedChoice(request.Functions, condition, chainConditionFunction, condition.Text+"()"),
		PrefixSets:       chainPostedChoice(request.PrefixSets, condition, chainConditionPrefixSet, condition.Text),
		ASSets:           chainPostedASSet(request.ASSets, condition),
		ValidationTables: request.ValidationTables,
		CanRemove:        request.CanRemove, Disabled: request.Disabled,
	}
}

// chainPostedChoice keeps a posted value selectable that the config no longer offers,
// so a refused save shows back what was sent instead of switching the value.
func chainPostedChoice(choices []builderChoiceView, condition chainCondition, kind chainConditionKind, label string) []builderChoiceView {
	if condition.Kind != kind || condition.Text == "" {
		return choices
	}
	if slices.ContainsFunc(choices, func(choice builderChoiceView) bool { return choice.Value == condition.Text }) {
		return choices
	}
	return append(slices.Clone(choices), builderChoiceView{Value: condition.Text, Label: label})
}

func chainPostedASSet(choices []builderChoiceView, condition chainCondition) []builderChoiceView {
	if condition.Kind == chainConditionASPosition && condition.Mode == chainASModeSet {
		return chainPostedChoice(choices, condition, chainConditionASPosition, condition.Text)
	}
	return chainPostedChoice(choices, condition, chainConditionPathSet, condition.Text)
}

func chainActionViewOf(prefix string, index int, action chainAction, kinds []chainActionChoiceView, disabled bool) chainActionView {
	return chainActionView{
		Prefix: prefix, Index: index,
		Kind: string(action.Kind), Text: action.Text, Number: chainActionNumberText(action),
		Kinds: kinds, Disabled: disabled,
	}
}

func chainActionNumberText(action chainAction) string {
	if action.Kind.scalarAttribute() != "" && action.Text != "" {
		return action.Text
	}
	if action.Number < 0 || (action.Kind != chainActionPrepend && action.Kind.scalarAttribute() == "") {
		return ""
	}
	return strconv.FormatInt(action.Number, 10)
}

func chainDefaultViewOf(prefix string, d chainDefault, actionKinds []chainActionChoiceView, disabled bool) chainDefaultView {
	if d.Decision == "" {
		d.Decision = chainReject
	}
	view := chainDefaultView{
		Prefix: prefix + "_default", Decision: string(d.Decision), Log: filterLogViewOf(d.Message, d.LogText),
		Decisions: chainDecisionChoices(), Disabled: disabled,
	}
	for index, action := range d.Actions {
		view.Actions = append(view.Actions, chainActionViewOf(view.Prefix, index, action, actionKinds, disabled))
	}
	return view
}

// BlankRule, BlankCondition and BlankAction are the rows the page clones when the
// operator adds one. renumber overwrites the names they carry.
func (v chainRulesView) BlankRule() chainRuleView {
	return chainRuleView{
		Prefix: chainRulePrefix(v.Prefix, 0), Number: 1,
		Decision: string(chainReject), Match: string(chainMatchAll), Log: filterLogViewOf("", nil),
		Decisions: chainRuleDecisionChoices(v.NamedFilter), Matches: chainMatchChoices(), Disabled: v.Locked, NamedFilter: v.NamedFilter,
	}
}

func (v chainRulesView) BlankCondition() chainConditionView {
	return chainConditionView{
		Prefix: chainRulePrefix(v.Prefix, 0), Index: 0,
		Kind: string(chainConditionExpression), Kinds: v.ConditionKinds,
		Operators: choiceViews(chainConditionOpChoices()),
		Functions: v.Functions, PrefixSets: v.PrefixSets, ASSets: v.ASSets, Disabled: v.Locked, ValidationTables: v.ValidationTables,
	}
}

func (v chainRulesView) BlankAction() chainActionView {
	return chainActionView{
		Prefix: chainRulePrefix(v.Prefix, 0), Index: 0,
		Kind: v.ActionKinds[0].Value, Kinds: v.ActionKinds, Disabled: v.Locked,
	}
}

func chainDecisionChoices() []builderChoiceView {
	return []builderChoiceView{
		{Value: string(chainAccept), Label: "Accept"},
		{Value: string(chainReject), Label: "Reject"},
	}
}

func chainRuleDecisionChoices(namedFilter bool) []builderChoiceView {
	choices := chainDecisionChoices()
	if namedFilter {
		choices = append(choices, builderChoiceView{Value: string(chainContinue), Label: "Continue"})
	}
	return choices
}

func chainMatchChoices() []builderChoiceView {
	return []builderChoiceView{
		{Value: string(chainMatchAll), Label: "all"},
		{Value: string(chainMatchAny), Label: "any"},
	}
}

func chainConditionKindChoicesView() []builderChoiceView {
	kinds := chainConditionKindChoices()
	choices := make([]builderChoiceView, 0, len(kinds))
	for _, kind := range kinds {
		choices = append(choices, builderChoiceView{Value: string(kind), Label: chainConditionKindLabel(kind)})
	}
	return choices
}

type chainActionChoiceView struct {
	Value         string
	Label         string
	Community     bool
	Call          bool
	Address       bool
	NumberLabel   string
	ASPlaceholder string
	OperandHint   string
	Group         string
	Options       []string
	Operand       string
	Suggest       string
}

type chainActionGroupView struct {
	Label string
	Kinds []chainActionChoiceView
}

func (v chainActionView) KindGroups() []chainActionGroupView {
	var groups []chainActionGroupView
	for _, kind := range v.Kinds {
		at := slices.IndexFunc(groups, func(g chainActionGroupView) bool { return g.Label == kind.Group })
		if at < 0 {
			at = len(groups)
			groups = append(groups, chainActionGroupView{Label: kind.Group})
		}
		groups[at].Kinds = append(groups[at].Kinds, kind)
	}
	return groups
}

func chainActionKindChoicesView(direction string) []chainActionChoiceView {
	kinds := chainActionKindChoices(direction)
	choices := make([]chainActionChoiceView, 0, len(kinds))
	for _, kind := range kinds {
		choice := chainActionChoice(kind)
		if kind == chainActionPrepend {
			choice.ASPlaceholder = "the local AS"
			if direction == "pipe" || direction == filterRulesPrefix {
				choice.ASPlaceholder = "AS number or define"
			}
		}
		choices = append(choices, choice)
	}
	return choices
}

func chainConditionKindLabel(kind chainConditionKind) string {
	switch kind {
	case chainConditionFunction:
		return "Function"
	case chainConditionPrefixSet:
		return "Prefix set"
	case chainConditionPrefix:
		return "Exact prefix"
	case chainConditionPathPattern:
		return "AS path mask"
	case chainConditionPathSet:
		return "AS set anywhere in path"
	case chainConditionASPosition:
		return "AS at path position"
	case chainConditionPrefixLength:
		return "Prefix length"
	case chainConditionPathLength:
		return "AS path length"
	case chainConditionCommunity:
		return "Community match"
	case chainConditionSource:
		return "Route source"
	case chainConditionROA:
		return "RPKI origin validation"
	case chainConditionASPA:
		return "ASPA path validation"
	case chainConditionExpression:
		return "BIRD expression"
	}
	return string(kind)
}

func chainActionChoice(kind chainActionKind) chainActionChoiceView {
	choice := chainActionChoiceView{Value: string(kind), Group: "Route attributes"}
	if community, ok := filterCommunityKind(kind); ok {
		return community.choice()
	}
	switch kind {
	case chainActionLocalPref:
		choice.Label = "Local preference"
	case chainActionPreference:
		choice.Label = "Preference"
	case chainActionMED:
		choice.Label = "MED"
	case chainActionIGPMetric:
		choice.Label = "IGP metric"
	case chainActionPrepend:
		choice.Label, choice.NumberLabel = "Prepend the AS path", "Prepend copies"
		choice.Group = "AS path"
	case chainActionPathDelete:
		choice.Label, choice.Group = "Delete from the AS path", "AS path"
		choice.Operand, choice.OperandHint = "AS to delete", "AS, define or [64512..65534]"
		choice.Suggest = operandNumber + " " + operandASSet
	case chainActionNextHop:
		choice.Label, choice.Operand, choice.OperandHint = "BGP next hop", "Next hop", "IP address or define"
		choice.Suggest = operandAddress
	case chainActionOrigin:
		choice.Label, choice.Options = "BGP origin", chainOrigins
	case chainActionUnset:
		choice.Label, choice.Options = "Remove attribute", chainUnsetAttributes
	case chainActionBlackhole:
		choice.Label = "Blackhole"
	case chainActionCall:
		choice.Label, choice.Call, choice.Group = "Call function", true, "Function"
	case chainActionSourceAddress:
		choice.Label, choice.Address = "Source address", true
	}
	if kind.scalarAttribute() != "" {
		choice.NumberLabel, choice.Suggest = choice.Label, operandNumber
	}
	return choice
}
