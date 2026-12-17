package web

import (
	"html"
	"net/http"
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
		`data-lg-route data-type="unicast" data-protocol="edge_v4" data-family="IPv4" data-best="Best only"`,
		`data-lg-route data-type="blackhole" data-protocol="edge_v6" data-family="IPv6" data-best="Non-best only"`,
		`data-lg-route data-type="" data-protocol="" data-family="" data-best="Non-best only"`,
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
