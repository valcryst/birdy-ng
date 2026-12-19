package web

import (
	"fmt"
	"html"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"testing"

	"github.com/valcryst/birdy-ng/internal/store"
)

// The channel gives the test a happens-before edge to the handler goroutine, so the race detector stays quiet.
func newRecordingRPKITarget(t *testing.T) (*httptest.Server, chan url.Values) {
	t.Helper()
	queries := make(chan url.Values, 4)
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/capabilities" {
			w.Header().Set("Content-Type", "application/json")
			fmt.Fprint(w, `{"version":"0.8.0-dev","birdMode":"bird3","readOnly":true,"configMode":"native","pendingApply":null}`)
			return
		}
		if r.URL.Path != "/api/rpki" {
			t.Errorf("the remote read asked for %s", r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
			return
		}
		if r.Header.Get("Authorization") != "Bearer "+remoteTargetToken {
			t.Errorf("the RPKI read carried %q", r.Header.Get("Authorization"))
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		q := r.URL.Query()
		queries <- q
		offset, _ := strconv.Atoi(q.Get("offset"))
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprintf(w, `{"servers":[`+
			`{"ID":1,"Name":"remote_rtr_off","Host":"192.0.2.53","Port":3323,"Enabled":false},`+
			`{"ID":2,"Name":"remote_rtr_on","Host":"192.0.2.54","Port":3323,"Enabled":true,"Refresh":900,"Expire":172800}],`+
			`"live":{},"feeds":{},`+
			`"policies":[{"name":"REMOTE_IMPORT","rov":"log","peers":["remote_v4"]}],`+
			`"hasLogging":true,`+
			`"invalids":[{"Network":"203.0.113.%d/32","Type":"unicast","Protocol":"remote_v4"},`+
			`{"Network":"203.0.113.%d/32","Type":"unicast","Protocol":"remote_v4"}],`+
			`"invalidTotal":120,"invalidByTable":[],"invalidsHasMore":%t}`,
			offset+1, offset+2, offset+2 < 120)
	}))
	t.Cleanup(target.Close)
	return target, queries
}

func TestRemoteRPKIForwardsTheInvalidPageAndRebuildsItsPager(t *testing.T) {
	target, queries := newRecordingRPKITarget(t)
	env := newRemoteSelectionEnv(t, target)

	body := env.do(t, http.MethodGet, "/rpki?offset=50&limit=50").Body.String()
	var got url.Values
	select {
	case got = <-queries:
	default:
		t.Fatal("the remote page never asked the target")
	}
	if want := "limit=50&offset=50"; got.Encode() != want {
		t.Errorf("the target was asked %q, want %q", got.Encode(), want)
	}
	for _, want := range []string{
		"203.0.113.51/32", "203.0.113.52/32",
		"rows 51\u201352 of 120",
		`href="/rpki?limit=50&amp;offset=0"`,
		`href="/rpki?limit=50&amp;offset=100"`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("the remote page does not carry %q", want)
		}
	}
	links := anchorLinks(body)
	if len(links) == 0 {
		t.Fatal("the remote page yielded no links at all")
	}
	for _, link := range links {
		if strings.HasPrefix(link, "/api/") {
			t.Errorf("the remote page links to the target's API: %s", link)
		}
	}

	paged := env.do(t, http.MethodGet, "/rpki?soffset=1&limit=1").Body.String()
	if !strings.Contains(paged, "remote_rtr_on") {
		t.Error("the second server page does not show the target's second server")
	}
	if strings.Contains(paged, "remote_rtr_off") {
		t.Error("the second server page also shows the first server")
	}
	if want := "rows 2\u20132 of 2"; !strings.Contains(paged, want) {
		t.Errorf("the server pager does not carry %q", want)
	}
	api := env.do(t, http.MethodGet, "/api/rpki").Body.String()
	for _, want := range []string{`"remote_rtr_off"`, `"remote_rtr_on"`} {
		if !strings.Contains(api, want) {
			t.Errorf("the relayed RPKI answer does not carry the whole server list: it lacks %s", want)
		}
	}
}

