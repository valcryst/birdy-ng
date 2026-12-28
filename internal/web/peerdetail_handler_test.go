package web

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/valcryst/birdy-ng/internal/birdc"
)

func TestPeersListShowsLiveState(t *testing.T) {
	env := newTestEnv(t, false)

	form := peerForm()
	form.Set("name", "edge_v4") // live in the fake client
	env.do(t, "POST", "/peers/new", form)
	form = peerForm()
	form.Set("name", "not_in_bird")
	form.Set("neighborIp", "198.51.100.2")
	assertSeeOther(t, env.do(t, "POST", "/peers/new", form), "create a peer absent from BIRD")

	body := env.do(t, "GET", "/peers", nil).Body.String()
	if !strings.Contains(body, `href="/peers/edge_v4"`) {
		t.Error("a peer name should link to its detail page")
	}
	if !strings.Contains(body, "not applied") {
		t.Error("a configured peer BIRD has no protocol for should say so")
	}
	if strings.Contains(body, "not running") {
		t.Error(`"not running" reads like a failure; it is an unapplied config`)
	}
}

// /sessions/{name} was the live view before it moved beside the peer.
func TestLegacySessionDetailRedirects(t *testing.T) {
	env := newTestEnv(t, false)
	rec := env.do(t, "GET", "/sessions/edge_v4", nil)
	if rec.Code != http.StatusMovedPermanently {
		t.Fatalf("want 301, got %d", rec.Code)
	}
	if got := rec.Header().Get("Location"); got != "/peers/edge_v4" {
		t.Errorf("Location = %q", got)
	}
}

// The literal routes must win over the {name} wildcard.
func TestPeerEditNotShadowedByDetailRoute(t *testing.T) {
	env := newTestEnv(t, false)
	form := peerForm()
	env.do(t, "POST", "/peers/new", form)

	rec := env.do(t, "GET", "/peers/transit_v4/edit", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("want 200, got %d", rec.Code)
	}
	if !strings.Contains(rec.Body.String(), `name="neighborIp"`) {
		t.Error("/peers/{name}/edit should render the peer form")
	}
	if rec := env.do(t, "GET", "/peers/new", nil); rec.Code != http.StatusOK {
		t.Fatalf("/peers/new should render the create form, got %d", rec.Code)
	}
}

// liveDetail makes the fake BIRD answer "show protocols all edge_v4", which is
// what turns the detail page from "not applied" into the live view.
func liveDetail(env *testEnv) {
	env.fc.details["edge_v4"] = birdc.ProtocolDetail{
		Summary:  birdc.ProtocolSummary{Proto: "BGP", State: "up"},
		BGPState: "Established",
		RawLines: []string{"edge_v4     BGP    ---    up    2026-07-08    Established"},
	}
}

func TestPeerDetailTabs(t *testing.T) {
	env := newTestEnv(t, false)
	liveDetail(env)

	body := env.do(t, "GET", "/peers/edge_v4", nil).Body.String()
	for _, want := range []string{`data-tab="general"`, `data-tab="bird"`, `show protocols all edge_v4`} {
		if !strings.Contains(body, want) {
			t.Errorf("peer detail is missing %q", want)
		}
	}
	// General is the default, so the BIRD output panel ships hidden.
	if !strings.Contains(body, `data-tab-panel="bird" hidden`) {
		t.Error("the BIRD output panel should be hidden until selected")
	}

	body = env.do(t, "GET", "/peers/edge_v4?tab=bird", nil).Body.String()
	if !strings.Contains(body, `data-tab-panel="general" hidden`) {
		t.Error("?tab=bird should hide the General panel, so the tab survives a reload")
	}
	if strings.Contains(body, `data-tab-panel="bird" hidden`) {
		t.Error("?tab=bird should show the BIRD output panel")
	}
}

func TestPeerRoutesTracePrefixes(t *testing.T) {
	env := newTestEnv(t, false)
	routes := []birdc.RouteTable{{Name: "blue", Routes: []birdc.RouteEntry{
		{Network: "203.0.113.0/24"}, {Network: "2001:db8::/32"}, {Network: "64512:1 203.0.113.0/24"},
	}}}
	for _, dir := range []string{"protocol", "export", "noexport"} {
		env.fc.routes[dir+":edge_v4"] = routes
		rec := env.do(t, "GET", "/api/peers/edge_v4/routes?dir="+dir, nil)
		var page PeerRoutesView
		if err := json.Unmarshal(rec.Body.Bytes(), &page); err != nil {
			t.Fatalf("%s: %v", dir, err)
		}
		if len(page.TracePrefixes) != 2 || !page.TracePrefixes["203.0.113.0/24"] || !page.TracePrefixes["2001:db8::/32"] {
			t.Errorf("%s trace prefixes: %v", dir, page.TracePrefixes)
		}
	}
}

