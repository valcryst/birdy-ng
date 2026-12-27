package web

import (
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"testing"
)

const readOnlyPagesConf = `router id 192.0.2.1;
define NETS = [ 198.51.100.0/24 ];
define ASNS = [ 64500, 64501 ];
define TAG = (64500, 1);
roa4 table roas;
function short() -> bool { return net.len < 8; }
filter edge_in { if short() then reject; accept; }
filter by_source { case source { RTS_STATIC: accept; else: reject; } }
protocol device {}
protocol static own { ipv4; route 198.51.100.0/24 blackhole; }
protocol rpki validator { roa4 { table roas; }; remote 192.0.2.10 port 3323; }
protocol bmp station { station address ip 192.0.2.20 port 1790; }
protocol bgp edge { local as 64500; neighbor 192.0.2.30 as 64501; ipv4 { import filter edge_in; export none; }; }
cli "/run/birdy/bird.ctl";
`

func TestReadOnlyPagesShowObjectsWithoutEditing(t *testing.T) {
	env := policyEnv(t)
	writeAdaptiveFile(t, env.confPath, readOnlyPagesConf)
	adoptValidAdaptiveConfig(t, env)
	lists := []struct{ path, name, view string }{
		{"/policies", "edge_in", "/policies/edge_in/edit"},
		{"/policies", "by_source", "/policies/by_source/edit"},
		{"/policies?tab=functions", "short", "/policies/functions/short/edit"},
		{"/library/prefix-sets", "NETS", "/library/prefix-sets/NETS/edit"},
		{"/library/as-sets", "ASNS", "/library/as-sets/ASNS/edit"},
		{"/library/communities", "TAG", "/library/communities/TAG/edit"},
		{"/library/static-routes", "own", ""},
		{"/rpki", "validator", ""},
		{"/bmp", "station", "/bmp/station/edit"},
		{"/peers", "edge", "/peers/edge/edit"},
	}
	for _, readOnly := range []bool{false, true} {
		env.srv.readOnly = readOnly
		for _, list := range lists {
			row := tableRowNaming(t, env.do(t, http.MethodGet, list.path, nil).Body.String(), list.name)
			view := list.view
			if view == "" {
				if link := regexp.MustCompile(`href="([^"?]+/edit)"`).FindStringSubmatch(row); link != nil {
					view = link[1]
				}
			}
			if view == "" || !strings.Contains(row, `href="`+view+`"`) {
				t.Errorf("read-only=%v: %s does not link %s for viewing: %s", readOnly, list.path, list.name, row)
				continue
			}
			if edits := strings.Contains(row, "icon-edit") || strings.Contains(row, `aria-label="Edit `) || strings.Contains(row, "/delete"); edits == readOnly {
				t.Errorf("read-only=%v: %s offers editing %s = %v", readOnly, list.path, list.name, edits)
			}
			rec := env.do(t, http.MethodGet, view, nil)
			page := rec.Body.String()
			if rec.Code != http.StatusOK || !strings.Contains(page, list.name) {
				t.Errorf("read-only=%v: %s returned %d", readOnly, view, rec.Code)
			}
			if stages := strings.Contains(page, "Stage change"); stages == readOnly {
				t.Errorf("read-only=%v: %s offers to stage = %v", readOnly, view, stages)
			}
		}
	}
	for _, path := range []string{"/library/prefix-sets", "/library/as-sets", "/library/communities", "/rpki", "/bmp"} {
		if page := env.do(t, http.MethodGet, path, nil).Body.String(); strings.Contains(page, `class="btn btn-success" href="`+path+`/new"`) {
			t.Errorf("read-only %s offers a new entry", path)
		}
	}
	rec := env.do(t, http.MethodPost, "/library/prefix-sets/NETS/edit", url.Values{"entries": {"203.0.113.0/24"}, "draftView": {""}})
	if rec.Code != http.StatusForbidden {
		t.Errorf("read-only save returned %d, want 403", rec.Code)
	}
	if _, ok, err := localDrafts(t, env).CurrentDraft(); err != nil || ok {
		t.Errorf("read-only save left a draft: ok=%v err=%v", ok, err)
	}
}
