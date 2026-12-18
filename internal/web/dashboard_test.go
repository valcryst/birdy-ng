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
	"github.com/valcryst/birdy-ng/internal/store"
)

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
