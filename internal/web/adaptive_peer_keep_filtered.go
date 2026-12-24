package web

import (
	"net/http"

	"github.com/valcryst/birdy-ng/internal/configmap"
)

type adaptiveChannelKeepFilteredField struct {
	Family, Input, Origin, Where, Value string
	On, Editable, ChannelOff            bool
}

func adaptiveChannelKeepFilteredFields(peer configmap.BGPSession, staged []configmap.ChannelDraft, canSave bool) []adaptiveChannelKeepFilteredField {
	var fields []adaptiveChannelKeepFilteredField
	for _, channel := range adaptivePeerFormChannels(peer) {
		if channel.Family != "ipv4" && channel.Family != "ipv6" {
			continue
		}
		value := channel.ImportKeepFiltered
		draft := stagedChannelDraft(staged, channel.Family)
		field := adaptiveChannelKeepFilteredField{
			Family: channel.Family, Input: channel.Family + "_keep_filtered", Value: value.Value,
			On: value.Value == "on", Editable: canSave,
			ChannelOff: !adaptiveChannelPresent(peer.Channels, channel.Family, draft),
		}
		if value.Origin != 0 {
			field.Where = value.Span.String()
		}
		if value.InheritedFrom != "" {
			field.Origin = "Comes from template " + value.InheritedFrom + "."
		}
		table := peer.EffectiveImportTable(channel.Family)
		reason, _ := peer.KeepFilteredProblem(channel.Family)
		switch {
		case table.Value == "on":
			field.Value, field.On, field.Editable = "On", true, false
			field.Origin = "The import table is on, so BIRD always keeps filtered routes."
		case reason != "":
			field.Editable, field.Origin = false, reason
		case draft.SetImportKeepFiltered != nil:
			field.On, field.Origin = *draft.SetImportKeepFiltered, "Pending change."
		}
		fields = append(fields, field)
	}
	return fields
}

func adaptiveKeepFilteredChanges(r *http.Request, v *adaptivePeerFormView, changes []configmap.ChannelDraft) []configmap.ChannelDraft {
	for _, field := range v.ChannelKeepFiltered {
		if !field.Editable || !adaptiveChannelFormActive(r, v.ChannelToggles, field.Family) {
			continue
		}
		value := r.PostFormValue(field.Input)
		on := value == "on"
		if (value != "on" && value != "off") || on == field.On {
			continue
		}
		var draft *configmap.ChannelDraft
		changes, draft = channelDraftFor(changes, field.Family)
		draft.SetImportKeepFiltered = &on
	}
	return changes
}
