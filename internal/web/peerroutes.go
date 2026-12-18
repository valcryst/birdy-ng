package web

import (
	"context"
	"encoding/json"
	"net/http"
	"time"

	"github.com/valcryst/birdy-ng/internal/birdc"
)

// PeerRoutesView backs the paginated Imports/Exports/Rejected tabs on the
// peer detail page — inline, so getting route detail for a session no
// longer means navigating away to the looking glass.
type PeerRoutesView struct {
	Name          string             `json:"name"`
	Dir           string             `json:"dir"`
	Tables        []birdc.RouteTable `json:"tables,omitempty"`
	Err           string             `json:"err,omitempty"`
	Offset        int                `json:"offset"`
	Limit         int                `json:"limit"`
	HasMore       bool               `json:"hasMore"`
	TracePrefixes map[string]bool    `json:"tracePrefixes,omitempty"`
}

var peerRouteDirs = map[string]bool{"protocol": true, "export": true, "noexport": true}

func (s *Server) apiPeerRoutes(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	dir := r.URL.Query().Get("dir")
	if dir == "" {
		dir = "protocol"
	}
	offset, limit := parsePageParams(r)

	v := PeerRoutesView{Name: name, Dir: dir, Offset: offset, Limit: limit}
	if !peerRouteDirs[dir] {
		v.Err = "invalid dir"
		writeJSON(w, v)
		return
	}
	if id := selectedInstanceID(r); id != 0 {
		writePeerRoutes(w, s.remotePeerRoutes(r, id, v))
		return
	}

	query := birdc.RoutePageQuery{Offset: offset, Limit: limit}
	var page birdc.RoutePage
	var err error
	switch dir {
	case "protocol":
		page, err = s.client.RoutesByProtocolPage(r.Context(), name, query)
	case "export":
		page, err = s.client.RoutesExportPage(r.Context(), name, query)
	case "noexport":
		page, err = s.client.RoutesNoExportPage(r.Context(), name, query)
	}
	if err != nil {
		v.Err = err.Error()
		writeJSON(w, v)
		return
	}
	v.Tables = page.Tables
	v.HasMore = page.HasMore
	writePeerRoutes(w, v)
}

func writePeerRoutes(w http.ResponseWriter, v PeerRoutesView) {
	v.TracePrefixes = make(map[string]bool)
	for _, table := range v.Tables {
		for _, route := range table.Routes {
			if isIPPrefix(route.Network) {
				v.TracePrefixes[route.Network] = true
			}
		}
	}
	writeJSON(w, v)
}

// remotePeerRoutes reads one page of a session's routes from the selected
// instance. The page is decoded into the same view and re-encoded, so only the
// known fields reach the browser, and a failure is an error, never local data.
func (s *Server) remotePeerRoutes(r *http.Request, id int64, v PeerRoutesView) PeerRoutesView {
	instance, ok, err := s.store.GetInstance(id)
	if err != nil || !ok {
		v.Err = "The selected Birdy instance is unavailable."
		return v
	}
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	body, err := s.remote(instance.BaseURL, instance.Token).FetchPeerRoutes(ctx, v.Name, v.Dir, v.Offset, v.Limit)
	if err != nil {
		v.Err = "Could not read the remote routes: " + err.Error()
		return v
	}
	var remote PeerRoutesView
	if err := json.Unmarshal(body, &remote); err != nil || remote.Name != v.Name || remote.Dir != v.Dir {
		v.Err = "The remote Birdy returned invalid route data."
		return v
	}
	return remote
}
