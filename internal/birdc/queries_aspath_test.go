package birdc

import (
	"context"
	"testing"
)

func TestASPathQueriesSendBirdMasks(t *testing.T) {
	ctx := context.Background()
	tests := []struct {
		name string
		call func(*Client) error
		want string
	}{
		{"origin", func(c *Client) error {
			_, err := c.RoutesByOriginASNPage(ctx, 65001, 0, "", RoutePageQuery{Limit: 10})
			return err
		}, "show route where bgp_path ~ [= * 65001 =]"},
		{"origin with transit and table", func(c *Client) error {
			_, err := c.RoutesByOriginASNPage(ctx, 65001, 64500, "master4", RoutePageQuery{All: true, Limit: 10})
			return err
		}, "show route table master4 where bgp_path ~ [= * 64500 * 65001 =] all"},
		{"origin with family", func(c *Client) error {
			_, err := c.RoutesByOriginASNPage(ctx, 65001, 0, "", RoutePageQuery{Family: RouteFamilyIPv6, Limit: 10})
			return err
		}, "show route where (bgp_path ~ [= * 65001 =]) && (net.type = NET_IP6)"},
		{"intermediate", func(c *Client) error {
			_, err := c.RoutesByTransitASNPage(ctx, 64500, RoutePageQuery{Limit: 10})
			return err
		}, "show route where bgp_path ~ [= * 64500 ? * =]"},
		{"for with excluded transit", func(c *Client) error {
			_, err := c.RoutesForPage(ctx, "192.0.2.0/24", RoutePageQuery{ExcludeTransitASN: 64500, Limit: 10})
			return err
		}, "show route for 192.0.2.0/24 where bgp_path !~ [= * 64500 ? * =]"},
		{"for table with family, exclusion and all", func(c *Client) error {
			_, err := c.RoutesForTablePage(ctx, "192.0.2.0/24", "master4", RoutePageQuery{All: true, Family: RouteFamilyIPv4, ExcludeTransitASN: 64500, Limit: 10})
			return err
		}, "show route for 192.0.2.0/24 table master4 where (net.type = NET_IP4) && (bgp_path !~ [= * 64500 ? * =]) all"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			srv := startFakeBirdServer(t, buildRouteReply(1))
			if err := tc.call(pageClient(srv.path, Mode2)); err != nil {
				t.Fatal(err)
			}
			if got := <-srv.cmds; got != tc.want {
				t.Errorf("sent %q, want %q", got, tc.want)
			}
		})
	}
}

func TestASPathQueriesRefuseUnsafeInput(t *testing.T) {
	ctx := context.Background()
	c := pageClient("/nonexistent", Mode2)
	if _, err := c.RoutesByOriginASNPage(ctx, 0, 0, "", RoutePageQuery{}); err == nil {
		t.Error("origin 0 accepted")
	}
	if _, err := c.RoutesByOriginASNPage(ctx, 1, 0, "master4; restart x", RoutePageQuery{}); err == nil {
		t.Error("table with command injection accepted")
	}
	if _, err := c.RoutesByOriginASNPage(ctx, 1, 0, "all", RoutePageQuery{}); err == nil {
		t.Error("table keyword all accepted")
	}
	if _, err := c.RoutesByTransitASNPage(ctx, 0, RoutePageQuery{}); err == nil {
		t.Error("transit 0 accepted")
	}
}

func TestParseASN(t *testing.T) {
	for in, want := range map[string]uint32{"65001": 65001, "AS65001": 65001, " as4200000000 ": 4200000000, "4294967295": 4294967295} {
		if got, err := ParseASN(in); err != nil || got != want {
			t.Errorf("ParseASN(%q) = %d, %v; want %d", in, got, err, want)
		}
	}
	for _, in := range []string{"", "0", "AS0", "AS", "4294967296", "-1", "+1", "1.1", "AS 1", "65001; x", "0x10"} {
		if _, err := ParseASN(in); err == nil {
			t.Errorf("ParseASN(%q) accepted", in)
		}
	}
}
