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

type builderEntryView struct {
	Choice string
	Expr   string
}

type builderDirectionCard struct {
	Prefix        string
	Direction     string
	Mode          string
	ModeChoices   []builderChoiceView
	ModeErr       string
	Filter        string
	FilterChoices []builderChoiceView
	FilterErr     string
	Entries       []builderEntryView
	EntryChoices  []builderChoiceView
	ChainErr      string
	Tags          string
	TagsErr       string
	Communities   []builderChoiceView
	Prepend       string
	PrependErr    string
	PrependAS     string
	PrependASErr  string
	Exports       bool
	Disabled      bool
	RawChoice     string

	ClearCommunities      bool
	ClearLargeCommunities bool
}

type builderChannelCard struct {
	Family    string
	Declared  bool
	Controls  []builderControl
	Limits    []builderLimitControl
	Import    builderDirectionCard
	Export    builderDirectionCard
	Extra     builderControl
	Disabled  bool
	LimitHint string
}

type bgpTemplateBuilderView struct {
	State    bgpTemplateBuilder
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
	channels := make([]bgpTemplateChannel, 0, len(adaptiveNewPeerFamilies))
	for _, family := range adaptiveNewPeerFamilies {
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
		if option.Group == group {
			controls = append(controls, v.control(option, option.Input, v.State.Session[option.Input]))
		}
	}
	return controls
}

func (v bgpTemplateBuilderView) control(option builderOption, input, value string) builderControl {
	return builderControlFor(option, input, value, v.Errs[input], v.ReadOnly)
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
		cards = append(cards, v.channelCard(channel))
	}
	return cards
}

func (v bgpTemplateBuilderView) channelCard(channel bgpTemplateChannel) builderChannelCard {
	card := builderChannelCard{Family: channel.Family, Declared: channel.Declared, Disabled: v.ReadOnly}
	for _, option := range bgpTemplateChannelOptions {
		input := builderChannelInput(channel.Family, option.Input)
		card.Controls = append(card.Controls, v.control(option, input, channel.Options[option.Input]))
	}
	for _, limit := range bgpTemplateLimitOptions {
		card.Limits = append(card.Limits, v.limitControl(channel, limit))
	}
	card.Import = v.directionCard(channel, "import", channel.Import)
	card.Export = v.directionCard(channel, "export", channel.Export)
	extra := builderChannelInput(channel.Family, "extra")
	card.Extra = builderControl{Input: extra, Label: channel.Family + " extra statements", Value: channel.Extra, Err: v.Errs[extra], Rows: 3, Disabled: v.ReadOnly,
		Hint: "Written inside this channel as typed."}
	return card
}

func (v bgpTemplateBuilderView) limitControl(channel bgpTemplateChannel, limit builderLimitOption) builderLimitControl {
	value := builderChannelInput(channel.Family, limit.Input)
	action := builderChannelInput(channel.Family, limit.Input, "action")
	return builderLimitControl{
		Label: limit.Label, ValueInput: value, Value: channel.Options[limit.Input],
		ActionInput: action, Action: channel.Options[limit.Input+"_action"], Actions: choiceViews(builderLimitActions),
		Err: v.Errs[value], ActionErr: v.Errs[action], Disabled: v.ReadOnly,
	}
}

func (v bgpTemplateBuilderView) directionCard(channel bgpTemplateChannel, direction string, d bgpTemplateDirection) builderDirectionCard {
	prefix := builderChannelInput(channel.Family, direction)
	card := builderDirectionCard{
		Prefix: prefix, Direction: direction, Mode: d.Mode, Filter: d.Filter, Tags: strings.Join(d.Tags, "\n"),
		Prepend: d.Prepend, PrependAS: d.PrependAS, Exports: direction == "export", Disabled: v.ReadOnly,
		ClearCommunities: d.ClearCommunities, ClearLargeCommunities: d.ClearLargeCommunities,
		ModeErr: v.Errs[prefix+"_mode"], FilterErr: v.Errs[prefix+"_filter"], ChainErr: v.Errs[prefix+"_chain_box"],
		TagsErr: v.Errs[prefix+"_tags"], PrependErr: v.Errs[prefix+"_prepend"], PrependASErr: v.Errs[prefix+"_prepend_as"],
		ModeChoices: directionModeChoices(direction), RawChoice: chainChoiceRaw,
	}
	for _, filter := range v.Catalog.filtersFor(channel.Family, direction) {
		card.FilterChoices = append(card.FilterChoices, v.choice(filter.Name, filter.Name, filter.Name, d.Filter))
	}
	if d.Filter != "" && !slices.ContainsFunc(card.FilterChoices, func(choice builderChoiceView) bool { return choice.Value == d.Filter }) {
		card.FilterChoices = append(card.FilterChoices, builderChoiceView{Value: d.Filter, Label: d.Filter})
	}
	for _, function := range v.Catalog.functionsFor(channel.Family, direction) {
		card.EntryChoices = append(card.EntryChoices, v.choice(function.Name, chainChoiceFunction+function.Name, function.Name+"()", ""))
	}
	card.EntryChoices = append(card.EntryChoices, builderChoiceView{Value: chainChoiceRaw, Label: "BIRD expression"})
	for _, entry := range d.Entries {
		card.Entries = append(card.Entries, builderEntryView{Choice: entry.Choice, Expr: entry.Expr})
	}
	for _, community := range v.Catalog.Communities {
		card.Communities = append(card.Communities, v.choice(community.Name, community.Name, community.Name, ""))
	}
	return card
}

type builderRowView struct {
	Prefix   string
	Choices  []builderChoiceView
	Choice   string
	Expr     string
	Disabled bool
}

// Rows keeps an entry whose function the config no longer offers selectable, so a
// refused post is shown back as sent.
func (c builderDirectionCard) Rows() []builderRowView {
	return chainRows(c.Prefix, c.Entries, c.EntryChoices, c.Disabled)
}

func (c builderDirectionCard) BlankRow() builderRowView {
	return builderRowView{Prefix: c.Prefix, Choices: c.EntryChoices}
}

// chainRows lists one chain's entries as the rows a form edits; the peer channel and
// the template channel show a chain through the same rows.
func chainRows(prefix string, entries []builderEntryView, choices []builderChoiceView, disabled bool) []builderRowView {
	rows := make([]builderRowView, 0, len(entries))
	for _, entry := range entries {
		if !slices.ContainsFunc(choices, func(choice builderChoiceView) bool { return choice.Value == entry.Choice }) {
			choices = append(slices.Clone(choices), builderChoiceView{Value: entry.Choice, Label: strings.TrimPrefix(entry.Choice, chainChoiceFunction)})
		}
		rows = append(rows, builderRowView{Prefix: prefix, Choices: choices, Choice: entry.Choice, Expr: entry.Expr, Disabled: disabled})
	}
	return rows
}

func directionModeChoices(direction string) []builderChoiceView {
	verb := map[string]string{"import": "Accept", "export": "Announce"}[direction]
	return []builderChoiceView{
		{Value: directionModeChain, Label: "Numbered chain"},
		{Value: directionModeFilter, Label: "Existing filter"},
		{Value: directionModeNone, Label: "none: " + strings.ToLower(verb) + " nothing"},
		{Value: directionModeAll, Label: "all: " + strings.ToLower(verb) + " everything"},
	}
}
