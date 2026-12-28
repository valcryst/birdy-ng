package web

import "strings"

type breadcrumbStep struct {
	Label, Path string
	Last        bool
}

// breadcrumbTrails names the pages as the sidebar does, keyed by the Active value
// that marks the sidebar entry.
var breadcrumbTrails = map[string][]breadcrumbStep{
	"lg":                    {{Label: "Looking Glass", Path: "/lg"}},
	"lookup":                {{Label: "Network Lookup", Path: "/lookup"}},
	"timeline":              {{Label: "Timeline", Path: "/timeline"}},
	"peers/all":             {{Label: "BGP Peers", Path: "/peers"}, {Label: "Peers", Path: "/peers"}},
	"peers/new":             {{Label: "BGP Peers", Path: "/peers"}, {Label: "Peers", Path: "/peers"}},
	"peers/templates":       {{Label: "BGP Peers", Path: "/peers"}, {Label: "Templates", Path: "/peers/templates"}},
	"policies/filters":      {{Label: "Policies", Path: "/policies"}, {Label: "Filters", Path: "/policies"}},
	"policies/functions":    {{Label: "Policies", Path: "/policies"}, {Label: "Functions", Path: "/policies?tab=functions"}},
	"policies/pipes":        {{Label: "Policies", Path: "/policies"}, {Label: "Pipes", Path: "/policies/pipes"}},
	"library/prefix-sets":   {{Label: "Library", Path: "/library/prefix-sets"}, {Label: "Prefix sets", Path: "/library/prefix-sets"}},
	"library/as-sets":       {{Label: "Library", Path: "/library/prefix-sets"}, {Label: "AS sets", Path: "/library/as-sets"}},
	"library/communities":   {{Label: "Library", Path: "/library/prefix-sets"}, {Label: "Communities", Path: "/library/communities"}},
	"library/static-routes": {{Label: "Library", Path: "/library/prefix-sets"}, {Label: "Static routes", Path: "/library/static-routes"}},
	"internal/kernel":       {{Label: "Internal", Path: "/internal/kernel"}, {Label: "Kernel", Path: "/internal/kernel"}},
	"internal/device":       {{Label: "Internal", Path: "/internal/kernel"}, {Label: "Device", Path: "/internal/device"}},
	"internal/direct":       {{Label: "Internal", Path: "/internal/kernel"}, {Label: "Direct", Path: "/internal/direct"}},
	"changes/candidate":     {{Label: "Changes", Path: "/changes"}, {Label: "Candidate", Path: "/changes"}},
	"changes/history":       {{Label: "Changes", Path: "/changes"}, {Label: "Apply history", Path: "/changes/history"}},
	"rpki":                  {{Label: "RPKI", Path: "/rpki"}},
	"bmp":                   {{Label: "BMP", Path: "/bmp"}},
	"settings":              {{Label: "Settings", Path: "/settings"}},
	"updates":               {{Label: "Updates", Path: "/updates"}},
	"instances":             {{Label: "Instances", Path: "/instances"}},
	"profile":               {{Label: "Profile", Path: "/profile"}},
}

// breadcrumb drops the link of a step the selected remote instance does not serve.
func breadcrumb(view any, active string) []breadcrumbStep {
	trail := append([]breadcrumbStep(nil), breadcrumbTrails[active]...)
	remote := isRemoteView(view)
	for i := range trail {
		path, _, _ := strings.Cut(trail[i].Path, "?")
		if remote && !remoteLinkServed(path) {
			trail[i].Path = ""
		}
		trail[i].Last = i == len(trail)-1
	}
	return trail
}
