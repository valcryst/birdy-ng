package birdc

import (
	"context"
	"fmt"
	"net"
	"regexp"
	"slices"
	"strings"
	"time"
)

// pageQueryTimeout is generous compared to the Client's usual short command
// timeout: a paginated query opens its own connection and, for a deep offset
// into a large table, may need BIRD to walk and transmit a lot of lines
// before reaching the requested page — even though none of them are held in
// memory once skipped.
const pageQueryTimeout = 20 * time.Second

const SymbolNamePattern = `[A-Za-z_][A-Za-z0-9_]*`

// The CLI sends plain newline-delimited text, so a symbol cannot contain command separators.
var identRe = regexp.MustCompile(`^` + SymbolNamePattern + `$`)

// SymbolName reports whether name has the shape of a BIRD symbol: the identifier
// form BIRD gives protocol names and the constants a config defines.
func SymbolName(name string) bool { return identRe.MatchString(name) }

// ValidateProtocolName guards a protocol name about to be written into a command.
// A page that links to one session asks this first: a name refused here has no
// session page, because the query that fills it would be refused too.
//
// Besides the shape, it refuses the one name that is also a keyword in that
// position: where BIRD takes a protocol name it also takes "all", so "restart
// all" restarts every protocol on the router and "show route protocol all" is
// not a question about one protocol. BIRD does let a protocol be called "all"
// (verified on 2.17.5) and then reads the word as that protocol, but which of
// the two meanings a command gets depends on what BIRD is running at that
// instant, which a caller cannot know, so the name is never sent. Keywords are
// case-sensitive in BIRD: "ALL" and "All" are ordinary names and pass.
func ValidateProtocolName(name string) error {
	if !SymbolName(name) {
		return fmt.Errorf("birdc: invalid identifier %q", name)
	}
	if name == "all" {
		return fmt.Errorf("birdc: %q is a BIRD keyword meaning every protocol, not a protocol name birdy will send", name)
	}
	return nil
}

// ValidateRoutingTableName guards a routing table name about to be written into
// a command. "show route table all" means every table, so the keyword is refused
// as a name, the same way ValidateProtocolName refuses it; "ALL" and "All" are
// ordinary names.
func ValidateRoutingTableName(name string) error {
	if !SymbolName(name) {
		return fmt.Errorf("birdc: invalid routing table name %q", name)
	}
	if name == "all" {
		return fmt.Errorf("birdc: %q is a BIRD keyword meaning every table, not a table name birdy will send", name)
	}
	return nil
}

func validPrefixOrIP(s string) error {
	if _, _, err := net.ParseCIDR(s); err == nil {
		return nil
	}
	if ip := net.ParseIP(s); ip != nil {
		return nil
	}
	return fmt.Errorf("birdc: invalid prefix or IP %q", s)
}

// Status runs "show status".
func (c *Client) Status(ctx context.Context) (Status, error) {
	r, err := c.Command(ctx, "show status")
	if err != nil {
		return Status{}, err
	}
	if r.IsError() {
		return Status{}, fmt.Errorf("birdc: %s", r.Terminal.Lines[0])
	}
	return ParseStatus(r)
}

// Protocols runs "show protocols".
func (c *Client) Protocols(ctx context.Context) ([]ProtocolSummary, error) {
	r, err := c.Command(ctx, "show protocols")
	if err != nil {
		return nil, err
	}
	if r.IsError() {
		return nil, fmt.Errorf("birdc: %s", r.Terminal.Lines[0])
	}
	return ParseProtocols(r)
}

// ProtocolDetail runs "show protocols all <name>".
func (c *Client) ProtocolDetail(ctx context.Context, name string) (ProtocolDetail, error) {
	if err := ValidateProtocolName(name); err != nil {
		return ProtocolDetail{}, err
	}
	r, err := c.Command(ctx, fmt.Sprintf("show protocols all %s", name))
	if err != nil {
		return ProtocolDetail{}, err
	}
	if r.IsError() {
		return ProtocolDetail{}, fmt.Errorf("birdc: %s", r.Terminal.Lines[0])
	}
	return ParseProtocolDetail(r)
}

