package web

import (
	"html"
	"net/http"
	"regexp"
	"strings"
	"testing"
)

var markup = regexp.MustCompile(`<[^>]*>`)

func breadcrumbText(t *testing.T, page string) string {
	t.Helper()
	_, rest, found := strings.Cut(page, `<div class="breadcrumb">`)
	if !found {
		t.Fatal("the page has no breadcrumb")
	}
	trail, _, _ := strings.Cut(rest, `</div>`)
	return html.UnescapeString(markup.ReplaceAllString(trail, ""))
}

func TestBreadcrumbFollowsTheSidebar(t *testing.T) {
	tests := map[string]string{
		"/lg":                      "Looking Glass",
		"/timeline":                "Timeline",
		"/lookup":                  "Network Lookup",
		"/peers":                   "BGP Peers/Peers",
		"/peers/new":               "BGP Peers/Peers/new",
		"/peers/templates":         "BGP Peers/Templates",
		"/peers/templates/new":     "BGP Peers/Templates/new",
		"/policies":                "Policies/Filters",
		"/policies/new":            "Policies/Filters/new",
		"/policies/pipes":          "Policies/Pipes",
		"/library/prefix-sets":     "Library/Prefix sets",
		"/library/as-sets":         "Library/AS sets",
		"/library/communities":     "Library/Communities",
		"/library/communities/new": "Library/Communities/new",
		"/library/static-routes":   "Library/Static routes",
		"/internal/device":         "Internal/Device",
		"/changes":                 "Changes/Candidate",
		"/changes/history":         "Changes/Apply history",
		"/rpki":                    "RPKI",
		"/bmp/new":                 "BMP/new",
		"/settings":                "Settings",
		"/alerts/new":              "Settings/Alerts/new",
		"/updates":                 "Updates",
		"/instances":               "Instances",
		"/profile":                 "Profile",
	}
	env := newTestEnv(t, false)
	for path, want := range tests {
		if got := breadcrumbText(t, env.do(t, http.MethodGet, path, nil).Body.String()); got != want {
			t.Errorf("%s: breadcrumb %q, want %q", path, got, want)
		}
	}
}

func TestAdaptiveBreadcrumbNamesFunctions(t *testing.T) {
	env, _ := newAdaptiveEnv(t)
	for path, want := range map[string]string{
		"/policies?tab=functions": "Policies/Functions",
		"/policies/functions/new": "Policies/Functions/new function",
	} {
		if got := breadcrumbText(t, env.do(t, http.MethodGet, path, nil).Body.String()); got != want {
			t.Errorf("%s: breadcrumb %q, want %q", path, got, want)
		}
	}
}

func TestRemoteBreadcrumbLinksOnlyServedPages(t *testing.T) {
	view := bmpView{remoteState: remoteState{Remote: true}}
	for active := range breadcrumbTrails {
		for _, step := range breadcrumb(view, active) {
			path, _, _ := strings.Cut(step.Path, "?")
			if path != "" && !remoteLinkServed(path) {
				t.Errorf("%s links to %s, which a remote view cannot open", active, path)
			}
		}
	}
}
