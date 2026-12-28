package poller

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/valcryst/birdy-ng/internal/birdc"
	"github.com/valcryst/birdy-ng/internal/store"
)

func upSessionWithCounts() *fakeClient {
	return &fakeClient{
		polls: [][]birdc.ProtocolSummary{{bgp("edge", "up", "Established")}},
		detail: map[string]birdc.ProtocolDetail{
			"edge": established(
				birdc.ChannelDetail{AFI: "ipv4", RoutesImported: 900000, RoutesFiltered: 307, FilteredReported: true, RoutesExported: 3, RoutesPreferred: 200000},
				birdc.ChannelDetail{AFI: "ipv6", RoutesImported: 250000, RoutesExported: 2}),
		},
	}
}

// historyPoller polls on a clock the test moves.
func historyPoller(t *testing.T, fc *fakeClient, c Collection) (p *Poller, pollAfter func(time.Duration)) {
	t.Helper()
	p = New(fc, openTestStore(t), 5*time.Second, nil)
	p.SetCollection(c)
	now := time.Now().Truncate(time.Second)
	p.clock = func() time.Time { return now }
	return p, func(d time.Duration) {
		now = now.Add(d)
		p.poll(context.Background())
	}
}

func history(t *testing.T, p *Poller) []store.RouteRun {
	t.Helper()
	runs, err := p.RouteHistory("edge", time.Time{})
	if err != nil {
		t.Fatal(err)
	}
	return runs
}

var everyMinute = Collection{PollInterval: 5 * time.Second, HistoryInterval: time.Minute, HistoryRetain: time.Hour}

func TestHistoryKeepsFamiliesApartAndMergesEqualReadings(t *testing.T) {
	p, pollAfter := historyPoller(t, upSessionWithCounts(), everyMinute)
	for _, d := range []time.Duration{0, 5 * time.Second, 55 * time.Second, time.Minute} {
		pollAfter(d)
	}
	runs := history(t, p)
	if len(runs) != 2 || runs[0].Family != "ipv4" || runs[1].Family != "ipv6" {
		t.Fatalf("want one run per family, got %+v", runs)
	}
	if got := runs[0].To.Sub(runs[0].From); got != 2*time.Minute {
		t.Errorf("run covers %v, want 2m", got)
	}
	v4, v6 := runs[0].RouteCounts, runs[1].RouteCounts
	if v4.Imported != 900000 || v4.Filtered.Int64 != 307 || v4.Exported != 3 || v4.Preferred != 200000 {
		t.Errorf("ipv4 counts = %+v", v4)
	}
	if v6.Imported != 250000 || v6.Filtered.Valid {
		t.Errorf("ipv6 counts = %+v, want filtered unreported", v6)
	}
}

func TestHistoryIsWrittenInBatchesAndOnStop(t *testing.T) {
	p, pollAfter := historyPoller(t, upSessionWithCounts(), everyMinute)
	saved := func() int {
		runs, err := p.store.ListRouteRuns("edge", time.Time{})
		if err != nil {
			t.Fatal(err)
		}
		return len(runs)
	}
	pollAfter(0)
	pollAfter(time.Minute)
	if saved() != 0 {
		t.Error("a reading reached the database before the batch was due")
	}
	pollAfter(historyFlushInterval)
	if saved() != 2 {
		t.Errorf("%d runs saved after the batch, want 2", saved())
	}

	stopped, cancel := context.WithCancel(context.Background())
	cancel()
	p.Run(stopped)
	runs, _ := p.store.ListRouteRuns("edge", time.Time{})
	if got := history(t, p); len(runs) != len(got) || !runs[len(runs)-1].To.Equal(got[len(got)-1].To) {
		t.Errorf("after the stop the database holds %+v, want %+v", runs, got)
	}
}

// Down for a few seconds between two readings: only the poll in between shows it.
func TestHistoryMarksAShortSessionLoss(t *testing.T) {
	fc := upSessionWithCounts()
	up := fc.polls[0]
	fc.polls = [][]birdc.ProtocolSummary{up, {bgp("edge", "start", "Active")}, up}
	p, pollAfter := historyPoller(t, fc, everyMinute)
	pollAfter(0)
	pollAfter(30 * time.Second)
	pollAfter(30 * time.Second)

	runs := history(t, p)
	if len(runs) != 4 || runs[0].AfterGap || !runs[1].AfterGap || !runs[3].AfterGap {
		t.Errorf("want a marked second run in both families, got %+v", runs)
	}
}

