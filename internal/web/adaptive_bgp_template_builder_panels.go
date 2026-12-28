package web

import (
	"slices"
	"strings"

	"github.com/valcryst/birdy-ng/internal/configmap"
)

const templateShadowedNote = "Read-only: this statement has a form Builder cannot show. Change it in the BIRD block."

// inherit reads what the parent template supplies, so an option left at Default says
// which value then applies.
func (v *bgpTemplateBuilderView) inherit(parent string) {
	templates := configmap.ProjectConfig(v.saved).PeerTemplates
	sessions := newPeerSessionContext(nil, templates)
	sessions.countTemplateRules(v.saved, templates)
	context := sessions.Templates[parent]
	v.Parent, v.Base, v.parentChannels, v.parentLocalAS = parent, context.Values, context.Channels, context.LocalAS
	v.asDefines = configmap.ASDefines(v.saved)
}

func (v bgpTemplateBuilderView) optionState(field, value string) peerOptionState {
	state := peerOptionState{value: value, base: v.Base[field], err: v.Errs[field], disabled: v.ReadOnly}
	if v.shadowed(field) {
		state.note, state.disabled = templateShadowedNote, true
	}
	return state
}

func (v bgpTemplateBuilderView) OptionRows(group string) []peerOptionRow {
	rows := peerOptionRows(group, v.Parent, func(input string) peerOptionState {
		return v.optionState(input, v.State.Session[input])
	})
	return slices.DeleteFunc(rows, func(row peerOptionRow) bool { return !isTemplateSessionOption(row.Input) })
}

func isTemplateSessionOption(input string) bool {
	return slices.ContainsFunc(bgpTemplateSessionOptions, func(option builderOption) bool { return option.Input == input })
}

func (v bgpTemplateBuilderView) MultihopRow() peerOptionRow {
	return multihopRow(v.Parent, v.optionState(multihopField, v.State.Session[multihopField]))
}

func (v bgpTemplateBuilderView) SourceAddressRow() *peerOptionRow {
	row := peerSessionSpec{
		option: templateSessionOption(sourceAddressInput),
		hint:   "Local address of the session.",
		help:   "Local address the session uses. Default: the address of the interface the neighbor is connected to. Recommended for multihop sessions.",
	}.row(v.Parent, v.optionState(sourceAddressInput, v.State.Session[sourceAddressInput]))
	return &row
}

// PasswordRow is nil: the builder neither shows nor writes a template's password.
func (v bgpTemplateBuilderView) PasswordRow() *peerPasswordRow { return nil }

func (v bgpTemplateBuilderView) LocalASRow() peerOptionRow {
	state := v.optionState("localAS", v.State.Session["localAS"])
	state.base = asLabel(v.parentLocalAS, v.asDefines)
	row := peerSessionSpec{
		option: templateSessionOption("localAS"),
		help:   "AS number or a define that resolves to one. Leave it empty when each peer states its own local AS.",
	}.row(v.Parent, state)
	row.Empty = "Not set"
	if _, known := v.asDefines[state.value]; known {
		row.Note = asLabel(state.value, v.asDefines)
	}
	return row
}

func (v bgpTemplateBuilderView) SessionContext() peerSessionContext {
	return peerSessionContext{ASN: v.asDefines, Templates: map[string]peerTemplateContext{}}
}

func (v bgpTemplateBuilderView) ChannelPanels() []peerChannelPanel {
	return v.channelPanels(true)
}

// AdditionalChannelPanels are the channel types neither the template nor most sessions use.
func (v bgpTemplateBuilderView) AdditionalChannelPanels() []peerChannelPanel {
	return v.channelPanels(false)
}

func (v bgpTemplateBuilderView) channelPanels(main bool) []peerChannelPanel {
	var panels []peerChannelPanel
	for _, channel := range v.State.Channels {
		existing := v.Edit != nil && v.Edit.channels[channel.Family] != nil
		if main == (channel.Declared || existing || slices.Contains(adaptiveNewPeerFamilies, channel.Family)) {
			panel := v.channelPanel(channel, existing)
			panel.Nested = !main
			panels = append(panels, panel)
		}
	}
	return panels
}

