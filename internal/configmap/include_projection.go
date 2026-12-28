package configmap

import (
	"slices"

	"github.com/valcryst/birdy-ng/internal/birdcfg"
)

// Session duplicates stay unknown rather than exposing a value that may have been overridden.
func projectSessionBody(src string, nodes []*birdcfg.Node, session *BGPSession) {
	for _, node := range nodes {
		projectSessionOption(src, node, session)
	}
	for _, node := range nodes {
		for _, file := range node.Include {
			var stated BGPSession
			projectSessionBody(file.Source.Text, file.Nodes, &stated)
			overlayIncludedSession(session, &stated, node.Span)
		}
	}
}

func projectChannelBody(src string, nodes []*birdcfg.Node, channel *Channel) {
	for _, node := range nodes {
		channel.notePolicy(src, node)
		if node.Kind != birdcfg.NodeInclude {
			projectChannelOption(src, node, channel)
		}
	}
	for _, node := range nodes {
		for _, file := range node.Include {
			stated := Channel{Family: channel.Family}
			projectChannelBody(file.Source.Text, file.Nodes, &stated)
			overlayIncludedChannel(channel, &stated, node.Span)
		}
	}
}

// includeWins reports whether BIRD reads the include after the statement held
// at span. A value from an earlier fragment lies in another file. An unreadable
// value without a position is kept, since its order is unknown.
func includeWins(origin ValueOrigin, span, include birdcfg.Span) bool {
	if origin == 0 {
		return true
	}
	if span.File == "" {
		return false
	}
	return span.File != include.File || span.Start.Offset < include.Start.Offset
}

func overlayIncludedValue(dst *ModelValue, stated ModelValue, include birdcfg.Span) bool {
	if stated.Origin == 0 || !includeWins(dst.Origin, dst.Span, include) {
		return false
	}
	if stated.Origin == OriginLocal {
		stated.Origin = OriginIncluded
	}
	*dst = stated
	return true
}

func (s *BGPSession) modelValues() []*ModelValue {
	return []*ModelValue{
		&s.Neighbor, &s.RemoteAS, &s.SourceAddress, &s.Interface, &s.Description, &s.Disabled,
		&s.Multihop, &s.Passive, &s.Password, &s.Role, &s.RequireRoles, &s.EnforceFirstAS,
		&s.GracefulRestart, &s.DeterministicMED, &s.HoldTime, &s.KeepaliveTime, &s.BFD, &s.GTSM, &s.RRClient, &s.RSClient,
		&s.Onlink, &s.CheckLink, &s.StrictBind, &s.FreeBind, &s.ConnectRetryTime, &s.RRClusterID, &s.AllowLocalAS,
	}
}

func overlayIncludedSession(session, stated *BGPSession, include birdcfg.Span) {
	values := stated.modelValues()
	for at, value := range session.modelValues() {
		overlaySessionValue(value, *values[at])
	}
	overlayIncludedLocalAS(session, stated)
	for _, channel := range stated.Channels {
		if slices.ContainsFunc(session.Channels, func(own Channel) bool { return own.Family == channel.Family }) {
			session.Unsupported = append(session.Unsupported, UnsupportedConstruct{
				Kind: UnsupportedStatement, Keyword: channel.Family, Text: channel.Family,
				Reason: reasonDuplicateOption, Origin: OriginIncluded, Span: channel.Span,
			})
			continue
		}
		included := Channel{Family: channel.Family, Span: channel.Span, ImportPolicy: channel.ImportPolicy, ExportPolicy: channel.ExportPolicy}
		overlayIncludedChannel(&included, &channel, include)
		session.Channels = append(session.Channels, included)
	}
	session.Unsupported = append(session.Unsupported, includedConstructs(stated.Unsupported)...)
}

// The model keeps one local AS and flags the repetition, as within one block.
func overlayIncludedLocalAS(session, stated *BGPSession) {
	switch {
	case stated.LocalAS.Origin == 0:
	case session.LocalAS.Origin == 0:
		overlaySessionValue(&session.LocalAS, stated.LocalAS)
		session.localASRepeated = stated.localASRepeated
	default:
		session.localASRepeated = true
	}
}

func overlaySessionValue(dst *ModelValue, stated ModelValue) {
	switch {
	case stated.Origin == 0:
		return
	case dst.Origin != 0:
		*dst = ModelValue{Origin: OriginUnsupported, Reason: reasonDuplicateOption, Span: stated.Span}
		return
	case stated.Origin == OriginLocal:
		stated.Origin = OriginIncluded
	}
	*dst = stated
}

func overlayIncludedChannel(channel, stated *Channel, include birdcfg.Span) {
	overlayIncludedFilter(&channel.Import, stated.Import, stated.ImportPolicy, include)
	overlayIncludedFilter(&channel.Export, stated.Export, stated.ExportPolicy, include)
	overlayIncludedValue(&channel.Table, stated.Table, include)
	overlayIncludedValue(&channel.NextHop, stated.NextHop, include)
	overlayIncludedValue(&channel.ImportKeepFiltered, stated.ImportKeepFiltered, include)
	overlayIncludedValue(&channel.ImportTable, stated.ImportTable, include)
	for _, direction := range limitDirections {
		limit, source := channel.limitRef(direction), stated.LimitFor(direction)
		if overlayIncludedValue(&limit.Value, source.Value, include) {
			limit.Action = ModelValue{}
			overlayIncludedValue(&limit.Action, source.Action, include)
		}
	}
	channel.Unsupported = append(channel.Unsupported, includedConstructs(stated.Unsupported)...)
}

func overlayIncludedFilter(dst *ChannelFilter, stated ChannelFilter, policy PolicyBlock, include birdcfg.Span) {
	if dst.Mode != FilterUnset && !includeWins(dst.Origin, dst.Span, include) {
		return
	}
	if stated.Mode == FilterUnset {
		// Showing the overridden filter would name one BIRD no longer applies.
		if policy.Issue == PolicyIssueUnmodeled {
			*dst = ChannelFilter{}
		}
		return
	}
	if stated.Origin == OriginLocal {
		stated.Origin = OriginIncluded
	}
	*dst = stated
}

func includedConstructs(constructs []UnsupportedConstruct) []UnsupportedConstruct {
	for at := range constructs {
		if constructs[at].Origin == OriginLocal {
			constructs[at].Origin = OriginIncluded
		}
	}
	return constructs
}
