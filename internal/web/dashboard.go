package web

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/valcryst/birdy-ng/internal/birdc"
	"github.com/valcryst/birdy-ng/internal/birdcfg"
	"github.com/valcryst/birdy-ng/internal/configmap"
	"github.com/valcryst/birdy-ng/internal/poller"
	"github.com/valcryst/birdy-ng/internal/store"
)

type protoRow struct {
	Name          string `json:"name"`
	Proto         string `json:"proto"`
	Table         string `json:"table"`
	DefaultTables bool   `json:"defaultTables,omitempty"`
	State         string `json:"state"`
	Since         string `json:"since"`
	Info          string `json:"info"`
	Up            bool   `json:"up"`

	// Route counts summed across the session's channels. HasCounts is
	// false when no detail is available: non-BGP protocols and sessions
	// that are down.
	HasCounts bool    `json:"hasCounts"`
	Imported  int     `json:"imported"`
	Filtered  int     `json:"filtered"`
	Exported  int     `json:"exported"`
	LimitPct  float64 `json:"limitPct"`  // worst channel, 0–100; -1 when no import limit is set
	LimitText string  `json:"limitText"` // e.g. "137 / 1000 (ipv4)"

	Configured        bool `json:"configured"`
	ConfigUnavailable bool `json:"configUnavailable,omitempty"`
	// Disabled: the model has this peer switched off, so BIRD is not even trying
	// to connect. BIRD calls that "down", the same word it uses for a session that
	// failed — but one is a fault and the other is a decision, and a dashboard that
	// paints them the same colour teaches you to ignore red.
	Disabled bool `json:"disabled"`
	// SessionRole is the iBGP/eBGP role BIRD reported for this session, from its
	// Session line or the local/remote AS pair. Empty when neither settled it; it
	// is never inferred from the peer's name.
	SessionRole string `json:"sessionRole,omitempty"`
	NeighborAS  string `json:"neighborAS,omitempty"`
	IPv4        bool   `json:"ipv4,omitempty"`
	IPv6        bool   `json:"ipv6,omitempty"`
	// SessionRoleNote says where SessionRole came from or why it is empty.
	SessionRoleNote string `json:"-"`
}

// IsBGP separates the sessions an operator cares about from the plumbing BIRD
// needs to function (device, kernel, static, direct).
func (p protoRow) IsBGP() bool { return strings.EqualFold(p.Proto, "BGP") }

func (p protoRow) IsPipe() bool { return strings.EqualFold(p.Proto, "Pipe") }

// BGPState is the state BIRD itself names — Established, Active, Connect, Idle —
// which "show protocols" reports in the Info column. State is only up/down/start,
// and an operator reading a BGP table expects BIRD's vocabulary.
func (p protoRow) BGPState() string {
	if p.Info != "" {
		return p.Info
	}
	return p.State
}

// DashboardView is both the html/template data for GET / and the base of the
// JSON body for GET /api/dashboard (see dashboardPayload), so the two can never
// drift apart.
type DashboardView struct {
	Active     string       `json:"-"`
	ReadOnly   bool         `json:"readOnly"`
	PeerImport bool         `json:"-"`
	Status     birdc.Status `json:"status"`
	LocalASN   string       `json:"localASN"`
	// Protocols is every protocol BIRD reports; Sessions and Infra are the same
	// rows split for display. The API keeps the flat list.
	Protocols []protoRow `json:"protocols"`
	Sessions  []protoRow `json:"-"`
	Infra     []protoRow `json:"-"`
	// UpCount/DownCount count every protocol; SessionUp/SessionDown count only the
	// BGP sessions. The dashboard's session stats and health verdict use the latter
	// — device/kernel/static/RPKI are infrastructure, not sessions.
	UpCount   int `json:"upCount"`
	DownCount int `json:"downCount"`
	SessionUp int `json:"sessionUp"`
	// SessionDown counts only sessions that are down and were meant to be up.
	// SessionDisabled counts the ones switched off in the model — they are not a
	// fault, and folding them into "down" would make the health verdict lie.
	SessionDown       int           `json:"sessionDown"`
	SessionDisabled   int           `json:"sessionDisabled"`
	SessionManaged    int           `json:"sessionManaged"`
	SessionUnmanaged  int           `json:"sessionUnmanaged"`
	ConfigUnavailable bool          `json:"configUnavailable,omitempty"`
	TotalRoutes       int           `json:"totalRoutes"`
	RIB               *dashboardRIB `json:"rib,omitempty"`
	PollErr           string        `json:"pollErr,omitempty"`
	UpdatedAt         time.Time     `json:"updatedAt"`
	RecentEvents      []store.Event `json:"recentEvents"`

	// One-line verdict shown in the dashboard hero. Computed here rather than
	// in the template or dashboard.js so the first paint and every poll agree.
	StatusText string `json:"statusText"`
	StatusOK   bool   `json:"statusOK"`

	// History is a short, downsampled imported-route series per session name, for
	// the dashboard's trend sparklines. Each point carries its timestamp so the
	// chart can name what is under the cursor. Sent in the JSON so the sparkline
	// survives the live table rebuild, and drawn identically server-side on first
	// paint.
	History map[string]Series `json:"history"`
	// ImportTrend is empty for a remote running a version that does not send it.
	ImportTrend    Series `json:"importTrend"`
	InstanceName   string `json:"instanceName"`
	InstanceRemote bool   `json:"instanceRemote"`
}

