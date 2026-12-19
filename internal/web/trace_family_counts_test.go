package web

import (
	"net/http"
	"strings"
	"testing"

	"github.com/valcryst/birdy-ng/internal/birdc"
)

func familyRoute(network, protocol, path string) birdc.RouteEntry {
	return birdc.RouteEntry{Network: network, Protocol: protocol, Primary: true, Attrs: []string{"BGP.as_path: " + path}}
}

// A table name does not state the family, and the count is of route entries:
// two paths to one prefix count twice. Keeping the graph data proves the
// selection script still has its routes without the rows.
func TestTraceOriginShowsFamilyCountsInsteadOfRows(t *testing.T) {
	env := newTestEnv(t, false)
	env.fc.routes["origin:64496:0@"] = []birdc.RouteTable{
		{Name: "master4", Routes: []birdc.RouteEntry{
			familyRoute("203.0.113.0/24", "edge_a", "64500 64496"),
			familyRoute("203.0.113.0/24", "edge_b", "64501 64496"),
			familyRoute("2001:db8:1::/48", "edge_c", "64502 64496"),
		}},
		{Name: "master6", Routes: []birdc.RouteEntry{
			familyRoute("2001:db8:2::/48", "edge_d", "64500 64496"),
			familyRoute("2001:db8:3::/48", "edge_e", "64503 64496"),
		}},
	}

	rec := env.do(t, http.MethodGet, "/lg?tab=trace&type=origin&target=AS64496", nil)
	page := rec.Body.String()
	if rec.Code != http.StatusOK {
		t.Fatalf("GET the ASN trace: %d", rec.Code)
	}
	for _, want := range []string{
		`<dt class="mono">IPv4</dt><dd><b class="mono">2</b> routes</dd>`,
		`<dt class="mono">IPv6</dt><dd><b class="mono">3</b> routes</dd>`,
	} {
		if !strings.Contains(page, want) {
			t.Errorf("the page does not contain %q", want)
		}
	}
	if strings.Contains(page, "data-trace-route=") || strings.Contains(page, `id="trace-routes"`) {
		t.Error("an ASN trace lists route rows")
	}
	if got := len(traceData(t, page).Routes); got != 5 {
		t.Errorf("graph routes = %d, want 5", got)
	}
}

func TestTraceOriginShowsBoundedResultsWithoutPagination(t *testing.T) {
	env := newTestEnv(t, false)
	env.fc.routeLookup = func(_ string, query birdc.RoutePageQuery) (birdc.RoutePage, error) {
		if query.Offset != 0 || query.Limit != maxPageSize {
			t.Errorf("trace query: offset=%d limit=%d, want offset=0 limit=%d", query.Offset, query.Limit, maxPageSize)
		}
		return birdc.RoutePage{
			Tables:  []birdc.RouteTable{{Name: "master4", Routes: []birdc.RouteEntry{familyRoute("203.0.113.0/24", "edge_a", "64500 64496")}}},
			HasMore: true,
		}, nil
	}

	rec := env.do(t, http.MethodGet, "/lg?tab=trace&type=origin&target=AS64496&offset=1&limit=1", nil)
	page := rec.Body.String()
	for _, want := range []string{
		`<dt class="mono">IPv4</dt><dd><b class="mono">1</b> routes</dd>`,
		`<dt class="mono">IPv6</dt><dd><b class="mono">0</b> routes</dd>`,
		`Showing the first 1 matching routes.`,
	} {
		if !strings.Contains(page, want) {
			t.Errorf("the page does not contain %q", want)
		}
	}
	if strings.Contains(page, `class="pager"`) || strings.Contains(page, "routes on this page") {
		t.Error("an ASN trace shows pagination")
	}
}

func TestTracePrefixKeepsRouteRowsWithoutFamilyCounts(t *testing.T) {
	env := newTestEnv(t, false)
	env.fc.routes["for:203.0.113.0/24"] = []birdc.RouteTable{{Name: "master4", Routes: []birdc.RouteEntry{
		familyRoute("203.0.113.0/24", "edge_a", "64500 64496"),
	}}}

	rec := env.do(t, http.MethodGet, "/lg?tab=trace&target=203.0.113.0%2F24", nil)
	page := rec.Body.String()
	if !strings.Contains(page, `data-trace-route="1"`) || !strings.Contains(page, `id="trace-routes"`) {
		t.Error("a prefix trace lost its route rows")
	}
	if !strings.Contains(page, `id="trace-expand" aria-controls="trace-graph" aria-expanded="false"`) {
		t.Error("the topology has no expand button")
	}
	if strings.Contains(page, `id="trace-families"`) {
		t.Error("a prefix trace shows family counts")
	}
}
