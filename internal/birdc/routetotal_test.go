package birdc

import (
	"bufio"
	"context"
	"math"
	"net"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// commandServer answers each command from respond; a nil reply keeps the
// connection silent so the caller's bound has to cut it off.
type commandServer struct {
	path string
	mu   sync.Mutex
	seen []string
}

func startCommandServer(t *testing.T, respond func(cmd string) *string) *commandServer {
	t.Helper()
	s := &commandServer{path: filepath.Join(t.TempDir(), "bird.ctl")}
	ln, err := net.Listen("unix", s.path)
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	t.Cleanup(func() { ln.Close() })
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go func() {
				defer conn.Close()
				conn.Write([]byte(fixtureBanner))
				line, err := bufio.NewReader(conn).ReadString('\n')
				if err != nil {
					return
				}
				cmd := strings.TrimSpace(line)
				s.mu.Lock()
				s.seen = append(s.seen, cmd)
				s.mu.Unlock()
				if reply := respond(cmd); reply != nil {
					if _, err := conn.Write([]byte(*reply)); err != nil {
						return // The client may already have the page it needs.
					}
					return
				}
				<-t.Context().Done()
			}()
		}
	}()
	return s
}

func (s *commandServer) commands() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]string(nil), s.seen...)
}

func (s *commandServer) countCommands() int {
	n := 0
	for _, cmd := range s.commands() {
		if strings.HasSuffix(cmd, " count") {
			n++
		}
	}
	return n
}

func countReply(perTable ...string) *string {
	var b strings.Builder
	for _, line := range perTable {
		b.WriteString("1007-" + line + "\n")
	}
	b.WriteString("0000 \n")
	r := b.String()
	return &r
}

func listAndCount(listing *string, count *string) func(string) *string {
	return func(cmd string) *string {
		if strings.HasSuffix(cmd, " count") {
			return count
		}
		return listing
	}
}

func totalQuery(offset, limit int) RoutePageQuery {
	return RoutePageQuery{Offset: offset, Limit: limit, WithTotal: true}
}

func intPtrValue(t *testing.T, p *int) int {
	t.Helper()
	if p == nil {
		t.Fatal("Total = nil, want a value")
	}
	return *p
}

func TestCountArgsSelectSameRoutesAsListing(t *testing.T) {
	for _, tc := range []struct {
		name  string
		query RoutePageQuery
		extra []string
		list  string
		count string
	}{
		{"no condition", RoutePageQuery{All: true}, nil, " all", " count"},
		{"family", RoutePageQuery{Family: RouteFamilyIPv6, All: true}, nil, " where net.type = NET_IP6 all", " where net.type = NET_IP6 count"},
		{
			"negated transit and selector",
			RoutePageQuery{Family: RouteFamilyIPv4, ExcludeTransitASN: 64500},
			[]string{"bgp_path ~ [= * 65001 =]"},
			" where (bgp_path ~ [= * 65001 =]) && (net.type = NET_IP4) && (bgp_path !~ [= * 64500 ? * =])",
			" where (bgp_path ~ [= * 65001 =]) && (net.type = NET_IP4) && (bgp_path !~ [= * 64500 ? * =]) count",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := tc.query.commandArgs(tc.extra...); got != tc.list {
				t.Fatalf("commandArgs = %q, want %q", got, tc.list)
			}
			if got := tc.query.countArgs(tc.extra...); got != tc.count {
				t.Fatalf("countArgs = %q, want %q", got, tc.count)
			}
		})
	}
}

func TestPageTotalDerivedWithoutCount(t *testing.T) {
	for _, tc := range []struct {
		name          string
		routes        int
		offset, limit int
		want          int
	}{
		{"empty first page", 0, 0, 10, 0},
		{"short last page", 14, 10, 10, 14},
		{"exactly full last page", 20, 10, 10, 20},
	} {
		t.Run(tc.name, func(t *testing.T) {
			listing := buildRouteReply(tc.routes)
			srv := startCommandServer(t, listAndCount(&listing, nil))
			page, err := pageClient(srv.path, Mode2).RoutesByProtocolPage(context.Background(), "p1", totalQuery(tc.offset, tc.limit))
			if err != nil {
				t.Fatal(err)
			}
			if got := intPtrValue(t, page.Total); got != tc.want {
				t.Fatalf("Total = %d, want %d", got, tc.want)
			}
			if n := srv.countCommands(); n != 0 {
				t.Fatalf("issued %d count commands, want 0", n)
			}
		})
	}
}

