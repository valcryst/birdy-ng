package web

import (
	"errors"
	"fmt"
	"html"
	"net/http"
	"net/netip"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/valcryst/birdy-ng/internal/birdc"
)

func TestLookingGlassPrefixLinksRunTraceWithDefaultTables(t *testing.T) {
	env := newTestEnv(t, false)
	env.fc.tables = []string{"vrf_a", "vrf_b"}
	env.fc.routes["protocol:edge_v4"] = []birdc.RouteTable{{
		Name: "vrf_a",
		Routes: []birdc.RouteEntry{
			{Network: "192.0.2.0/24", Protocol: "edge_v4", Type: "unicast", Primary: true, LocalPref: "100"},
			{Network: "2001:db8::/32", Protocol: "edge_v6", Type: "blackhole"},
			{Network: "64496"},
		},
	}}
	page := env.do(t, http.MethodGet, "/lg?type=protocol&target=edge_v4", nil)
	if page.Code != http.StatusOK {
		t.Fatalf("Routes page: %d", page.Code)
	}
	body := page.Body.String()
	for _, want := range []string{
		`data-lg-route data-type="unicast" data-protocol="edge_v4" data-best="Best only"`,
		`data-lg-route data-type="blackhole" data-protocol="edge_v6" data-best="Non-best only"`,
		`data-lg-route data-type="" data-protocol="" data-best="Non-best only"`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("missing route filter data: %s", want)
		}
	}
	links := regexp.MustCompile(`class="lg-trace-link" href="([^"]+)"`).FindAllStringSubmatch(body, -1)
	if len(links) != 2 {
		t.Fatalf("got %d trace links, want one per IP prefix", len(links))
	}
	for _, link := range links {
		trace := env.do(t, http.MethodGet, html.UnescapeString(link[1]), nil)
		if trace.Code != http.StatusOK || !strings.Contains(trace.Body.String(), `data-tab="trace" role="tab" aria-selected="true"`) {
			t.Fatalf("link %s did not open the trace tab (HTTP %d)", link[1], trace.Code)
		}
	}
	if want := []string{"protocol:edge_v4", "for:192.0.2.0/24", "for:2001:db8::/32"}; !slices.Equal(env.fc.routeCalls, want) {
		t.Errorf("BIRD lookups: %v, want %v", env.fc.routeCalls, want)
	}
}

type familyRouteRow struct {
	table string
	route birdc.RouteEntry
}

func familyPagedRouteLookup(rows []familyRouteRow) func(string, birdc.RoutePageQuery) (birdc.RoutePage, error) {
	return func(_ string, query birdc.RoutePageQuery) (birdc.RoutePage, error) {
		matched := make([]familyRouteRow, 0, len(rows))
		for _, row := range rows {
			prefix, err := netip.ParsePrefix(row.route.Network)
			if err != nil {
				continue
			}
			if query.Family == birdc.RouteFamilyIPv4 && !prefix.Addr().Is4() {
				continue
			}
			if query.Family == birdc.RouteFamilyIPv6 && !prefix.Addr().Is6() {
				continue
			}
			matched = append(matched, row)
		}
		start := min(query.Offset, len(matched))
		end := min(start+query.Limit, len(matched))
		page := birdc.RoutePage{HasMore: end < len(matched)}
		for _, row := range matched[start:end] {
			addFamilyRouteRow(&page, row)
		}
		return page, nil
	}
}

func addFamilyRouteRow(page *birdc.RoutePage, row familyRouteRow) {
	for i := range page.Tables {
		if page.Tables[i].Name == row.table {
			page.Tables[i].Routes = append(page.Tables[i].Routes, row.route)
			return
		}
	}
	page.Tables = append(page.Tables, birdc.RouteTable{Name: row.table, Routes: []birdc.RouteEntry{row.route}})
}

func mixedFamilyRouteRows() []familyRouteRow {
	rows := make([]familyRouteRow, 0, 110)
	for i := range 55 {
		rows = append(rows, familyRouteRow{"master4", birdc.RouteEntry{
			Network: fmt.Sprintf("10.0.%d.0/24", i), Protocol: "iBGP_SR7_V4", Type: "unicast",
		}})
	}
	rows = append(rows, familyRouteRow{"master6", birdc.RouteEntry{
		Network: "2001:db8::/32", Protocol: "iBGP_SR7_V4", Type: "unicast",
	}})
	for i := 1; i < 55; i++ {
		rows = append(rows, familyRouteRow{"master6", birdc.RouteEntry{
			Network: fmt.Sprintf("2001:db8:%x::/48", i), Protocol: "iBGP_SR7_V4", Type: "unicast",
		}})
	}
	return rows
}