// dashboardEvent is one activity row in the dashboard API: the stored event plus
// the badge the browser has to repaint after a poll.
type dashboardEvent struct {
	store.Event
	BadgeClass string `json:"badgeClass"`
	BadgeLabel string `json:"badgeLabel"`
}

// dashboardPayload is the JSON body of GET /api/dashboard. The badge travels
// with the event because dashboard.js repaints the activity table from this
// payload; a second mapping in the browser is how that table ended up painting
// some kinds without a colour.
//
// The row list shadows the view's own, since encoding/json prefers the shallower
// field of a name. Remote instances are decoded into DashboardView, which drops
// the badge, so a remote dashboard is painted with this version's mapping.
type dashboardPayload struct {
	DashboardView
	RecentEvents []dashboardEvent `json:"recentEvents"`
}

func newDashboardPayload(v DashboardView) dashboardPayload {
	rows := make([]dashboardEvent, 0, len(v.RecentEvents))
	for _, event := range v.RecentEvents {
		class, label := eventBadgeParts(event.Kind)
		rows = append(rows, dashboardEvent{Event: event, BadgeClass: class, BadgeLabel: label})
	}
	return dashboardPayload{DashboardView: v, RecentEvents: rows}
}

// protoRowFromSummary is the identity half of a protocol table row: what BIRD
// printed, before any poller state or model annotation.
func protoRowFromSummary(p birdc.ProtocolSummary) protoRow {
	return protoRow{
		Name: p.Name, Proto: p.Proto, Table: p.Table, State: p.State, Since: p.Since, Info: p.Info,
		LimitPct: -1,
	}
}

// buildProtoRows turns a poll snapshot into the table rows shared by the
// dashboard and the sessions page, so the two can never disagree about what
// BIRD is doing.
func buildProtoRows(snap poller.Snapshot) (rows []protoRow, up, down int) {
	for _, p := range snap.Protocols {
		row := protoRowFromSummary(p)
		st, ok := snap.States[p.Name]
		if ok {
			row.Up = st.Up
			if row.IsBGP() {
				row.SessionRole, row.SessionRoleNote = bgpSessionRoleLabel(st.SessionType, st.NeighborAS, st.LocalAS)
				row.NeighborAS, row.IPv4, row.IPv6 = st.NeighborAS, st.IPv4, st.IPv6
			}
		}
		if row.Up {
			up++
		} else {
			down++
		}
		if ok && len(st.Channels) > 0 {
			row.HasCounts = true
			// BIRD may report no main table even though its channels each have one.
			useChannelTables := row.Table == "" || row.Table == "---"
			var tables []string
			for _, ch := range st.Channels {
				if useChannelTables && ch.Table != "" && ch.Table != "---" && !slices.Contains(tables, ch.Table) {
					tables = append(tables, ch.Table)
				}
				row.Imported += ch.RoutesImported
				row.Filtered += ch.RoutesFiltered
				row.Exported += ch.RoutesExported
				limit, _ := birdc.ParseImportLimit(ch.ImportLimit)
				if limit <= 0 {
					continue
				}
				pct := min(float64(ch.RoutesImported)/float64(limit)*100, 100)
				if pct >= row.LimitPct {
					row.LimitPct = pct
					row.LimitText = fmt.Sprintf("%s / %s (%s)", comma(ch.RoutesImported), comma(limit), ch.AFI)
				}
			}
			if len(tables) > 0 {
				row.Table = strings.Join(tables, ", ")
			}
		}
		row.DefaultTables = row.IsBGP() && (row.Table == "master4, master6" || row.Table == "master6, master4")
		rows = append(rows, row)
	}
	return rows, up, down
}

