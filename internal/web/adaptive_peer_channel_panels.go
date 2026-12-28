package web

import (
	"cmp"
	"slices"
	"strconv"
	"strings"

	"github.com/valcryst/birdy-ng/internal/birdcfg"
	"github.com/valcryst/birdy-ng/internal/configmap"
)

type peerChannelPanel struct {
	Family  string
	OffNote string
	// Nested panels share one tab, so they are no tab section of their own.
	Nested  bool
	Toggle  peerChannelToggle
	Options []peerOptionRow
	// ImportTable is nil on the create form, which does not offer the option.
	ImportTable *adaptiveChannelImportTableField
	Limits      []peerLimitRow
	Policies    []peerPolicyPanel
}

type peerChannelToggle struct {
	// ID is set where the form scripts look the switch up to follow it.
	ID, Name, Value   string
	Checked, Disabled bool
	// Companion posts an explicit off, which an unticked checkbox would not.
	Companion bool
	// Inherited is a channel the block has without declaring it.
	Inherited bool
	// Existing names the marker that tells a channel turned off from one never declared.
	Existing string
	// FollowName is the input name once a template change makes the switch the peer's own,
	// and Own its state then.
	FollowName string
	Own        bool
}

type peerLimitRow struct {
	peerOptionRow
	ActionInput string
	Action      string
	Actions     []builderChoiceView
	ActionEmpty string
	// ActionOptional keeps the empty choice on offer once an action is set.
	ActionOptional bool
	ActionErr      string
}

type peerPolicyPanel struct {
	Input, Label                string
	Value, Base, BaseFrom, Note string
	NoteFixed                   bool
	Err, ChainErr               string
	Choices                     []adaptivePolicyChoice
	// Custom keeps a value selectable that the config no longer offers.
	Custom   bool
	ReadOnly bool
	Disabled bool
	// Channel names the family switch that turns an editable control on and off.
	Channel string
	Chain   chainRulesView
	// Builder is set in the template form, whose policy control names its input differently
	// and follows the destination file.
	Builder *builderDirectionCard
}

var peerChannelOptionHints = map[string]string{
	"next_hop_self": "Default: off.",
	"keep_filtered": "Rejected routes stay visible in the Looking Glass.",
	"import":        "Routes the import policy accepts.",
	"receive":       "Routes before the import policy.",
	"export":        "Routes announced to the neighbor.",
}

var peerChannelOptionHelp = map[string]string{
	"next_hop_self": "Announces our own local address as the next hop, overriding the received next hop. With iBGP or eBGP, only for routes learned from peers of that kind. Default: off.",
	"keep_filtered": "Keeps routes rejected by the import filter in the routing table, hidden and not propagated; show route filtered lists them. They count toward the receive limit. Default: off.",
	"import":        "Maximum number of routes imported from the peer (accepted routes only). Without an action BIRD disables the session when the limit is hit. Default: off.",
	"receive":       "Maximum number of routes received and remembered, to protect routing tables from overflow. With Keep filtered routes on, rejected routes count too. Default: off.",
	"export":        "Maximum number of routes exported to the peer. Without an action BIRD disables the session when the limit is hit. Experimental in BIRD: a reload can exceed the limit for a moment without triggering it. Default: off.",
}

func peerNextHopRow(family, template string, state peerOptionState) peerOptionRow {
	row := peerSessionSpec{
		option: builderOption{Input: adaptiveNewPeerNextHopSelfInput(family), Label: "Next hop self"},
		hint:   peerChannelOptionHints["next_hop_self"],
		help:   peerChannelOptionHelp["next_hop_self"],
	}.row(template, state)
	row.Segmented = true
	row.Choices = []builderChoiceView{{Value: nextHopSelfOn, Label: "On"}, {Value: nextHopSelfOff, Label: "Off"}, {Value: "ibgp", Label: "iBGP"}, {Value: "ebgp", Label: "eBGP"}}
	return row
}

func peerKeepFilteredRow(family, template string, state peerOptionState) peerOptionRow {
	return peerSessionSpec{
		option: builderOption{Input: adaptiveNewPeerKeepFilteredInput(family), Label: "Keep filtered routes", Kind: builderSwitch},
		hint:   peerChannelOptionHints["keep_filtered"],
		help:   peerChannelOptionHelp["keep_filtered"],
	}.row(template, state)
}

func newPeerLimitRow(family, direction, template, action, baseAction string, state peerOptionState) peerLimitRow {
	row := peerSessionSpec{
		option: builderOption{Input: adaptiveLimitInputName(family, direction), Label: peerDirectionLabel(direction), Kind: builderNumber},
		hint:   peerChannelOptionHints[direction],
		help:   peerChannelOptionHelp[direction],
	}.row(template, state)
	row.Empty = "No limit"
	if !row.NoteFixed && row.Note != "" && baseAction != "" {
		row.Note = peerTemplateNote(template, state.base+", action "+baseAction)
	}
	return peerLimitRow{
		peerOptionRow: row, ActionInput: adaptiveLimitActionInputName(family, direction),
		Action: action, Actions: choiceViews(configmap.LimitActions()), ActionEmpty: "Default action",
	}
}

