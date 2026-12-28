package web

import (
	"context"
	"encoding/csv"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/valcryst/birdy-ng/internal/birdc"
	"github.com/valcryst/birdy-ng/internal/poller"
	"github.com/valcryst/birdy-ng/internal/store"
)

func TestDashboardRIBCountsTablesOncePerFamily(t *testing.T) {
	snap := poller.Snapshot{
		States: map[string]poller.ProtoState{
			"a": {Channels: []birdc.ChannelDetail{{AFI: "ipv4", Table: "transit", RoutesImported: 20}}},
			"b": {Channels: []birdc.ChannelDetail{{AFI: "ipv4", Table: "transit", RoutesImported: 30}}},
		},
		RouteTables: []birdc.RouteCountEntry{
			{Table: "master4", Routes: 7}, {Table: "transit", Routes: 51}, {Table: "master6", Routes: 92},
		},
		RouteTables6h: []birdc.RouteCountEntry{
			{Table: "master4", Routes: 6}, {Table: "transit", Routes: 50}, {Table: "master6", Routes: 95},
		},
	}
	families := map[string]string{"master4": "ipv4", "master6": "ipv6", "transit": "ipv6"}
	rib := dashboardRouteCounts(snap, families)
	if rib.IPv4 != 58 || rib.IPv6 != 92 || rib.Delta4 == nil || *rib.Delta4 != 2 || rib.Delta6 == nil || *rib.Delta6 != -3 {
		t.Fatalf("unexpected route counts: %+v", rib)
	}
	snap.RouteTables = append(snap.RouteTables, birdc.RouteCountEntry{Table: "unknown6", Routes: 9})
	rib = dashboardRouteCounts(snap, families)
	if rib.Other != 9 || rib.IPv6 != 92 || rib.Delta4 != nil || rib.Delta6 != nil {
		t.Fatalf("guessed family or delta for unclassified routes: %+v", rib)
	}
}

func TestDashboardPeerMapUsesObservedChannelsAndRole(t *testing.T) {
	env := newTestEnv(t, false)
	env.fc.protocols = []birdc.ProtocolSummary{{Name: "edge", Proto: "BGP", State: "up", Info: "Established"}}
	env.fc.details["edge"] = birdc.ProtocolDetail{
		BGPState: "Established", SessionType: "internal AS4", NeighborAS: "64496",
		Channels: []birdc.ChannelDetail{{AFI: "ipv6", State: "UP", RoutesReported: true}},
	}
	env.srv.poller.Run(cancelledCtx())
	rec := env.do(t, "GET", "/api/dashboard", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("dashboard: code=%d body=%s", rec.Code, rec.Body.String())
	}
	if body := rec.Body.String(); !strings.Contains(body, `"name":"edge"`) || !strings.Contains(body, `"up":true`) {
		t.Fatalf("dashboard response lacks the session name or up flag: %s", body)
	}
	view := decodePeerContractAnswer[DashboardView](t, rec)
	if len(view.Protocols) != 1 || view.RIB == nil || view.RIB.IPv4 != 5 || view.RIB.Delta4 != nil {
		t.Fatalf("unexpected dashboard data: %+v", view)
	}
	peer := view.Protocols[0]
	if peer.SessionRole != "iBGP" || peer.NeighborAS != "64496" || peer.IPv4 || !peer.IPv6 {
		t.Errorf("unexpected peer: %+v", peer)
	}
	page := env.do(t, "GET", "/", nil).Body.String()
	if !strings.Contains(page, `data-peer="edge"`) || !strings.Contains(page, `class="peer-family" role="img" aria-label="IPv6"`) {
		t.Fatal("session row lacks its peer key or observed family marker")
	}
	_, data, ok := strings.Cut(page, `<script type="application/json" id="peer-map-data">`)
	data, _, _ = strings.Cut(data, "</script>")
	var initial struct {
		Sessions []protoRow
		RIB      *dashboardRIB
	}
	if !ok || json.Unmarshal([]byte(data), &initial) != nil || len(initial.Sessions) != 1 || initial.Sessions[0] != peer || initial.RIB == nil || *initial.RIB != *view.RIB {
		t.Fatalf("initial map differs from API: %s", data)
	}
}