// RestartProtocol runs "restart <name>": BIRD takes the protocol down and brings
// it straight back up. For an RPKI protocol that is a new RTR session over a new
// TCP connection — which, against an anycast cache, may land on a different and
// healthier backend. It does not touch the configuration.
func (c *Client) RestartProtocol(ctx context.Context, name string) error {
	if err := ValidateProtocolName(name); err != nil {
		return err
	}
	send := c.Command
	if c.Mode() == Mode3 {
		send = c.oneShot
	}
	r, err := send(ctx, "restart "+name)
	if err != nil {
		return err
	}
	if r.IsError() {
		return fmt.Errorf("birdc: %s", r.Terminal.Lines[0])
	}
	// BIRD answers a protocol it would not restart (a disabled one) with an
	// informational line, not an error code, so success is the word itself.
	for _, line := range r.Lines() {
		if strings.HasSuffix(strings.TrimSpace(line), ": restarted") {
			return nil
		}
	}
	return fmt.Errorf("birdc: restart %s: %s", name, strings.TrimSpace(strings.Join(r.Lines(), "; ")))
}

// SetProtocolEnabled runs "enable <name>" or "disable <name>": BIRD switches the
// running protocol now, and the change is gone once a configure loads the protocol
// again. changed is false when BIRD answered "already disabled"/"already enabled":
// it sends that without an error code, so a caller that did not read the word would
// report a change that did not happen.
func (c *Client) SetProtocolEnabled(ctx context.Context, name string, enabled bool) (changed bool, err error) {
	if err := ValidateProtocolName(name); err != nil {
		return false, err
	}
	verb, done, already := "disable", "disabled", "already disabled"
	if enabled {
		verb, done, already = "enable", "enabled", "already enabled"
	}
	send := c.Command
	if c.Mode() == Mode3 {
		send = c.oneShot
	}
	r, err := send(ctx, verb+" "+name)
	if err != nil {
		return false, err
	}
	if r.IsError() {
		return false, fmt.Errorf("birdc: %s", r.Terminal.Lines[0])
	}
	for _, line := range r.Lines() {
		trimmed := strings.TrimSpace(line)
		if strings.HasSuffix(trimmed, ": "+already) {
			return false, nil
		}
		if strings.HasSuffix(trimmed, ": "+done) {
			return true, nil
		}
	}
	detail := strings.Join(r.Lines(), "; ")
	if len(r.Blocks) == 0 {
		// A reply that carried no status block put whatever it said on the
		// terminal line; dropping it would report an empty answer.
		detail = strings.Join(r.Terminal.Lines, "; ")
	}
	return false, fmt.Errorf("birdc: %s %s: %s", verb, name, strings.TrimSpace(detail))
}

// ReloadBGP runs "reload bgp [in|out] <name>": BIRD asks the neighbor for a route
// refresh, sends its own routes again, or both when direction is empty. The session
// stays up. skipped holds the parts BIRD refused without an error code, such as a
// request to a neighbor without the route refresh capability.
func (c *Client) ReloadBGP(ctx context.Context, name, direction string) (skipped []string, err error) {
	if err := ValidateProtocolName(name); err != nil {
		return nil, err
	}
	command := "reload bgp "
	switch direction {
	case "":
	case "in", "out":
		command += direction + " "
	default:
		return nil, fmt.Errorf("birdc: unknown reload direction %q", direction)
	}
	// BIRD 3.3.4 treats whatever carries this name as a BGP session without checking,
	// so a protocol of another type must never reach the command.
	protocols, err := c.Protocols(ctx)
	if err != nil {
		return nil, err
	}
	if !slices.ContainsFunc(protocols, func(p ProtocolSummary) bool { return p.Name == name && p.Proto == "BGP" }) {
		return nil, fmt.Errorf("birdc: BIRD is not running a BGP protocol named %s", name)
	}
	send := c.Command
	if c.Mode() == Mode3 {
		send = c.oneShot
	}
	r, err := send(ctx, command+name)
	if err != nil {
		return nil, err
	}
	if r.IsError() {
		return nil, fmt.Errorf("birdc: %s", r.Terminal.Lines[0])
	}
	reloading := false
	for _, line := range r.Lines() {
		line = strings.TrimSpace(line)
		switch {
		case strings.Contains(line, ": reloading"):
			reloading = true
		case line != "":
			skipped = append(skipped, line)
		}
	}
	if !reloading {
		return nil, fmt.Errorf("birdc: reload bgp %s: %s", name, strings.Join(skipped, "; "))
	}
	return skipped, nil
}

