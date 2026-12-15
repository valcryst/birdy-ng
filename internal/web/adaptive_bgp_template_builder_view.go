package web

import (
	"slices"
	"strconv"
	"strings"

	"github.com/valcryst/birdy-ng/internal/birdcfg"
	"github.com/valcryst/birdy-ng/internal/configmap"
)

type builderChoiceView struct {
	Value string
	Label string

	// VisibleIn lists the destination files, as ",0,2,", above which this object is
	// declared; empty when the page has no reading order to offer.
	VisibleIn string
	Hidden    bool
}

type builderControl struct {
	Input      string
	Label      string
	Hint       string
	Value      string
	Err        string
	Choices    []builderChoiceView
	EmptyLabel string
	InputMode  string
	Rows       int
	Disabled   bool
}

type builderLimitControl struct {
	Label       string
	ValueInput  string
	Value       string
	ActionInput string
	Action      string
	Actions     []builderChoiceView
	Err         string
	ActionErr   string
	Disabled    bool
}

type builderDirectionCard struct {
	Prefix     string
	Label      string
	Value      string
	EmptyLabel string
	Choices    []builderChoiceView
	Err        string
	Chain      chainRulesView
	ChainErr   string
	Source     builderControl
	Disabled   bool
}

type builderChannelCard struct {
	Family         string
	Input          string
	Remove         string
	Removed        bool
	Declared       bool
	Existing       bool
	Compact        bool
	Nested         bool
	Controls       []builderControl
	Table          builderControl
	NextHopAddress builderControl
	KeepFiltered   builderControl
	NextHopSelf    builderControl
	Limits         []builderLimitControl
	Import         builderDirectionCard
	Export         builderDirectionCard
	Extra          builderControl
	Statements     []builderControl
	Disabled       bool
}

type bgpTemplateBuilderView struct {
	State    bgpTemplateBuilder
	Edit     *bgpTemplateEdit
	Catalog  bgpTemplateCatalog
	Errs     map[string]string
	ReadOnly bool
	Notice   string

	File  string
	files []adaptivePolicyFile

	saved   *birdcfg.ParsedConfig
	pending configmap.Draft
}

func newBGPTemplateBuilderView(saved *birdcfg.ParsedConfig, pending configmap.Draft, files []adaptivePolicyFile, file string, readOnly bool) *bgpTemplateBuilderView {
	return &bgpTemplateBuilderView{
		State:    bgpTemplateBuilder{Mode: builderModeBuilder, Session: map[string]string{}, Channels: emptyBuilderChannels()},
		Errs:     map[string]string{},
		ReadOnly: readOnly,
		File:     file,
		files:    files,
		saved:    saved,
		pending:  pending,
	}
}

// choice marks a picker entry hidden while its declaration stands below the
// destination, unless the form already has it selected: that one stays visible so
// the refusal can name it.
func (v bgpTemplateBuilderView) choice(name, value, label, selected string) builderChoiceView {
	choice := builderChoiceView{Value: value, Label: label}
	if len(v.Catalog.declaredBefore) == 0 {
		return choice
	}
	var visible strings.Builder
	visible.WriteString(",")
	for at, file := range v.files {
		if v.Catalog.readableFrom(file.Path, name) {
			visible.WriteString(strconv.Itoa(at) + ",")
		}
	}
	choice.VisibleIn = visible.String()
	choice.Hidden = !v.Catalog.readableFrom(v.File, name) && selected != value
	return choice
}

func emptyBuilderChannels() []bgpTemplateChannel {
	families := birdcfg.BGPChannelNames()
	channels := make([]bgpTemplateChannel, 0, len(families))
	for _, family := range families {
		channels = append(channels, bgpTemplateChannel{Family: family, Options: map[string]string{}})
	}
	return channels
}

func (v bgpTemplateBuilderView) SourceMode() bool {
	return v.State.Mode == builderModeSource
}

func (v bgpTemplateBuilderView) SessionControls(group string) []builderControl {
	var controls []builderControl
	for _, option := range bgpTemplateSessionOptions {
		if option.Group == group && !v.shadowed(option.Input) {
			controls = append(controls, v.control(option, option.Input, v.State.Session[option.Input]))
		}
	}
	return controls
}

func (v bgpTemplateBuilderView) control(option builderOption, input, value string) builderControl {
	return builderControlFor(option, input, value, v.Errs[input], v.ReadOnly)
}

func (v bgpTemplateBuilderView) shadowed(field string) bool {
	return v.Edit != nil && v.Edit.shadowed[field]
}