func TestPeerDetailLinksDeclaredChannelFilters(t *testing.T) {
	env, _ := newAdaptiveEnv(t)
	writeAdaptiveFile(t, env.confPath, readAdaptiveFile(t, env.confPath)+`filter edge_out { reject; }`)
	liveDetail(env)
	detail := env.fc.details["edge_v4"]
	detail.Channels = []birdc.ChannelDetail{
		{AFI: "ipv4", ImportFilter: "verizon_in", ExportFilter: "edge_out"},
		{AFI: "ipv6", ImportFilter: "ACCEPT", ExportFilter: "missing_out"},
	}
	env.fc.details["edge_v4"] = detail

	body := env.do(t, "GET", "/peers/edge_v4", nil).Body.String()
	for _, name := range []string{"verizon_in", "edge_out"} {
		path := "/policies/" + name + "/edit"
		if !strings.Contains(body, `class="lg-trace-link" href="`+path+`">`+name+`</a>`) {
			t.Errorf("missing link to the %s editor", name)
		}
		if rec := env.do(t, "GET", path, nil); rec.Code != http.StatusOK {
			t.Errorf("editor %s returned %d", path, rec.Code)
		}
	}
	for _, name := range []string{"ACCEPT", "missing_out"} {
		if !strings.Contains(body, `>`+name+`</td>`) || strings.Contains(body, `/policies/`+name) {
			t.Errorf("%s must stay plain text", name)
		}
	}
}

func TestInheritedPoliciesNameTheirTemplate(t *testing.T) {
	env, _ := newAdaptiveEnv(t)
	writeAdaptiveFile(t, env.confPath, `filter base_in { accept; }
template bgp base {
  local as 65547;
  ipv4 { import filter base_in; export none; };
}
template bgp child from base {
  ipv4 { export where source = RTS_BGP; };
}
protocol bgp INHERITS from child { neighbor 192.0.2.1 as 65548; }
protocol bgp OVERRIDES from child { neighbor 192.0.2.2 as 65549; ipv4 { import all; }; }
`)
	liveDetail(env)
	for _, name := range []string{"INHERITS", "OVERRIDES"} {
		detail := env.fc.details["edge_v4"]
		detail.Channels = []birdc.ChannelDetail{{AFI: "ipv4", ImportFilter: "base_in", ExportFilter: "(unnamed)"}}
		env.fc.details[name] = detail
	}
	for path, want := range map[string]map[string]bool{
		"/peers/INHERITS":       {">, from base</span>": true, ">, from child</span>": true},
		"/peers/OVERRIDES":      {">, from base</span>": false, ">, from child</span>": true},
		"/peers/INHERITS/edit":  {"data-policy-origin>from base</span>": true, "data-policy-origin>from child</span>": true},
		"/peers/OVERRIDES/edit": {"data-policy-origin>from base</span>": false, "data-policy-origin>from child</span>": true},
	} {
		body := env.do(t, "GET", path, nil).Body.String()
		for text, shown := range want {
			if strings.Contains(body, text) != shown {
				t.Errorf("%s: %q shown is %v, want %v", path, text, !shown, shown)
			}
		}
	}
}

// An unknown ?tab= is a stale bookmark, not a 404.
func TestUnknownTabFallsBackToTheFirst(t *testing.T) {
	env := newTestEnv(t, false)
	liveDetail(env)
	rec := env.do(t, "GET", "/peers/edge_v4?tab=nonsense", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("want 200, got %d", rec.Code)
	}
	if !strings.Contains(rec.Body.String(), `data-tab-panel="bird" hidden`) {
		t.Error("an unknown tab should land on General")
	}
}

func TestAdaptivePeerDetailUsesConfigFiles(t *testing.T) {
	env, _ := newAdaptiveEnv(t)
	const name = "AS702_SR3_V4"
	liveDetail(env)
	env.fc.details[name] = env.fc.details["edge_v4"]
	form := peerForm()
	form.Set("name", "edge_v4")
	sabotageDB(t, env, "UPDATE settings SET config_mode = 'native' WHERE id = 1")
	if rec := env.do(t, "POST", "/peers/new", form); rec.Code != http.StatusSeeOther {
		t.Fatalf("create native peer: %d %s", rec.Code, rec.Body.String())
	}
	setAdaptiveMode(t, env)

	body := env.do(t, "GET", "/peers/"+name, nil).Body.String()
	if !strings.Contains(body, `href="/peers/AS702_SR3_V4/edit"`) || strings.Contains(body, "not managed by birdy") {
		t.Error("file-backed live peer should link to its configuration")
	}
	body = env.do(t, "GET", "/peers/edge_v4", nil).Body.String()
	if strings.Contains(body, `href="/peers/edge_v4/edit"`) || !strings.Contains(body, "not managed by birdy") {
		t.Error("a stale native peer row should not count as adaptive configuration")
	}

	delete(env.fc.details, name)
	body = env.do(t, "GET", "/peers/"+name, nil).Body.String()
	if !strings.Contains(body, "Not running") || strings.Contains(body, "holds this peer in its model") {
		t.Error("a configured adaptive peer missing from BIRD should not show native apply instructions")
	}

	env.fc.details[name] = env.fc.details["edge_v4"]
	writeAdaptiveFile(t, env.confPath, `include "missing.conf";`)
	body = env.do(t, "GET", "/peers/"+name, nil).Body.String()
	if !strings.Contains(body, "peer configuration unavailable") || strings.Contains(body, "not managed by birdy") || !strings.Contains(body, "Established") {
		t.Error("unreadable configuration should not hide live state or imply that the peer is unmanaged")
	}
}

