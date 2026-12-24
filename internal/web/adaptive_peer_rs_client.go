package web

import "github.com/valcryst/birdy-ng/internal/configmap"

type adaptivePeerRSClientField struct {
	Origin, Where, Value string
}

func adaptivePeerRSClientFieldOf(peer configmap.BGPSession) adaptivePeerRSClientField {
	value := peer.EffectiveRSClient()
	var field adaptivePeerRSClientField
	field.Value, field.Origin = adaptiveReadOnlySwitchState(value)
	if value.Origin != 0 {
		field.Where = value.Span.String()
	}
	return field
}