func (v bgpTemplateBuilderView) Statements(family string) []builderControl {
	if v.Edit == nil {
		return nil
	}
	var controls []builderControl
	for _, s := range v.Edit.statements[family] {
		value, posted := v.State.Statements[s.Input]
		if !posted {
			value = v.Edit.base.Statements[s.Input]
		}
		rows := min(8, max(2, 1+strings.Count(value, "\n")))
		controls = append(controls, builderControl{Input: s.Input, Label: s.Label, Value: value, Err: v.Errs[s.Input], Rows: rows, Disabled: v.ReadOnly})
	}
	return controls
}

// builderControlFor renders one builder option as a form control, so a second view that
// offers the same option presents it the same way.
func builderControlFor(option builderOption, input, value, err string, disabled bool) builderControl {
	control := builderControl{
		Input: input, Label: option.Label, Hint: option.Hint, Value: value,
		Err: err, EmptyLabel: "Not set", InputMode: "text", Disabled: disabled,
	}
	switch option.Kind {
	case builderSwitch:
		control.Choices = choiceViews(builderSwitchChoices)
	case builderEnum:
		control.Choices = choiceViews(option.Choices)
	case builderNumber:
		control.InputMode = "numeric"
	}
	return control
}

func choiceViews(values []string) []builderChoiceView {
	views := make([]builderChoiceView, 0, len(values))
	for _, value := range values {
		views = append(views, builderChoiceView{Value: value, Label: value})
	}
	return views
}

func (v bgpTemplateBuilderView) ChannelCards() []builderChannelCard {
	cards := make([]builderChannelCard, 0, len(v.State.Channels))
	for _, channel := range v.State.Channels {
		if channel.Declared || slices.Contains(adaptiveNewPeerFamilies, channel.Family) || (v.Edit != nil && v.Edit.channels[channel.Family] != nil) {
			cards = append(cards, v.channelCard(channel))
		}
	}
	return cards
}

func (v bgpTemplateBuilderView) AdditionalChannelCards() []builderChannelCard {
	var cards []builderChannelCard
	for _, channel := range v.State.Channels {
		if !channel.Declared && !slices.Contains(adaptiveNewPeerFamilies, channel.Family) && (v.Edit == nil || v.Edit.channels[channel.Family] == nil) {
			card := v.channelCard(channel)
			card.Nested = true
			cards = append(cards, card)
		}
	}
	return cards
}

func (v bgpTemplateBuilderView) channelCard(channel bgpTemplateChannel) builderChannelCard {
	card := builderChannelCard{Family: channel.Family, Input: builderChannelInput(channel.Family, "channel"), Declared: channel.Declared, Disabled: v.ReadOnly,
		Existing:   v.Edit != nil && v.Edit.channels[channel.Family] != nil,
		Remove:     builderChannelInput(channel.Family, "remove"),
		Removed:    channel.Remove,
		Compact:    slices.Contains(adaptiveNewPeerFamilies, channel.Family),
		Statements: v.Statements(channel.Family)}
	for _, option := range bgpTemplateChannelOptions {
		input := builderChannelInput(channel.Family, option.Input)
		if v.shadowed(input) {
			continue
		}
		control := v.control(option, input, channel.Options[option.Input])
		switch option.Input {
		case "keep_filtered":
			control.Label = "Keep filtered " + channel.Family + " routes"
			control.Choices = choiceViews(builderSwitchChoices)
		case "next_hop_self":
			control.Label = channel.Family + " next hop self"
			control.Choices = choiceViews(nextHopSelfChoices)
		case "table":
			card.Table = control
		case "next_hop_address":
			card.NextHopAddress = control
		}
		if option.Input == "keep_filtered" {
			card.KeepFiltered = control
		}
		if option.Input == "next_hop_self" {
			card.NextHopSelf = control
		}
		card.Controls = append(card.Controls, control)
	}
	for _, limit := range bgpTemplateLimitOptions {
		if !v.shadowed(builderChannelInput(channel.Family, limit.Input)) {
			card.Limits = append(card.Limits, v.limitControl(channel, limit))
		}
	}
	card.Import = v.directionCard(channel, "import", channel.Import)
	card.Export = v.directionCard(channel, "export", channel.Export)
	extra := builderChannelInput(channel.Family, "extra")
	card.Extra = builderControl{Input: extra, Label: "Extra statements", Value: channel.Extra, Err: v.Errs[extra], Rows: 3, Disabled: v.ReadOnly,
		Hint: "Written inside this channel as typed."}
	return card
}

func (v bgpTemplateBuilderView) limitControl(channel bgpTemplateChannel, limit builderLimitOption) builderLimitControl {
	value := builderChannelInput(channel.Family, limit.Input)
	action := builderChannelInput(channel.Family, limit.Input, "action")
	return builderLimitControl{
		Label: channel.Family + " " + limit.Label, ValueInput: value, Value: channel.Options[limit.Input],
		ActionInput: action, Action: channel.Options[limit.Input+"_action"], Actions: choiceViews(builderLimitActions),
		Err: v.Errs[value], ActionErr: v.Errs[action], Disabled: v.ReadOnly,
	}
}

