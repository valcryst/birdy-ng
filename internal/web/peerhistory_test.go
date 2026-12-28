package web

import (
	"database/sql"
	"encoding/json"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/valcryst/birdy-ng/internal/birdc"
	"github.com/valcryst/birdy-ng/internal/poller"
	"github.com/valcryst/birdy-ng/internal/store"
)

func TestHistoryPointsKeepShortDropsAndGaps(t *testing.T) {
	base := time.Date(2026, 7, 12, 0, 0, 0, 0, time.UTC)
	run := func(from, to, imported int, afterGap bool) store.RouteRun {
		return store.RouteRun{Family: "ipv4", Step: time.Minute, AfterGap: afterGap,
			From: base.Add(time.Duration(from) * time.Minute), To: base.Add(time.Duration(to) * time.Minute),
			RouteCounts: store.RouteCounts{Imported: imported}}
	}
	points := historyPoints([]store.RouteRun{
		run(0, 100, 1000, false),
		run(101, 101, 5, false), // one minute inside a 30 minute bucket
		run(102, 200, 1000, false),
		run(201, 260, 1000, true), // session lost between two readings
		run(400, 460, 1000, false),
	}, base, 30*time.Minute)

	lowest, gaps := 1000, 0
	for _, p := range points {
		lowest = min(lowest, p.Imported[0])
		if p.Gap {
			gaps++
		}
		if p.Filtered != nil {
			t.Fatal("an unreported filtered count was turned into a number")
		}
	}
	if lowest != 5 {
		t.Errorf("lowest = %d, the one-minute drop is gone", lowest)
	}
	if gaps != 2 {
		t.Errorf("%d gaps, want the short session loss and the missing readings", gaps)
	}
	if len(points) > 20 {
		t.Errorf("%d points for 460 minutes in 30 minute buckets", len(points))
	}
}

func TestHistoryPointsStartInsideALongRun(t *testing.T) {
	now := time.Now().Truncate(time.Second)
	long := store.RouteRun{Family: "ipv4", Step: time.Minute, From: now.Add(-100 * time.Hour), To: now}
	from := now.Add(-time.Hour)
	points := historyPoints([]store.RouteRun{long}, from, time.Hour/historyBuckets)
	if len(points) < 59 || points[0].T < from.UnixMilli() || points[len(points)-1].T != now.UnixMilli() {
		t.Errorf("got %d points", len(points))
	}
	for _, p := range points {
		if p.Gap {
			t.Fatal("a steady session shows a gap")
		}
	}
}

func TestPeerHistoryAPISplitsFamilies(t *testing.T) {
	env := newTestEnv(t, false)
	now := time.Now()
	run := func(family string, imported int) store.RouteRun {
		return store.RouteRun{Protocol: "edge_v4", Family: family, From: now.Add(-10 * time.Minute), To: now, Step: time.Minute,
			RouteCounts: store.RouteCounts{Imported: imported, Filtered: sql.NullInt64{Int64: 3, Valid: true}}}
	}
	if err := env.store.SaveRouteRuns([]store.RouteRun{run("ipv4", 172194), run("ipv6", 192630)}); err != nil {
		t.Fatal(err)
	}
	var v PeerHistoryView
	rec := env.do(t, "GET", "/api/peers/edge_v4/history?range=1h", nil)
	if err := json.Unmarshal(rec.Body.Bytes(), &v); err != nil {
		t.Fatal(err)
	}
	if v.Range != "1h" || v.To-v.From != time.Hour.Milliseconds() {
		t.Errorf("range %q spans %d ms, want the whole hour", v.Range, v.To-v.From)
	}
	got := map[string]int{}
	for _, s := range v.Series {
		if len(s.Points) > 0 {
			got[s.Family] = s.Points[0].Imported[2]
		}
	}
	if got["ipv4"] != 172194 || got["ipv6"] != 192630 {
		t.Errorf("imported per family = %v", got)
	}
}

