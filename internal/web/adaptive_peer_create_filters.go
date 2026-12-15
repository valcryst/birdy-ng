package web

import (
	"net/http"
	"slices"
	"strings"

	"github.com/valcryst/birdy-ng/internal/configmap"
)

var adaptiveNewPeerFamilies = []string{"ipv4", "ipv6"}

type adaptiveNewPeerFilterInput struct {
	Input   string
	Label   string
	Value   string
	Err     string
	Choices []adaptivePolicyChoice
	// Chain is the rows behind this option, hidden until the option names a chain.
	Chain chainRulesView
	// EmptyLabel says what the empty choice does, which the selected template decides.
	EmptyLabel string
	// Custom keeps a posted value selectable that the config no longer offers.
	Custom bool
	// Inherited is set when the selected template supplies this direction and birdy can
	// override it; Locked when it supplies one birdy cannot rewrite.
	Inherited bool
	Locked    bool
	Template  string
}

type adaptiveNewPeerOptionInput struct {
	Input   string
	Label   string
	Value   string
	Choices []string
	// EmptyLabel says what an untouched control writes: nothing, so the template's
	// value or BIRD's default stays in force.
	EmptyLabel string
	Err        string
	Disabled   bool
}

type adaptiveNewPeerLimitInput struct {
	Input       string
	ActionInput string
	Label       string
	Value       string
	Action      string
	Actions     []builderChoiceView
	Err         string
	Disabled    bool
}

type adaptiveNewPeerChannelInput struct {
	Family       string
	Filters      []adaptiveNewPeerFilterInput
	KeepFiltered adaptiveNewPeerOptionInput
	NextHopSelf  adaptiveNewPeerOptionInput
	Limits       []adaptiveNewPeerLimitInput
}

// adaptiveNewPeerTemplateState is what one template supplies per channel field, for
// the script that follows the template select.
type adaptiveNewPeerTemplateState struct {
	Inherit []string `json:"inherit"`
	Locked  []string `json:"locked"`
}

func adaptiveNewPeerKeepFilteredInput(family string) string {
	return family + "_keep_filtered"
}

func adaptiveNewPeerNextHopSelfInput(family string) string {
	return family + "_next_hop_self"
}

func adaptiveNewPeerOptionInputs(family string) []string {
	return []string{adaptiveNewPeerKeepFilteredInput(family), adaptiveNewPeerNextHopSelfInput(family)}
}

// The action control sits beside the limit input under the same name plus a suffix.
func adaptiveLimitInputName(family, direction string) string {
	return family + "_" + direction + "_limit"
}

func adaptiveLimitActionInputName(family, direction string) string {
	return adaptiveLimitInputName(family, direction) + "_action"
}

func (v adaptivePeerNewView) ChannelRows() []adaptiveNewPeerChannelInput {
	var rows []adaptiveNewPeerChannelInput
	templates := adaptiveNewPeerTemplates(v.templateSessions, v.Template)
	for _, family := range adaptiveNewPeerFamilies {
		row := adaptiveNewPeerChannelInput{
			Family:       family,
			KeepFiltered: v.keepFilteredInput(family),
			NextHopSelf:  v.nextHopSelfInput(family),
		}
		for _, direction := range adaptiveFilterDirections {
			row.Filters = append(row.Filters, v.filterInput(templates, family, direction))
		}
		for _, direction := range adaptiveLimitDirections {
			row.Limits = append(row.Limits, v.limitInput(family, direction))
		}
		rows = append(rows, row)
	}
	return rows
}

// keepFilteredInput offers off as well, so a peer can turn off what its template keeps.
func (v adaptivePeerNewView) keepFilteredInput(family string) adaptiveNewPeerOptionInput {
	input := adaptiveNewPeerKeepFilteredInput(family)
	return adaptiveNewPeerOptionInput{
		Input: input, Label: "Keep filtered " + family + " routes", Value: v.ChannelOptions[input],
		Choices: builderSwitchChoices, EmptyLabel: "Not set",
		Err: v.Errs[input], Disabled: !v.CanSave,
	}
}

