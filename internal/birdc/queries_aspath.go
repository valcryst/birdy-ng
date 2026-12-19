package birdc

import (
	"context"
	"fmt"
	"strconv"
	"strings"
)

// ParseASN reads a decimal AS number, optionally written "AS65001". Zero is
// refused: BIRD takes it in a path mask, but no route is originated by AS 0.
func ParseASN(s string) (uint32, error) {
	text := strings.TrimSpace(s)
	if len(text) > 2 && strings.EqualFold(text[:2], "AS") {
		text = text[2:]
	}
	n, err := strconv.ParseUint(text, 10, 32)
	if err != nil || n == 0 {
		return 0, fmt.Errorf("birdc: invalid AS number %q", s)
	}
	return uint32(n), nil
}

// transitPathMask matches paths where asn is followed by at least one more AS,
// so a route the AS only originates is not a hit.
func transitPathMask(asn uint32) string {
	return fmt.Sprintf("[= * %d ? * =]", asn)
}

// RoutesByOriginASNPage pages routes whose AS path ends in origin. The "*"
// between transit and origin also matches a direct hop. An empty table means
// BIRD's default tables.
func (c *Client) RoutesByOriginASNPage(ctx context.Context, origin, transit uint32, table string, query RoutePageQuery) (RoutePage, error) {
	if origin == 0 {
		return RoutePage{}, fmt.Errorf("birdc: invalid origin AS number 0")
	}
	mask := fmt.Sprintf("[= * %d =]", origin)
	if transit != 0 {
		mask = fmt.Sprintf("[= * %d * %d =]", transit, origin)
	}
	cmd := "show route"
	if table != "" {
		if err := ValidateRoutingTableName(table); err != nil {
			return RoutePage{}, err
		}
		cmd += " table " + table
	}
	return c.pageRoutes(ctx, cmd, query, "bgp_path ~ "+mask)
}

func (c *Client) RoutesByTransitASNPage(ctx context.Context, transit uint32, query RoutePageQuery) (RoutePage, error) {
	if transit == 0 {
		return RoutePage{}, fmt.Errorf("birdc: invalid transit AS number 0")
	}
	return c.pageRoutes(ctx, "show route", query, "bgp_path ~ "+transitPathMask(transit))
}