func TestPeerPageRefreshDoesNotAskBIRD(t *testing.T) {
	env := newTestEnv(t, false)
	detail := birdc.ProtocolDetail{
		Summary: birdc.ProtocolSummary{Name: "edge_v4", Proto: "BGP", State: "up"}, BGPState: "Established",
		Channels: []birdc.ChannelDetail{{AFI: "ipv4", State: "UP", RoutesReported: true}}, RawLines: []string{"read by the poller"},
	}
	env.fc.details["edge_v4"] = detail
	env.srv.poller.Run(cancelledCtx())
	detail.RawLines = []string{"asked BIRD again"}
	env.fc.details["edge_v4"] = detail

	page := func(refresh bool) string {
		req := httptest.NewRequest("GET", "/peers/edge_v4", nil)
		req.AddCookie(env.cookie)
		if refresh {
			req.Header.Set(refreshHeader, "1")
		}
		rec := httptest.NewRecorder()
		env.srv.ServeHTTP(rec, req)
		return rec.Body.String()
	}
	if !strings.Contains(page(false), "asked BIRD again") {
		t.Error("opening the page must read BIRD")
	}
	if !strings.Contains(page(true), "read by the poller") {
		t.Error("a refresh must use the poller's reading")
	}
}

func TestFilteredColumnFollowsWhatBIRDReports(t *testing.T) {
	const column, unreported = `<th class="num">Filtered</th>`, "BIRD only counts these with"
	for name, tc := range map[string]struct{ v4, v6, column, note bool }{
		"no channel":  {},
		"one channel": {v4: true, column: true, note: true},
		"all":         {v4: true, v6: true, column: true},
	} {
		t.Run(name, func(t *testing.T) {
			env := newTestEnv(t, false)
			env.fc.details["edge_v4"] = birdc.ProtocolDetail{
				Summary: birdc.ProtocolSummary{Name: "edge_v4", Proto: "BGP", State: "up"}, BGPState: "Established",
				Channels: []birdc.ChannelDetail{
					{AFI: "ipv4", RoutesReported: true, FilteredReported: tc.v4}, {AFI: "ipv6", RoutesReported: true, FilteredReported: tc.v6},
				},
			}
			body := env.do(t, "GET", "/peers/edge_v4", nil).Body.String()
			if strings.Contains(body, column) != tc.column || strings.Contains(body, unreported) != tc.note {
				t.Errorf("column shown %t, note shown %t; want %t, %t", strings.Contains(body, column), strings.Contains(body, unreported), tc.column, tc.note)
			}
		})
	}
}

func TestMonitoringSettingsReachTheRunningPoller(t *testing.T) {
	env := newTestEnv(t, false)
	env.srv.collectionFlags = poller.Collection{PollInterval: 2 * time.Second, HistoryInterval: time.Minute, HistoryRetain: 7 * 24 * time.Hour}
	env.srv.poller.SetCollection(env.srv.collectionFlags)
	if body := env.do(t, "GET", "/settings?tab=monitoring", nil).Body.String(); !strings.Contains(body, "2 seconds (server flag)") {
		t.Error("a flag value outside the menu should stay visible")
	}

	form := url.Values{"pollInterval": {""}, "historyInterval": {"300"}, "historyRetain": {"21600"}}
	assertSeeOther(t, env.do(t, "POST", "/settings/monitoring", form), "save monitoring")
	want := poller.Collection{PollInterval: 2 * time.Second, HistoryInterval: 5 * time.Minute, HistoryRetain: 6 * time.Hour}
	if got := env.srv.poller.Collection(); got != want {
		t.Errorf("poller uses %+v, want %+v", got, want)
	}
	saved, err := env.store.GetCollectionSettings()
	if err != nil {
		t.Fatal(err)
	}
	if got := poller.StoredCollection(env.srv.collectionFlags, saved); got != want {
		t.Errorf("after a restart it would use %+v, want %+v", got, want)
	}

	form.Set("pollInterval", "1")
	if rec := env.do(t, "POST", "/settings/monitoring", form); rec.Code != http.StatusBadRequest {
		t.Errorf("an interval that is not offered got HTTP %d", rec.Code)
	}
	if got := env.srv.poller.Collection(); got != want {
		t.Errorf("a rejected form changed the poller to %+v", got)
	}
}

// Family names and errors can come from a remote instance.
func TestPeerHistoryJSBuildsNoMarkupFromStrings(t *testing.T) {
	src, err := fs.ReadFile(staticFS, "static/peer-history.js")
	if err != nil {
		t.Fatal(err)
	}
	if regexp.MustCompile(`innerHTML\s*\+?=[^=]|insertAdjacentHTML|outerHTML\s*=`).Match(src) {
		t.Error("peer-history.js builds markup from strings; use textContent")
	}
}