func (s *Server) buildDashboardView() DashboardView {
	snap := s.poller.Snapshot()
	v := DashboardView{
		Active:      "dashboard",
		ReadOnly:    s.readOnly,
		Status:      snap.Status,
		UpdatedAt:   snap.UpdatedAt,
		TotalRoutes: snap.TotalRoutes,
	}
	settings, settingsFound, configErr := s.store.GetSettings()
	if configErr == nil {
		v.PeerImport = !settingsFound || settings.ConfigMode == store.ConfigModeNative
		if settings.LocalASN.Valid {
			v.LocalASN = strconv.FormatInt(settings.LocalASN.Int64, 10)
		}
	}
	if snap.Err != nil {
		v.PollErr = snap.Err.Error()
	}
	v.Protocols, v.UpCount, v.DownCount = buildProtoRows(snap)

	tableFamilies := map[string]string{"master4": "ipv4", "master6": "ipv6"}
	var enabledByName map[string]bool
	if configErr == nil && slices.ContainsFunc(v.Protocols, protoRow.IsBGP) {
		enabledByName, configErr = s.dashboardPeerNames(settings, tableFamilies)
	}
	v.RIB = dashboardRouteCounts(snap, tableFamilies)
	v.ConfigUnavailable = configErr != nil
	for i := range v.Protocols {
		row := &v.Protocols[i]
		if row.IsBGP() {
			enabled, configured := enabledByName[row.Name]
			row.Configured = configured
			row.ConfigUnavailable = v.ConfigUnavailable
			row.Disabled = configured && !enabled
			if settings.ConfigMode == store.ConfigModeAdaptive {
				row.Disabled = snap.States[row.Name].Disabled
			}
			v.Sessions = append(v.Sessions, *row)
			if row.Configured {
				v.SessionManaged++
			} else if !row.ConfigUnavailable {
				v.SessionUnmanaged++
			}
			switch {
			// A disabled peer that BIRD still has up has not been applied yet; it is
			// genuinely still carrying traffic, so it counts as up until it isn't.
			case row.Disabled && !row.Up:
				v.SessionDisabled++
			case row.Up:
				v.SessionUp++
			default:
				v.SessionDown++
			}
		} else {
			v.Infra = append(v.Infra, *row)
		}
	}

	if events, err := s.store.ListEvents(8, 0); err == nil {
		v.RecentEvents = events
	}
	v.History, v.ImportTrend = s.dashboardHistory()
	v.StatusText, v.StatusOK = sessionVerdict(v.PollErr, v.SessionUp+v.SessionDown, v.SessionDown, v.SessionDisabled)
	return v
}

type dashboardRIB struct {
	IPv4   int  `json:"ipv4"`
	IPv6   int  `json:"ipv6"`
	Other  int  `json:"other"`
	Delta4 *int `json:"delta4,omitempty"`
	Delta6 *int `json:"delta6,omitempty"`
}

func dashboardRouteCounts(snap poller.Snapshot, families map[string]string) *dashboardRIB {
	if len(snap.RouteTables) == 0 {
		return nil
	}
	// A live channel is stronger evidence than a declaration not yet applied.
	for _, state := range snap.States {
		for _, ch := range state.Channels {
			if ch.Table != "" && ch.Table != "---" && ch.AFI != "" {
				families[ch.Table] = ch.AFI
			}
		}
	}
	sum := func(tables []birdc.RouteCountEntry) dashboardRIB {
		var rib dashboardRIB
		for _, t := range tables {
			switch families[t.Table] {
			case "ipv4":
				rib.IPv4 += t.Routes
			case "ipv6":
				rib.IPv6 += t.Routes
			default:
				rib.Other += t.Routes
			}
		}
		return rib
	}
	rib := sum(snap.RouteTables)
	if len(snap.RouteTables6h) > 0 {
		before := sum(snap.RouteTables6h)
		if before.Other == 0 && rib.Other == 0 {
			d4, d6 := rib.IPv4-before.IPv4, rib.IPv6-before.IPv6
			rib.Delta4, rib.Delta6 = &d4, &d6
		}
	}
	return &rib
}

