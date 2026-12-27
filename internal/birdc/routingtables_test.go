package birdc

import (
	"context"
	"slices"
	"testing"
	"time"
)

func TestRoutingTablesListsOnlyRoutingTableSymbols(t *testing.T) {
	srv := startFakeBirdServer(t, "1010-vrf_b  \trouting table\n"+
		"1010-master4\trouting table\n"+
		"1010-all\trouting table\n"+
		"1010-edge_in\tfilter\n"+
		"1010-master6\trouting table\n"+
		"0000 \n")
	c, err := DialWithMode(srv.path, Mode2, 5*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()

	got, err := c.RoutingTables(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"master4", "master6", "vrf_b"}; !slices.Equal(got, want) {
		t.Errorf("tables = %v, want %v", got, want)
	}
	if cmd, want := <-srv.cmds, "show symbols table"; cmd != want {
		t.Errorf("sent %q, want %q", cmd, want)
	}
}

func TestRoutesForTablePageSendsTheTableToBird(t *testing.T) {
	srv := startFakeBirdServer(t, buildRouteReply(1))
	query := RoutePageQuery{All: true, Limit: 10}
	if _, err := pageClient(srv.path, Mode2).RoutesForTablePage(context.Background(), "10.0.0.0/24", "master4", query); err != nil {
		t.Fatal(err)
	}
	if cmd, want := <-srv.cmds, "show route for 10.0.0.0/24 table master4 all"; cmd != want {
		t.Errorf("sent %q, want %q", cmd, want)
	}

	if _, err := pageClient(srv.path, Mode2).RoutesForTablePage(context.Background(), "10.0.0.0/24", "master4 protocol x", query); err == nil {
		t.Error("a table name with a space reached the command line")
	}
	if _, err := pageClient(srv.path, Mode2).RoutesForTablePage(context.Background(), "10.0.0.0/24", "all", query); err == nil {
		t.Error("the keyword all reached the command line as a table name")
	}
	if err := ValidateRoutingTableName("ALL"); err != nil {
		t.Errorf("ALL is an ordinary table name: %v", err)
	}
}

func TestRoutePagesFilterFamilyInBird(t *testing.T) {
	ctx := context.Background()
	tests := []struct {
		name string
		call func(*Client) error
		want string
	}{
		{
			name: "protocol ipv4",
			call: func(c *Client) error {
				_, err := c.RoutesByProtocolPage(ctx, "edge", RoutePageQuery{All: true, Family: RouteFamilyIPv4, Limit: 10})
				return err
			},
			want: "show route protocol edge where net.type = NET_IP4 all",
		},
		{
			name: "for ipv6",
			call: func(c *Client) error {
				_, err := c.RoutesForPage(ctx, "2001:db8::/32", RoutePageQuery{Family: RouteFamilyIPv6, Limit: 10})
				return err
			},
			want: "show route for 2001:db8::/32 where net.type = NET_IP6",
		},
		{
			name: "for table ipv4",
			call: func(c *Client) error {
				_, err := c.RoutesForTablePage(ctx, "192.0.2.0/24", "master4", RoutePageQuery{All: true, Family: RouteFamilyIPv4, Limit: 10})
				return err
			},
			want: "show route for 192.0.2.0/24 table master4 where net.type = NET_IP4 all",
		},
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
