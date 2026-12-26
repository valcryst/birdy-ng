package web

import (
	"net/http"
	"slices"

	"github.com/valcryst/birdy-ng/internal/birdcfg"
	"github.com/valcryst/birdy-ng/internal/configmap"
)

type adaptiveChannelToggle struct {
	Family    string
	Present   bool
	Inherited string
	Locked    bool
	// Own is what remains without the template: the block declares the channel, or the
	// pending draft does.
	Own bool
}

func adaptiveChannelToggles(peer configmap.BGPSession, templates []configmap.BGPSession, staged configmap.PeerDraft) []adaptiveChannelToggle {
	var inherited []configmap.Channel
	if at := slices.IndexFunc(templates, func(t configmap.BGPSession) bool { return t.Name == peer.Template }); at >= 0 {
		inherited = templates[at].Channels
	}
	var rows []adaptiveChannelToggle
	for _, family := range adaptiveNewPeerFamilies {
		isFamily := func(channel configmap.Channel) bool { return channel.Family == family }
		row := adaptiveChannelToggle{Family: family, Present: slices.ContainsFunc(peer.Channels, isFamily), Locked: peer.InheritanceProblem != ""}
		if at := slices.IndexFunc(peer.Channels, isFamily); at >= 0 {
			row.Own = !slices.ContainsFunc(inherited, isFamily) || spanWithin(peer.Channels[at].Span, peer.Span)
		}
		if slices.ContainsFunc(inherited, isFamily) {
			row.Inherited = peer.Template
		} else if present := stagedChannelDraft(staged.Channels, family).Present; present != nil {
			row.Present, row.Own = *present, *present
		}
		rows = append(rows, row)
	}
	return rows
}

func spanWithin(inner, outer birdcfg.Span) bool {
	return inner.File == outer.File && inner.Start.Offset >= outer.Start.Offset && inner.End.Offset <= outer.End.Offset
}

// followTemplateChannels gives each channel the state it has under the template the form
// chose, so the same save judges it by that template.
func (v *adaptivePeerFormView) followTemplateChannels(channels []string) {
	for at := range v.ChannelToggles {
		toggle := &v.ChannelToggles[at]
		toggle.Inherited, toggle.Present = "", toggle.Own
		if slices.Contains(channels, toggle.Family) {
			toggle.Inherited, toggle.Present = v.Template, true
		}
	}
}

func adaptiveChannelFormActive(r *http.Request, rows []adaptiveChannelToggle, family string) bool {
	for _, row := range rows {
		if row.Family != family {
			continue
		}
		if !row.Locked && row.Inherited == "" {
			switch r.PostFormValue("channel_" + family) {
			case "on":
				return true
			case "off":
				return false
			}
		}
		return row.Present
	}
	return false
}

func adaptivePeerFormChannels(peer configmap.BGPSession) []configmap.Channel {
	channels := append([]configmap.Channel(nil), peer.Channels...)
	for _, family := range adaptiveNewPeerFamilies {
		if !slices.ContainsFunc(channels, func(channel configmap.Channel) bool { return channel.Family == family }) {
			channels = append(channels, configmap.Channel{Family: family})
		}
	}
	return channels
}

func adaptiveChannelToggleChanges(r *http.Request, rows []adaptiveChannelToggle, changes []configmap.ChannelDraft) []configmap.ChannelDraft {
	for _, row := range rows {
		value := r.PostFormValue("channel_" + row.Family)
		if row.Locked || row.Inherited != "" || (value != "on" && value != "off") || (value == "on") == row.Present {
			continue
		}
		present := value == "on"
		var draft *configmap.ChannelDraft
		changes, draft = channelDraftFor(changes, row.Family)
		draft.Present = &present
	}
	return changes
}
