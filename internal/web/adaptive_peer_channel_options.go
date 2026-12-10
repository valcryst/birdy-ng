package web

import (
	"slices"

	"github.com/valcryst/birdy-ng/internal/configmap"
)

type adaptiveChannelOptions struct {
	Family      string
	Where       string
	Fields      []adaptiveField
	Unsupported []adaptiveConstruct
}

// Keep the sidebar for statements the form cannot represent, not for read-only pages.
func adaptiveChannelOptionsOf(peer configmap.BGPSession, chains peerChainPage) []adaptiveChannelOptions {
	out := make([]adaptiveChannelOptions, 0, len(peer.Channels))
	for _, channel := range peer.Channels {
		options := adaptiveChannelOptions{
			Family:      channel.Family,
			Where:       channel.Span.String(),
			Unsupported: adaptiveConstructsOf(channel.Unsupported),
		}
		if !slices.Contains(adaptiveNewPeerFamilies, channel.Family) {
			options.Fields = append(options.Fields, adaptiveField{Label: "Channel not available in Form fields"})
		}
		for _, option := range []struct {
			label string
			value configmap.ModelValue
		}{
			{"Table", channel.Table},
			{"Import", chains.unreadableChannelChain(channel, "import", channel.Import)},
			{"Export", chains.unreadableChannelChain(channel, "export", channel.Export)},
			{"Keep filtered routes", channel.ImportKeepFiltered},
			{"Next hop", channel.NextHop},
		} {
			if option.value.Origin != configmap.OriginUnsupported {
				continue
			}
			options.Fields = append(options.Fields, adaptiveFieldOf(option.label, option.value))
		}
		options.Fields = append(options.Fields, adaptiveChannelLimitFieldsOf(channel)...)
		if len(options.Fields)+len(options.Unsupported) > 0 {
			out = append(out, options)
		}
	}
	return out
}

func adaptiveChannelLimitFieldsOf(channel configmap.Channel) []adaptiveField {
	var fields []adaptiveField
	for _, direction := range adaptiveLimitDirections {
		limit := channel.LimitFor(direction)
		if limit.Value.Origin == configmap.OriginUnsupported {
			fields = append(fields, adaptiveFieldOf(limitLabel(direction), limit.Value))
		}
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

func (p peerChainPage) unreadableChannelChain(channel configmap.Channel, direction string, filter configmap.ChannelFilter) configmap.ModelValue {
	if filter.Mode != configmap.FilterInline || filter.Origin != configmap.OriginLocal || channel.PolicyBlockFor(direction).Issue != configmap.PolicyIssueNone {
		return configmap.ModelValue{}
	}
	body, ok := chainBodyAt(p.parsed, filter.Span)
	if ok {
		if _, recognized := p.reader.chainSpec(body, channel.Family, direction); recognized {
			return configmap.ModelValue{}
		}
	}
	return configmap.ModelValue{Value: "inline chain", Origin: configmap.OriginUnsupported, Span: filter.Span, Reason: peerChainReadOnly}
}
