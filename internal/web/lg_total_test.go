package web

import (
	"fmt"
	"math"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/valcryst/birdy-ng/internal/birdc"
	"github.com/valcryst/birdy-ng/internal/federation"
)

func intPtr(n int) *int { return &n }

func totalPagedLookup(total *int) func(string, birdc.RoutePageQuery) (birdc.RoutePage, error) {
	return func(_ string, q birdc.RoutePageQuery) (birdc.RoutePage, error) {
		page := birdc.RoutePage{Tables: []birdc.RouteTable{{Name: "master4", Routes: []birdc.RouteEntry{{Network: "203.0.113.0/24"}}}}}
		if q.WithTotal {
			page.Total = total
			page.HasMore = total != nil && *total > q.Offset+1
		}
		return page, nil
	}
}

func TestLookingGlassTotalIsAskedOnlyByTheRoutesTabAndTotalParameter(t *testing.T) {
	env := newTestEnv(t, false)
	env.fc.routeLookup = totalPagedLookup(intPtr(1))
	for _, tc := range []struct {
		path      string
		wantTotal bool
	}{
		{"/lg?tab=routes&type=protocol&target=edge_v4", true},
		{"/api/lg?type=protocol&target=edge_v4", false},
		{"/api/lg?type=protocol&target=edge_v4&total=1", true},
		{"/lg?tab=trace&type=for&target=203.0.113.0%2F24", false},
	} {
		env.fc.routeQueries = nil
		env.do(t, http.MethodGet, tc.path, nil)
		if len(env.fc.routeQueries) != 1 || env.fc.routeQueries[0].WithTotal != tc.wantTotal {
			t.Errorf("%s: BIRD queries = %+v, want WithTotal %t", tc.path, env.fc.routeQueries, tc.wantTotal)
		}
	}
}

func TestLookingGlassAPIReportsTheLocalTotalOnlyWhenKnown(t *testing.T) {
	env := newTestEnv(t, false)
	env.fc.routeLookup = totalPagedLookup(intPtr(1))
	known := env.do(t, http.MethodGet, "/api/lg?type=protocol&target=edge_v4&total=1", nil).Body.String()
	if !strings.Contains(known, `"total":1`) {
		t.Errorf("answer = %s, want total 1", known)
	}
	if plain := env.do(t, http.MethodGet, "/api/lg?type=protocol&target=edge_v4", nil).Body.String(); strings.Contains(plain, `"total"`) {
		t.Errorf("answer = %s, want no total unless asked", plain)
	}
	env.fc.routeLookup = totalPagedLookup(nil)
	if unknown := env.do(t, http.MethodGet, "/api/lg?type=protocol&target=edge_v4&total=1", nil).Body.String(); strings.Contains(unknown, `"total"`) {
		t.Errorf("answer = %s, want the total omitted when BIRD could not count", unknown)
	}
}

func TestLookingGlassPagerKeepsRangeSummaryWithKnownTotal(t *testing.T) {
	env := newTestEnv(t, false)
	env.fc.routeLookup = totalPagedLookup(intPtr(251))
	req := httptest.NewRequest(http.MethodGet, "/lg?type=protocol&target=edge_v4&offset=50&limit=50&family=ipv4", nil)
	v := env.srv.runRoutesTab(req)
	if v.Total == nil || *v.Total != 251 || v.Pager.Total != 251 {
		t.Fatalf("total = %v, pager total = %d, want 251", v.Total, v.Pager.Total)
	}
	if got, want := v.Pager.Summary(), "rows 51–51 · more available"; got != want {
		t.Errorf("summary = %q, want %q", got, want)
	}
	if got := v.Pager.TotalPages(); got != 6 {
		t.Errorf("total pages = %d, want 6", got)
	}
}

