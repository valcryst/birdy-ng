package configmap

import (
	"strings"

	"github.com/valcryst/birdy-ng/internal/birdcfg"
)

const filterChannelMarkerPrefix = "# birdy-channel: "

// FilterChannelMarker is the channel metadata of a declaration. Functions still
// honor the legacy marker; for named filters only Family is set from a ROA check.
type FilterChannelMarker struct {
	Family    string
	Direction string
	Stated    bool // An unreadable legacy marker has Stated set but no family or direction.
}

func (m FilterChannelMarker) Fits(family, direction string) bool {
	if m.Stated {
		return m.Family == family && m.Direction == direction
	}
	return m.FitsFamily(family)
}

// FitsFamily reports whether a marker without a stated direction allows this family.
func (m FilterChannelMarker) FitsFamily(family string) bool {
	return m.Family == "" || m.Family == family
}

// FilterChannelMarkers fixes only the address family a filter's own ROA check
// implies. Direction belongs to the channel assignment, and a filter's legacy
// marker neither states nor blocks one.
func FilterChannelMarkers(parsed *birdcfg.ParsedConfig) map[string]FilterChannelMarker {
	return policyChannels(parsed, declareFilter, func(i *configIndex, ref blockRef) FilterChannelMarker {
		return FilterChannelMarker{Family: i.roaPolicyFamily(ref.node)}
	})
}

func FunctionChannels(parsed *birdcfg.ParsedConfig) map[string]FilterChannelMarker {
	return policyChannels(parsed, declareFunction, func(i *configIndex, ref blockRef) FilterChannelMarker {
		return i.policyChannel(ref)
	})
}

func policyChannels(parsed *birdcfg.ParsedConfig, kind declarationKind, classify func(*configIndex, blockRef) FilterChannelMarker) map[string]FilterChannelMarker {
	index, err := newConfigIndex(parsed)
	if err != nil {
		return nil
	}
	channels := make(map[string]FilterChannelMarker)
	for key, refs := range index.decls {
		if key.kind == kind && len(refs) == 1 {
			channels[key.name] = classify(index, refs[0])
		}
	}
	return channels
}

func (i *configIndex) policyChannel(ref blockRef) FilterChannelMarker {
	if marker := bodyChannelMarker(filterBodyText(ref.source(), ref.node)); marker.Stated {
		return marker
	}
	return FilterChannelMarker{Family: i.roaPolicyFamily(ref.node)}
}

func bodyChannelMarker(body string) FilterChannelMarker {
	if line := firstTextLine(body); line != "" {
		return parseFilterChannelMarker(line)
	}
	return FilterChannelMarker{}
}

func parseFilterChannelMarker(line string) FilterChannelMarker {
	rest, ok := strings.CutPrefix(line, filterChannelMarkerPrefix)
	if !ok {
		return FilterChannelMarker{}
	}
	words := strings.Fields(rest)
	if len(words) != 2 || !channelFamily(words[0]) || !filterDirection(words[1]) {
		return FilterChannelMarker{Stated: true}
	}
	return FilterChannelMarker{Family: words[0], Direction: words[1], Stated: true}
}

func filterChannelRefusal(marker FilterChannelMarker, family, direction string) string {
	switch {
	case marker.Fits(family, direction):
		return ""
	case !marker.Stated:
		return reasonFilterROAFamily
	case marker.Family == "" || marker.Direction == "":
		return reasonFilterMarker
	}
	return reasonFilterChannel
}

func filterROAFamilyRefusal(marker FilterChannelMarker, channelFamily string) string {
	if marker.FitsFamily(channelFamily) {
		return ""
	}
	return reasonFilterROAFamily
}

// channelFamily reports whether the word names a unicast channel birdy writes.
func channelFamily(family string) bool {
	return family == "ipv4" || family == "ipv6"
}

// filterDirection reports whether the word names one direction of a channel.
func filterDirection(direction string) bool {
	return direction == "import" || direction == "export"
}