func TestPageTotalCountsOnMoreAndOutOfRange(t *testing.T) {
	for _, tc := range []struct {
		name          string
		routes        int
		offset, limit int
		counted       string
		want          int
	}{
		{"more pages", 30, 0, 10, "30 of 40 routes for 30 networks in table master4", 30},
		{"sums per table", 30, 0, 10, "20 of 30 routes for 20 networks in table master4", 30},
		{"out of range page", 5, 50, 10, "5 of 5 routes for 5 networks in table master4", 5},
	} {
		t.Run(tc.name, func(t *testing.T) {
			listing := buildRouteReply(tc.routes)
			lines := []string{tc.counted}
			if tc.name == "sums per table" {
				lines = append(lines, "10 of 10 routes for 10 networks in table master6")
			}
			srv := startCommandServer(t, listAndCount(&listing, countReply(lines...)))
			page, err := pageClient(srv.path, Mode2).RoutesByProtocolPage(context.Background(), "p1", totalQuery(tc.offset, tc.limit))
			if err != nil {
				t.Fatal(err)
			}
			if got := intPtrValue(t, page.Total); got != tc.want {
				t.Fatalf("Total = %d, want %d", got, tc.want)
			}
			if got, want := srv.countCommands(), 1; got != want {
				t.Fatalf("count commands = %d, want %d", got, want)
			}
		})
	}
}

func TestPageTotalLeftOutWhenNotRequested(t *testing.T) {
	listing := buildRouteReply(30)
	srv := startCommandServer(t, listAndCount(&listing, countReply("30 of 30 routes for 30 networks in table master4")))
	page, err := pageClient(srv.path, Mode2).RoutesByProtocolPage(context.Background(), "p1", RoutePageQuery{Limit: 10})
	if err != nil {
		t.Fatal(err)
	}
	if page.Total != nil || srv.countCommands() != 0 {
		t.Fatalf("Total = %v, count commands = %d; want nil and 0", page.Total, srv.countCommands())
	}
}

func TestPageTotalNilWhenCountUnusable(t *testing.T) {
	errReply := "8001 Network not found\n"
	for _, tc := range []struct {
		name  string
		count *string
	}{
		{"error reply", &errReply},
		{"reply without table line", countReply("unexpected text")},
		{"count below the page", countReply("5 of 5 routes for 5 networks in table master4")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			listing := buildRouteReply(30)
			srv := startCommandServer(t, listAndCount(&listing, tc.count))
			page, err := pageClient(srv.path, Mode2).RoutesByProtocolPage(context.Background(), "p1", totalQuery(0, 10))
			if err != nil {
				t.Fatalf("listing must survive a bad count: %v", err)
			}
			if page.Total != nil || len(page.Tables) != 1 || len(page.Tables[0].Routes) != 10 {
				t.Fatalf("Total = %v, tables = %+v; want nil and the 10 listed routes", page.Total, page.Tables)
			}
		})
	}
}

func TestPageTotalNilWhenCountOverrunsPageEnd(t *testing.T) {
	listing := buildRouteReply(5)
	srv := startCommandServer(t, listAndCount(&listing, countReply("9 of 9 routes for 9 networks in table master4")))
	page, err := pageClient(srv.path, Mode2).RoutesByProtocolPage(context.Background(), "p1", totalQuery(5, 10))
	if err != nil {
		t.Fatal(err)
	}
	if page.Total != nil {
		t.Fatalf("Total = %d, want nil: count exceeds the offset the listing ran past", *page.Total)
	}
}

func TestPageTotalCountBoundedByCallerDeadline(t *testing.T) {
	listing := buildRouteReply(30)
	srv := startCommandServer(t, listAndCount(&listing, nil))
	ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
	defer cancel()

	start := time.Now()
	_, err := pageClient(srv.path, Mode2).countRoutes(ctx, "show route protocol p1 count")
	if err == nil {
		t.Fatal("count against a silent server succeeded")
	}
	if elapsed := time.Since(start); elapsed > time.Second {
		t.Fatalf("count took %s past a 300ms caller deadline", elapsed)
	}
}