func (v adaptivePeerNewView) nextHopSelfInput(family string) adaptiveNewPeerOptionInput {
	input := adaptiveNewPeerNextHopSelfInput(family)
	return adaptiveNewPeerOptionInput{
		Input: input, Label: family + " next hop self", Value: v.ChannelOptions[input],
		Choices:    nextHopSelfChoices,
		EmptyLabel: "Leave it to the template",
		Err:        v.Errs[input],
	}
}

// limitInput leaves the action empty when the operator names none, so the statement
// keeps the action the template applies.
func (v adaptivePeerNewView) limitInput(family, direction string) adaptiveNewPeerLimitInput {
	input := adaptiveLimitInputName(family, direction)
	return adaptiveNewPeerLimitInput{
		Input: input, ActionInput: adaptiveLimitActionInputName(family, direction), Label: family + " " + direction + " limit",
		Value: v.Limits[input], Action: v.Limits[adaptiveLimitActionInputName(family, direction)],
		Actions: choiceViews(configmap.LimitActions()), Err: v.Errs[input], Disabled: !v.CanSave,
	}
}

// filterInput is one channel direction of the create form. The select offers what the
// config declares; a posted value nobody offers stays selectable, so a hand-built
// request is shown back instead of silently dropped by the next render.
func (v adaptivePeerNewView) filterInput(templates []configmap.BGPSession, family, direction string) adaptiveNewPeerFilterInput {
	input := family + "_" + direction
	value := v.Filters[input]
	choices := adaptivePolicyChoicesFor(v.PolicyChoices, family, direction)
	field := adaptiveNewPeerFilterInput{
		Input: input, Label: family + " " + direction, Value: value, Err: v.Errs[input],
		Choices:    choices,
		EmptyLabel: "BIRD's default",
		Custom: value != "" && !slices.ContainsFunc(choices, func(choice adaptivePolicyChoice) bool {
			return choice.Value == value
		}),
		Template: v.Template,
		Chain:    v.chainCard(family, direction),
	}
	if len(templates) != 1 {
		return field
	}
	inherited, ok := adaptiveNewPeerTemplateField(templates[0], family, direction)
	if !ok {
		return field
	}
	switch {
	case !inherited.Editable:
		field.Locked = true
		field.EmptyLabel = "Set by the template"
	case inherited.Value != "" || inherited.Inline:
		field.Inherited = true
		field.EmptyLabel = "Use template " + v.Template
	}
	return field
}

// chainCard is the chain panel behind one direction's select. The rows are the ones the
// form posted, and the panel stays hidden until the option names a chain.
func (v adaptivePeerNewView) chainCard(family, direction string) chainRulesView {
	reader := v.chains
	input := builderChannelInput(family, direction)
	return reader.chainRules(chainRulesRequest{
		Prefix: input, Family: family, Direction: direction, Spec: v.Chains[input].Rules,
		PrefixSets: v.peerCreatePrefixSetChoices(family),
		ASSets:     v.peerCreateSymbolChoices(v.chains.catalog.ASSets),
		ASNDefines: v.peerCreateSymbolChoices(v.chains.catalog.ASNDefines),
		Hidden:     v.Filters[input] != directionModeChain, Locked: !v.CanSave,
	})
}

// adaptiveNewPeerTemplateStates classifies every template's channel fields once, so the
// form script can show inheritance for whichever template the operator picks.
func adaptiveNewPeerTemplateStates(templates []configmap.BGPSession) map[string]adaptiveNewPeerTemplateState {
	states := make(map[string]adaptiveNewPeerTemplateState, len(templates))
	for _, template := range templates {
		var state adaptiveNewPeerTemplateState
		for _, family := range adaptiveNewPeerFamilies {
			for _, direction := range adaptiveFilterDirections {
				field, ok := adaptiveNewPeerTemplateField(template, family, direction)
				input := family + "_" + direction
				switch {
				case !ok:
				case !field.Editable:
					state.Locked = append(state.Locked, input)
				case field.Value != "" || field.Inline:
					state.Inherit = append(state.Inherit, input)
				}
			}
		}
		states[template.Name] = state
	}
	return states
}

