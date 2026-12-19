package birdc

import (
	"bufio"
	"context"
	"fmt"
	"math"
	"net"
	"time"
)

// routeTotalTimeout bounds the optional count. A slow BIRD can still delay an
// already successful listing by up to this long; the caller's deadline wins if
// it is shorter.
const routeTotalTimeout = 2 * time.Second

// The count is best-effort so an unavailable total does not hide a valid page.
func (c *Client) pageRoutes(ctx context.Context, base string, query RoutePageQuery, extra ...string) (RoutePage, error) {
	page, err := c.paginate(ctx, base+query.commandArgs(extra...), query.Offset, query.Limit)
	if err != nil || !query.WithTotal {
		return page, err
	}
	page.Total = c.routeTotal(ctx, base+query.countArgs(extra...), query.Offset, page)
	return page, nil
}

func (p RoutePage) shownRoutes() int {
	n := 0
	for _, t := range p.Tables {
		n += len(t.Routes)
	}
	return n
}

// exactTotal answers from the page alone when it reaches the end of the
// listing, which saves BIRD a second walk over a full table. offset and shown
// must be nonnegative; a sum that would overflow is not derived.
func exactTotal(offset, shown int, hasMore bool) (int, bool) {
	switch {
	case hasMore:
		return 0, false
	case shown > 0:
		if offset > math.MaxInt-shown {
			return 0, false
		}
		return offset + shown, true
	default:
		return 0, offset == 0
	}
}

// totalFitsPage rejects a count that contradicts what the listing saw. The
// count runs on its own connection, so routes may have changed in between;
// an unknown total is better than one that disagrees with the page. All
// arguments must be nonnegative; the subtraction form cannot overflow.
func totalFitsPage(counted, offset, shown int, hasMore bool) bool {
	if hasMore {
		return counted > offset && counted-offset > shown
	}
	return counted <= offset
}

func (c *Client) routeTotal(ctx context.Context, countCmd string, offset int, page RoutePage) *int {
	offset = max(offset, 0)
	shown := page.shownRoutes()
	if total, ok := exactTotal(offset, shown, page.HasMore); ok {
		return &total
	}
	counted, err := c.countRoutes(ctx, countCmd)
	if err != nil || counted < 0 || !totalFitsPage(counted, offset, shown, page.HasMore) {
		return nil
	}
	return &counted
}

// Use a private socket so the count cannot block the poller's shared connection.
func (c *Client) countRoutes(ctx context.Context, cmd string) (int, error) {
	ctx, cancel := context.WithTimeout(ctx, routeTotalTimeout)
	defer cancel()

	var d net.Dialer
	conn, err := d.DialContext(ctx, "unix", c.path)
	if err != nil {
		return 0, ctxErr(ctx, fmt.Errorf("birdc: connect %s: %w", c.path, err))
	}
	defer conn.Close()
	stop := context.AfterFunc(ctx, func() { conn.Close() })
	defer stop()
	if err := conn.SetDeadline(deadlineFor(ctx, routeTotalTimeout)); err != nil {
		return 0, err
	}

	private := &Client{path: c.path, mode: c.mode, timeout: routeTotalTimeout, conn: conn, r: bufio.NewReader(conn)}
	if _, err := readFrame(private.r); err != nil {
		return 0, ctxErr(ctx, fmt.Errorf("birdc: reading banner: %w", err))
	}
	reply, err := private.commandLocked(ctx, cmd)
	if err != nil {
		return 0, err
	}
	if reply.IsError() {
		return 0, fmt.Errorf("birdc: %s", reply.Terminal.Lines[0])
	}
	entries, err := ParseRouteCount(reply)
	if err != nil {
		return 0, err
	}
	if len(entries) == 0 {
		return 0, fmt.Errorf("birdc: count reply without a table line")
	}
	total := 0
	for _, e := range entries {
		if e.Routes < 0 || total > math.MaxInt-e.Routes {
			return 0, fmt.Errorf("birdc: count reply out of range")
		}
		total += e.Routes
	}
	return total, nil
}
