package web

import (
	"cmp"
	"context"
	"encoding/json"
	"net/http"
	"slices"
	"time"

	"github.com/valcryst/birdy-ng/internal/birdc"
	"github.com/valcryst/birdy-ng/internal/poller"
	"github.com/valcryst/birdy-ng/internal/store"
)

// The first range is the default.
var historyRanges = []struct {
	Key  string
	Span time.Duration
}{
	{"6h", 6 * time.Hour},
	{"1h", time.Hour},
	{"12h", 12 * time.Hour},
	{"1d", 24 * time.Hour},
	{"3d", 72 * time.Hour},
	{"7d", 7 * 24 * time.Hour},
}

type historyRangeButton struct {
	Key     string
	Seconds int64
}

func (SessionDetailView) HistoryRanges() []historyRangeButton {
	var out []historyRangeButton
	for _, r := range historyRanges {
		out = append(out, historyRangeButton{r.Key, int64(r.Span / time.Second)})
	}
	slices.SortFunc(out, func(a, b historyRangeButton) int { return cmp.Compare(a.Seconds, b.Seconds) })
	return out
}

// historyBuckets is about how many points a chart gets: one every two or three
// pixels on a wide screen.
const historyBuckets = 360

type PeerHistoryView struct {
	Name  string `json:"name"`
	Err   string `json:"err,omitempty"`
	Range string `json:"range"`
	// From and To are milliseconds since the epoch. They span the whole window
	// asked for, not just the part that has data.
	From int64 `json:"from"`
	To   int64 `json:"to"`
	// IntervalS is 0 when nothing is being recorded.
	IntervalS int64           `json:"intervalS"`
	RetainS   int64           `json:"retainS"`
	Series    []HistorySeries `json:"series"`
}

type HistorySeries struct {
	Family string         `json:"family"`
	Now    *HistoryCounts `json:"now,omitempty"` // nil while the session is down
	Points []HistoryPoint `json:"points"`
}

type HistoryCounts struct {
	Imported  int  `json:"imported"`
	Filtered  *int `json:"filtered"`
	Exported  int  `json:"exported"`
	Preferred int  `json:"preferred"`
}

// HistoryPoint summarises the readings of one bucket. Keeping the lowest and the
// highest is what lets a short drop survive on a chart of several days.
type HistoryPoint struct {
	T         int64        `json:"t"`
	Gap       bool         `json:"gap,omitempty"` // nothing is known between the previous point and this one
	Imported  bucketRange  `json:"imported"`
	Filtered  *bucketRange `json:"filtered"`
	Exported  bucketRange  `json:"exported"`
	Preferred bucketRange  `json:"preferred"`
}

// bucketRange is lowest, highest, latest.
type bucketRange [3]int

func newBucketRange(v int) bucketRange { return bucketRange{v, v, v} }

func (b *bucketRange) add(v int) {
	b[0], b[1], b[2] = min(b[0], v), max(b[1], v), v
}

func historyRange(key string) (string, time.Duration) {
	for _, r := range historyRanges {
		if r.Key == key {
			return r.Key, r.Span
		}
	}
	return historyRanges[0].Key, historyRanges[0].Span
}

func (s *Server) buildPeerHistory(name, rangeKey string, now time.Time) (PeerHistoryView, error) {
	key, span := historyRange(rangeKey)
	from := now.Add(-span)
	c := s.poller.Collection()
	v := PeerHistoryView{
		Name: name, Range: key, From: from.UnixMilli(), To: now.UnixMilli(),
		IntervalS: int64(c.HistoryInterval / time.Second), RetainS: int64(c.HistoryRetain / time.Second),
		Series: []HistorySeries{},
	}
	runs, err := s.poller.RouteHistory(name, from)
	if err != nil {
		return v, err
	}
	for len(runs) > 0 {
		n := 1
		for n < len(runs) && runs[n].Family == runs[0].Family {
			n++
		}
		v.Series = append(v.Series, HistorySeries{Family: runs[0].Family, Points: historyPoints(runs[:n], from, span/historyBuckets)})
		runs = runs[n:]
	}
	if state, ok := s.poller.Snapshot().States[name]; ok && state.Up {
		for _, ch := range state.Channels {
			if ch.RoutesReported {
				v.setNow(ch)
			}
		}
	}
	return v, nil
}