// RouteCount runs "show route count".
func (c *Client) RouteCount(ctx context.Context) ([]RouteCountEntry, error) {
	r, err := c.Command(ctx, "show route count")
	if err != nil {
		return nil, err
	}
	if r.IsError() {
		return nil, fmt.Errorf("birdc: %s", r.Terminal.Lines[0])
	}
	return ParseRouteCount(r)
}

// RoutesFor runs "show route for <prefix-or-ip>" (longest-prefix match), or
// with all=true, "show route for <prefix-or-ip> all" (includes non-best routes
// and per-route attributes).
func (c *Client) RoutesFor(ctx context.Context, prefixOrIP string, all bool) ([]RouteTable, error) {
	if err := validPrefixOrIP(prefixOrIP); err != nil {
		return nil, err
	}
	cmd := fmt.Sprintf("show route for %s", prefixOrIP)
	if all {
		cmd += " all"
	}
	return c.runRouteQuery(ctx, cmd)
}

func (c *Client) runRouteQuery(ctx context.Context, cmd string) ([]RouteTable, error) {
	r, err := c.Command(ctx, cmd)
	if err != nil {
		return nil, err
	}
	if r.IsError() {
		return nil, fmt.Errorf("birdc: %s", r.Terminal.Lines[0])
	}
	return ParseRoutesWithMode(r, c.mode)
}

// RouteFamily selects one address family for a paginated route query. BIRD
// applies the condition before sending routes, so offset and limit count only
// matching entries.
type RouteFamily uint8

const (
	RouteFamilyAny RouteFamily = iota
	RouteFamilyIPv4
	RouteFamilyIPv6
)

type RoutePageQuery struct {
	All    bool
	Family RouteFamily
	Offset int
	Limit  int
	// WithTotal asks for RoutePage.Total. The count is an extra BIRD query that
	// can add up to routeTotalTimeout of delay, so leave it off unless shown.
	WithTotal bool
	// ExcludeTransitASN hides routes that pass through this AS; 0 disables.
	ExcludeTransitASN uint32
}

func (f RouteFamily) condition() string {
	switch f {
	case RouteFamilyIPv4:
		return "net.type = NET_IP4"
	case RouteFamilyIPv6:
		return "net.type = NET_IP6"
	default:
		return ""
	}
}

// commandArgs ANDs the conditions (extra first); each is parenthesised so &&
// cannot rebind. BIRD reads a missing bgp_path as an empty path, so the
// negated exclusion keeps routes without one; no defined() guard is needed.
func (q RoutePageQuery) commandArgs(extra ...string) string {
	args := q.whereArgs(extra...)
	if q.All {
		args += " all"
	}
	return args
}

// countArgs shares whereArgs with commandArgs so the count can never select
// different routes than the listing. "all" is left out: it only changes how
// routes are printed, and BIRD prints none for a count.
func (q RoutePageQuery) countArgs(extra ...string) string {
	return q.whereArgs(extra...) + " count"
}

func (q RoutePageQuery) whereArgs(extra ...string) string {
	conds := append(extra, q.Family.condition())
	if q.ExcludeTransitASN != 0 {
		conds = append(conds, "bgp_path !~ "+transitPathMask(q.ExcludeTransitASN))
	}
	conds = slices.DeleteFunc(conds, func(c string) bool { return c == "" })
	args := ""
	if len(conds) == 1 {
		args = " where " + conds[0]
	} else if len(conds) > 1 {
		args = " where (" + strings.Join(conds, ") && (") + ")"
	}
	return args
}

// The Page variants below back paginated UI (peer route listings, looking
// glass). Each opens its own short-lived connection via streamRoutes and
// stops reading as soon as it has the requested page — a peer carrying a
// full table (millions of routes) never gets loaded into memory just to
// show page one.

// RoutesForPage is the paginated form of RoutesFor.
func (c *Client) RoutesForPage(ctx context.Context, prefixOrIP string, query RoutePageQuery) (RoutePage, error) {
	if err := validPrefixOrIP(prefixOrIP); err != nil {
		return RoutePage{}, err
	}
	return c.pageRoutes(ctx, fmt.Sprintf("show route for %s", prefixOrIP), query)
}