func TestPeerDetailWithoutLiveProtocolDoesNotClaimConfigState(t *testing.T) {
	tests := []struct {
		name       string
		setup      func(t *testing.T) *testEnv
		peer       string
		wantBadge  string
		forbidText string
	}{
		{
			name: "unreadable adaptive configuration",
			setup: func(t *testing.T) *testEnv {
				env, _ := newAdaptiveEnv(t)
				writeAdaptiveFile(t, env.confPath, `include "missing.conf";`)
				return env
			},
			peer:       "AS702_SR3_V4",
			wantBadge:  "peer configuration unavailable",
			forbidText: "not managed by birdy",
		},
		{
			name:       "unknown peer",
			setup:      func(t *testing.T) *testEnv { return newTestEnv(t, false) },
			peer:       "ghost",
			wantBadge:  "not managed by birdy",
			forbidText: "peer configuration unavailable",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			env := tt.setup(t)
			body := env.do(t, "GET", "/peers/"+tt.peer, nil).Body.String()
			if !strings.Contains(body, "unknown protocol "+tt.peer) {
				t.Error("the page should show BIRD's live error")
			}
			if !strings.Contains(body, tt.wantBadge) {
				t.Errorf("badge %q missing", tt.wantBadge)
			}
			if strings.Contains(body, tt.forbidText) {
				t.Errorf("page must not contain %q", tt.forbidText)
			}
			if strings.Contains(body, "Configured in birdy") {
				t.Error("a peer without live detail must not claim to be configured in birdy")
			}
			if !strings.Contains(body, "No live state from BIRD.") {
				t.Error("a peer without live detail should say that BIRD returned no live state")
			}
		})
	}
}

// A peer birdy knows and BIRD does not is the normal read-only state, not an error.
func TestPeerDetailOfAnUnappliedPeerExplainsItself(t *testing.T) {
	env := newTestEnv(t, false)
	form := peerForm()
	form.Set("name", "not_running")
	env.do(t, "POST", "/peers/new", form)

	body := env.do(t, "GET", "/peers/not_running", nil).Body.String()
	if !strings.Contains(body, "Not applied") {
		t.Error("a configured peer BIRD has no protocol for should say it is not applied")
	}
	if !strings.Contains(body, `href="/changes"`) {
		t.Error("it should point at the config that would create it")
	}
}

func TestClonePeerPrefillsShapeNotIdentity(t *testing.T) {
	env := newTestEnv(t, false)
	withIdentity(t, env)

	// Make a source peer with a distinctive shape.
	form := peerForm()
	form.Set("name", "cust_a")
	form.Set("role", "customer")
	form.Set("neighborIp", "198.51.100.20")
	form.Set("remoteAsn", "64512")
	form.Set("password", "s3cr3t")
	form.Set("prependCount", "2")
	form.Set("importPolicyIds", "") // no chains, keep it simple
	if rec := env.do(t, "POST", "/peers/new", form); rec.Code != http.StatusSeeOther {
		t.Fatalf("create source: %d %s", rec.Code, rec.Body.String())
	}

	body := env.do(t, "GET", "/peers/new?from=cust_a", nil).Body.String()
	// The shape carries: role customer, prepend 2.
	if !strings.Contains(body, `value="customer" selected`) {
		t.Error("clone should carry the role")
	}
	if !strings.Contains(body, `Cloned from`) {
		t.Error("clone should note its source")
	}
	// The identity and secret do NOT carry.
	if strings.Contains(body, "198.51.100.20") || strings.Contains(body, "64512") {
		t.Error("clone must not carry the neighbor or ASN")
	}
	if strings.Contains(body, "s3cr3t") {
		t.Error("clone must never carry the password")
	}
}

// Cloning a peer that no longer exists falls back to a blank form, not a 404.
func TestCloneMissingPeerIsBlankForm(t *testing.T) {
	env := newTestEnv(t, false)
	withIdentity(t, env)
	rec := env.do(t, "GET", "/peers/new?from=ghost", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("want a blank form, got %d", rec.Code)
	}
	if strings.Contains(rec.Body.String(), "Cloned from") {
		t.Error("a missing source should not claim to be a clone")
	}
}
