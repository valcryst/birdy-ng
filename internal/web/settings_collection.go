package web

import (
	"fmt"
	"net/http"
	"strconv"
	"time"

	"github.com/valcryst/birdy-ng/internal/poller"
)

type collectionField struct {
	Name, Label, Hint, Help string
	Choices                 []collectionChoice
}

type collectionChoice struct {
	Value, Label string
	Selected     bool
}

var (
	pollIntervals    = []time.Duration{5 * time.Second, 10 * time.Second, 15 * time.Second, 30 * time.Second, time.Minute}
	historyIntervals = []time.Duration{0, time.Minute, 5 * time.Minute}
	historyRetains   = []time.Duration{6 * time.Hour, 12 * time.Hour, 24 * time.Hour, 72 * time.Hour, 7 * 24 * time.Hour}
)

func collectionLabel(d time.Duration) string {
	unit := func(n time.Duration, name string) string {
		if n == 1 {
			return "1 " + name
		}
		return fmt.Sprintf("%d %ss", n, name)
	}
	switch {
	case d >= 24*time.Hour && d%(24*time.Hour) == 0:
		return unit(d/(24*time.Hour), "day")
	case d >= time.Hour && d%time.Hour == 0:
		return unit(d/time.Hour, "hour")
	case d >= time.Minute && d%time.Minute == 0:
		return unit(d/time.Minute, "minute")
	case d >= time.Second && d%time.Second == 0:
		return unit(d/time.Second, "second")
	}
	return d.String()
}

// A server flag may hold a value
// that is not offered; it stays selectable as the empty value, so saving another field
// does not silently replace it.
func collectionChoices(offered []time.Duration, current time.Duration, zero string) []collectionChoice {
	label := func(d time.Duration) string {
		if d == 0 {
			return zero
		}
		return collectionLabel(d)
	}
	var out []collectionChoice
	found := false
	for _, d := range offered {
		found = found || d == current
		out = append(out, collectionChoice{Value: strconv.Itoa(int(d / time.Second)), Label: label(d), Selected: d == current})
	}
	if !found {
		out = append([]collectionChoice{{Label: label(current) + " (server flag)", Selected: true}}, out...)
	}
	return out
}

func (v SettingsView) CollectionFields() []collectionField {
	return []collectionField{
		{Name: "pollInterval", Label: "Poll BIRD every",
			Hint:    "Session state, counters and alerts are up to this old.",
			Help:    "Each poll asks BIRD for its protocol list and for the details of every BGP session that is up. A longer interval means fewer queries on a router with many peers, but a session change is noticed and alerted later.",
			Choices: collectionChoices(pollIntervals, v.Collection.PollInterval, "")},
		{Name: "historyInterval", Label: "Record route counts",
			Hint:    "Uses the counts from the last poll, without extra BIRD queries.",
			Help:    "Imported, filtered, exported and preferred routes per BGP channel, for the chart on the peer page. Unchanged counts take no extra space. Readings are written to the database together every five minutes. Off keeps what is already recorded until it expires.",
			Choices: collectionChoices(historyIntervals, v.Collection.HistoryInterval, "Off")},
		{Name: "historyRetain", Label: "Keep history for",
			Hint:    "Older readings are deleted every hour.",
			Help:    "A shorter time takes effect with the next poll and deletes what is older for good.",
			Choices: collectionChoices(historyRetains, v.Collection.HistoryRetain, "Forever")},
	}
}

func (s *Server) handleSettingsCollection(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		http.Error(w, "bad form", http.StatusBadRequest)
		return
	}
	saved, err := s.store.GetCollectionSettings()
	if err != nil {
		s.serverError(w, "read collection settings", err)
		return
	}
	for _, f := range []struct {
		name    string
		offered []time.Duration
		target  **time.Duration
	}{
		{"pollInterval", pollIntervals, &saved.PollInterval},
		{"historyInterval", historyIntervals, &saved.HistoryInterval},
		{"historyRetain", historyRetains, &saved.HistoryRetain},
	} {
		value := r.FormValue(f.name)
		if value == "" {
			*f.target = nil
			continue
		}
		var chosen *time.Duration
		for _, d := range f.offered {
			if value == strconv.Itoa(int(d/time.Second)) {
				chosen = &d
			}
		}
		if chosen == nil {
			http.Error(w, "unknown value for "+f.name, http.StatusBadRequest)
			return
		}
		*f.target = chosen
	}
	if err := s.store.SaveCollectionSettings(saved); err != nil {
		s.serverError(w, "save collection settings", err)
		return
	}
	before := s.poller.Collection()
	after := poller.StoredCollection(s.collectionFlags, saved)
	s.poller.SetCollection(after)
	if before != after {
		s.audit(r, "updated monitoring: "+describeCollection(after))
	}
	s.settingsRedirect(w, r, "monitoring", "Monitoring settings saved")
}

func describeCollection(c poller.Collection) string {
	history := "route history off"
	if c.HistoryInterval > 0 {
		history = "route history every " + collectionLabel(c.HistoryInterval)
	}
	keep := "kept forever"
	if c.HistoryRetain > 0 {
		keep = "kept for " + collectionLabel(c.HistoryRetain)
	}
	return "poll every " + collectionLabel(c.PollInterval) + ", " + history + ", " + keep
}