func (v bgpTemplateBuilderView) channelPanel(channel bgpTemplateChannel, existing bool) peerChannelPanel {
	family := channel.Family
	panel := peerChannelPanel{Family: family, OffNote: "This template does not use " + family + ".", Toggle: peerChannelToggle{
		Name: builderChannelInput(family, "channel"), Value: "1",
		Checked: !channel.Remove && (channel.Declared || existing), Disabled: v.ReadOnly,
		Inherited: !existing && slices.Contains(v.parentChannels, family),
	}}
	if existing && !v.ReadOnly {
		panel.Toggle.Existing = builderChannelInput(family, "existing")
	}
	for _, option := range bgpTemplateChannelOptionsFor(family) {
		input := builderChannelInput(family, option.Input)
		state := v.optionState(input, channel.Options[option.Input])
		var row peerOptionRow
		switch option.Input {
		case "next_hop_self":
			row = peerNextHopRow(family, v.Parent, state)
		case "keep_filtered":
			row = peerKeepFilteredRow(family, v.Parent, state)
		case "table":
			option.Input = input
			row = peerSessionSpec{option: option, hint: defaultTableHint(family)}.row(v.Parent, state)
			row.Choices = v.tableChoices(family, state.value)
			row.Width = "control-symbol mono"
		default:
			option.Input = input
			row = peerSessionSpec{
				option: option,
				hint:   "Default: the source address of the session.",
				help:   "Address BIRD announces as next hop wherever it would use our own local address. Default: the session's source address, or the preferred interface address.",
			}.row(v.Parent, state)
			row.Width = "control-symbol"
		}
		panel.Options = append(panel.Options, row)
	}
	for _, limit := range bgpTemplateLimitOptions {
		input, action := builderChannelInput(family, limit.Input), builderChannelInput(family, limit.Input, "action")
		row := newPeerLimitRow(family, limit.Direction, v.Parent, channel.Options[limit.Input+"_action"], v.Base[action], v.optionState(input, channel.Options[limit.Input]))
		row.Input, row.ActionInput, row.ActionEmpty, row.ActionErr = input, action, "Choose action", v.Errs[action]
		panel.Limits = append(panel.Limits, row)
	}
	for _, direction := range []struct {
		name  string
		value bgpTemplateDirection
	}{{"import", channel.Import}, {"export", channel.Export}} {
		card := v.directionCard(channel, direction.name, direction.value)
		base := v.Base[card.Prefix]
		policy := peerPolicyPanel{
			Input: card.Prefix, Label: peerDirectionLabel(direction.name),
			Value: card.Value, Base: base, BaseFrom: v.Base[policyOriginInput(card.Prefix)], Note: peerTemplateNote(v.Parent, base), Builder: &card,
		}
		if card.Unmodeled {
			policy.Value = "Edit in the BIRD block"
		}
		panel.Policies = append(panel.Policies, policy)
	}
	return panel
}

// channelTableFamily is the network type a table needs to fit the channel. The BGP
// variants of a family, such as ipv4 mpls, share its tables.
func channelTableFamily(channel string) string {
	if channel == "neighbors" {
		return "neighbor"
	}
	family, _, _ := strings.Cut(channel, " ")
	return family
}

// BIRD declares these two itself, so they are readable from every file.
var implicitTables = map[string]string{"ipv4": "master4", "ipv6": "master6"}

func defaultTableHint(channel string) string {
	family := channelTableFamily(channel)
	if name := implicitTables[family]; name != "" {
		return "Default: " + name + "."
	}
	return "Default: the first " + family + " table."
}

func (v bgpTemplateBuilderView) tableChoices(channel, selected string) []builderChoiceView {
	family := channelTableFamily(channel)
	var choices []builderChoiceView
	offered := map[string]bool{}
	if name := implicitTables[family]; name != "" {
		choices = append(choices, builderChoiceView{Value: name, Label: name})
		offered[name] = true
	}
	for _, table := range v.Catalog.Tables {
		if table.Family == family && !offered[table.Name] {
			choices = append(choices, v.choice(table.Name, table.Name, table.Name, selected))
			offered[table.Name] = true
		}
	}
	// A table the config no longer declares stays selected, so saving does not drop it.
	if selected != "" && !offered[selected] {
		choices = append(choices, builderChoiceView{Value: selected, Label: selected})
	}
	return choices
}
