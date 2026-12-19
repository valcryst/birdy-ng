package web

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/valcryst/birdy-ng/internal/birdc"
	"github.com/valcryst/birdy-ng/internal/federation"
	"github.com/valcryst/birdy-ng/internal/store"
)

// lgRoute is a route decorated with its decoded communities for display.
type lgRoute struct {
	birdc.RouteEntry
	Comms []commChip
}

func (r lgRoute) HasIPPrefix() bool { return isIPPrefix(r.Network) }

func isIPPrefix(network string) bool {
	_, err := netip.ParsePrefix(network)
	return err == nil
}

// lgTable groups decorated routes for one BIRD table.
type lgTable struct {
	Name   string
	Routes []lgRoute
}

type LGView struct {
	Active   string `json:"-"`
	ReadOnly bool   `json:"readOnly"`
	// Remote stays out of the JSON: a token holder reads a router's routes, not
	// this view's origin.
	Remote bool   `json:"-"`
	Type   string `json:"type"`
	Target string `json:"target"`
	// Family is "ipv4", "ipv6" or empty for all; a target echoes it so an older
	// peer that ignores the filter is caught.
	Family string `json:"family,omitempty"`
	All    bool   `json:"all"`
	// Table restricts a prefix or origin AS lookup to one routing table; empty keeps BIRD's
	// default tables. A target echoes it back so a node that ignores it is caught.
	Table string `json:"table,omitempty"`
	// ExcludeTransit and Transit echo their request parameters for the same
	// reason as Table. Both hold the canonical decimal AS number.
	ExcludeTransit string `json:"excludeTransit,omitempty"`
	Transit        string `json:"transit,omitempty"`
	// TableNames is the routing-table inventory, filled only by the API when a
	// caller asks for it with tables=1.
	TableNames []string  `json:"tableNames,omitempty"`
	Tables     []lgTable `json:"tables,omitempty"`
	Err        string    `json:"err,omitempty"`
	Ran        bool      `json:"ran"`
	Offset     int       `json:"offset"`
	Limit      int       `json:"limit"`
	HasMore    bool      `json:"hasMore"`
	// Total is the exact number of routes the whole query matches, nil when it
	// was not asked for or could not be established. An older Birdy never sets it.
	Total *int `json:"total,omitempty"`
	// Sessions is the BIRD session state of the protocols the routes came from.
	// A caller opts in with sessions=1, and an older Birdy that does not know the
	// parameter answers without it.
	Sessions     map[string]lgSession `json:"sessions,omitempty"`
	WantSessions bool                 `json:"-"`
	// WantTotal asks for Total. The counted query walks every match, so only a
	// caller that shows the number (the Routes tab, or total=1) opts in.
	WantTotal bool `json:"-"`
	// Pager draws the page controls, the same ones every other table in birdy has.
	Pager Pager `json:"-"`
}

var lgTypes = map[string]string{
	"for":      "Route for prefix / IP",
	"origin":   "Routes originated by an AS",
	"transit":  "Routes transiting an AS",
	"protocol": "Imported from peer",
	"export":   "Exported to peer",
	"noexport": "Rejected on export to peer",
}

func (s *Server) runLookingGlass(r *http.Request) LGView {
	return s.answerLookingGlass(r, s.lookingGlassRequest(r))
}

// runRoutesTab is the HTML Routes tab: it always asks for the total, which the
// pager turns into numbered pages. The trace and the API leave it off.
func (s *Server) runRoutesTab(r *http.Request) LGView {
	v := s.lookingGlassRequest(r)
	v.WantTotal = true
	return s.answerLookingGlass(r, v)
}

func (s *Server) lookingGlassRequest(r *http.Request) LGView {
	offset, limit := parsePageParams(r)
	v := LGView{
		Active:   "lg",
		ReadOnly: s.readOnly,
		Type:     r.URL.Query().Get("type"),
		Target:   strings.TrimSpace(r.URL.Query().Get("target")),
		Family:   r.URL.Query().Get("family"),
		All:      r.URL.Query().Get("all") == "1",
		Table:    strings.TrimSpace(r.URL.Query().Get("table")),
		Offset:   offset,
		Limit:    limit,

		ExcludeTransit: strings.TrimSpace(r.URL.Query().Get("exclude_transit")),
		Transit:        strings.TrimSpace(r.URL.Query().Get("transit")),
		// Opt-in, so a caller that never asks pays for no snapshot read.
		WantSessions: r.URL.Query().Get("sessions") == "1",
		WantTotal:    r.URL.Query().Get("total") == "1",
	}
	if v.Type == "" {
		v.Type = "for"
	}
	return v
}

