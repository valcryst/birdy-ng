package web

import (
	"github.com/valcryst/birdy-ng/internal/birdcfg"
	"github.com/valcryst/birdy-ng/internal/configmap"
)

// BIRD 3.3.4 DEF_PREF_INHERITED.
const kernelChannelPreference = "10"

// Defaults from krt_init_config and the Linux krt_sys_init_config.
var kernelOptionDefaults = []struct{ key, fallback string }{
	{"disabled", "off"}, {"description", ""}, {"vrf", ""},
	{"kernel table", "254 (main)"}, {"metric", "32"}, {"scan time", "60"},
	{"learn", "off"}, {"persist", "off"}, {"graceful restart", "off"}, {"merge paths", "off"},
	{"netlink rx buffer", ""}, {"router id", ""}, {"hostname", ""}, {"restart time", ""},
	{"thread group", ""}, {"debug", ""}, {"mrtdump", ""},
}

var kernelChannelDefaults = []struct{ key, fallback string }{
	{"import", "all"}, {"export", "none"}, {"export prefilter", ""}, {"preference", kernelChannelPreference},
	{"import limit", ""}, {"export limit", ""}, {"receive limit", ""},
	{"import keep filtered", ""}, {"rpki reload", "on"}, {"debug", ""},
}

// BIRD 3.3.4 mpls_channel_start and mpls_channel_postconfig.
var mplsChannelDefaults = []struct{ key, fallback string }{
	{"domain", "default domain"}, {"label range", "dynamic"}, {"label policy", "prefix"},
}

// kernelProtocolCards shows the kernel protocols as the files on disk state
// them, with the statement each value comes from.
func (s *Server) kernelProtocolCards(parsed *birdcfg.ParsedConfig) []infrastructureCard {
	var cards []infrastructureCard
	for _, protocol := range configmap.KernelProtocols(parsed) {
		cards = append(cards, s.kernelProtocolCard(protocol))
	}
	return cards
}

func (s *Server) kernelProtocolCard(protocol configmap.InfrastructureProtocol) infrastructureCard {
	b := s.infrastructureRows(protocol)
	for _, option := range kernelOptionDefaults {
		b.setting(option.key, protocol.Setting(option.key), option.fallback)
	}
	for _, channel := range protocol.Channels {
		if !protocol.IsTemplate && protocol.Problem == "" && channel.Family != protocol.MainChannel {
			b.add(channel.Family+" channel", "ignored, BIRD runs only the "+protocol.MainChannel+" channel", b.location(channel.Span))
			continue
		}
		b.kernelChannel(channel)
	}
	if len(protocol.Channels) == 0 {
		b.setting("channel", configmap.ModelValue{}, "none")
	}
	return b.card(protocol)
}

func (b *infrastructureRows) kernelChannel(channel configmap.InfrastructureChannel) {
	b.add(channel.Family+" channel", "", b.location(channel.Span))
	table := channel.DefaultTable
	switch channel.Family {
	case "ipv4":
		table = "master4"
	case "ipv6":
		table = "master6"
	}
	b.setting(channel.Family+" BIRD table", channel.Setting("table"), table)
	for _, option := range kernelChannelDefaults {
		b.setting(channel.Family+" "+option.key, channel.Setting(option.key), option.fallback)
	}
	if channel.Family != "mpls" {
		return
	}
	for _, option := range mplsChannelDefaults {
		b.setting(channel.Family+" "+option.key, channel.Setting(option.key), option.fallback)
	}
}
