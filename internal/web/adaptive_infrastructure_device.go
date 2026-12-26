package web

import (
	"strconv"

	"github.com/valcryst/birdy-ng/internal/birdcfg"
	"github.com/valcryst/birdy-ng/internal/configmap"
)

// BIRD 3.3.4 kif_init_config.
const deviceScanSeconds = "60"

func deviceProtocolCards(parsed *birdcfg.ParsedConfig) []infrastructureCard {
	var cards []infrastructureCard
	for _, protocol := range configmap.DeviceProtocols(parsed) {
		cards = append(cards, deviceProtocolCard(parsed, protocol))
	}
	return cards
}

func deviceProtocolCard(parsed *birdcfg.ParsedConfig, protocol configmap.DeviceProtocol) infrastructureCard {
	b := newInfrastructureRows(protocol.InfrastructureProtocol)
	b.option("disabled", protocol.Setting("disabled"), "off")
	b.option("description", protocol.Setting("description"), "")
	b.option("vrf", protocol.Setting("vrf"), "")
	b.option("scan time", protocol.Setting("scan time"), deviceScanSeconds)
	var patterns []configmap.ModelValue
	for at, block := range protocol.Blocks {
		label := "interface " + strconv.Itoa(at+1)
		b.setting(label, block.Pattern, "")
		for _, address := range block.Preferred {
			b.setting(label+" preferred", address, "")
		}
		patterns = append(patterns, block.Pattern)
	}
	if len(protocol.Blocks) == 0 {
		b.setting("interface", configmap.ModelValue{}, allInterfaces)
	}
	b.flows = append(b.flows, infrastructureFlow{From: maskedFragment(b.interfaces(patterns))})
	return b.card(parsed, protocol.InfrastructureProtocol)
}
