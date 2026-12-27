package web

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"time"

	"github.com/valcryst/birdy-ng/internal/birdc"
	"github.com/valcryst/birdy-ng/internal/configmap"
	"github.com/valcryst/birdy-ng/internal/store"
)

type SessionDetailView struct {
	Active            string               `json:"-"`
	ReadOnly          bool                 `json:"readOnly"`
	Tab               string               `json:"-"`
	Name              string               `json:"name"`
	Detail            birdc.ProtocolDetail `json:"detail"`
	Err               string               `json:"err,omitempty"`
	Configured        bool                 `json:"configured"`
	Adaptive          bool                 `json:"-"`
	ConfigUnavailable bool                 `json:"-"`
	FilterLinks       map[string]string    `json:"-"`
	// FilterOrigins names the template behind a channel's filter, by policy input.
	FilterOrigins map[string]string `json:"-"`

	// Imported/Exported are the recent route-count history for this session, drawn
	// as sparklines. Empty until the poller has recorded at least two samples. Each
	// point keeps its timestamp: hovering the chart names the count and the moment.
	Imported Series `json:"imported,omitempty"`
	Exported Series `json:"exported,omitempty"`

	// Set only on a central Birdy showing another instance's session; never
	// part of the JSON, so what a token holder reads is unchanged.
	InstanceRemote bool   `json:"-"`
	InstanceName   string `json:"-"`
}

// HasHistory reports whether there are enough samples to draw a trend.
func (v SessionDetailView) HasHistory() bool { return len(v.Imported) >= 2 }

func (s *Server) buildSessionDetailView(ctx context.Context, name string) SessionDetailView {
	v := SessionDetailView{Active: "peers/all", ReadOnly: s.readOnly, Name: name}
	if samples, err := s.store.ListSamples(name, time.Now().Add(-peerHistoryWindow)); err == nil {
		for _, sm := range samples {
			v.Imported = append(v.Imported, Point{Ts: sm.Ts.UnixMilli(), V: sm.Imported})
			v.Exported = append(v.Exported, Point{Ts: sm.Ts.UnixMilli(), V: sm.Exported})
		}
		v.Imported = downsample(v.Imported, peerHistoryPoints)
		v.Exported = downsample(v.Exported, peerHistoryPoints)
	}
	detail, err := s.client.ProtocolDetail(ctx, name)
	if err != nil {
		v.Err = err.Error()
	} else {
		v.Detail = detail
	}
	s.setSessionConfig(&v)
	return v
}

func (s *Server) setSessionConfig(v *SessionDetailView) {
	mode, err := s.configMode()
	switch {
	case err != nil:
		v.ConfigUnavailable = true
	case mode == store.ConfigModeAdaptive:
		v.Adaptive = true
		source, err := s.readAdaptiveConfig()
		if err != nil {
			v.ConfigUnavailable = true
			return
		}
		peer, found, problem := adaptivePeerByName(source, v.Name)
		v.Configured = found
		v.ConfigUnavailable = problem != ""
		v.FilterOrigins = inheritedFilterOrigins(peer)
		v.setFilterLinks(func(name string) bool {
			_, found, _ := adaptivePolicyIn(source, name)
			return found
		})
	default:
		_, err := s.store.GetPeerByName(v.Name)
		v.Configured = err == nil
		v.setFilterLinks(func(name string) bool {
			_, err := s.store.GetPolicyByName(name)
			return err == nil
		})
	}
}

func inheritedFilterOrigins(peer configmap.BGPSession) map[string]string {
	origins := map[string]string{}
	for _, channel := range peer.Channels {
		for _, direction := range adaptiveFilterDirections {
			if filter := channelFilter(channel, direction); filter.Origin == configmap.OriginInherited {
				origins[channel.Family+"_"+direction] = filter.InheritedFrom
			}
		}
	}
	return origins
}

func (v *SessionDetailView) setFilterLinks(hasPolicy func(string) bool) {
	if len(v.Detail.Channels) == 0 {
		return
	}
	v.FilterLinks = make(map[string]string)
	for _, channel := range v.Detail.Channels {
		for _, name := range []string{channel.ImportFilter, channel.ExportFilter} {
			switch name {
			case "", "ACCEPT", "REJECT":
				continue
			}
			if _, checked := v.FilterLinks[name]; !checked {
				v.FilterLinks[name] = ""
				if hasPolicy(name) {
					v.FilterLinks[name] = "/policies/" + url.PathEscape(name) + "/edit"
				}
			}
		}
	}
}

func (s *Server) handlePeerDetail(w http.ResponseWriter, r *http.Request) {
	v := s.selectedSessionDetailView(r)
	v.Tab = tabParam(r, "general", "bird")
	render(w, s.log, "peer_detail.html", v)
}

func (s *Server) apiPeerDetail(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, s.selectedSessionDetailView(r))
}

// selectedSessionDetailView follows the router selection. A token read never
// has one (requireDashboardAuth drops its cookies), so it always gets the
// local session. A remote failure is reported as such, never filled with this
// instance's data.
func (s *Server) selectedSessionDetailView(r *http.Request) SessionDetailView {
	name := r.PathValue("name")
	id := selectedInstanceID(r)
	if id == 0 {
		return s.buildSessionDetailView(r.Context(), name)
	}
	v := SessionDetailView{Active: "peers/all", ReadOnly: true, Name: name, InstanceRemote: true}
	instance, ok, err := s.store.GetInstance(id)
	if err != nil || !ok {
		v.Err = "The selected Birdy instance is unavailable."
		return v
	}
	v.InstanceName = instance.Name
	ctx, cancel := context.WithTimeout(r.Context(), 6*time.Second)
	defer cancel()
	body, err := s.remote(instance.BaseURL, instance.Token).FetchPeerDetail(ctx, name)
	if err != nil {
		v.Err = "Could not read the remote session: " + err.Error()
		return v
	}
	var remote SessionDetailView
	if err := json.Unmarshal(body, &remote); err != nil || remote.Name != name {
		v.Err = "The remote Birdy returned invalid peer data."
		return v
	}
	remote.Active, remote.ReadOnly, remote.Name = "peers/all", true, name
	remote.InstanceRemote, remote.InstanceName = true, instance.Name
	if remote.Err != "" {
		remote.Err = "The remote BIRD reported: " + remote.Err
	}
	return remote
}

// handleLegacySessionDetail keeps /sessions/{name} bookmarks alive now that the
// live view lives beside the peer it belongs to.
func (s *Server) handleLegacySessionDetail(w http.ResponseWriter, r *http.Request) {
	http.Redirect(w, r, "/peers/"+url.PathEscape(r.PathValue("name")), http.StatusMovedPermanently)
}

// liveStates indexes the poll snapshot by protocol name, so the peers list can
// show whether each configured peer is actually running.
func (s *Server) liveStates() map[string]protoRow {
	rows, _, _ := buildProtoRows(s.poller.Snapshot())
	out := make(map[string]protoRow, len(rows))
	for _, r := range rows {
		out[r.Name] = r
	}
	return out
}