// A modelled session's badge on the central page is the up flag the target
// published: the target reads BIRD, the central view cannot.
func TestRemoteRPKIPageShowsTheTargetsProtocolState(t *testing.T) {
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/rpki" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{"servers":[`+
			`{"ID":1,"Name":"remote_up","Host":"192.0.2.54","Port":3323,"Enabled":true},`+
			`{"ID":2,"Name":"remote_down","Host":"192.0.2.55","Port":3323,"Enabled":true}],`+
			`"live":{`+
			`"remote_up":{"name":"remote_up","proto":"RPKI","table":"---","state":"up","since":"2026-12-03","info":"Established","up":true},`+
			`"remote_down":{"name":"remote_down","proto":"RPKI","table":"---","state":"start","since":"2026-12-03","info":"","up":false}},`+
			`"feeds":{},"policies":[],"hasLogging":false,"invalids":[],"invalidTotal":0,"invalidByTable":[],"invalidsHasMore":false}`)
	}))
	defer target.Close()
	env := newRemoteSelectionEnv(t, target)

	body := env.do(t, http.MethodGet, "/rpki").Body.String()
	for _, want := range []string{
		`badge-success"><span class="dot"></span>Established`,
		`badge-danger"><span class="dot"></span>start`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("the central page does not show the target's protocol state: missing %q", want)
		}
	}
}

func TestRemoteBMPPagesTheTargetsStationsLocally(t *testing.T) {
	env := newRemoteSelectionEnv(t, newRemoteFederationTarget(t))

	paged := env.do(t, http.MethodGet, "/bmp?offset=1&limit=1").Body.String()
	if !strings.Contains(paged, "remote_bmp_on") {
		t.Error("the second station page does not show the target's second station")
	}
	if strings.Contains(paged, "remote_bmp_off") {
		t.Error("the second station page also shows the first station")
	}
	if want := "rows 2\u20132 of 2"; !strings.Contains(paged, want) {
		t.Errorf("the station pager does not carry %q", want)
	}
	api := env.do(t, http.MethodGet, "/api/bmp").Body.String()
	for _, want := range []string{`"remote_bmp_off"`, `"remote_bmp_on"`} {
		if !strings.Contains(api, want) {
			t.Errorf("the relayed BMP answer does not carry the whole station list: it lacks %s", want)
		}
	}
}

