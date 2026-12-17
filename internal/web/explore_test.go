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
			{Network: "192.0.2.0/24"},
			{Network: "2001:db8::/32"},
			{Network: "64496"},
		},
	}}
	page := env.do(t, http.MethodGet, "/lg?type=protocol&target=edge_v4", nil)
	if page.Code != http.StatusOK {
		t.Fatalf("Routes page: %d", page.Code)
	}
	links := regexp.MustCompile(`class="lg-trace-link" href="([^"]+)"`).FindAllStringSubmatch(page.Body.String(), -1)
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
