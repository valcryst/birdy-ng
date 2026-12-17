package web

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/valcryst/birdy-ng/internal/birdc"
)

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
