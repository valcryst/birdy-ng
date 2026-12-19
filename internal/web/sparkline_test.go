package web

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/valcryst/birdy-ng/internal/birdc"
	"github.com/valcryst/birdy-ng/internal/store"
)

// The peer-detail page draws a route-history chart once samples exist.
func TestPeerDetailShowsHistory(t *testing.T) {
	env := newTestEnv(t, false)
	env.fc.details["edge_v4"] = birdc.ProtocolDetail{
		Summary:  birdc.ProtocolSummary{Name: "edge_v4", Proto: "BGP", State: "up"},
		BGPState: "Established",
	}

	now := time.Now()
	var batch []store.Sample
	for i := 0; i < 5; i++ {
		batch = append(batch, store.Sample{
			Ts: now.Add(time.Duration(-i) * time.Minute), Protocol: "edge_v4",
			Imported: 1000 + i*10, Exported: 3,
		})
	}
	if err := env.store.InsertSamples(batch); err != nil {
		t.Fatal(err)
	}

	body := env.do(t, "GET", "/peers/edge_v4", nil).Body.String()
	if !strings.Contains(body, "Route history") || !strings.Contains(body, "sparkline") {
		t.Errorf("peer detail should render a history chart when samples exist")
	}
}

// The dashboard JSON carries per-session history for the trend sparklines.
func TestDashboardHistoryInJSON(t *testing.T) {
	env := newTestEnv(t, false)
	now := time.Now()
	if err := env.store.InsertSamples([]store.Sample{
		{Ts: now.Add(-2 * time.Minute), Protocol: "edge_v4", Imported: 10, Exported: 1},
		{Ts: now.Add(-1 * time.Minute), Protocol: "edge_v4", Imported: 20, Exported: 1},
	}); err != nil {
		t.Fatal(err)
	}
	body := env.do(t, "GET", "/api/dashboard", nil).Body.String()
	if !strings.Contains(body, `"history"`) || !strings.Contains(body, "edge_v4") {
		t.Errorf("dashboard JSON should include per-session history, got %s", body)
	}
}

func TestImportTotalDropsDownSessions(t *testing.T) {
	first := time.UnixMilli(1000)
	second := time.UnixMilli(2000)
	got := importTotal([]store.Sample{
		{Ts: first, Protocol: "edge_v4", Imported: 10},
		{Ts: first, Protocol: "edge_v6", Imported: 5},
		{Ts: second, Protocol: "edge_v4", Imported: 12},
	}, dashboardHistoryPoints)
	want := Series{{Ts: 1000, V: 15}, {Ts: 2000, V: 12}}
	if !slices.Equal(got, want) {
		t.Errorf("importTotal = %v, want %v", got, want)
	}
}

func TestSparklineBreaksWhereSamplesAreMissing(t *testing.T) {
	at := func(minutes ...int64) Series {
		s := make(Series, len(minutes))
		for i, m := range minutes {
			s[i] = Point{Ts: m * 60_000, V: 10}
		}
		return s
	}
	tests := []struct {
		name   string
		series Series
		want   int
	}{
		{"steady", at(0, 1, 2, 3, 4), 1},
		{"uneven downsampling", at(0, 1, 3, 4, 6, 7), 1},
		{"session down", at(0, 1, 2, 3, 60, 61, 62), 2},
		{"two points", at(0, 5), 1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := len(tt.series.runs()); got != tt.want {
				t.Errorf("runs() = %d, want %d", got, tt.want)
			}
		})
	}
}
