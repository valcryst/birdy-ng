package poller

import (
	"cmp"
	"database/sql"
	"slices"
	"sync"
	"time"

	"github.com/valcryst/birdy-ng/internal/store"
)

const (
	// Readings are collected in memory and written in one transaction, because
	// every peer's rows sit on a database page of their own. A crash loses at most
	// this much history; a normal stop writes it.
	historyFlushInterval = 5 * time.Minute
	// historyMaxPending bounds the memory while the database refuses writes.
	historyMaxPending    = 50_000
	historyPruneInterval = time.Hour
)

type channelKey struct{ protocol, family string }

type openRun struct {
	store.RouteRun
	dirty bool
}

// The poll goroutine writes to it while page requests read, hence the lock.
type routeRecorder struct {
	mu        sync.Mutex
	open      map[channelKey]*openRun
	closed    []store.RouteRun
	lost      map[string]bool // protocols seen down since their last reading
	lastFlush time.Time
}

func (r *routeRecorder) add(key channelKey, now time.Time, step time.Duration, counts store.RouteCounts) {
	r.mu.Lock()
	defer r.mu.Unlock()
	run := r.open[key]
	if run != nil && run.RouteCounts == counts && run.Step == step && now.Sub(run.To) <= GapAfter(step) {
		run.To, run.dirty = now, true
		return
	}
	r.close(key)
	if r.open == nil {
		r.open = map[channelKey]*openRun{}
	}
	r.open[key] = &openRun{dirty: true, RouteRun: store.RouteRun{
		Protocol: key.protocol, Family: key.family, From: now, To: now, Step: step,
		AfterGap: r.lost[key.protocol], RouteCounts: counts,
	}}
}

// recorded must follow the last channel of a protocol, because every channel's new
// run carries the loss mark this clears.
func (r *routeRecorder) recorded(protocol string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	delete(r.lost, protocol)
}

func (r *routeRecorder) sessionLost(protocol string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.lost[protocol] {
		return
	}
	if r.lost == nil {
		r.lost = map[string]bool{}
	}
	r.lost[protocol] = true
	for key := range r.open {
		if key.protocol == protocol {
			r.close(key)
		}
	}
}

func (r *routeRecorder) forget(states map[string]ProtoState) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for key := range r.open {
		if _, ok := states[key.protocol]; !ok {
			r.close(key)
		}
	}
	for name := range r.lost {
		if _, ok := states[name]; !ok {
			delete(r.lost, name)
		}
	}
}

func (r *routeRecorder) close(key channelKey) {
	run := r.open[key]
	if run == nil {
		return
	}
	if run.dirty {
		r.closed = append(r.closed, run.RouteRun)
	}
	delete(r.open, key)
}

func (r *routeRecorder) unsaved() []store.RouteRun {
	out := slices.Clone(r.closed)
	for _, run := range r.open {
		if run.dirty {
			out = append(out, run.RouteRun)
		}
	}
	return out
}

func (r *routeRecorder) flush(st *store.Store) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	batch := r.unsaved()
	if err := st.SaveRouteRuns(batch); err != nil {
		if over := len(r.closed) - historyMaxPending; over > 0 {
			r.closed = slices.Delete(r.closed, 0, over)
		}
		return err
	}
	r.closed = nil
	for _, run := range r.open {
		run.dirty = false
	}
	return nil
}

// GapAfter is how far apart two readings may be before the time between them
// counts as unknown. One missed reading is a busy router, not an outage.
func GapAfter(step time.Duration) time.Duration { return step * 5 / 2 }

// RouteHistory is store.ListRouteRuns plus the readings still held in memory.
func (p *Poller) RouteHistory(protocol string, since time.Time) ([]store.RouteRun, error) {
	// Held across the read, or a flush in between would hide its rows from both.
	p.history.mu.Lock()
	defer p.history.mu.Unlock()
	runs, err := p.store.ListRouteRuns(protocol, since)
	if err != nil {
		return nil, err
	}
	for _, run := range p.history.unsaved() {
		if run.Protocol != protocol || run.To.Before(since) {
			continue
		}
		saved := slices.IndexFunc(runs, func(r store.RouteRun) bool {
			return r.Family == run.Family && r.From.Unix() == run.From.Unix()
		})
		if saved >= 0 {
			runs[saved] = run
		} else {
			runs = append(runs, run)
		}
	}
	slices.SortStableFunc(runs, func(a, b store.RouteRun) int {
		return cmp.Or(cmp.Compare(a.Family, b.Family), a.From.Compare(b.From))
	})
	return runs, nil
}