// answerLookingGlass runs one settled query against this router or the selected
// instance, for the Routes tab and for the AS-path trace, which asks the same
// question with "all" for the per-route attributes.
func (s *Server) answerLookingGlass(r *http.Request, v LGView) LGView {
	// Settle the form before asking either side: a blank target or an unknown type
	// must not spend a query, on the target any more than on this router.
	id := selectedInstanceID(r)
	if id != 0 {
		v.ReadOnly, v.Remote = true, true
	}
	if v.Target == "" {
		return v
	}
	asns, err := settleLookingGlassQuery(&v)
	if err != nil {
		v.Err = err.Error()
		return v
	}
	if id != 0 {
		return s.remoteLookingGlass(r, id, v)
	}
	return s.localLookingGlass(r, v, asns)
}

// lgASNs holds the AS numbers of a settled query; zero means the query has none
// in that role.
type lgASNs struct {
	target         uint32
	transit        uint32
	excludeTransit uint32
}

// lgASNQueryTimeout bounds a local AS query: BIRD has no index on an AS path,
// so it scans tables until the page is full or this runs out.
const lgASNQueryTimeout = federation.LookingGlassScanBound

// settleLookingGlassQuery rejects what the chosen query type cannot honor, so a
// filter is never dropped silently and shown as if it had applied. The AS
// numbers in v are rewritten to their canonical decimal form, which is what a
// remote target echoes back.
func settleLookingGlassQuery(v *LGView) (lgASNs, error) {
	var asns lgASNs
	if _, ok := lgTypes[v.Type]; !ok {
		return asns, errors.New("unknown query type")
	}
	switch v.Family {
	case "", store.FamilyV4, store.FamilyV6:
	default:
		return asns, errors.New("unknown address family")
	}
	if v.Table != "" {
		if v.Type != "for" && v.Type != "origin" {
			return asns, errors.New("a routing table applies to a prefix or origin AS lookup only")
		}
		if birdc.ValidateRoutingTableName(v.Table) != nil {
			return asns, errors.New("invalid routing table name")
		}
	}
	var err error
	if v.Type == "origin" || v.Type == "transit" {
		if asns.target, err = settleASN(&v.Target, "an AS number"); err != nil {
			return asns, err
		}
	}
	if v.Transit != "" {
		if v.Type != "origin" {
			return asns, errors.New("a transit AS applies to an origin AS query only")
		}
		if asns.transit, err = settleASN(&v.Transit, "the transit AS number"); err != nil {
			return asns, err
		}
	}
	if v.ExcludeTransit != "" {
		if v.Type != "for" {
			return asns, errors.New("an excluded transit AS applies to a prefix lookup only")
		}
		if asns.excludeTransit, err = settleASN(&v.ExcludeTransit, "the excluded transit AS number"); err != nil {
			return asns, err
		}
	}
	return asns, nil
}

// settleASN leaves *field untouched on error, so the form shows what was typed.
func settleASN(field *string, what string) (uint32, error) {
	asn, err := birdc.ParseASN(*field)
	if err != nil {
		return 0, fmt.Errorf("%s is expected, such as 64500 or AS64500", what)
	}
	*field = strconv.FormatUint(uint64(asn), 10)
	return asn, nil
}

func routeFamily(family string) birdc.RouteFamily {
	switch family {
	case store.FamilyV4:
		return birdc.RouteFamilyIPv4
	case store.FamilyV6:
		return birdc.RouteFamilyIPv6
	default:
		return birdc.RouteFamilyAny
	}
}

func (s *Server) localLookingGlass(r *http.Request, v LGView, asns lgASNs) LGView {
	query := birdc.RoutePageQuery{
		All:               v.All,
		Family:            routeFamily(v.Family),
		Offset:            v.Offset,
		Limit:             v.Limit,
		ExcludeTransitASN: asns.excludeTransit,
		WithTotal:         v.WantTotal,
	}
	ctx := r.Context()
	if asns.target != 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, lgASNQueryTimeout)
		defer cancel()
	}
	page, err := s.localRoutePage(ctx, v, asns, query)
	v.Ran = true
	if err != nil {
		v.Err = err.Error()
		return v
	}
	v.Tables = s.decorateRoutes(page.Tables)
	if v.WantSessions {
		v.Sessions = s.localSessionContexts(v.Tables)
	}
	v.HasMore = page.HasMore
	v.Total = acceptTotal(page.Total, v)
	v.Pager = lookingGlassPager(r, v)
	return v
}