func TestAcceptTotalDropsWhatThePageContradicts(t *testing.T) {
	page := func(offset, shown int, more bool) LGView {
		routes := make([]lgRoute, shown)
		return LGView{WantTotal: true, Offset: offset, HasMore: more, Tables: []lgTable{{Routes: routes}}}
	}
	for _, tc := range []struct {
		name  string
		view  LGView
		total *int
		want  int
	}{
		{"last page is exact", page(50, 10, false), intPtr(60), 60},
		{"more pages follow", page(0, 50, true), intPtr(120), 120},
		{"empty result", page(0, 0, false), intPtr(0), 0},
		{"page past the end", page(100, 0, false), intPtr(60), 60},
		{"unknown", page(0, 10, false), nil, -1},
		{"negative", page(0, 10, false), intPtr(-4), -1},
		{"below the rows shown", page(50, 10, false), intPtr(30), -1},
		{"last page claims more rows", page(50, 10, false), intPtr(75), -1},
		{"more pages but no more rows", page(0, 50, true), intPtr(50), -1},
		{"page past the end claims a larger total", page(100, 0, false), intPtr(500), -1},
		{"huge total on a page with more", page(0, 50, true), intPtr(math.MaxInt), math.MaxInt},
		{"huge total cannot be the last page", page(0, 50, false), intPtr(math.MaxInt), -1},
		{"huge total past the end", page(100, 0, false), intPtr(math.MaxInt), -1},
		{"huge offset below the total", page(math.MaxInt-10, 5, false), intPtr(0), -1},
		{"huge offset, exact end", page(math.MaxInt-10, 5, false), intPtr(math.MaxInt - 5), math.MaxInt - 5},
		{"total equals the offset past the end", page(100, 0, false), intPtr(100), 100},
		{"total one below the offset past the end", page(100, 0, false), intPtr(99), 99},
		{"total one above the offset past the end", page(100, 0, false), intPtr(101), -1},
		{"last page total one short", page(50, 10, false), intPtr(59), -1},
		{"last page total one over", page(50, 10, false), intPtr(61), -1},
		{"more pages total at the shown end", page(0, 50, true), intPtr(50), -1},
		{"more pages total one past the shown end", page(0, 50, true), intPtr(51), 51},
		{"not asked for", func() LGView { v := page(0, 10, false); v.WantTotal = false; return v }(), intPtr(10), -1},
	} {
		got := acceptTotal(tc.total, tc.view)
		if (tc.want < 0) != (got == nil) || (got != nil && *got != tc.want) {
			t.Errorf("%s: accepted %v, want %d", tc.name, got, tc.want)
		}
	}
}

func lgTotalAnswer(offset int, hasMore bool, extra string) string {
	return fmt.Sprintf(`{"type":"protocol","target":"remote_v4","all":false,"offset":%d,"limit":50,"ran":true,"hasMore":%t%s,`+
		`"tables":[{"Name":"master4","Routes":[{"Network":"203.0.113.0/24","Protocol":"remote_v4"}]}]}`, offset, hasMore, extra)
}

func TestRemoteLookingGlassTotalIsTakenWhenPlausibleAndIgnoredOtherwise(t *testing.T) {
	for _, tc := range []struct {
		name    string
		answer  string
		hasMore bool
		want    string
	}{
		{"known", lgTotalAnswer(50, true, `,"total":251`), true, "251"},
		{"old remote omits it", lgTotalAnswer(50, true, ""), true, ""},
		{"null", lgTotalAnswer(50, true, `,"total":null`), true, ""},
		{"impossible", lgTotalAnswer(50, true, `,"total":10`), true, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			env := newRemoteSelectionEnv(t, newAnsweringLookingGlassTarget(t, tc.answer))
			page := env.do(t, http.MethodGet, "/lg?type=protocol&target=remote_v4&offset=50&limit=50").Body.String()
			if strings.Contains(page, remoteLGFailure) || !strings.Contains(page, "203.0.113.0/24") || !strings.Contains(page, "rows 51–51 · more available") {
				t.Fatalf("the page was not kept intact: %s", page)
			}
			if known := strings.Contains(page, "offset=250"); known != (tc.want != "") {
				t.Errorf("last-page link present = %t, want %t", known, tc.want != "")
			}
		})
	}
}

func TestRemoteLookingGlassAsksForTheTotalWithinAShortBudget(t *testing.T) {
	counted := LGView{Type: "for", WantTotal: true}
	if got := remoteLookingGlassTimeout(counted); got != federation.LookingGlassCountTimeout {
		t.Errorf("counted budget = %v, want 10s", got)
	}
	if got := remoteLookingGlassTimeout(LGView{Type: "for"}); got != 6*time.Second {
		t.Errorf("plain budget = %v, want 6s", got)
	}
	if got := lookingGlassQuery(counted); got.Get("total") != "1" {
		t.Errorf("query = %s, want total=1", url.Values(got).Encode())
	}
}
