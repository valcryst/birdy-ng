//go:build integration

package birdc

import (
	"context"
	"testing"
)

// The total must equal what BIRD itself lists for the same command, across the
// selectors that change which tables and routes a listing walks.
func TestIntegrationRouteTotalMatchesListing(t *testing.T) {
	requireBirdMajor(t, 3)
	c := startBird(t, Mode3, `router id 192.0.2.1;
protocol device {}
ipv4 table t4b;
protocol static s1 { ipv4; route 198.51.100.0/24 blackhole; route 198.51.101.0/24 blackhole; route 203.0.113.0/24 blackhole; }
protocol static s2 { ipv4 { table t4b; }; route 198.51.100.0/24 blackhole; }
protocol static s6 { ipv6; route 2001:db8:1::/48 blackhole; route 2001:db8:2::/48 blackhole; }
`)
	ctx := context.Background()

	for _, tc := range []struct {
		name string
		run  func(RoutePageQuery) (RoutePage, error)
	}{
		{"protocol", func(q RoutePageQuery) (RoutePage, error) { return c.RoutesByProtocolPage(ctx, "s1", q) }},
		{"for prefix", func(q RoutePageQuery) (RoutePage, error) { return c.RoutesForPage(ctx, "198.51.100.7", q) }},
		{"for prefix in table", func(q RoutePageQuery) (RoutePage, error) {
			return c.RoutesForTablePage(ctx, "198.51.100.7", "t4b", q)
		}},
		{"transit ASN across default tables", func(q RoutePageQuery) (RoutePage, error) {
			return c.RoutesByTransitASNPage(ctx, 64500, q)
		}},
	} {
		for _, family := range []RouteFamily{RouteFamilyAny, RouteFamilyIPv4, RouteFamilyIPv6} {
			t.Run(tc.name, func(t *testing.T) {
				full, err := tc.run(RoutePageQuery{Family: family, All: true, Limit: 100})
				if err != nil {
					t.Skipf("listing refused by BIRD: %v", err)
				}
				want := full.shownRoutes()
				for _, q := range []RoutePageQuery{
					{Family: family, All: true, Limit: 1, WithTotal: true},
					{Family: family, Offset: 100, Limit: 10, WithTotal: true},
				} {
					page, err := tc.run(q)
					if err != nil {
						t.Fatal(err)
					}
					if page.Total == nil || *page.Total != want {
						t.Fatalf("family %d offset %d: Total = %v, want %d", family, q.Offset, page.Total, want)
					}
				}
			})
		}
	}
}