func assertPageStrings(t *testing.T, body string, want, absent []string) {
	t.Helper()
	for _, s := range want {
		if !strings.Contains(body, s) {
			t.Errorf("page lacks %q", s)
		}
	}
	for _, s := range absent {
		if strings.Contains(body, s) {
			t.Errorf("page carries %q", s)
		}
	}
}

func nextPagerQuery(t *testing.T, body string) url.Values {
	t.Helper()
	match := regexp.MustCompile("href=\"([^\"]+)\" rel=\"next\"").FindStringSubmatch(body)
	if len(match) != 2 {
		t.Fatalf("page has no next link: %s", body)
	}
	link, err := url.Parse(html.UnescapeString(match[1]))
	if err != nil {
		t.Fatalf("next link %q: %v", match[1], err)
	}
	return link.Query()
}

func TestLookingGlassFamilyFiltersBeforePaging(t *testing.T) {
	env := newTestEnv(t, false)
	env.fc.routeLookup = familyPagedRouteLookup(mixedFamilyRouteRows())

	page := env.do(t, http.MethodGet, "/lg?tab=routes&type=protocol&target=iBGP_SR7_V4&all=1&family=ipv6", nil)
	if page.Code != http.StatusOK {
		t.Fatalf("Routes page: %d", page.Code)
	}
	if want := []string{"protocol:iBGP_SR7_V4"}; !slices.Equal(env.fc.routeCalls, want) {
		t.Fatalf("BIRD lookups: %v, want %v", env.fc.routeCalls, want)
	}
	wantQuery := birdc.RoutePageQuery{All: true, Family: birdc.RouteFamilyIPv6, Offset: 0, Limit: 50, WithTotal: true}
	if got := env.fc.routeQueries[0]; got != wantQuery {
		t.Errorf("BIRD query = %+v, want %+v", got, wantQuery)
	}
	body := page.Body.String()
	assertPageStrings(t, body, []string{
		"2001:db8::/32",
		"rows 1–50 · more available",
		"id=\"family\" name=\"family\"",
		"<option value=\"ipv4\" >IPv4</option>",
		"<option value=\"ipv6\" selected>IPv6</option>",
	}, []string{"10.0.0.0/24"})
	wantLink := url.Values{
		"all": {"1"}, "family": {"ipv6"}, "limit": {"50"}, "offset": {"50"},
		"tab": {"routes"}, "target": {"iBGP_SR7_V4"}, "type": {"protocol"},
	}
	if got := nextPagerQuery(t, body); got.Encode() != wantLink.Encode() {
		t.Errorf("next link query = %q, want %q", got.Encode(), wantLink.Encode())
	}
}

func TestLookingGlassFamilySelectionSurvivesEmptyAndError(t *testing.T) {
	for _, tc := range []struct {
		name        string
		family      string
		queryFamily birdc.RouteFamily
		setup       func(*testEnv)
		want        []string
		absent      []string
	}{
		{
			name: "empty result", family: "ipv4", queryFamily: birdc.RouteFamilyIPv4,
			want: []string{
				"No matching routes. Try All families",
				"<option value=\"ipv4\" selected>IPv4</option>",
				"<option value=\"ipv6\" >IPv6</option>",
			},
			absent: []string{"card-danger"},
		},
		{
			name: "BIRD error", family: "ipv6", queryFamily: birdc.RouteFamilyIPv6,
			setup: func(env *testEnv) { env.fc.routeErr = errors.New("birdc: connect failed") },
			want: []string{
				"birdc: connect failed",
				"<option value=\"ipv6\" selected>IPv6</option>",
				"<option value=\"ipv4\" >IPv4</option>",
			},
			absent: []string{"No matching routes"},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			env := newTestEnv(t, false)
			if tc.setup != nil {
				tc.setup(env)
			}
			page := env.do(t, http.MethodGet, "/lg?type=protocol&target=iBGP_SR7_V4&family="+tc.family, nil)
			if page.Code != http.StatusOK {
				t.Fatalf("Routes page: %d", page.Code)
			}
			if got := env.fc.routeQueries[0]; got.Family != tc.queryFamily || got.Offset != 0 {
				t.Errorf("BIRD query = %+v, want family %v at offset 0", got, tc.queryFamily)
			}
			body := page.Body.String()
			assertPageStrings(t, body, tc.want, append(tc.absent, "data-route-filter=\"family\""))
		})
	}
}