// RoutesForTablePage is RoutesForPage asked of one routing table. BIRD does the
// restriction ("show route for <prefix> table <name> all"); filtering a default
// answer afterwards would page through the wrong routes.
func (c *Client) RoutesForTablePage(ctx context.Context, prefixOrIP, table string, query RoutePageQuery) (RoutePage, error) {
	if err := validPrefixOrIP(prefixOrIP); err != nil {
		return RoutePage{}, err
	}
	if err := ValidateRoutingTableName(table); err != nil {
		return RoutePage{}, err
	}
	return c.pageRoutes(ctx, fmt.Sprintf("show route for %s table %s", prefixOrIP, table), query)
}

// RoutingTables runs "show symbols table", the one answer that lists every
// routing table the running config defines, including tables no route is in yet.
func (c *Client) RoutingTables(ctx context.Context) ([]string, error) {
	r, err := c.Command(ctx, "show symbols table")
	if err != nil {
		return nil, err
	}
	if r.IsError() {
		return nil, fmt.Errorf("birdc: %s", r.Terminal.Lines[0])
	}
	return ParseRoutingTables(r), nil
}

// RoutesByProtocolPage requires All to include communities and path attributes.
func (c *Client) RoutesByProtocolPage(ctx context.Context, name string, query RoutePageQuery) (RoutePage, error) {
	if err := ValidateProtocolName(name); err != nil {
		return RoutePage{}, err
	}
	return c.pageRoutes(ctx, fmt.Sprintf("show route protocol %s", name), query)
}

// RoutesExportPage reflects the current export filter, not what the peer has received.
func (c *Client) RoutesExportPage(ctx context.Context, name string, query RoutePageQuery) (RoutePage, error) {
	if err := ValidateProtocolName(name); err != nil {
		return RoutePage{}, err
	}
	return c.pageRoutes(ctx, fmt.Sprintf("show route export %s", name), query)
}

// RoutesRPKIInvalidPage pages the routes carrying the RPKI_INVALID large
// community birdy tags in log-only mode — i.e. what a policy would drop if it
// were switched from log-only to reject. The community must match the
// RPKI_INVALID define the renderer emits, (localASN, 2, 1).
func (c *Client) RoutesRPKIInvalidPage(ctx context.Context, localASN int64, offset, limit int) (RoutePage, error) {
	if localASN < 1 || localASN > 4294967295 {
		return RoutePage{}, fmt.Errorf("birdc: invalid local ASN %d", localASN)
	}
	cmd := fmt.Sprintf("show route where (%d, 2, 1) ~ bgp_large_community", localASN)
	return c.paginate(ctx, cmd, offset, limit)
}

// RoutesRPKIInvalidCount asks BIRD how many routes carry the RPKI_INVALID tag —
// the number a policy would drop if it moved from log-only to reject, which is
// the whole point of the dry run.
//
// BIRD does the counting and answers with one line per table, so this is cheap
// even on a full-table router: nothing walks 2.6M routes across the socket. The
// paginated listing exists to show *which* routes; this says *how many*.
func (c *Client) RoutesRPKIInvalidCount(ctx context.Context, localASN int64) ([]RouteCountEntry, error) {
	if localASN < 1 || localASN > 4294967295 {
		return nil, fmt.Errorf("birdc: invalid local ASN %d", localASN)
	}
	r, err := c.Command(ctx, fmt.Sprintf("show route where (%d, 2, 1) ~ bgp_large_community count", localASN))
	if err != nil {
		return nil, err
	}
	if r.IsError() {
		return nil, fmt.Errorf("birdc: %s", r.Terminal.Lines[0])
	}
	return ParseRouteCount(r)
}

// RoutesNoExportPage reflects the current export filter, not the peer's routing state.
func (c *Client) RoutesNoExportPage(ctx context.Context, name string, query RoutePageQuery) (RoutePage, error) {
	if err := ValidateProtocolName(name); err != nil {
		return RoutePage{}, err
	}
	return c.pageRoutes(ctx, fmt.Sprintf("show route noexport %s", name), query)
}