// adaptiveNewPeerTemplateField is the channel direction one template supplies. A
// direction birdy cannot rewrite has Editable unset; a template without the family
// reports none at all, which the callers keep apart.
func adaptiveNewPeerTemplateField(template configmap.BGPSession, family, direction string) (adaptiveChannelFilterField, bool) {
	at := slices.IndexFunc(template.Channels, func(channel configmap.Channel) bool { return channel.Family == family })
	if at < 0 {
		return adaptiveChannelFilterField{}, false
	}
	channel := template.Channels[at]
	filter := channel.Import
	if direction == "export" {
		filter = channel.Export
	}
	field := adaptiveChannelFilterField{Family: family, Direction: direction}
	adaptiveChannelFilterValue(&field, channel, filter, nil, nil, template.InheritanceProblem)
	return field, true
}

// sortedFilterNames lists the filters the config declares exactly once; a name
// declared twice cannot be referenced, so it is not offered.
func sortedFilterNames(markers map[string]configmap.FilterChannelMarker) []string {
	names := make([]string, 0, len(markers))
	for name := range markers {
		names = append(names, name)
	}
	slices.Sort(names)
	return names
}

// adaptiveNewPeerFilterInputs reads the four filter fields as chosen, so a refused
// save shows them again.
func adaptiveNewPeerFilterInputs(r *http.Request) map[string]string {
	inputs := make(map[string]string)
	for _, family := range adaptiveNewPeerFamilies {
		for _, direction := range adaptiveFilterDirections {
			input := family + "_" + direction
			inputs[input] = strings.TrimSpace(r.FormValue(input))
		}
	}
	return inputs
}

// A refused save shows the route limits and their actions as typed.
func adaptiveNewPeerLimitInputs(r *http.Request) map[string]string {
	limits := make(map[string]string, 2*len(adaptiveNewPeerFamilies)*len(adaptiveLimitDirections))
	for _, family := range adaptiveNewPeerFamilies {
		for _, direction := range adaptiveLimitDirections {
			input := adaptiveLimitInputName(family, direction)
			limits[input] = strings.TrimSpace(r.FormValue(input))
			limits[adaptiveLimitActionInputName(family, direction)] = strings.TrimSpace(r.FormValue(adaptiveLimitActionInputName(family, direction)))
		}
	}
	return limits
}

// adaptiveNewPeerChannelOptionValues keeps a refused save's choices visible.
func adaptiveNewPeerChannelOptionValues(r *http.Request) map[string]string {
	values := make(map[string]string, 2*len(adaptiveNewPeerFamilies))
	for _, family := range adaptiveNewPeerFamilies {
		for _, input := range adaptiveNewPeerOptionInputs(family) {
			values[input] = strings.TrimSpace(r.FormValue(input))
		}
	}
	return values
}

// adaptiveNewPeerChannels builds the channel drafts of a new block. A channel option
// selects its channel even when the box is unticked, so a chosen value is never
// dropped silently. The writer decides whether the template allows the override.
func adaptiveNewPeerChannels(v *adaptivePeerNewView) []configmap.ChannelDraft {
	var drafts []configmap.ChannelDraft
	var selected []string
	for _, family := range adaptiveNewPeerFamilies {
		if !v.HasChannel(family) {
			continue
		}
		selected = append(selected, family)
		draft := configmap.ChannelDraft{
			Family:      family,
			Import:      adaptiveNewPeerFilter(v, family, "import"),
			Export:      adaptiveNewPeerFilter(v, family, "export"),
			ImportChain: adaptiveNewPeerChain(v, family, "import"),
			ExportChain: adaptiveNewPeerChain(v, family, "export"),
		}
		draft.SetImportKeepFiltered = adaptiveNewPeerOption(v, adaptiveNewPeerKeepFilteredInput(family), adaptiveKeepFilteredDraft)
		draft.NextHopSelf = adaptiveNewPeerOption(v, adaptiveNewPeerNextHopSelfInput(family), adaptiveNextHopSelfDraft)
		adaptiveNewPeerLimits(v, &draft)
		drafts = append(drafts, draft)
	}
	v.Channels = selected
	return drafts
}