func (v *PeerHistoryView) setNow(ch birdc.ChannelDetail) {
	counts := &HistoryCounts{Imported: ch.RoutesImported, Exported: ch.RoutesExported, Preferred: ch.RoutesPreferred}
	if ch.FilteredReported {
		counts.Filtered = &ch.RoutesFiltered
	}
	for i := range v.Series {
		if v.Series[i].Family == ch.AFI {
			v.Series[i].Now = counts
			return
		}
	}
	v.Series = append(v.Series, HistorySeries{Family: ch.AFI, Now: counts, Points: []HistoryPoint{}})
}

// historyPoints expects the runs of one channel in time order.
func historyPoints(runs []store.RouteRun, from time.Time, width time.Duration) []HistoryPoint {
	points := []HistoryPoint{}
	bucket := int64(-1)
	var last time.Time
	for _, run := range runs {
		add := func(at time.Time) {
			gap := !last.IsZero() && (at.Sub(last) > poller.GapAfter(run.Step) || run.AfterGap && at.Equal(run.From))
			last = at
			if at.Before(from) {
				return
			}
			// Counted from the epoch, so a refresh does not move readings between
			// buckets and make the line shimmer.
			b := at.UnixMilli() / max(1, width.Milliseconds())
			if b != bucket || gap {
				bucket = b
				p := HistoryPoint{T: at.UnixMilli(), Gap: gap, Imported: newBucketRange(run.Imported),
					Exported: newBucketRange(run.Exported), Preferred: newBucketRange(run.Preferred)}
				if run.Filtered.Valid {
					filtered := newBucketRange(int(run.Filtered.Int64))
					p.Filtered = &filtered
				}
				points = append(points, p)
				return
			}
			p := &points[len(points)-1]
			p.T = at.UnixMilli()
			p.Imported.add(run.Imported)
			p.Exported.add(run.Exported)
			p.Preferred.add(run.Preferred)
			if run.Filtered.Valid {
				if p.Filtered == nil {
					filtered := newBucketRange(int(run.Filtered.Int64))
					p.Filtered = &filtered
				} else {
					p.Filtered.add(int(run.Filtered.Int64))
				}
			}
		}
		step := max(run.Step, time.Second)
		at := run.From
		if behind := from.Sub(at); behind > step {
			at = at.Add(behind / step * step)
		}
		// Readings drift off the exact step; To is the one known to be real.
		for ; run.To.Sub(at) > step/2; at = at.Add(step) {
			add(at)
		}
		add(run.To)
	}
	return points
}

func (s *Server) apiPeerHistory(w http.ResponseWriter, r *http.Request) {
	name, rangeKey := r.PathValue("name"), r.URL.Query().Get("range")
	if id := selectedInstanceID(r); id != 0 {
		writeJSON(w, s.remotePeerHistory(r, id, name, rangeKey))
		return
	}
	v, err := s.buildPeerHistory(name, rangeKey, time.Now())
	if err != nil {
		s.log.Error("read route history failed", "error", err)
		v.Err = "Could not read the route history."
	}
	writeJSON(w, v)
}

func (s *Server) remotePeerHistory(r *http.Request, id int64, name, rangeKey string) PeerHistoryView {
	key, _ := historyRange(rangeKey)
	failed := func(msg string) PeerHistoryView {
		return PeerHistoryView{Name: name, Range: key, Err: msg, Series: []HistorySeries{}}
	}
	instance, ok, err := s.store.GetInstance(id)
	if err != nil || !ok {
		return failed("The selected Birdy instance is unavailable.")
	}
	ctx, cancel := context.WithTimeout(r.Context(), 6*time.Second)
	defer cancel()
	body, err := s.remote(instance.BaseURL, instance.Token).FetchPeerHistory(ctx, name, key)
	if err != nil {
		return failed("Could not read the remote route history: " + err.Error())
	}
	var v PeerHistoryView
	if err := json.Unmarshal(body, &v); err != nil || v.Name != name {
		return failed("The remote Birdy returned invalid route history.")
	}
	return v
}