func peerDirectionLabel(direction string) string {
	return strings.ToUpper(direction[:1]) + direction[1:]
}

// peerPolicyText names a policy the way the form lists it; an inline filter has no name.
func peerPolicyText(value string) string {
	if value == directionModeChain {
		return "an " + peerChainUnreadable
	}
	return value
}

// chainSizeText matches what peer-channel-panel.js counts for the rules of the peer itself.
func chainSizeText(spec chainSpec) string {
	counted := func(count int, noun string) string {
		if count != 1 {
			noun += "s"
		}
		return strconv.Itoa(count) + " " + noun
	}
	text := counted(len(spec.Rules), "rule")
	if actions := len(spec.Default.Actions); actions != 0 && spec.Default.Decision != chainReject {
		text += ", " + counted(actions, "action")
	}
	return text
}

// countTemplateRules replaces the generic name of an inline filter with the size of its
// rules, where the builder can read them.
func (c peerSessionContext) countTemplateRules(parsed *birdcfg.ParsedConfig, templates []configmap.BGPSession) {
	page := peerChainPage{parsed: parsed}
	page.reader.catalog = newBGPTemplateCatalog(parsed.Files)
	for _, template := range templates {
		values := c.Templates[template.Name].Values
		page.reader.localAS = template.LocalAS.Value
		for _, channel := range template.Channels {
			for _, direction := range adaptiveFilterDirections {
				filter, input := channelFilter(channel, direction), channel.Family+"_"+direction
				if filter.Mode != configmap.FilterInline || values[input] == "" {
					continue
				}
				if spec, _, ok := page.readChain(page.reader.codec(channel.Family, direction), filter.Span); ok {
					values[input] = chainSizeText(spec)
				}
			}
		}
	}
}

func (v adaptivePeerFormView) ChannelPanels() []peerChannelPanel {
	base := v.SessionContext.Templates[v.Template].Values
	var panels []peerChannelPanel
	for _, toggle := range v.ChannelToggles {
		family := toggle.Family
		panel := peerChannelPanel{Family: family, OffNote: "This peer does not use " + family + ".", Toggle: peerChannelToggle{
			ID: "channel_" + family, Value: "on", Checked: toggle.Present,
			Disabled: toggle.Inherited != "" || toggle.Locked || !v.CanSave,
		}}
		if !toggle.Locked && v.CanSave {
			panel.Toggle.FollowName, panel.Toggle.Own = "channel_"+family, toggle.Own
		}
		if toggle.Inherited == "" {
			panel.Toggle.Name = "channel_" + family
			panel.Toggle.Companion = !panel.Toggle.Disabled
		} else {
			panel.Toggle.Inherited = true
		}
		state := func(input, value, note string, editable, off bool) peerOptionState {
			state := peerOptionState{value: value, base: base[input], note: note, err: v.Errs[input], disabled: !editable || off}
			if editable {
				state.channel = family
			}
			return state
		}
		for _, field := range v.ChannelNextHopSelf {
			if field.Family == family {
				panel.Options = append(panel.Options, peerNextHopRow(family, v.Template, state(field.Input, field.Value, field.Origin, field.Editable, field.ChannelOff)))
			}
		}
		for _, field := range v.ChannelKeepFiltered {
			if field.Family == family {
				panel.Options = append(panel.Options, peerKeepFilteredRow(family, v.Template, state(field.Input, field.Value, field.Origin, field.Editable, field.ChannelOff)))
			}
		}
		if at := slices.IndexFunc(v.ChannelImportTable, func(field adaptiveChannelImportTableField) bool { return field.Family == family }); at >= 0 {
			panel.ImportTable = &v.ChannelImportTable[at]
		}
		for _, field := range v.ChannelLimits {
			if field.Family == family {
				panel.Limits = append(panel.Limits, newPeerLimitRow(family, field.Direction, v.Template, field.Action, base[field.ActionInput],
					state(field.Input, field.Value, field.Origin, field.Editable, field.ChannelOff)))
			}
		}
		for _, field := range v.ChannelFilters {
			if field.Family != family {
				continue
			}
			policy := v.policyPanel(field, base[field.Input])
			policy.BaseFrom = base[policyOriginInput(field.Input)]
			panel.Policies = append(panel.Policies, policy)
		}
		panels = append(panels, panel)
	}
	return panels
}

// policyOriginInput is the key of the template that states a policy, which can be a
// parent of the selected one. peer-session-options.js builds the same key.
func policyOriginInput(input string) string { return input + "_from" }

func channelFilter(channel configmap.Channel, direction string) configmap.ChannelFilter {
	if direction == "export" {
		return channel.Export
	}
	return channel.Import
}

func (p peerPolicyPanel) ReadOnlyLabel() string {
	switch p.Value {
	case directionModeChain:
		return "Numbered chain"
	case "":
		return "Default"
	}
	return p.Value
}