func TestDashboardClassifiesPeerBeforeItEstablishes(t *testing.T) {
	env := newTestEnv(t, false)
	const name = "peer"
	env.fc.protocols = []birdc.ProtocolSummary{{Name: name, Proto: "BGP", State: "start", Info: "Active Socket: Connection refused"}}
	detail := birdc.ProtocolDetail{BGPState: "Active", NeighborAS: "64500", LocalAS: "64500"}
	env.fc.details[name] = detail

	env.srv.poller.Run(cancelledCtx())
	dashboard := func() DashboardView {
		return decodePeerContractAnswer[DashboardView](t, env.do(t, "GET", "/api/dashboard", nil))
	}
	view := dashboard()
	if len(view.Protocols) != 1 || view.SessionDown != 1 {
		t.Fatalf("expected one down session, got %+v", view.Protocols)
	}
	if peer := view.Protocols[0]; peer.SessionRole != "iBGP" || peer.Up || peer.HasCounts {
		t.Fatalf("expected an iBGP peer without live route counts, got %+v", peer)
	}

	env.fc.protocols[0].State, env.fc.protocols[0].Info = "up", "Established"
	detail.BGPState, detail.SessionType = "Established", "external AS4"
	env.fc.details[name] = detail
	env.srv.poller.Run(cancelledCtx())
	view = dashboard()
	if len(view.Protocols) != 1 || view.Protocols[0].SessionRole != "eBGP" || !view.Protocols[0].Up {
		t.Fatalf("expected BIRD's explicit role to override the AS pair, got %+v", view.Protocols)
	}
}

func TestDashboardPassiveSessionUsesWarningBadge(t *testing.T) {
	env := newTestEnv(t, false)
	env.fc.protocols = []birdc.ProtocolSummary{
		{Name: "listener", Proto: "BGP", State: "start", Info: "Passive"},
		{Name: "connector", Proto: "BGP", State: "start", Info: "Active Socket: Connection refused"},
	}
	env.srv.poller.Run(cancelledCtx())
	page := env.do(t, "GET", "/", nil).Body.String()
	for _, badge := range []string{
		`class="badge badge-warning"><span class="dot"></span>Passive</span>`,
		`class="badge badge-danger"><span class="dot"></span>Active Socket: Connection refused</span>`,
	} {
		if !strings.Contains(page, badge) {
			t.Errorf("missing badge: %s", badge)
		}
	}
	view := decodePeerContractAnswer[DashboardView](t, env.do(t, "GET", "/api/dashboard", nil))
	if view.SessionDown != 2 || view.StatusOK {
		t.Fatalf("passive session changed dashboard health: down=%d, OK=%t", view.SessionDown, view.StatusOK)
	}
}

func TestDashboardAdaptiveCoverage(t *testing.T) {
	target, _ := newAdaptiveEnv(t)
	const declared = "AS702_SR3_V4"
	const stale = "edge_v4"
	if _, err := target.store.CreatePeer(store.Peer{Name: stale, Role: store.RoleUpstream, NeighborIP: "192.0.2.9", RemoteASN: 64500, Enabled: false}); err != nil {
		t.Fatal(err)
	}
	target.fc.protocols = append(target.fc.protocols, birdc.ProtocolSummary{Name: declared, Proto: "BGP", State: "up", Info: "Established"})
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	target.srv.poller.Run(ctx)

	token := strings.Repeat("t", 40)
	if err := target.store.SaveInstanceAPITokenHash(store.HashInstanceAPIToken(token)); err != nil {
		t.Fatal(err)
	}
	remote := httptest.NewServer(target.srv)
	t.Cleanup(remote.Close)
	central := newTestEnv(t, false)
	id, err := central.store.CreateInstance("Edge", remote.URL, token)
	if err != nil {
		t.Fatal(err)
	}
	remoteGet := func(path string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodGet, path, nil)
		req.AddCookie(central.cookie)
		req.AddCookie(&http.Cookie{Name: instanceCookieName, Value: fmt.Sprint(id)})
		rec := httptest.NewRecorder()
		central.srv.ServeHTTP(rec, req)
		return rec
	}
	for _, unavailable := range []bool{false, true} {
		if unavailable {
			writeAdaptiveFile(t, target.confPath, `include "missing.conf";`)
		}
		for _, request := range []struct {
			name string
			get  func(string) *httptest.ResponseRecorder
		}{
			{"local", func(path string) *httptest.ResponseRecorder { return target.do(t, http.MethodGet, path, nil) }},
			{"remote", remoteGet},
		} {
			t.Run(fmt.Sprintf("%s/unavailable=%t", request.name, unavailable), func(t *testing.T) {
				view := decodePeerContractAnswer[DashboardView](t, request.get("/api/dashboard"))
				wantCount, wantBadge := 1, ">configured</span>"
				if unavailable {
					wantCount, wantBadge = 0, ">unknown</span>"
				}
				if view.ConfigUnavailable != unavailable || view.SessionManaged != wantCount || view.SessionUnmanaged != wantCount || view.SessionUp != 2 || !view.StatusOK {
					t.Errorf("unexpected dashboard coverage or live state: %+v", view)
				}
				for _, row := range view.Protocols {
					if row.Configured != (row.Name == declared && !unavailable) || row.ConfigUnavailable != unavailable || row.Disabled {
						t.Errorf("unexpected coverage for %s: %+v", row.Name, row)
					}
				}
				pages := []*httptest.ResponseRecorder{request.get("/")}
				if request.name == "remote" {
					pages = append(pages, central.do(t, http.MethodGet, fmt.Sprintf("/instances/%d", id), nil))
				}
				for _, page := range pages {
					if page.Code != http.StatusOK || !strings.Contains(page.Body.String(), wantBadge) || strings.Contains(page.Body.String(), ">unmanaged</span>") == unavailable {
						t.Errorf("wrong coverage badges (HTTP %d)", page.Code)
					}
				}
				export := request.get("/export/sessions")
				rows, err := csv.NewReader(export.Body).ReadAll()
				if err != nil || len(rows) != 3 || !slices.Contains(rows[0], "managed") {
					t.Fatalf("session CSV: %v, %v", rows, err)
				}
				for _, row := range rows[1:] {
					want := "no"
					if unavailable {
						want = "unknown"
					} else if row[0] == declared {
						want = "yes"
					}
					if row[slices.Index(rows[0], "managed")] != want {
						t.Errorf("CSV row %v: want managed=%s", row, want)
					}
				}
			})
		}
	}
}

