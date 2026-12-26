package web

import (
	"net/http"

	"github.com/valcryst/birdy-ng/internal/configmap"
)

type adaptiveChannelKeepFilteredField struct {
	Family, Input, Origin, Value, Base string
	Editable, ChannelOff               bool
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
			Family: channel.Family, Input: channel.Family + "_keep_filtered", Editable: canSave,
			ChannelOff: !adaptiveChannelPresent(peer.Channels, channel.Family, draft),
		}
		if value.InheritedFrom != "" {
			field.Base = value.Value
		} else {
			field.Value = value.Value
		}
		table := peer.EffectiveImportTable(channel.Family)
		reason, _ := peer.KeepFilteredProblem(channel.Family)
		switch {
		case table.Value == "on":
			field.Value, field.Editable = "on", false
			field.Origin = "The import table is on, so BIRD always keeps filtered routes."
		case reason != "":
			field.Editable, field.Origin = false, reason
		case draft.SetImportKeepFiltered != nil:
			field.Value, field.Origin = adaptiveOnOffText(*draft.SetImportKeepFiltered), adaptiveStagedNote
		case draft.RemoveKeepFiltered:
			field.Value, field.Origin = "", adaptiveStagedNote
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
		remove := clearsOption(r, field.Input, field.Value)
		if !remove && ((value != "on" && value != "off") || value == field.Value) {
			continue
		}
		var draft *configmap.ChannelDraft
		changes, draft = channelDraftFor(changes, field.Family)
		draft.RemoveKeepFiltered = remove
		if !remove {
			on := value == "on"
			draft.SetImportKeepFiltered = &on
		}
	}
	return changes
}
