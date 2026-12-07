package web

import (
	"github.com/valcryst/birdy-ng/internal/configmap"
)

// adaptiveChannelOptions is everything one channel block states, read-only. The
// edit fields above cover only the options birdy can write.
type adaptiveChannelOptions struct {
	Family      string
	Where       string
	Fields      []adaptiveField
	Unsupported []adaptiveConstruct
}

// adaptiveChannelOptionsOf keeps an option birdy does not model in Unsupported as
// written, so the page never shows a value it cannot stand behind.
func adaptiveChannelOptionsOf(peer configmap.BGPSession) []adaptiveChannelOptions {
	out := make([]adaptiveChannelOptions, 0, len(peer.Channels))
	for _, channel := range peer.Channels {
		options := adaptiveChannelOptions{
			Family:      channel.Family,
			Where:       channel.Span.String(),
			Unsupported: adaptiveConstructsOf(channel.Unsupported),
		}
		for _, option := range []struct {
			label string
			value configmap.ModelValue
		}{
			{"Table", channel.Table},
			{"Import", adaptiveFilterValue(channel.Import)},
			{"Export", adaptiveFilterValue(channel.Export)},
			{"Keep filtered routes", channel.ImportKeepFiltered},
			{"Next hop", channel.NextHop},
		} {
			if option.value.Origin == 0 {
				continue
			}
			options.Fields = append(options.Fields, adaptiveFieldOf(option.label, option.value))
		}
		options.Fields = append(options.Fields, adaptiveChannelLimitFieldsOf(channel)...)
		out = append(out, options)
	}
	return out
}

// adaptiveChannelLimitFieldsOf shows the action BIRD applies, which a number alone does
// not tell.
func adaptiveChannelLimitFieldsOf(channel configmap.Channel) []adaptiveField {
	var fields []adaptiveField
	for _, direction := range adaptiveLimitDirections {
		limit := channel.LimitFor(direction)
		if limit.Value.Origin == 0 {
			continue
		}
		field := adaptiveFieldOf(limitLabel(direction), limit.Value)
		if limit.Value.Origin != configmap.OriginUnsupported {
			field.Reason = adaptiveLimitHitText(limit)
		}
		fields = append(fields, field)
	}
	return fields
}

func limitLabel(direction string) string {
	switch direction {
	case "import":
		return "Import limit"
	case "receive":
		return "Receive limit"
	case "export":
		return "Export limit"
	}
	return "Limit"
}

// adaptiveFilterValue shows a named or all/none filter as a value. A hand-written
// inline filter is left to the Unsupported list, which carries its text; a chain birdy
// wrote has no such entry, so the card names it here and the form shows its rows.
func adaptiveFilterValue(filter configmap.ChannelFilter) configmap.ModelValue {
	if filter.Mode == configmap.FilterUnset || (filter.Mode == configmap.FilterInline && filter.Origin == configmap.OriginUnsupported) {
		return configmap.ModelValue{}
	}
	if filter.Mode == configmap.FilterInline {
		return configmap.ModelValue{Value: "inline chain", Origin: filter.Origin, Span: filter.Span, InheritedFrom: filter.InheritedFrom}
	}
	return configmap.ModelValue{
		Value:         configmap.ChannelFilterRef{Mode: filter.Mode, Name: filter.Name}.CanonicalText(),
		Origin:        filter.Origin,
		Span:          filter.Span,
		InheritedFrom: filter.InheritedFrom,
	}
}
