package web

import (
	"net/http"
	"strings"
	"testing"

	"github.com/valcryst/birdy-ng/internal/store"
)

func TestTimelineFiltersBeforePagination(t *testing.T) {
	env := newTestEnv(t, false)
	for _, row := range []struct{ kind, protocol, message string }{
		{store.EventFlap, "edge_alpha", "older-match"},
		{store.EventSessionDown, "edge_alpha", "different-severity"},
		{store.EventFlap, "edge_alpha", "newer-match"},
		{store.EventLimitHit, "edge_alpha", "different-kind"},
		{store.EventFlap, "edge_beta", "different-peer"},
		{store.EventSessionUp, "edge_gamma", "recovery"},
	} {
		if err := env.store.InsertEvent(row.kind, row.protocol, row.message); err != nil {
			t.Fatal(err)
		}
	}

	const filter = "?kind=flap&protocol=edge_alpha&severity=warn&limit=1"
	for _, tc := range []struct{ query, want, other string }{
		{filter, "newer-match", "older-match"},
		{filter + "&offset=1", "older-match", "newer-match"},
	} {
		page := env.do(t, http.MethodGet, "/timeline"+tc.query, nil).Body.String()
		if !strings.Contains(page, tc.want) {
			t.Errorf("%s is missing %q", tc.query, tc.want)
		}
		for _, absent := range []string{tc.other, "different-severity", "different-kind", "different-peer", "recovery", "/static/timeline.js"} {
			if strings.Contains(page, absent) {
				t.Errorf("%s unexpectedly contains %q", tc.query, absent)
			}
		}
		for _, expected := range []string{
			`<span class="badge badge-warning">warn</span>`,
			`value="flap" selected`, `value="edge_alpha" selected`, `value="warn" selected`,
			`protocol=edge_alpha&amp;severity=warn`,
			`<option value="edge_gamma">`,
		} {
			if !strings.Contains(page, expected) {
				t.Errorf("%s is missing %q", tc.query, expected)
			}
		}
	}

	empty := env.do(t, http.MethodGet, "/timeline?kind=flap&severity=error", nil).Body.String()
	if !strings.Contains(empty, `>No events match these filters. <a href="/timeline">Clear filters</a>`) {
		t.Error("an empty filter result needs its own message and a way to clear the filters")
	}

	for severity, want := range map[string][]string{
		"error": {"different-severity"},
		"warn":  {"different-peer", "different-kind", "newer-match", "older-match"},
		"info":  {"recovery"},
	} {
		got := eventsVia(t, env, "?severity="+severity, "")
		if len(got) != len(want) {
			t.Errorf("%s: got %d events, want %d", severity, len(got), len(want))
			continue
		}
		for i, event := range got {
			if event.Message != want[i] {
				t.Errorf("%s event %d: got %q, want %q", severity, i, event.Message, want[i])
			}
		}
	}
}

func TestRemoteTimelineFiltersTheFetchedEvents(t *testing.T) {
	env := newRemoteSelectionEnv(t, newRemoteFederationTarget(t))
	for _, tc := range []struct{ query, want, absent string }{
		{"?kind=session_up&protocol=remote_v4&severity=info", "remote event", localOnlyEvent},
		{"?severity=error", "No events match these filters.", "remote event"},
	} {
		page := env.do(t, http.MethodGet, "/timeline"+tc.query).Body.String()
		if !strings.Contains(page, tc.want) || strings.Contains(page, tc.absent) {
			t.Errorf("remote timeline %s must include %q and exclude %q", tc.query, tc.want, tc.absent)
		}
		if !strings.Contains(page, `<option value="remote_v4"`) {
			t.Error("remote filter options should come from the fetched events before filtering")
		}
	}
}