func (s *Server) localRoutePage(ctx context.Context, v LGView, asns lgASNs, query birdc.RoutePageQuery) (birdc.RoutePage, error) {
	switch v.Type {
	case "for":
		if v.Table != "" {
			return s.client.RoutesForTablePage(ctx, v.Target, v.Table, query)
		}
		return s.client.RoutesForPage(ctx, v.Target, query)
	case "origin":
		return s.client.RoutesByOriginASNPage(ctx, asns.target, asns.transit, v.Table, query)
	case "transit":
		return s.client.RoutesByTransitASNPage(ctx, asns.target, query)
	case "protocol":
		return s.client.RoutesByProtocolPage(ctx, v.Target, query)
	case "export":
		return s.client.RoutesExportPage(ctx, v.Target, query)
	case "noexport":
		return s.client.RoutesNoExportPage(ctx, v.Target, query)
	}
	return birdc.RoutePage{}, errors.New("unknown query type")
}

// remoteLookingGlassTimeout gives a remote AS scan the local bound plus the
// network margin. A counted query gets the count budget, so a slow count costs
// the page nothing but the total; every other remote query keeps the read budget.
func remoteLookingGlassTimeout(v LGView) time.Duration {
	switch {
	case v.Type == "origin" || v.Type == "transit":
		return federation.LookingGlassScanTimeout
	case v.WantTotal:
		return federation.LookingGlassCountTimeout
	}
	return remoteLookingGlassReadTimeout
}

const remoteLookingGlassReadTimeout = 6 * time.Second

const remoteLGFailure = "Could not read the remote looking glass: "

// remoteLGQueryFailed replaces the target's own sentence in transit: it comes
// from BIRD and can quote a path on the target's host.
const remoteLGQueryFailed = "The remote router could not run this query. Run it on that router to see why."

// errRemoteLGView keeps the decoder's message out: it quotes payload bytes.
var errRemoteLGView = errors.New("the remote Birdy returned invalid looking-glass data")

// remoteLGAnswer is what a target's /api/lg body is decoded into before any of it
// reaches the page. The echo fields are pointers so a missing one is told apart
// from a zero value, and the elements so a null is told apart from an empty table.
type remoteLGAnswer struct {
	Type   *string `json:"type"`
	Target *string `json:"target"`
	Family *string `json:"family"`
	All    *bool   `json:"all"`
	Table  *string `json:"table"`
	// ExcludeTransit and Transit are pointers like Table: an older Birdy ignores
	// them and would answer the unfiltered query.
	ExcludeTransit *string `json:"excludeTransit"`
	Transit        *string `json:"transit"`
	Offset         *int    `json:"offset"`
	Limit          *int    `json:"limit"`
	Ran            *bool   `json:"ran"`
	HasMore        *bool   `json:"hasMore"`
	// Total is optional: an older Birdy ignores total=1 and omits it.
	Total  *int             `json:"total"`
	Err    string           `json:"err"`
	Tables []*remoteLGTable `json:"tables"`
	// Sessions is absent from an older Birdy, which leaves the graph without
	// session context.
	Sessions map[string]lgSession `json:"sessions"`
}

// remoteLGTable is one table of a remote answer.
type remoteLGTable struct {
	Name   string     `json:"Name"`
	Routes []*lgRoute `json:"Routes"`
}

// The pager is not on the wire and is rebuilt from the page the target reported;
// this router's BIRD is never asked and a failed read stays an error.
func (s *Server) remoteLookingGlass(r *http.Request, id int64, v LGView) LGView {
	instance, ok, err := s.store.GetInstance(id)
	if err != nil {
		s.log.Error("could not resolve the selected instance", "instance", id, "error", err)
	}
	if err != nil || !ok {
		v.Err = remoteLGFailure + errRemoteInstanceGone.Error()
		return v
	}
	ctx, cancel := context.WithTimeout(r.Context(), remoteLookingGlassTimeout(v))
	defer cancel()
	body, err := s.remote(instance.BaseURL, instance.Token).FetchLookingGlass(ctx, lookingGlassQuery(v))
	if err != nil {
		v.Err = remoteLGFailure + err.Error()
		return v
	}
	answer, err := decodeRemoteLG(body, v)
	if err != nil {
		s.log.Error("invalid remote looking-glass answer", "instance", id, "error", err)
		v.Err = remoteLGFailure + errRemoteLGView.Error()
		return v
	}
	// The target's BIRD refused the query: keep it an error so the empty-result
	// text does not claim the query found nothing.
	if answer.Err != "" {
		v.Err = remoteLGQueryFailed
		return v
	}
	v.Tables = answer.tables()
	if v.WantSessions {
		v.Sessions = collectSessions(v.Tables, func(protocol string) (lgSession, bool) {
			session, ok := answer.Sessions[protocol]
			return session, ok
		})
	}
	v.HasMore = *answer.HasMore
	v.Total = acceptTotal(answer.Total, v)
	v.Ran = true
	v.Pager = lookingGlassPager(r, v)
	return v
}

