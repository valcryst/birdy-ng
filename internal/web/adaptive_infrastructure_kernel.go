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

func kernelProtocolCards(parsed *birdcfg.ParsedConfig) []infrastructureCard {
	var cards []infrastructureCard
	for _, protocol := range configmap.KernelProtocols(parsed) {
		cards = append(cards, kernelProtocolCard(parsed, protocol))
	}
	return cards
}

func kernelProtocolCard(parsed *birdcfg.ParsedConfig, protocol configmap.InfrastructureProtocol) infrastructureCard {
	b := newInfrastructureRows(protocol)
	for _, option := range kernelOptionDefaults {
		if option.key == "kernel table" {
			b.setting(option.key, protocol.Setting(option.key), option.fallback)
			continue
		}
		b.option(option.key, protocol.Setting(option.key), option.fallback)
	}
	for _, channel := range protocol.Channels {
		if !protocol.IsTemplate && protocol.Problem == "" && channel.Family != protocol.MainChannel {
			b.add(channel.Family+" channel", "ignored, BIRD runs only the "+protocol.MainChannel+" channel", sourceIgnored)
			continue
		}
		b.kernelChannel(channel)
		b.kernelFlows(protocol, channel)
	}
	if len(protocol.Channels) == 0 {
		b.setting("channel", configmap.ModelValue{}, "none")
	}
	return b.card(parsed, protocol)
}

func (b *infrastructureRows) kernelFlows(protocol configmap.InfrastructureProtocol, channel configmap.InfrastructureChannel) {
	birdTable := b.effective(channel.Setting("table"), defaultChannelTable(channel))
	linuxTable := "kernel table " + b.effective(protocol.Setting("kernel table"), "254 (main)")
	b.flow(birdTable, linuxTable, b.effective(channel.Setting("export"), "none"))
	// Without learn BIRD ignores foreign kernel routes, whatever import says.
	if learn := protocol.Setting("learn"); learn.Origin != 0 && switchedOn(learn) {
		b.flow(linuxTable, birdTable, b.effective(channel.Setting("import"), "all"))
	}
}

func (b *infrastructureRows) kernelChannel(channel configmap.InfrastructureChannel) {
	b.setting(channel.Family+" BIRD table", channel.Setting("table"), defaultChannelTable(channel))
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
