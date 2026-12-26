package web

import (
	"slices"
	"strconv"
	"strings"

	"github.com/valcryst/birdy-ng/internal/birdcfg"
	"github.com/valcryst/birdy-ng/internal/configmap"
)

// BIRD 3.3.4 DEF_PREF_DIRECT.
const directChannelPreference = "240"

const allInterfaces = "all interfaces"

type infrastructureCard struct {
	Kind       string
	Name       string // empty when BIRD generates the name
	IsTemplate bool
	Disabled   bool
	Problem    string
	Flows      []infrastructureFlow
	// Options are the protocol options the config sets, as BIRD writes them.
	Options []string
	Rows    []infrastructureRow
	// Code is the declaration with its secrets masked, empty when they could not be.
	Code string
	span birdcfg.Span
}

// infrastructureFlow is one direction routes take. To stays empty for a device
// protocol, which moves none.
type infrastructureFlow struct {
	From   string
	To     string
	Policy string
}

// infrastructureRow is one effective setting. Source is empty when the
// declaration itself states it.
type infrastructureRow struct {
	Setting string
	Value   string
	Source  string
}

type infrastructureGroup struct {
	Source string
	Rows   []infrastructureRow
}

// Settings groups the rows by where they come from, the declaration's own first
// and BIRD's defaults last.
func (c infrastructureCard) Settings() []infrastructureGroup {
	var groups []infrastructureGroup
	for _, source := range c.sources() {
		group := infrastructureGroup{Source: source}
		for _, row := range c.Rows {
			if row.Source != source {
				continue
			}
			// The code next to the settings shows a block in full.
			if strings.Contains(row.Value, "\n") {
				row.Value = "see code"
			}
			group.Rows = append(group.Rows, row)
		}
		if source == "" {
			group.Source = "Set here"
		}
		groups = append(groups, group)
	}
	return groups
}

func (c infrastructureCard) sources() []string {
	rank := func(source string) int {
		switch source {
		case "":
			return 0
		case sourceDefault:
			return 2
		}
		return 1
	}
	var sources []string
	for _, row := range c.Rows {
		if !slices.Contains(sources, row.Source) {
			sources = append(sources, row.Source)
		}
	}
	slices.SortStableFunc(sources, func(a, b string) int { return rank(a) - rank(b) })
	return sources
}

const (
	sourceDefault  = "BIRD defaults"
	sourceIncluded = "From an included file"
	sourceIgnored  = "Not in effect"
)

type infrastructureRows struct {
	complete bool
	rows     []infrastructureRow
	flows    []infrastructureFlow
	options  []string
}

// maskedDeclaration returns a block exactly as the source file carries it, with
// the session secrets replaced. A block that cannot be masked keeps no code: the
// extent of a secret is unknown then, so no byte of it may reach the page.
func maskedDeclaration(source string, span birdcfg.Span) string {
	if span.Start.Offset < 0 || span.End.Offset > len(source) || span.End.Offset < span.Start.Offset {
		return ""
	}
	code, err := birdcfg.MaskConfigSecrets(source[span.Start.Offset:span.End.Offset])
	if err != nil {
		return ""
	}
	return code
}

func directProtocolCards(parsed *birdcfg.ParsedConfig) []infrastructureCard {
	var cards []infrastructureCard
	for _, protocol := range configmap.DirectProtocols(parsed) {
		cards = append(cards, directProtocolCard(parsed, protocol))
	}
	return cards
}

func newInfrastructureRows(protocol configmap.InfrastructureProtocol) infrastructureRows {
	return infrastructureRows{complete: protocol.Problem == ""}
}

func (b *infrastructureRows) card(parsed *birdcfg.ParsedConfig, protocol configmap.InfrastructureProtocol) infrastructureCard {
	for _, construct := range protocol.Unsupported {
		b.add(construct.Text, "not read", valueSource(construct.Origin, construct.InheritedFrom))
	}
	disabled := protocol.Setting("disabled")
	return infrastructureCard{
		Kind: protocol.Kind, Name: protocol.Name, IsTemplate: protocol.IsTemplate,
		Disabled: disabled.Origin != 0 && switchedOn(disabled),
		Problem:  protocol.Problem, Flows: b.flows, Options: b.options, Rows: b.rows,
		Code: declarationCode(parsed, protocol.Span), span: protocol.Span,
	}
}

func declarationCode(parsed *birdcfg.ParsedConfig, span birdcfg.Span) string {
	for _, file := range parsed.Files {
		if file.Source.Path == span.File {
			return maskedDeclaration(file.Source.Text, span)
		}
	}
	return ""
}