func TestDashboardShowsChannelTablesWhenSummaryHasNone(t *testing.T) {
	for _, mode := range []string{"native", "adaptive"} {
		t.Run(mode, func(t *testing.T) {
			env := newTestEnv(t, false)
			if mode == "adaptive" {
				setAdaptiveMode(t, env)
			}
			env.fc.protocols = []birdc.ProtocolSummary{
				{Name: "transit", Proto: "BGP", Table: "---", State: "up", Info: "Established"},
				{Name: "dual", Proto: "BGP", Table: "---", State: "up", Info: "Established"},
				{Name: "internal", Proto: "BGP", Table: "master4", State: "up", Info: "Established"},
				{Name: "device1", Proto: "Device", Table: "---", State: "up"},
			}
			env.fc.details["transit"] = birdc.ProtocolDetail{
				BGPState: "Established",
				Channels: []birdc.ChannelDetail{
					{AFI: "ipv4", State: "UP", Table: "transit4", RoutesReported: true},
					{AFI: "ipv6", State: "UP", Table: "transit6", RoutesReported: true},
					{AFI: "other", State: "DOWN", Table: "transit4"},
					{AFI: "unknown", State: "DOWN", Table: "---"},
				},
			}
			env.fc.details["internal"] = env.fc.details["transit"]
			env.fc.details["dual"] = birdc.ProtocolDetail{
				BGPState: "Established",
				Channels: []birdc.ChannelDetail{
					{AFI: "ipv6", State: "UP", Table: "master6", RoutesReported: true},
					{AFI: "ipv4", State: "UP", Table: "master4", RoutesReported: true},
				},
			}
			ctx, cancel := context.WithCancel(context.Background())
			cancel()
			env.srv.poller.Run(ctx)

			page := env.do(t, http.MethodGet, "/", nil)
			for _, cell := range []string{`data-col="table">transit4, transit6</td>`, `data-col="table">default</td>`, `data-col="table">master4</td>`} {
				if page.Code != http.StatusOK || !strings.Contains(page.Body.String(), cell) {
					t.Errorf("dashboard missing %s (status %d)", cell, page.Code)
				}
			}
			res := env.do(t, http.MethodGet, "/api/dashboard", nil)
			var view DashboardView
			if err := json.Unmarshal(res.Body.Bytes(), &view); res.Code != http.StatusOK || err != nil {
				t.Fatalf("dashboard API: status %d, decode error %v", res.Code, err)
			}
			want := map[string]string{"transit": "transit4, transit6", "internal": "master4", "dual": "master6, master4", "device1": "---"}
			if len(view.Protocols) != len(want) {
				t.Fatalf("got %d protocols, want %d", len(view.Protocols), len(want))
			}
			for _, row := range view.Protocols {
				if row.Table != want[row.Name] || row.DefaultTables != (row.Name == "dual") {
					t.Errorf("%s: table = %q, default = %t; want %q, %t", row.Name, row.Table, row.DefaultTables, want[row.Name], row.Name == "dual")
				}
			}
		})
	}
}