func (v adaptivePeerFormView) policyPanel(field adaptiveChannelFilterField, base string) peerPolicyPanel {
	panel := peerPolicyPanel{
		Input: field.Input, Label: peerDirectionLabel(field.Direction),
		Value: field.Value, Base: base, Note: field.Origin, NoteFixed: field.Origin != "",
		Err: v.Errs[field.Input], ChainErr: v.Errs[field.Input+"_chain_box"],
		Choices: field.Choices(v.PolicyChoices), Custom: field.CustomPolicyChoice(v.PolicyChoices),
		ReadOnly: !field.Editable && !field.ChannelOff, Disabled: !field.Editable || field.ChannelOff, Chain: field.Chain,
	}
	if field.Editable {
		panel.Channel = field.Family
	}
	if panel.Note == "" {
		panel.Note = peerTemplateNote(v.Template, base)
	}
	return panel
}

func (v adaptivePeerNewView) ChannelPanels() []peerChannelPanel {
	base := v.SessionContext.Templates[v.Template].Values
	templates := adaptiveNewPeerTemplates(v.templateSessions, v.Template)
	var panels []peerChannelPanel
	for _, family := range adaptiveNewPeerFamilies {
		panel := peerChannelPanel{Family: family, OffNote: "This peer does not use " + family + ".", Toggle: peerChannelToggle{
			Name: "channel", Value: family, Checked: v.HasChannel(family), Disabled: !v.CanSave,
			Inherited: slices.Contains(v.SessionContext.Templates[v.Template].Channels, family),
		}}
		state := func(input, value string) peerOptionState {
			return peerOptionState{value: value, base: base[input], err: v.Errs[input], disabled: !v.CanSave}
		}
		nextHop, keep := adaptiveNewPeerNextHopSelfInput(family), adaptiveNewPeerKeepFilteredInput(family)
		panel.Options = []peerOptionRow{
			peerNextHopRow(family, v.Template, state(nextHop, v.ChannelOptions[nextHop])),
			peerKeepFilteredRow(family, v.Template, state(keep, v.ChannelOptions[keep])),
		}
		for _, direction := range adaptiveLimitDirections {
			input := adaptiveLimitInputName(family, direction)
			panel.Limits = append(panel.Limits, newPeerLimitRow(family, direction, v.Template,
				v.Limits[adaptiveLimitActionInputName(family, direction)], base[adaptiveLimitActionInputName(family, direction)], state(input, v.Limits[input])))
		}
		for _, direction := range adaptiveFilterDirections {
			policy := v.policyPanel(templates, family, direction, base[family+"_"+direction])
			policy.BaseFrom = base[policyOriginInput(policy.Input)]
			panel.Policies = append(panel.Policies, policy)
		}
		panels = append(panels, panel)
	}
	return panels
}

func (v adaptivePeerNewView) policyPanel(templates []configmap.BGPSession, family, direction, base string) peerPolicyPanel {
	input := family + "_" + direction
	value := v.Filters[input]
	panel := peerPolicyPanel{
		Input: input, Label: peerDirectionLabel(direction),
		Value: value, Base: base, Note: peerTemplateNote(v.Template, base),
		Err: v.Errs[input], ChainErr: v.Errs[input+"_chain_box"],
		Choices: adaptivePolicyChoicesFor(v.PolicyChoices, family), Disabled: !v.CanSave, Chain: v.chainCard(family, direction),
	}
	panel.Custom = value != "" && !slices.ContainsFunc(panel.Choices, func(choice adaptivePolicyChoice) bool { return choice.Value == value })
	if len(templates) == 1 {
		if inherited, ok := adaptiveNewPeerTemplateField(templates[0], family, direction); ok && !inherited.Editable {
			panel.Disabled = true
		}
	}
	return panel
}

// templateChannelValues adds what a template supplies per channel to the values the notes
// of the form name.
func templateChannelValues(template configmap.BGPSession, values map[string]string) {
	set := func(input string, value configmap.ModelValue) {
		if value.Origin != configmap.OriginUnsupported && value.Value != "" {
			values[input] = value.Value
		}
	}
	for _, channel := range template.Channels {
		if !slices.Contains(adaptiveNewPeerFamilies, channel.Family) {
			continue
		}
		set(adaptiveNewPeerNextHopSelfInput(channel.Family), channel.NextHop)
		set(adaptiveNewPeerKeepFilteredInput(channel.Family), channel.ImportKeepFiltered)
		for _, direction := range adaptiveLimitDirections {
			limit := channel.LimitFor(direction)
			set(adaptiveLimitInputName(channel.Family, direction), limit.Value)
			if limit.Value.Value != "" && limit.Value.Value != limitOff {
				values[adaptiveLimitActionInputName(channel.Family, direction)] = adaptiveLimitAction(limit)
			}
		}
		for _, direction := range adaptiveFilterDirections {
			if field, ok := adaptiveNewPeerTemplateField(template, channel.Family, direction); ok && field.Editable && field.Value != "" {
				input := channel.Family + "_" + direction
				values[input] = peerPolicyText(field.Value)
				values[policyOriginInput(input)] = cmp.Or(channelFilter(channel, direction).InheritedFrom, template.Name)
			}
		}
	}
}