func TestHistoryOffRecordsNothingButStillPrunes(t *testing.T) {
	p, pollAfter := historyPoller(t, upSessionWithCounts(), Collection{PollInterval: 5 * time.Second, HistoryRetain: time.Hour})
	old := p.clock().Add(-2 * time.Hour)
	if err := p.store.SaveRouteRuns([]store.RouteRun{{Protocol: "edge", Family: "ipv4", From: old, To: old, Step: time.Minute}}); err != nil {
		t.Fatal(err)
	}
	pollAfter(0)
	if runs := history(t, p); len(runs) != 0 {
		t.Errorf("got %+v, want nothing", runs)
	}
}

func TestHistoryPrunesWhileBIRDIsUnreachable(t *testing.T) {
	fc := upSessionWithCounts()
	fc.errAt = map[int]error{0: errors.New("connection refused")}
	p, pollAfter := historyPoller(t, fc, everyMinute)
	old := p.clock().Add(-2 * time.Hour)
	if err := p.store.SaveRouteRuns([]store.RouteRun{{Protocol: "edge", Family: "ipv4", From: old, To: old, Step: time.Minute}}); err != nil {
		t.Fatal(err)
	}
	pollAfter(0)
	if runs := history(t, p); len(runs) != 0 {
		t.Errorf("got %+v, want nothing", runs)
	}
}

// A session carried forward because one reply lacked its row has no fresh counts.
func TestHistoryIgnoresACarriedSession(t *testing.T) {
	fc := upSessionWithCounts()
	device := birdc.ProtocolSummary{Name: "device1", Proto: "Device", Table: "---", State: "up", Since: "12:00:00.124"}
	fc.polls = [][]birdc.ProtocolSummary{{device, bgp("edge", "up", "Established")}, {device}}
	p, pollAfter := historyPoller(t, fc, everyMinute)
	pollAfter(0)
	pollAfter(time.Minute)
	if runs := history(t, p); len(runs) != 2 || !runs[0].To.Equal(runs[0].From) {
		t.Errorf("want only the reading from the poll that saw the session, got %+v", runs)
	}
}

func TestSetCollectionRetimesARunningPoller(t *testing.T) {
	fc := upSessionWithCounts()
	p := New(fc, openTestStore(t), time.Hour, nil)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { defer close(done); p.Run(ctx) }()
	p.SetCollection(Collection{PollInterval: time.Millisecond})
	first := time.Time{}
	deadline := time.Now().Add(5 * time.Second)
	for changes := 0; changes < 3 && time.Now().Before(deadline); time.Sleep(time.Millisecond) {
		if at := p.Snapshot().UpdatedAt; !at.Equal(first) {
			first = at
			changes++
		}
	}
	if time.Now().After(deadline) {
		t.Error("the poller kept its old interval")
	}
	cancel()
	<-done
}

// The poller prunes the event timeline to its retention window, on a slow
// cadence; retention 0 keeps everything.
func TestPollerPrunesEventsPastRetention(t *testing.T) {
	for name, tc := range map[string]struct {
		retain time.Duration
		want   int
	}{
		"pruned":   {retain: 90 * 24 * time.Hour, want: 0},
		"disabled": {retain: 0, want: 1},
	} {
		t.Run(name, func(t *testing.T) {
			st := openTestStore(t)
			if err := st.InsertEvent("session_down", "edge_v4", "edge_v4 (BGP) went down"); err != nil {
				t.Fatal(err)
			}
			p := New(upSessionWithCounts(), st, time.Second, nil)
			p.SetEventRetention(tc.retain)
			later := time.Now().Add(100 * 24 * time.Hour) // the event is now 100 days old
			p.clock = func() time.Time { return later }
			p.poll(context.Background())

			events, _ := st.ListEvents(10, 0)
			if len(events) != tc.want {
				t.Errorf("got %d events after the poll, want %d", len(events), tc.want)
			}
		})
	}
}