// recordHistory uses the counts the poll already has and asks BIRD for nothing.
func (p *Poller) recordHistory(states map[string]ProtoState, now time.Time) {
	for name, st := range states {
		if st.Summary.Proto == "BGP" && !st.Up {
			p.history.sessionLost(name)
		}
	}
	c := p.Collection()
	if c.HistoryInterval <= 0 {
		return
	}
	// Polls do not land exactly on the interval; without the slack a reading due
	// a moment after a poll would wait for the next one.
	if !p.lastSample.IsZero() && now.Sub(p.lastSample) < c.HistoryInterval-c.PollInterval/2 {
		return
	}
	p.lastSample = now
	p.history.forget(states)
	for name, st := range states {
		if st.Summary.Proto != "BGP" || !st.Up || !st.countsFresh || !st.staleSince.IsZero() {
			continue
		}
		for _, ch := range st.Channels {
			if !ch.RoutesReported {
				continue
			}
			p.history.add(channelKey{name, ch.AFI}, now, c.HistoryInterval, store.RouteCounts{
				Imported: ch.RoutesImported, Exported: ch.RoutesExported, Preferred: ch.RoutesPreferred,
				Filtered: sql.NullInt64{Int64: int64(ch.RoutesFiltered), Valid: ch.FilteredReported},
			})
		}
		p.history.recorded(name)
	}
}

// maintainHistory writes and prunes on its own clock. It runs before any BIRD
// I/O, so neither a BIRD outage nor switched-off recording stops the cleanup.
func (p *Poller) maintainHistory(now time.Time) {
	if p.history.lastFlush.IsZero() {
		p.history.lastFlush = now
	}
	if now.Sub(p.history.lastFlush) >= historyFlushInterval {
		p.flushHistory(now)
	}
	retain := p.Collection().HistoryRetain
	if retain <= 0 {
		return
	}
	if !p.historyPruneDue.Swap(false) && now.Sub(p.lastHistoryPrune) < historyPruneInterval {
		return
	}
	p.lastHistoryPrune = now
	n, err := p.store.PruneRouteHistory(now.Add(-retain))
	if err != nil {
		p.log.Warn("prune route history failed", "error", err)
	} else if n > 0 {
		p.log.Info("pruned old route history", "count", n, "olderThan", retain)
	}
}

func (p *Poller) flushHistory(now time.Time) {
	p.history.lastFlush = now
	if err := p.history.flush(p.store); err != nil {
		p.log.Warn("write route history failed; keeping it in memory", "error", err)
	}
}

type Collection struct {
	PollInterval    time.Duration
	HistoryInterval time.Duration // 0 records nothing
	HistoryRetain   time.Duration // 0 keeps everything
}

func (p *Poller) Collection() Collection {
	p.collectionMu.Lock()
	defer p.collectionMu.Unlock()
	return p.collection
}

// SetCollection takes effect on a running poller: the next poll comes one new
// interval from now, and a shorter retention is applied with it.
func (p *Poller) SetCollection(c Collection) {
	p.collectionMu.Lock()
	p.collection = c
	p.collectionMu.Unlock()
	p.historyPruneDue.Store(true)
	select {
	case p.retimed <- struct{}{}:
	default: // one wake-up is enough, Run reads the latest value
	}
}

func StoredCollection(flags Collection, saved store.CollectionSettings) Collection {
	if saved.PollInterval != nil {
		flags.PollInterval = *saved.PollInterval
	}
	if saved.HistoryInterval != nil {
		flags.HistoryInterval = *saved.HistoryInterval
	}
	if saved.HistoryRetain != nil {
		flags.HistoryRetain = *saved.HistoryRetain
	}
	return flags
}
