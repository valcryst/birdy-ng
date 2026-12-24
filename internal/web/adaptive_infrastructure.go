package web

import (
	"strconv"

	"github.com/valcryst/birdy-ng/internal/birdcfg"
	"github.com/valcryst/birdy-ng/internal/configmap"
)

// BIRD 3.3.4 DEF_PREF_DIRECT.
const directChannelPreference = "240"

type infrastructureCard struct {
	Title   string
	Problem string
	Rows    []infrastructureRow
}

type infrastructureRow struct {
	Setting string
	Value   string
	Source  string
}

type infrastructureRows struct {
	location func(birdcfg.Span) string
	complete bool
	rows     []infrastructureRow
}

// directProtocolCards shows the direct protocols as the files on disk state
// them, with the statement each value comes from.
func (s *Server) directProtocolCards(parsed *birdcfg.ParsedConfig) []infrastructureCard {
	var cards []infrastructureCard
	for _, protocol := range configmap.DirectProtocols(parsed) {
		cards = append(cards, s.directProtocolCard(protocol))
	}
	return cards
}

func (s *Server) infrastructureRows(protocol configmap.InfrastructureProtocol) infrastructureRows {
	b := infrastructureRows{location: s.adaptiveModelLocation, complete: protocol.Problem == ""}
	if protocol.Parent != "" {
		b.add("from", protocol.Parent, b.location(protocol.Span))
	}
	return b
}

func (b *infrastructureRows) card(protocol configmap.InfrastructureProtocol) infrastructureCard {
	title := "protocol " + protocol.Kind
	if protocol.IsTemplate {
		title = "template " + protocol.Kind
	}
	if protocol.Name == "" {
		title += " (unnamed)"
	} else {
		title += " " + protocol.Name
	}
	for _, construct := range protocol.Unsupported {
		b.add(construct.Text, "not read", b.source(construct.Origin, construct.InheritedFrom, construct.Span))
	}
	return infrastructureCard{Title: title, Problem: protocol.Problem, Rows: b.rows}
}

func (s *Server) directProtocolCard(protocol configmap.InfrastructureProtocol) infrastructureCard {
	b := s.infrastructureRows(protocol)
	b.setting("disabled", protocol.Setting("disabled"), "off")
	b.setting("description", protocol.Setting("description"), "")
	b.setting("vrf", protocol.Setting("vrf"), "")
	b.setting("check link", protocol.Setting("check link"), "off")
	for at, clause := range protocol.Interfaces {
		b.setting("interface "+strconv.Itoa(at+1), clause, "")
	}
	if len(protocol.Interfaces) == 0 {
		b.setting("interface", configmap.ModelValue{}, "all interfaces")
	}
	for _, channel := range protocol.Channels {
		b.channel(channel)
	}
	if len(protocol.Channels) == 0 {
		b.setting("channel", configmap.ModelValue{}, "none")
	}
	return b.card(protocol)
}

func (b *infrastructureRows) channel(channel configmap.InfrastructureChannel) {
	b.add(channel.Family+" channel", "", b.location(channel.Span))
	table := ""
	switch channel.Family {
	case "ipv4":
		table = "master4"
	case "ipv6":
		table = "master6"
	case "ipv6 sadr":
		table = channel.DefaultTable
	}
	b.setting(channel.Family+" table", channel.Setting("table"), table)
	b.setting(channel.Family+" import", channel.Setting("import"), "all")
	b.setting(channel.Family+" export", channel.Setting("export"), "none")
	b.setting(channel.Family+" export prefilter", channel.Setting("export prefilter"), "")
	b.setting(channel.Family+" preference", channel.Setting("preference"), directChannelPreference)
}

// setting adds nothing for an unstated option without a fallback to name.
func (b *infrastructureRows) setting(label string, value configmap.ModelValue, fallback string) {
	switch {
	case value.Origin == 0 && fallback == "":
	case value.Origin == 0 && b.complete:
		b.add(label, fallback, "BIRD default")
	case value.Origin == 0:
		b.add(label, "unknown", "")
	case value.Origin == configmap.OriginUnsupported:
		b.add(label, "unknown", b.source(value.Origin, value.InheritedFrom, value.Span))
	default:
		text := value.Value
		if text == "" {
			text = "on"
		}
		b.add(label, text, b.source(value.Origin, value.InheritedFrom, value.Span))
	}
}

func (b *infrastructureRows) source(origin configmap.ValueOrigin, parent string, span birdcfg.Span) string {
	switch {
	case parent != "":
		return "inherited from " + parent + ", " + b.location(span)
	case origin == configmap.OriginIncluded:
		return "included, " + b.location(span)
	}
	return b.location(span)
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
