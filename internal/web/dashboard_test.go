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
				{Name: "internal", Proto: "BGP", Table: "main4", State: "up", Info: "Established"},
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
			ctx, cancel := context.WithCancel(context.Background())
			cancel()
			env.srv.poller.Run(ctx)

			page := env.do(t, http.MethodGet, "/", nil)
			if page.Code != http.StatusOK || !strings.Contains(page.Body.String(), `data-col="table">transit4, transit6</td>`) {
				t.Errorf("dashboard did not render the channel tables (status %d)", page.Code)
			}
			res := env.do(t, http.MethodGet, "/api/dashboard", nil)
			var view DashboardView
			if err := json.Unmarshal(res.Body.Bytes(), &view); res.Code != http.StatusOK || err != nil {
				t.Fatalf("dashboard API: status %d, decode error %v", res.Code, err)
			}
			want := map[string]string{"transit": "transit4, transit6", "internal": "main4", "device1": "---"}
			if len(view.Protocols) != len(want) {
				t.Fatalf("got %d protocols, want %d", len(view.Protocols), len(want))
			}
			for _, row := range view.Protocols {
				if row.Table != want[row.Name] {
					t.Errorf("%s: table = %q, want %q", row.Name, row.Table, want[row.Name])
				}
			}
		})
	}
}
