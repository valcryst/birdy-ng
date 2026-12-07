package web

import (
	"net/http"
	"slices"

	"github.com/valcryst/birdy-ng/internal/configmap"
)

// nextHopSelfChoices is every value birdy writes for the option.
const (
	nextHopSelfOn  = "on"
	nextHopSelfOff = "off"
)

var nextHopSelfChoices = []string{nextHopSelfOn, nextHopSelfOff, "ibgp", "ebgp"}

type adaptiveChannelNextHopSelfField struct {
	Family     string
	Input      string
	Value      string
	Origin     string
	Where      string
	Editable   bool
	ChannelOff bool

	// Removable and Removed work as on adaptiveChannelFilterField.
	Removable   bool
	RemoveInput string
	Removed     bool
}

// The switch stays read-only when a rewrite could not say which statement it replaces.
func adaptiveChannelNextHopSelfFields(peer configmap.BGPSession, staged []configmap.ChannelDraft, canSave bool) []adaptiveChannelNextHopSelfField {
	var fields []adaptiveChannelNextHopSelfField
	for _, channel := range adaptivePeerFormChannels(peer) {
		if channel.Family != "ipv4" && channel.Family != "ipv6" {
			continue
		}
		draft := stagedChannelDraft(staged, channel.Family)
		field := adaptiveChannelNextHopSelfField{
			Family: channel.Family, Input: adaptiveNewPeerNextHopSelfInput(channel.Family),
			Value:       channel.NextHop.Value,
			ChannelOff:  !adaptiveChannelPresent(peer.Channels, channel.Family, draft),
			RemoveInput: adaptiveNewPeerNextHopSelfInput(channel.Family) + "_remove",
			Removed:     draft.RemoveNextHopSelf,
		}
		if channel.NextHop.Origin != 0 {
			field.Where = channel.NextHop.Span.String()
		}
		if channel.NextHop.InheritedFrom != "" {
			field.Origin = "Comes from template " + channel.NextHop.InheritedFrom + "."
		}
		if reason, _ := peer.NextHopSelfProblem(channel.Family); reason != "" {
			field.Origin = "The next hop self statement stays read-only: " + reason
			fields = append(fields, field)
			continue
		}
		field.Editable = canSave
		switch {
		case field.Removed:
			field.Origin = "The pending draft removes the statement; the template's switch or BIRD's default, off, then applies."
		case draft.NextHopSelf != nil:
			field.Value, field.Origin = *draft.NextHopSelf, "Pending change."
		}
		field.Removable = field.Editable && channel.NextHop.Origin == configmap.OriginLocal
		fields = append(fields, field)
	}
	return fields
}

// A disabled input posts nothing and is skipped here as well, so a hand-built request
// cannot rewrite a statement the page showed as read-only.
func adaptiveNextHopSelfChanges(r *http.Request, v *adaptivePeerFormView, changes []configmap.ChannelDraft) ([]configmap.ChannelDraft, bool) {
	valid := true
	for _, field := range v.ChannelNextHopSelf {
		if !field.Editable || !adaptiveChannelFormActive(r, v.ChannelToggles, field.Family) {
			continue
		}
		posted := r.PostFormValue(field.Input)
		if posted != "" && !slices.Contains(nextHopSelfChoices, posted) {
			v.Errs[field.Input] = "Choose on, off, ibgp or ebgp."
			valid = false
			continue
		}
		set := posted != "" && posted != field.Value
		remove := field.Removable && r.FormValue(field.RemoveInput) != ""
		switch {
		case remove && set:
			v.Errs[field.Input] = removeOverrideConflict
			valid = false
			continue
		case !remove && !set:
			continue
		}
		var draft *configmap.ChannelDraft
		changes, draft = channelDraftFor(changes, field.Family)
		value := posted
		draft.NextHopSelf = nil
		if set {
			draft.NextHopSelf = &value
		}
		draft.RemoveNextHopSelf = remove
	}
	return changes, valid
}
