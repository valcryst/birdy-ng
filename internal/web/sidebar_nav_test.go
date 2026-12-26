package web

import (
	"net/http"
	"strings"
	"testing"
)

// Check the section highlight separately from the current link: a form can
// belong to a section without having its own sidebar entry.
func TestSidebarMarksThePageYouAreOn(t *testing.T) {
	tests := []struct {
		path, group, entry string
	}{
		{"/peers", "BGP Peers", "/peers"},
		{"/peers/new", "BGP Peers", ""},
		{"/peers/templates", "BGP Peers", "/peers/templates"},
		{"/peers/templates/new", "BGP Peers", "/peers/templates"},
		{"/policies", "Policies", "/policies"},
		{"/policies/new", "Policies", "/policies"},
		{"/policies/pipes", "Policies", "/policies/pipes"},
		{"/library/prefix-sets", "Library", "/library/prefix-sets"},
		{"/library/prefix-sets/new", "Library", "/library/prefix-sets"},
		{"/library/as-sets", "Library", "/library/as-sets"},
		{"/library/as-sets/new", "Library", "/library/as-sets"},
		{"/library/communities", "Library", "/library/communities"},
		{"/library/communities/new", "Library", "/library/communities"},
		{"/library/static-routes", "Library", "/library/static-routes"},
		{"/library/static-routes/new", "Library", "/library/static-routes"},
		{"/internal/kernel", "Internal", "/internal/kernel"},
		{"/internal/device", "Internal", "/internal/device"},
		{"/internal/direct", "Internal", "/internal/direct"},
		{"/changes", "Changes", "/changes"},
		{"/changes/history", "Changes", "/changes/history"},
	}
	env := newTestEnv(t, false)
	for _, tt := range tests {
		t.Run(tt.path, func(t *testing.T) {
			rec := env.do(t, http.MethodGet, tt.path, nil)
			if rec.Code != http.StatusOK {
				t.Fatalf("%s answered %d, want 200", tt.path, rec.Code)
			}
			body := rec.Body.String()
			if !strings.Contains(body, `title="`+tt.group+`" class="active"`) {
				t.Errorf("%s does not tint the %s group", tt.path, tt.group)
			}
			subnav := sidebarSubnav(t, body)
			if tt.entry == "" {
				if strings.Contains(subnav, `aria-current="page"`) {
					t.Errorf("%s has no sidebar entry to mark as current: %s", tt.path, subnav)
				}
				return
			}
			if got := strings.Count(subnav, `aria-current="page"`); got != 1 {
				t.Fatalf("%s marks %d entries as current, want 1: %s", tt.path, got, subnav)
			}
			if !strings.Contains(subnav, `href="`+tt.entry+`" class="active" aria-current="page"`) {
				t.Errorf("%s does not mark %s as the current entry: %s", tt.path, tt.entry, subnav)
			}
		})
	}
}

func TestAdaptivePolicySidebar(t *testing.T) {
	env := policyEnv(t)
	for _, tt := range []struct{ path, current string }{
		{"/policies", "/policies"},
		{"/policies/new", "/policies"},
		{"/policies/new?custom=1", "/policies"},
		{"/policies/orphan_export/edit", "/policies"},
		{"/policies?tab=functions", "/policies?tab=functions"},
		{"/policies/functions/new", "/policies?tab=functions"},
		{"/policies/functions/lab_helper/edit", "/policies?tab=functions"},
		{"/policies/pipes", "/policies/pipes"},
	} {
		t.Run(tt.path, func(t *testing.T) {
			rec := env.do(t, http.MethodGet, tt.path, nil)
			if rec.Code != http.StatusOK {
				t.Fatalf("status = %d, want 200", rec.Code)
			}
			subnav := sidebarSubnav(t, rec.Body.String())
			for _, entry := range []struct{ path, label string }{
				{"/policies", "Filters"},
				{"/policies?tab=functions", "Functions"},
				{"/policies/pipes", "Pipes"},
			} {
				link := `href="` + entry.path + `"`
				if entry.path == tt.current {
					link += ` class="active" aria-current="page"`
				}
				if !strings.Contains(subnav, link+">"+entry.label+"</a>") {
					t.Errorf("missing %s link: %s", entry.label, subnav)
				}
			}
			if strings.Count(subnav, "<a ") != 3 {
				t.Errorf("unexpected Policy sidebar entries: %s", subnav)
			}
		})
	}
}

// A sub-navigation names pages of its own group: /changes belongs to the Changes
// group, so a shortcut there could never be the entry the page is on.
func TestPeersSubnavStaysInsideThePeersGroup(t *testing.T) {
	env := newTestEnv(t, false)
	rec := env.do(t, http.MethodGet, "/peers", nil)
	body := rec.Body.String()
	subnav := sidebarSubnav(t, body)
	if strings.Contains(subnav, `href="/changes"`) {
		t.Errorf("the peers sub-navigation links into the changes group: %s", subnav)
	}
	if !strings.Contains(subnav, `>Peers</a>`) || strings.Contains(subnav, `href="/peers/new"`) {
		t.Errorf("unexpected Peers sidebar entries: %s", subnav)
	}
	if !strings.Contains(body, `class="btn btn-success" href="/peers/new"`) {
		t.Error("the Peers page is missing its Add peer button")
	}
}

// sidebarSubnav cuts the open sub-navigation out of a page, so a marker in the
// group links or elsewhere on the page cannot pass for one inside it.
func sidebarSubnav(t *testing.T, body string) string {
	t.Helper()
	const open = `<div class="sidebar-subnav">`
	start := strings.Index(body, open)
	if start < 0 {
		t.Fatal("the sidebar rendered no sub-navigation")
	}
	rest := body[start:]
	end := strings.Index(rest, "</div>")
	if end < 0 {
		t.Fatal("the sidebar sub-navigation is unterminated")
	}
	return rest[:end]
}
