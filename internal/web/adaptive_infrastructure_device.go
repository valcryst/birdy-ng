package web

import (
	"strconv"

	"github.com/valcryst/birdy-ng/internal/birdcfg"
	"github.com/valcryst/birdy-ng/internal/configmap"
)

// BIRD 3.3.4 kif_init_config.
const deviceScanSeconds = "60"

// deviceProtocolCards shows the device protocols as the files on disk state
// them, with the statement each value comes from.
func (s *Server) deviceProtocolCards(parsed *birdcfg.ParsedConfig) []infrastructureCard {
	var cards []infrastructureCard
	for _, protocol := range configmap.DeviceProtocols(parsed) {
		cards = append(cards, s.deviceProtocolCard(protocol))
	}
	return cards
}

func (s *Server) deviceProtocolCard(protocol configmap.DeviceProtocol) infrastructureCard {
	b := s.infrastructureRows(protocol.InfrastructureProtocol)
	b.setting("disabled", protocol.Setting("disabled"), "off")
	b.setting("description", protocol.Setting("description"), "")
	b.setting("vrf", protocol.Setting("vrf"), "")
	b.setting("scan time", protocol.Setting("scan time"), deviceScanSeconds)
	for at, block := range protocol.Blocks {
		label := "interface " + strconv.Itoa(at+1)
		b.setting(label, block.Pattern, "")
		for _, address := range block.Preferred {
			b.setting(label+" preferred", address, "")
		}
	}
	if len(protocol.Blocks) == 0 {
		b.setting("interface", configmap.ModelValue{}, "all interfaces")
	}
	return b.card(protocol.InfrastructureProtocol)
}