func (v bgpTemplateBuilderView) directionCard(channel bgpTemplateChannel, direction string, d bgpTemplateDirection) builderDirectionCard {
	prefix := builderChannelInput(channel.Family, direction)
	if v.shadowed(prefix) {
		return builderDirectionCard{}
	}
	value := d.Mode
	if d.Mode == directionModeFilter {
		value = directionModeFilter + " " + d.Filter
	}
	errText := v.Errs[prefix+"_mode"]
	if filterErr := v.Errs[prefix+"_filter"]; filterErr != "" {
		if errText != "" {
			errText += "\n"
		}
		errText += filterErr
	}
	card := builderDirectionCard{
		Prefix: prefix, Label: channel.Family + " " + direction, Value: value, EmptyLabel: "BIRD's default",
		Err: errText, Disabled: v.ReadOnly,
		Source: builderControl{Input: prefix + "_source", Label: "BIRD " + direction + " statement", Value: d.Source,
			Rows: min(12, max(3, 1+strings.Count(d.Source, "\n"))), Err: v.Errs[prefix+"_source"], Disabled: v.ReadOnly},
		ChainErr: v.Errs[prefix+"_chain_box"],
		Chain: newChainRulesView(chainRulesRequest{
			Prefix: prefix, Family: channel.Family, Direction: direction, Spec: d.Rules,
			Functions: v.functionChoices(channel.Family, direction), Communities: v.communityChoices(),
			PrefixSets: v.prefixSetChoices(channel.Family),
			ASSets:     v.chainSymbolChoices(v.Catalog.ASSets),
			ASNDefines: v.chainSymbolChoices(v.Catalog.ASNDefines),
			Locked:     v.ReadOnly,
		}),
	}
	card.Choices = append(card.Choices,
		builderChoiceView{Value: directionModeAll, Label: "all"},
		builderChoiceView{Value: directionModeNone, Label: "none"},
		builderChoiceView{Value: directionModeChain, Label: "Numbered chain"},
	)
	for _, filter := range v.Catalog.filtersFor(channel.Family, direction) {
		optionValue := directionModeFilter + " " + filter.Name
		card.Choices = append(card.Choices, v.choice(filter.Name, optionValue, filter.Name, value))
	}
	card.Choices = append(card.Choices, builderChoiceView{Value: directionModeSource, Label: "BIRD statement"})
	if d.Mode == directionModeFilter && d.Filter != "" && !slices.ContainsFunc(card.Choices, func(choice builderChoiceView) bool { return choice.Value == value }) {
		card.Choices = append(card.Choices, builderChoiceView{Value: value, Label: d.Filter})
	}
	return card
}

// functionChoices offers the zero-argument bool functions of one channel direction,
// hidden while their declaration stands below the destination's template position.
func (v bgpTemplateBuilderView) functionChoices(family, direction string) []builderChoiceView {
	var choices []builderChoiceView
	for _, function := range v.Catalog.functionsFor(family, direction) {
		choices = append(choices, v.choice(function.Name, function.Name, function.Name+"()", ""))
	}
	return choices
}

func (v bgpTemplateBuilderView) prefixSetChoices(family string) []builderChoiceView {
	var choices []builderChoiceView
	for _, set := range v.Catalog.prefixSetsFor(family) {
		choices = append(choices, v.chainSymbolChoice(set.Name))
	}
	return choices
}

func (v bgpTemplateBuilderView) chainSymbolChoices(symbols []bgpTemplateASSymbol) []builderChoiceView {
	var choices []builderChoiceView
	for _, symbol := range symbols {
		choices = append(choices, v.chainSymbolChoice(symbol.Name))
	}
	return choices
}

func (v bgpTemplateBuilderView) chainSymbolChoice(name string) builderChoiceView {
	choice := builderChoiceView{Value: name, Label: name, Hidden: !v.Catalog.chainSymbolReadableFrom(v.File, name)}
	if v.Catalog.declaredBefore != nil {
		var visible strings.Builder
		visible.WriteByte(',')
		for at, file := range v.files {
			if v.Catalog.chainSymbolReadableFrom(file.Path, name) {
				visible.WriteString(strconv.Itoa(at) + ",")
			}
		}
		choice.VisibleIn = visible.String()
	}
	return choice
}

func (v bgpTemplateBuilderView) communityChoices() []builderChoiceView {
	var choices []builderChoiceView
	for _, community := range v.Catalog.Communities {
		choices = append(choices, v.choice(community.Name, community.Name, community.Name, ""))
	}
	return choices
}