// An answer that names another query is not this query's result, and a null
// table or route would panic the template that walks it.
func decodeRemoteLG(body []byte, sent LGView) (remoteLGAnswer, error) {
	var answer remoteLGAnswer
	if err := json.Unmarshal(body, &answer); err != nil {
		return remoteLGAnswer{}, err
	}
	if answer.Type == nil || answer.Target == nil || answer.All == nil ||
		answer.Offset == nil || answer.Limit == nil || answer.Ran == nil || answer.HasMore == nil {
		return remoteLGAnswer{}, errors.New("the answer does not echo the query")
	}
	// This instance sends the trimmed target, so a padded echo is the same query.
	if *answer.Type != sent.Type || strings.TrimSpace(*answer.Target) != sent.Target ||
		*answer.All != sent.All || *answer.Offset != sent.Offset || *answer.Limit != sent.Limit {
		return remoteLGAnswer{}, fmt.Errorf("the answer echoes another query: type %q target %q offset %d limit %d",
			*answer.Type, *answer.Target, *answer.Offset, *answer.Limit)
	}
	// An older Birdy drops the unknown parameter and answers its default tables;
	// taking that for the chosen table would show the wrong routes as right.
	if sent.Table != "" && (answer.Table == nil || *answer.Table != sent.Table) {
		return remoteLGAnswer{}, errors.New("the answer does not echo the routing table")
	}
	if sent.Family != "" && (answer.Family == nil || *answer.Family != sent.Family) {
		return remoteLGAnswer{}, errors.New("the answer does not echo the address family")
	}
	if err := answer.checkASNFilters(sent); err != nil {
		return remoteLGAnswer{}, err
	}
	if !*answer.Ran {
		return remoteLGAnswer{}, errors.New("the answer reports no finished query")
	}
	for i, table := range answer.Tables {
		if table == nil {
			return remoteLGAnswer{}, fmt.Errorf("table %d is null", i)
		}
		for j, route := range table.Routes {
			if route == nil {
				return remoteLGAnswer{}, fmt.Errorf("table %d route %d is null", i, j)
			}
		}
	}
	return answer, nil
}

// checkASNFilters refuses an answer that did not apply a filter it was sent: an
// older Birdy drops the parameter and the unfiltered routes would pass as filtered.
func (a remoteLGAnswer) checkASNFilters(sent LGView) error {
	if sent.ExcludeTransit != "" && (a.ExcludeTransit == nil || *a.ExcludeTransit != sent.ExcludeTransit) {
		return errors.New("the answer does not echo the excluded transit AS")
	}
	if sent.Transit != "" && (a.Transit == nil || *a.Transit != sent.Transit) {
		return errors.New("the answer does not echo the transit AS")
	}
	return nil
}

// decodeRemoteLG has ruled out the nulls, so the pointers can be dereferenced here.
func (a remoteLGAnswer) tables() []lgTable {
	out := make([]lgTable, 0, len(a.Tables))
	for _, table := range a.Tables {
		routes := make([]lgRoute, 0, len(table.Routes))
		for _, route := range table.Routes {
			routes = append(routes, *route)
		}
		out = append(out, lgTable{Name: table.Name, Routes: routes})
	}
	return out
}

// Only query-form parameters travel: a tab marker or a stray parameter from
// the browser never reaches the target.
func lookingGlassQuery(v LGView) url.Values {
	all := "0"
	if v.All {
		all = "1"
	}
	q := url.Values{}
	q.Set("type", v.Type)
	q.Set("target", v.Target)
	if v.Family != "" {
		q.Set("family", v.Family)
	}
	q.Set("all", all)
	q.Set("offset", strconv.Itoa(v.Offset))
	q.Set("limit", strconv.Itoa(v.Limit))
	if v.Table != "" {
		q.Set("table", v.Table)
	}
	if v.ExcludeTransit != "" {
		q.Set("exclude_transit", v.ExcludeTransit)
	}
	if v.Transit != "" {
		q.Set("transit", v.Transit)
	}
	if v.WantSessions {
		q.Set("sessions", "1")
	}
	if v.WantTotal {
		q.Set("total", "1")
	}
	return q
}