// A refused value is reported beside its control and yields no draft.
func adaptiveNewPeerOption[T any](v *adaptivePeerNewView, input string, read func(string) (T, string)) T {
	var none T
	value := v.ChannelOptions[input]
	if value == "" {
		return none
	}
	draft, problem := read(value)
	if problem != "" {
		v.Errs[input] = problem
		return none
	}
	return draft
}

// adaptiveKeepFilteredDraft keeps the legacy "1" of the former checkbox meaning on.
func adaptiveKeepFilteredDraft(value string) (*bool, string) {
	switch value {
	case "on", "1":
		on := true
		return &on, ""
	case "off":
		off := false
		return &off, ""
	}
	return nil, "Choose on or off."
}

func adaptiveNextHopSelfDraft(value string) (*string, string) {
	if !slices.Contains(nextHopSelfChoices, value) {
		return nil, "Choose on, off, ibgp or ebgp."
	}
	return &value, ""
}

func adaptiveNewPeerLimits(v *adaptivePeerNewView, draft *configmap.ChannelDraft) {
	for _, direction := range adaptiveLimitDirections {
		limit, problem := adaptiveLimitDraft("", "", v.Limits[adaptiveLimitInputName(draft.Family, direction)],
			v.Limits[adaptiveLimitActionInputName(draft.Family, direction)])
		if problem != "" {
			v.Errs[adaptiveLimitInputName(draft.Family, direction)] = problem
			continue
		}
		draft.SetLimitDraft(direction, limit)
	}
}

// adaptiveNewPeerFilter yields no override for an empty field or for the filter the
// template provably applies already; anything else is the writer's to accept. A filter
// whose body states another channel direction is refused before it reaches the writer.
func adaptiveNewPeerFilter(v *adaptivePeerNewView, family, direction string) *configmap.ChannelFilterRef {
	input := family + "_" + direction
	if v.Filters[input] == directionModeChain {
		// The rows state the direction; a filter reference beside them would write the
		// same statement twice.
		return nil
	}
	ref, problem := adaptiveChannelFilterDraft(adaptiveNewPeerTemplateFilter(v, family, direction), v.Filters[input])
	if problem == "" && ref != nil && ref.Mode == configmap.FilterNamed {
		problem = adaptiveFilterChannelProblem(v.policyMarkers[ref.Name], family, direction)
	}
	if problem != "" {
		v.Errs[input] = problem
	}
	return ref
}

// adaptiveNewPeerChain stages the chain one direction states. Rows that render to no
// chain leave the draft empty, and a refused entry lands in errs beside its control.
func adaptiveNewPeerChain(v *adaptivePeerNewView, family, direction string) *configmap.ChannelChainDraft {
	input := builderChannelInput(family, direction)
	if v.Filters[input] != directionModeChain {
		return nil
	}
	reader := v.chains
	reader.localAS = v.chainLocalAS()
	reader.symbols = v.chainTargets.forTemplate(v.Template)
	spec := v.Chains[input]
	body, ok := reader.chainBody(family, direction, spec, v.Errs)
	if !ok {
		return nil
	}
	return &configmap.ChannelChainDraft{Body: body, Functions: chainFunctions(spec.Rules)}
}

// adaptiveNewPeerTemplateFilter is the filter text the selected template applies to
// a direction, or empty when it cannot be told for sure: an unresolved chain, a
// policy birdy cannot rewrite, a duplicated template or no statement at all.
func adaptiveNewPeerTemplateFilter(v *adaptivePeerNewView, family, direction string) string {
	templates := adaptiveNewPeerTemplates(v.templateSessions, v.Template)
	if len(templates) != 1 {
		return ""
	}
	field, ok := adaptiveNewPeerTemplateField(templates[0], family, direction)
	if !ok || !field.Editable {
		return ""
	}
	return field.Value
}
