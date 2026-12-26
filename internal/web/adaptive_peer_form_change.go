package web

import (
	"fmt"
	"net/http"
	"strings"

	"github.com/valcryst/birdy-ng/internal/birdcfg"
	"github.com/valcryst/birdy-ng/internal/configmap"
)

func adaptivePeerFormChangesNothing(change configmap.PeerDraft) bool {
	return change.RawBody == nil && change.SetName == nil && change.SetTemplate == nil && change.Neighbor == nil &&
		change.RemoteAS == nil && change.SourceAddress == nil && change.Multihop == nil &&
		adaptivePeerSwitchesUnchanged(change) && adaptivePeerSessionUnchanged(change) &&
		change.Password == nil && len(change.Channels) == 0
}

func adaptivePeerSessionUnchanged(change configmap.PeerDraft) bool {
	return change.Role == nil && change.RequireRoles == nil && change.EnforceFirstAS == nil &&
		change.GracefulRestart == nil && change.DeterministicMED == nil && change.HoldTime == nil && change.KeepaliveTime == nil
}

func adaptivePeerChangeFromForm(r *http.Request, v *adaptivePeerFormView) (configmap.PeerDraft, bool) {
	shown := v.Raw
	var posted string
	v.Raw, posted = adaptivePeerRawBodyPosted(r)
	if v.Raw.Source() {
		return adaptivePeerRawBodyChange(v, posted, shown)
	}
	change := configmap.PeerDraft{Name: v.Name, Kind: configmap.ChangeUpdate}
	return change, adaptivePeerHeadValues(r, v, &change) &&
		adaptivePeerTransportValues(r, v, &change) &&
		adaptivePeerSessionChanges(r, v, &change) &&
		adaptivePeerChannelValues(r, v, &change)
}

func adaptivePeerHeadValues(r *http.Request, v *adaptivePeerFormView, change *configmap.PeerDraft) bool {
	if r.PostForm.Has("name") {
		name := strings.TrimSpace(r.PostFormValue("name"))
		switch {
		case name == "":
			v.Errs["name"] = "A peer needs a name."
		case name != v.SetName:
			if _, declared := v.chains.reader.catalog.prefixSet(name); declared {
				v.Errs["name"] = "A prefix set already uses this name."
			}
			change.SetName = &name
			v.SetName = name
		}
		if v.Errs["name"] != "" {
			return false
		}
	}
	if r.PostForm.Has("template") {
		name := r.PostFormValue("template")
		if name != v.Template {
			change.SetTemplate = &name
			v.Template = name
		}
	}
	return true
}

func adaptivePeerTransportValues(r *http.Request, v *adaptivePeerFormView, change *configmap.PeerDraft) bool {
	if v.NeighborEditable {
		neighbor := strings.TrimSpace(r.FormValue("neighbor"))
		switch {
		case neighbor == "":
			v.Errs["neighbor"] = "A neighbor address is required."
		case !isAddress(neighbor):
			v.Errs["neighbor"] = "A neighbor must be a single IPv4 or IPv6 address."
		case neighbor != v.Neighbor:
			change.Neighbor = &neighbor
		}
		if v.Errs["neighbor"] != "" {
			return false
		}
	}
	if v.RemoteASEditable {
		remoteAS, problem := adaptiveRemoteASDraft(v.RemoteAS, r.FormValue("remoteAS"))
		if problem != "" {
			v.Errs["remoteAS"] = problem
			return false
		}
		change.RemoteAS = remoteAS
	}
	if v.SourceAddressEditable {
		address, problem := adaptiveSourceAddressDraft(v.SourceAddress, r.FormValue("sourceAddress"))
		if problem != "" {
			v.Errs["sourceAddress"] = problem
			return false
		}
		change.SourceAddress = address
	}
	if v.MultihopEditable {
		multihop, problem := adaptiveMultihopDraft(v.Multihop, r.FormValue("multihop"))
		if problem != "" {
			v.Errs["multihop"] = problem
			return false
		}
		change.Multihop = multihop
	}
	if password := r.FormValue("password"); password != "" {
		change.Password = &password
	}
	return true
}

func adaptivePeerChannelValues(r *http.Request, v *adaptivePeerFormView, change *configmap.PeerDraft) bool {
	switched, switchesValid := adaptiveSwitchValues(r, v.Errs)
	if !switchesValid {
		return false
	}
	adaptivePeerSwitchChanges(switched, v.Switches, change)
	channels, valid := adaptiveChannelFilterChanges(r, v)
	if !valid {
		return false
	}
	if channels, valid = adaptiveChannelLimitChanges(r, v, channels); !valid {
		return false
	}
	if channels, valid = adaptiveNextHopSelfChanges(r, v, channels); !valid {
		return false
	}
	channels = adaptiveKeepFilteredChanges(r, v, channels)
	change.Channels = adaptiveChannelToggleChanges(r, v.ChannelToggles, channels)
	return true
}

func adaptivePeerRawBodyChange(v *adaptivePeerFormView, posted string, shown peerRawBody) (configmap.PeerDraft, bool) {
	change := configmap.PeerDraft{Name: v.Name, Kind: configmap.ChangeUpdate}
	block, err := readPostedBlock(configmap.PeerBlock, posted, "")
	if err != nil {
		v.Errs["block"] = err.Error()
		return change, false
	}
	posted = strings.Trim(block.Body, "\r\n")
	if posted == shown.Body && block.Head == shown.Head {
		return change, true
	}
	if block.Head != shown.Head {
		change.Head, change.SetName, change.SetTemplate = &block.Head, &block.Name, &block.Template
	}
	if shown.pendingBody != nil {
		// These credentials have not reached disk yet, so the updater cannot restore their masks.
		body, err := birdcfg.RestoreConfigSecretMasks(*shown.pendingBody, posted)
		if err != nil {
			v.Errs["block"] = err.Error()
			return change, false
		}
		posted = body
	}
	change.RawBody = &posted
	return change, true
}

// A raw block can carry secrets, so its audit entry never includes the body.
func adaptivePeerSaveAudit(revision int64, change configmap.PeerDraft) string {
	message := fmt.Sprintf("saved pending config draft revision %d: peer %s", revision, change.Name)
	if change.Kind == configmap.ChangeDelete {
		return message + " removed"
	}
	if change.SetName != nil && *change.SetName != change.Name {
		message += " renamed to " + *change.SetName
	}
	if change.Neighbor != nil {
		message += " neighbor " + *change.Neighbor
	}
	if change.RemoteAS != nil {
		message += fmt.Sprintf(" remote as %d", *change.RemoteAS)
	}
	if change.SourceAddress != nil {
		message += " source address " + *change.SourceAddress
	}
	if change.Multihop != nil {
		message += fmt.Sprintf(" multihop %d", *change.Multihop)
	}
	if change.SetTemplate != nil {
		if *change.SetTemplate == "" {
			message += " template removed"
		} else {
			message += " template " + *change.SetTemplate
		}
	}
	if change.RawBody != nil {
		message += " block as typed"
	}
	message += adaptiveSwitchAudit(change)
	message += adaptivePeerSessionAudit(change)
	message += adaptiveChannelAudit(change.Channels)
	if change.CloneSource != nil {
		message += " cloned from " + *change.CloneSource
	}
	return message
}