func TestPageTotalCountCappedWithoutCallerDeadline(t *testing.T) {
	srv := startCommandServer(t, func(string) *string { return nil })
	start := time.Now()
	_, err := pageClient(srv.path, Mode2).countRoutes(context.Background(), "show route count")
	if err == nil {
		t.Fatal("count against a silent server succeeded")
	}
	if elapsed := time.Since(start); elapsed < routeTotalTimeout-100*time.Millisecond || elapsed > routeTotalTimeout+time.Second {
		t.Fatalf("count took %s, want about %s", elapsed, routeTotalTimeout)
	}
}

func TestPageTotalCountStopsOnCancel(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	srv := startCommandServer(t, func(string) *string {
		cancel()
		return nil
	})
	start := time.Now()
	_, err := pageClient(srv.path, Mode2).countRoutes(ctx, "show route count")
	if err != context.Canceled {
		t.Fatalf("err = %v, want context.Canceled", err)
	}
	if elapsed := time.Since(start); elapsed > time.Second {
		t.Fatalf("cancel took %s", elapsed)
	}
}

func TestExactTotalOverflowAndEdges(t *testing.T) {
	for _, tc := range []struct {
		name          string
		offset, shown int
		hasMore       bool
		want          int
		wantOK        bool
	}{
		{"has more", 0, 5, true, 0, false},
		{"empty beyond first page", 3, 0, false, 0, false},
		{"max sum fits", math.MaxInt - 5, 5, false, math.MaxInt, true},
		{"sum would overflow", math.MaxInt - 4, 5, false, 0, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := exactTotal(tc.offset, tc.shown, tc.hasMore)
			if got != tc.want || ok != tc.wantOK {
				t.Fatalf("exactTotal = %d, %v; want %d, %v", got, ok, tc.want, tc.wantOK)
			}
		})
	}
}

func TestTotalFitsPageOverflowAndEdges(t *testing.T) {
	for _, tc := range []struct {
		name                   string
		counted, offset, shown int
		hasMore                bool
		want                   bool
	}{
		{"more, one beyond page", 16, 10, 5, true, true},
		{"more, count ends at page", 15, 10, 5, true, false},
		{"more, huge offset and shown", math.MaxInt, math.MaxInt - 1, math.MaxInt - 1, true, false},
		{"more, count below offset", 3, math.MaxInt, 5, true, false},
		{"last, count at offset", 10, 10, 0, false, true},
		{"last, count past offset", 11, 10, 0, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := totalFitsPage(tc.counted, tc.offset, tc.shown, tc.hasMore); got != tc.want {
				t.Fatalf("totalFitsPage = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestPageTotalNegativeOffsetTreatedAsZero(t *testing.T) {
	listing := buildRouteReply(3)
	srv := startCommandServer(t, listAndCount(&listing, nil))
	page, err := pageClient(srv.path, Mode2).RoutesByProtocolPage(context.Background(), "p1", totalQuery(-4, 10))
	if err != nil {
		t.Fatal(err)
	}
	if got := intPtrValue(t, page.Total); got != 3 {
		t.Fatalf("Total = %d, want 3", got)
	}
}

func TestPageHugeLimitDoesNotOverflow(t *testing.T) {
	listing := buildRouteReply(5)
	srv := startCommandServer(t, listAndCount(&listing, nil))
	page, err := pageClient(srv.path, Mode2).RoutesByProtocolPage(context.Background(), "p1", totalQuery(2, math.MaxInt))
	if err != nil {
		t.Fatal(err)
	}
	if page.HasMore || page.shownRoutes() != 3 {
		t.Fatalf("HasMore = %v, shown = %d; want false, 3", page.HasMore, page.shownRoutes())
	}
	if got := intPtrValue(t, page.Total); got != 5 {
		t.Fatalf("Total = %d, want 5", got)
	}
}

func TestCountRoutesRejectsSumOverflow(t *testing.T) {
	srv := startCommandServer(t, func(string) *string {
		return countReply(
			"9223372036854775807 of 9223372036854775807 routes for 1 networks in table master4",
			"1 of 1 routes for 1 networks in table master6",
		)
	})
	if _, err := pageClient(srv.path, Mode2).countRoutes(context.Background(), "show route count"); err == nil {
		t.Fatal("overflowing count sum accepted")
	}
}
