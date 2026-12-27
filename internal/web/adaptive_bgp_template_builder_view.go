package web

import (
	"slices"
	"strconv"
	"strings"

	"github.com/valcryst/birdy-ng/internal/birdcfg"
	"github.com/valcryst/birdy-ng/internal/configmap"
)

type builderChoiceView struct {
	Value  string
	Label  string
	Family string

	// VisibleIn lists the destination files, as ",0,2,", above which this object is
	// declared; empty when the page has no reading order to offer.
	VisibleIn string
	Hidden    bool

	// Attribute is the BGP attribute a community belongs to.
	Attribute string
	Kind      string
}

type builderDirectionCard struct {
	Prefix      string
	Label       string
	Value       string
	EmptyLabel  string
	Choices     []builderChoiceView
	Err         string
	Chain       chainRulesView
	ChainErr    string
	Unmodeled   bool
	HasComments bool
	Disabled    bool
}

type bgpTemplateBuilderView struct {
	State    bgpTemplateBuilder
	Edit     *bgpTemplateEdit
	Catalog  bgpTemplateCatalog
	Errs     map[string]string
	ReadOnly bool
	Notice   string

	// Parent is the template this one inherits from, and Base what it supplies.
	Parent         string
	Base           map[string]string
	parentChannels []string
	parentLocalAS  string
	asDefines      map[string]int64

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

func (v bgpTemplateBuilderView) shadowed(field string) bool {
	return v.Edit != nil && v.Edit.shadowed[field]
}

func choiceViews(values []string) []builderChoiceView {
	views := make([]builderChoiceView, 0, len(values))
	for _, value := range values {
		views = append(views, builderChoiceView{Value: value, Label: value})
	}
	return views
}

func (v bgpTemplateBuilderView) directionCard(channel bgpTemplateChannel, direction string, d bgpTemplateDirection) builderDirectionCard {
	prefix := builderChannelInput(channel.Family, direction)
	if v.shadowed(prefix) {
		return builderDirectionCard{Prefix: prefix, Label: channel.Family + " " + direction, Unmodeled: true}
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
	hasComments := v.Edit != nil && v.Edit.directionHasComments(prefix)
	disabled := v.ReadOnly || hasComments
	card := builderDirectionCard{
		Prefix: prefix, Label: channel.Family + " " + direction, Value: value, EmptyLabel: "Default",
		Err: errText, Disabled: disabled, HasComments: hasComments,
		ChainErr: v.Errs[prefix+"_chain_box"],
		Chain: newChainRulesView(chainRulesRequest{
			Prefix: prefix, Family: channel.Family, Direction: direction, Spec: d.Rules,
			Functions: v.functionChoices(channel.Family), Calls: v.callChoices(channel.Family), Communities: v.communityChoices(), Operands: v.operandChoices(channel.Family),
			PrefixSets: v.prefixSetChoices(channel.Family),
			ASSets:     v.chainSymbolChoices(v.Catalog.ASSets),
			ASNDefines: v.chainSymbolChoices(v.Catalog.ASNDefines),
			Locked:     disabled,
		}),
	}
	card.Choices = append(card.Choices,
		builderChoiceView{Value: directionModeAll, Label: "all"},
		builderChoiceView{Value: directionModeNone, Label: "none"},
		builderChoiceView{Value: directionModeChain, Label: "Numbered chain"},
	)
	for _, filter := range v.Catalog.filtersFor(channel.Family) {
		optionValue := directionModeFilter + " " + filter.Name
		card.Choices = append(card.Choices, v.choice(filter.Name, optionValue, filter.Name, value))
	}
	if d.Mode == directionModeFilter && d.Filter != "" && !slices.ContainsFunc(card.Choices, func(choice builderChoiceView) bool { return choice.Value == value }) {
		card.Choices = append(card.Choices, builderChoiceView{Value: value, Label: d.Filter})
	}
	return card
}

// functionChoices offers the zero-argument bool functions of one address family,
// hidden while their declaration stands below the destination's template position.
func (v bgpTemplateBuilderView) functionChoices(family string) []builderChoiceView {
	var choices []builderChoiceView
	for _, function := range v.Catalog.functionsFor(family) {
		choices = append(choices, v.choice(function.Name, function.Name, function.Name+"()", ""))
	}
	return choices
}

func (v bgpTemplateBuilderView) callChoices(family string) []builderChoiceView {
	var choices []builderChoiceView
	for _, function := range functionsFitting(v.Catalog.Calls, family) {
		choices = append(choices, v.choice(function.Name, function.Name, function.choice().Label, ""))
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

func (v bgpTemplateBuilderView) operandChoices(family string) []builderChoiceView {
	var choices []builderChoiceView
	for _, operand := range v.Catalog.Operands {
		if !configmap.PolicyFamilyFits(operand.Family, family) {
			continue
		}
		choice := operand.choice()
		placed := v.choice(operand.Name, operand.Name, "", "")
		choice.VisibleIn, choice.Hidden = placed.VisibleIn, placed.Hidden
		choices = append(choices, choice)
	}
	return choices
}

func (v bgpTemplateBuilderView) communityChoices() []builderChoiceView {
	var choices []builderChoiceView
	for _, community := range v.Catalog.Communities {
		choice := v.choice(community.Name, community.Name, community.Value, "")
		choice.Attribute = community.Attribute
		choices = append(choices, choice)
	}
	return choices
}