func (s *Server) dashboardPeerNames(settings store.Settings, tableFamilies map[string]string) (map[string]bool, error) {
	if settings.ConfigMode != store.ConfigModeAdaptive {
		return s.store.PeerNameEnabled()
	}
	root := settings.ConfigBaseline.Root
	if root == "" {
		root = adaptiveRoot
	}
	// Coverage only needs declarations on disk, not a candidate or its baseline hashes.
	parsed := birdcfg.ParseConfigTree(root, filepath.Clean(s.birdConfPath))
	if len(parsed.Diagnostics) != 0 {
		return nil, fmt.Errorf("adaptive peer configuration unavailable")
	}
	for _, table := range configmap.TableDeclarations(parsed) {
		tableFamilies[table.Name] = table.Family
	}
	peers := configmap.ProjectConfig(parsed).Peers
	enabled := make(map[string]bool, len(peers))
	for _, peer := range peers {
		enabled[peer.Name] = true
	}
	return enabled, nil
}

// sessionVerdict renders the hero's headline answer to "is my router healthy?".
// total counts only the sessions meant to be up: a peer you switched off is not a
// session that is down, and rolling it into the verdict would turn a deliberate
// change into a permanent red banner.
func sessionVerdict(pollErr string, total, down, disabled int) (string, bool) {
	off := ""
	if disabled > 0 {
		off = fmt.Sprintf(" · %d disabled", disabled)
	}
	switch {
	case pollErr != "":
		return "BIRD unreachable", false
	case total == 0 && disabled > 0:
		return fmt.Sprintf("No active BGP sessions (%d disabled)", disabled), true
	case total == 0:
		return "No BGP sessions", false
	case down == 0:
		return fmt.Sprintf("All %d %s up%s", total, plural(total, "session"), off), true
	default:
		return fmt.Sprintf("%d of %d %s down%s", down, total, plural(total, "session"), off), false
	}
}

func plural(n int, word string) string {
	if n == 1 {
		return word
	}
	return word + "s"
}

func (s *Server) handleDashboard(w http.ResponseWriter, r *http.Request) {
	render(w, s.log, "dashboard.html", s.selectedDashboardView(r))
}

func (s *Server) apiDashboard(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, newDashboardPayload(s.selectedDashboardView(r)))
}

func (s *Server) selectedDashboardView(r *http.Request) DashboardView {
	id := selectedInstanceID(r)
	if id == 0 {
		v := s.buildDashboardView()
		v.InstanceName = s.localInstanceName()
		return v
	}
	instance, ok, err := s.store.GetInstance(id)
	if err != nil || !ok {
		v := DashboardView{Active: "dashboard", InstanceName: "Unknown instance", InstanceRemote: true, PollErr: "The selected Birdy instance no longer exists."}
		v.StatusText, v.StatusOK = sessionVerdict(v.PollErr, 0, 0, 0)
		return v
	}
	ctx, cancel := context.WithTimeout(r.Context(), 6*time.Second)
	defer cancel()
	body, err := s.remote(instance.BaseURL, instance.Token).FetchDashboard(ctx)
	if err != nil {
		v := DashboardView{Active: "dashboard", InstanceName: instance.Name, InstanceRemote: true, PollErr: err.Error()}
		v.StatusText, v.StatusOK = sessionVerdict(v.PollErr, 0, 0, 0)
		return v
	}
	var v DashboardView
	if err := json.Unmarshal(body, &v); err != nil {
		v = DashboardView{PollErr: "The remote Birdy returned invalid dashboard data."}
	}
	v.Active, v.InstanceName, v.InstanceRemote = "dashboard", instance.Name, true
	if v.PollErr != "" {
		v.StatusText, v.StatusOK = sessionVerdict(v.PollErr, 0, 0, 0)
	}
	for _, row := range v.Protocols {
		if row.IsBGP() {
			v.Sessions = append(v.Sessions, row)
		} else {
			v.Infra = append(v.Infra, row)
		}
	}
	return v
}

// Replace the cached history rather than mutating it while requests may still read it.
func (s *Server) dashboardHistory() (map[string]Series, Series) {
	s.histMu.Lock()
	defer s.histMu.Unlock()
	if s.histCache != nil && time.Since(s.histComputed) < dashboardHistoryTTL {
		return s.histCache, s.histTotal
	}
	samples, err := s.store.RecentSamples(time.Now().Add(-dashboardHistoryWindow))
	if err != nil {
		return s.histCache, s.histTotal
	}
	s.histCache = seriesByProtocol(samples, dashboardHistoryPoints)
	s.histTotal = importTotal(samples, dashboardHistoryPoints)
	s.histComputed = time.Now()
	return s.histCache, s.histTotal
}

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(v)
}
