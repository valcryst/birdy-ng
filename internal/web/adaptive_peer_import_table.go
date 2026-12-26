package web

import "github.com/valcryst/birdy-ng/internal/configmap"

type adaptiveChannelImportTableField struct {
	Family, Origin, Value string
}

func adaptiveChannelImportTableFields(peer configmap.BGPSession) []adaptiveChannelImportTableField {
	var fields []adaptiveChannelImportTableField
	for _, channel := range peer.Channels {
		if channel.Family != "ipv4" && channel.Family != "ipv6" {
			continue
		}
		value := peer.EffectiveImportTable(channel.Family)
		field := adaptiveChannelImportTableField{Family: channel.Family}
		field.Value, field.Origin = adaptiveReadOnlySwitchState(value)
		fields = append(fields, field)
	}
	return fields
}

func adaptiveReadOnlySwitchState(value configmap.ModelValue) (string, string) {
	switch {
	case value.Origin == configmap.OriginUnsupported:
		return "Unknown", value.Reason
	case value.Origin == 0:
		return "Off", "Not stated; BIRD's default is off."
	}
	state := "Off"
	if value.Value == "on" {
		state = "On"
	}
	switch {
	case value.InheritedFrom != "" && value.Reason != "":
		return state, "Comes from template " + value.InheritedFrom + ". " + value.Reason + "."
	case value.InheritedFrom != "":
		return state, "Comes from template " + value.InheritedFrom + "."
	case value.Origin == configmap.OriginIncluded:
		return state, adaptiveIncludedNote
	}
	return state, ""
}