func directProtocolCard(parsed *birdcfg.ParsedConfig, protocol configmap.InfrastructureProtocol) infrastructureCard {
	b := newInfrastructureRows(protocol)
	b.option("disabled", protocol.Setting("disabled"), "off")
	b.option("description", protocol.Setting("description"), "")
	b.option("vrf", protocol.Setting("vrf"), "")
	b.option("check link", protocol.Setting("check link"), "off")
	for at, clause := range protocol.Interfaces {
		b.setting("interface "+strconv.Itoa(at+1), clause, "")
	}
	if len(protocol.Interfaces) == 0 {
		b.setting("interface", configmap.ModelValue{}, allInterfaces)
	}
	for _, channel := range protocol.Channels {
		b.channel(channel)
		b.flow(b.interfaces(protocol.Interfaces), b.effective(channel.Setting("table"), defaultChannelTable(channel)),
			b.effective(channel.Setting("import"), "all"))
	}
	if len(protocol.Channels) == 0 {
		b.setting("channel", configmap.ModelValue{}, "none")
	}
	return b.card(parsed, protocol)
}

func defaultChannelTable(channel configmap.InfrastructureChannel) string {
	switch channel.Family {
	case "ipv4":
		return "master4"
	case "ipv6":
		return "master6"
	}
	return channel.DefaultTable
}

func (b *infrastructureRows) channel(channel configmap.InfrastructureChannel) {
	b.setting(channel.Family+" table", channel.Setting("table"), defaultChannelTable(channel))
	b.setting(channel.Family+" import", channel.Setting("import"), "all")
	b.setting(channel.Family+" export", channel.Setting("export"), "none")
	b.setting(channel.Family+" export prefilter", channel.Setting("export prefilter"), "")
	b.setting(channel.Family+" preference", channel.Setting("preference"), directChannelPreference)
}

func (b *infrastructureRows) interfaces(clauses []configmap.ModelValue) string {
	if len(clauses) == 0 {
		return b.effective(configmap.ModelValue{}, allInterfaces)
	}
	var patterns []string
	for _, clause := range clauses {
		patterns = append(patterns, b.effective(clause, ""))
	}
	return strings.Join(patterns, "; ")
}

// flow leaves out a direction whose policy lets nothing pass.
func (b *infrastructureRows) flow(from, to, policy string) {
	switch {
	case policy == "none":
		return
	case strings.HasPrefix(policy, "filter {") || policy == "inline filter":
		policy = "inline filter"
	default:
		policy = strings.Join(strings.Fields(policy), " ")
	}
	b.flows = append(b.flows, infrastructureFlow{From: maskedFragment(from), To: maskedFragment(to), Policy: maskedFragment(policy)})
}

func (b *infrastructureRows) effective(value configmap.ModelValue, fallback string) string {
	switch {
	case value.Origin == configmap.OriginUnsupported, value.Origin == 0 && !b.complete:
		return "unknown"
	case value.Origin == 0:
		return fallback
	case value.Value == "":
		return "on"
	}
	return value.Value
}

func switchedOn(value configmap.ModelValue) bool {
	return !slices.Contains([]string{"off", "no", "false"}, value.Value)
}

// option is a setting of the protocol itself, which the overview names when the
// config states it.
func (b *infrastructureRows) option(label string, value configmap.ModelValue, fallback string) {
	b.setting(label, value, fallback)
	if value.Origin == 0 || label == "disabled" {
		return
	}
	text := label
	if value.Value != "" {
		text += " " + b.effective(value, "")
	}
	b.options = append(b.options, maskedFragment(text))
}

// setting adds nothing for an unstated option without a fallback to name.
func (b *infrastructureRows) setting(label string, value configmap.ModelValue, fallback string) {
	switch {
	case value.Origin == 0 && fallback == "":
	case value.Origin == 0 && b.complete:
		b.add(label, fallback, sourceDefault)
	default:
		b.add(label, b.effective(value, fallback), valueSource(value.Origin, value.InheritedFrom))
	}
}

func valueSource(origin configmap.ValueOrigin, parent string) string {
	switch {
	case parent != "":
		return "Inherited from " + parent
	case origin == configmap.OriginIncluded:
		return sourceIncluded
	}
	return ""
}

// Settings and values quote config source, so every row is masked here before it
// reaches the page.
func (b *infrastructureRows) add(setting, value, source string) {
	b.rows = append(b.rows, infrastructureRow{Setting: maskedFragment(setting), Value: maskedFragment(value), Source: source})
}

// A fragment that does not lex leaves the extent of a secret unknown.
func maskedFragment(fragment string) string {
	masked, err := birdcfg.MaskConfigSecrets(fragment)
	if err != nil {
		return "withheld"
	}
	return masked
}