func TestRemoteRPKIHidesTheTargetsDryRunError(t *testing.T) {
	const socketPath = "/run/bird/target-only.sock"

	target := newTestEnv(t, false)
	// Settings first: saving them later would drop the token this test reads with.
	if err := target.store.SaveSettings(store.Settings{LocalASN: nullInt(64500)}); err != nil {
		t.Fatal(err)
	}
	if err := target.store.SaveInstanceAPITokenHash(store.HashInstanceAPIToken(remoteTargetToken)); err != nil {
		t.Fatal(err)
	}
	if _, err := target.store.CreateRPKIServer(store.RPKIServer{
		Name: "target_rtr", Host: "192.0.2.53", Port: 3323, Enabled: true,
		Refresh: 900, Expire: 172800,
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := target.store.CreatePolicy(store.Policy{
		Name: "REMOTE_IMPORT", Direction: store.DirImport, DefaultRoute: store.DefaultReject,
		BogonASNs: store.BogonASNsAll, ROV: store.ROVLog,
	}); err != nil {
		t.Fatal(err)
	}
	target.fc.routeErr = fmt.Errorf("birdc: connect to %s: no such file or directory", socketPath)
	targetSrv := httptest.NewServer(target.srv)
	defer targetSrv.Close()

	local := target.do(t, http.MethodGet, "/rpki", nil).Body.String()
	if !strings.Contains(local, socketPath) {
		t.Error("the target's own RPKI page lost the dry-run error")
	}

	rec := tokenGet(t, target, "/api/rpki", remoteTargetToken, "")
	if rec.Code != http.StatusOK || strings.Contains(rec.Body.String(), socketPath) {
		t.Fatalf("the relayed RPKI state answers %d with %s", rec.Code, rec.Body)
	}
	if !strings.Contains(rec.Body.String(), rpkiDryRunFailedOnWire) {
		t.Errorf("the relayed RPKI state does not carry the fixed sentence: %s", rec.Body)
	}

	central := newTestEnv(t, false)
	seedCentralProtect(t, central)
	id, err := central.store.CreateInstance("Edge 7", targetSrv.URL, remoteTargetToken)
	if err != nil {
		t.Fatal(err)
	}
	remoteBody := remoteSelectedAPI(t, central, "/rpki", id).Body.String()
	for _, want := range []string{"target_rtr", "REMOTE_IMPORT", rpkiDryRunFailedOnWire} {
		if !strings.Contains(remoteBody, want) {
			t.Errorf("the remote page does not show %q", want)
		}
	}
	if strings.Contains(remoteBody, socketPath) {
		t.Error("the remote page quotes the target's socket path")
	}
	if strings.Contains(remoteBody, "central_rtr") {
		t.Error("the remote page fell back to this instance")
	}
	if rec := remoteSelectedAPI(t, central, "/api/rpki", id); strings.Contains(rec.Body.String(), socketPath) {
		t.Error("the relayed RPKI state from the central instance quotes the socket path")
	}
}

func TestRemoteRPKIPayloadTellsNullFactsFromFalse(t *testing.T) {
	const (
		invalidAnswer = "Could not read the remote RPKI state: the remote Birdy returned invalid RPKI state"
		nullFacts     = `{"servers":[{"ID":2,"Name":"remote_rtr_on","Host":"192.0.2.54","Port":3323,"Enabled":true}],"live":{},"feeds":{},"policies":[],"hasLogging":null,"invalids":[],"invalidTotal":null,"invalidByTable":[],"invalidsHasMore":null}`
		falseFacts    = `{"servers":[{"ID":2,"Name":"remote_rtr_on","Host":"192.0.2.54","Port":3323,"Enabled":true}],"live":{},"feeds":{},"policies":[],"hasLogging":false,"invalids":[],"invalidTotal":0,"invalidByTable":[],"invalidsHasMore":false}`
	)

	selectAnsweringTarget := func(t *testing.T, body string) (*testEnv, int64) {
		t.Helper()
		target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path != "/api/rpki" {
				http.NotFound(w, r)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			fmt.Fprint(w, body)
		}))
		t.Cleanup(target.Close)
		central := newTestEnv(t, false)
		seedCentralProtect(t, central)
		id, err := central.store.CreateInstance("answering target", target.URL, remoteTargetToken)
		if err != nil {
			t.Fatal(err)
		}
		return central, id
	}

	t.Run("null facts are refused", func(t *testing.T) {
		central, id := selectAnsweringTarget(t, nullFacts)
		page := remoteSelectedAPI(t, central, "/rpki", id)
		api := remoteSelectedAPI(t, central, "/api/rpki", id)
		if !strings.Contains(page.Body.String(), invalidAnswer) {
			t.Errorf("the page accepted a null dry-run fact: %s", page.Body)
		}
		if api.Code != http.StatusBadGateway || !strings.Contains(api.Body.String(), invalidAnswer) {
			t.Errorf("the JSON read answers %d with %s", api.Code, api.Body)
		}
		for _, answer := range []*httptest.ResponseRecorder{page, api} {
			if strings.Contains(answer.Body.String(), "central_rtr") {
				t.Error("the answer fell back to this instance")
			}
		}
	})

	t.Run("false facts render", func(t *testing.T) {
		central, id := selectAnsweringTarget(t, falseFacts)
		page := remoteSelectedAPI(t, central, "/rpki", id)
		api := remoteSelectedAPI(t, central, "/api/rpki", id)
		if page.Code != http.StatusOK || api.Code != http.StatusOK {
			t.Fatalf("the page answers %d and the JSON read %d", page.Code, api.Code)
		}
		for _, answer := range []*httptest.ResponseRecorder{page, api} {
			if strings.Contains(answer.Body.String(), invalidAnswer) {
				t.Error("a false dry-run fact was reported as a failure")
			}
		}
		if !strings.Contains(page.Body.String(), "remote_rtr_on") || !strings.Contains(api.Body.String(), `"remote_rtr_on"`) {
			t.Error("the valid answer does not carry the target's server")
		}
	})
}