// localTableNames returns no names when BIRD cannot list them: the inventory is a
// convenience, and the default lookup must keep working without it.
func (s *Server) localTableNames(ctx context.Context) []string {
	names, err := s.client.RoutingTables(ctx)
	if err != nil {
		s.log.Warn("could not list the routing tables", "error", err)
		return nil
	}
	return names
}

// remoteTableNames asks the selected instance for its inventory through the
// looking-glass contract. An older Birdy ignores tables=1 and sends none, which
// leaves the table choice out rather than guessing it.
func (s *Server) remoteTableNames(r *http.Request, id int64) []string {
	instance, ok, err := s.store.GetInstance(id)
	if err != nil || !ok {
		return nil
	}
	ctx, cancel := context.WithTimeout(r.Context(), 6*time.Second)
	defer cancel()
	body, err := s.remote(instance.BaseURL, instance.Token).FetchLookingGlass(ctx, url.Values{"type": {"for"}, "tables": {"1"}})
	if err != nil {
		s.log.Warn("could not list the remote routing tables", "instance", id, "error", err)
		return nil
	}
	var answer struct {
		TableNames []string `json:"tableNames"`
	}
	if err := json.Unmarshal(body, &answer); err != nil {
		s.log.Warn("invalid remote routing-table inventory", "instance", id, "error", err)
		return nil
	}
	names := make([]string, 0, len(answer.TableNames))
	for _, name := range answer.TableNames {
		if birdc.ValidateRoutingTableName(name) == nil {
			names = append(names, name)
		}
	}
	return names
}

func (v LGView) routeCount() int {
	shown := 0
	for _, t := range v.Tables {
		shown += len(t.Routes)
	}
	return shown
}

// acceptTotal drops a count the page itself contradicts instead of failing the
// query: a wrong number would draw page links to nowhere, while the page is
// still right. A count is never trusted when it was not asked for.
func acceptTotal(total *int, v LGView) *int {
	if total == nil || !v.WantTotal {
		return nil
	}
	shown := v.routeCount()
	// Subtracting keeps a huge total or offset from overflowing the sum.
	if *total < 0 {
		return nil
	}
	if shown == 0 {
		// A page past the last route: the count lies at or before the offset.
		if v.HasMore || *total > v.Offset {
			return nil
		}
		return total
	}
	beyondOffset := *total - v.Offset
	if v.HasMore && beyondOffset <= shown || !v.HasMore && beyondOffset != shown {
		return nil
	}
	return total
}

// Without an exact total the pager offers only the pages it can prove exist.
// The footer keeps its range wording either way.
func lookingGlassPager(r *http.Request, v LGView) Pager {
	total := TotalUnknown
	if v.Total != nil {
		total = *v.Total
	}
	pager := newPager(r, v.Offset, v.Limit, v.routeCount(), total, v.HasMore)
	pager.rangeSummary = true
	return pager
}

// decorateRoutes annotates every route's communities with decoded labels so the
// looking glass can show what a route is tagged with, not just the raw tuples.
func (s *Server) decorateRoutes(tables []birdc.RouteTable) []lgTable {
	semantic, named := s.routeCommunityLabels()
	out := make([]lgTable, 0, len(tables))
	for _, t := range tables {
		dt := lgTable{Name: t.Name, Routes: make([]lgRoute, 0, len(t.Routes))}
		for _, r := range t.Routes {
			dt.Routes = append(dt.Routes, lgRoute{RouteEntry: r, Comms: decodeCommunities(r.Communities, semantic, named)})
		}
		out = append(out, dt)
	}
	return out
}

// blankLG is the looking-glass view with no query run — just the form, for when
// the Routes tab is not the active one.
func (s *Server) blankLG() LGView {
	return LGView{Active: "lg", ReadOnly: s.readOnly, Type: "for"}
}

func (s *Server) apiLookingGlass(w http.ResponseWriter, r *http.Request) {
	v := s.runLookingGlass(r)
	// Only the API carries the inventory; the HTML looking glass has no table choice.
	if r.URL.Query().Get("tables") == "1" && selectedInstanceID(r) == 0 {
		v.TableNames = s.localTableNames(r.Context())
	}
	writeJSON(w, v)
}