// The central view shows the target's unmanaged RTR sessions too: live and feeds
// travel in the payload, and the block is derived here. Keys the answer does not
// carry stay unreported: no invented endpoint, version or ROA count.
func TestRemoteRPKIPageListsUnmanagedRTRSessions(t *testing.T) {
	fetches := make(chan string, 4)
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/rpki" {
			http.NotFound(w, r)
			return
		}
		fetches <- r.URL.Path
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{"servers":[{"ID":1,"Name":"remote_rtr_on","Host":"192.0.2.54","Port":3323,"Enabled":true}],`+
			`"live":{`+
			`"rpki1":{"name":"rpki1","proto":"RPKI","table":"---","state":"up","since":"2026-12-03","info":"Established","up":true},`+
			`"rpki2":{"name":"rpki2","proto":"RPKI","table":"---","state":"up","since":"2026-12-03","info":"Established","up":true},`+
			`"rpki3":{"name":"rpki3","proto":"RPKI","table":"---","state":"up","since":"2026-12-03","info":"Established","up":true},`+
			`"rpki4":{"name":"rpki4","proto":"RPKI","table":"---","state":"up","since":"2026-12-03","info":"Sync-Start","up":true}},`+
			`"feeds":{`+
			`"rpki1":{"live":true,"status":"Established","established":true,"version":2,"hasSession":true,"sessionId":34595,"serial":7,"roas4":812,"roas6":211,"serialAge":"2h 5m","cacheServer":"192.0.2.30","cachePort":3323,"transport":"Unprotected over TCP"},`+
			`"rpki2":{"live":true,"status":"Established","established":true,"version":0,"hasSession":true,"sessionId":4102,"serial":0,"roas4":640,"roas6":0,"serialAge":"under a minute"},`+
			`"rpki3":{"live":true,"status":"Established","established":true,"version":0,"hasSession":true,"sessionId":7,"serial":3,"roas4":0,"roas6":0,"serialAge":"5m","reported":{}},`+
			`"rpki4":{"live":false,"status":"Established","established":true,"version":2,"hasSession":true,"sessionId":999,"serial":42,"roas4":5,"roas6":6,"serialAge":"1h","cacheServer":"192.0.2.40","cachePort":3323}},`+
			`"policies":[],"hasLogging":false,"invalids":[],"invalidTotal":0,"invalidByTable":[],"invalidsHasMore":false}`)
	}))
	defer target.Close()
	env := newRemoteSelectionEnv(t, target)

	body := html.UnescapeString(env.do(t, http.MethodGet, "/rpki").Body.String())
	select {
	case <-fetches:
	default:
		t.Fatal("the central page never asked the target")
	}
	select {
	case second := <-fetches:
		t.Errorf("the central page asked the target a second time, for %s", second)
	default:
	}
	for _, want := range []string{
		"does not model",
		"rpki1", "192.0.2.30:3323", "Unprotected over TCP", "RTR v2", "session 34595", "serial 7", "812 + 211 ROAs", "2h 5m",
		// An older target supplies its numbers with no presence flag, and a supplied
		// zero is a value: RTR version 0 is RFC 6810, and 0 IPv6 ROAs is a count.
		"rpki2", "RTR v0", "session 4102", "serial 0", "640 + 0 ROAs",
		// rpki3's presence field says no version and no ROA count was read: the version
		// stays unreported and the count is left out rather than named per family.
		"rpki3", "not reported",
		// rpki4 is a feed the target only retains: its old session and its old
		// endpoint are not current, whatever the payload still says about them.
		"rpki4", "not read yet",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("the central page does not show the target's unmanaged session: missing %q", want)
		}
	}
	for _, forbidden := range []string{
		`href="/rpki/seed"`, `href="/rpki/rpki1/edit"`, `action="/rpki/rpki1/restart"`, `class="row-actions"`,
		// A count the target did not report is not a reading, and naming the family
		// it never read would read as a count of zero.
		"IPv4 not reported", "IPv6 not reported",
		// A retained feed's numbers and endpoint must not come back as current.
		"session 999", "5 + 6 ROAs", "192.0.2.40:3323",
	} {
		if strings.Contains(body, forbidden) {
			t.Errorf("the central page shows %q for a session it cannot vouch for", forbidden)
		}
	}
}
