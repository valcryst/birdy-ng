package web

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/valcryst/birdy-ng/internal/birdc"
	"github.com/valcryst/birdy-ng/internal/store"
)

func seedCentralProtect(t *testing.T, env *testEnv) {
	t.Helper()
	if _, err := env.store.CreateRPKIServer(store.RPKIServer{
		Name: "central_rtr", Description: "Local validator", Host: "192.0.2.90", Port: 3323,
		Enabled: true, Refresh: 900, Retry: 90, Expire: 172800,
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := env.store.CreateBMPStation(store.BMPStation{
		Name: "central_station", Description: "Local collector", Address: "192.0.2.91",
		Port: 1790, Enabled: true, PrePolicy: true, PostPolicy: true,
	}); err != nil {
		t.Fatal(err)
	}
	env.fc.protocols = append(env.fc.protocols,
		birdc.ProtocolSummary{Name: "central_rtr", Proto: "RPKI", Table: "---", State: "up", Since: "2026-11-12", Info: "Established"},
		birdc.ProtocolSummary{Name: "central_station", Proto: "BMP", Table: "---", State: "up", Since: "2026-11-12", Info: "Established"})
	env.fc.details["central_rtr"] = birdc.ProtocolDetail{
		RPKI:     &birdc.RPKICache{Status: "Established", Version: 1, VersionReported: true, SessionID: 25012, Serial: 7},
		Channels: []birdc.ChannelDetail{{AFI: "roa4", State: "UP", RoutesImported: 12, RoutesReported: true}},
	}
	env.srv.poller.Run(cancelledCtx())
}

func TestRemoteProtectPagesKeepReadsAndWithholdWrites(t *testing.T) {
	env := newRemoteSelectionEnv(t, newRemoteFederationTarget(t))
	seedCentralProtect(t, env.env)

	for _, page := range []struct {
		path   string
		reads  []string
		writes []string
		local  []string
	}{
		{
			path: "/rpki",
			reads: []string{
				"remote_rtr_on", "remote_rtr_off", "Established", "session 25012", "serial 41",
				"795,569", "237,784", "serial unchanged for 3h 10m", "REMOTE_IMPORT", "roa_check r4",
				"remote_v4", "2 would be dropped", `<span class="mono">master4</span>: 1`, "203.0.113.0/24", "2001:db8:dead::/48",
			},
			writes: []string{
				`href="/rpki/new"`, `href="/rpki/seed"`, `class="row-actions"`,
				`href="/rpki/remote_rtr_on/edit"`, `action="/rpki/remote_rtr_on/restart"`,
				`action="/rpki/remote_rtr_off/delete"`, `href="/policies/REMOTE_IMPORT/edit"`,
			},
			local: []string{
				"central_rtr", `href="/rpki/new"`, `href="/rpki/seed"`, `class="row-actions"`,
				`href="/rpki/central_rtr/edit"`, `action="/rpki/central_rtr/restart"`,
				`action="/rpki/central_rtr/delete"`,
			},
		},
		{
			path: "/bmp",
			reads: []string{
				"remote_bmp_on", "remote_bmp_off", "192.0.2.61", "pre-policy", "post-policy", "Established",
			},
			writes: []string{
				`href="/bmp/new"`, `class="row-actions"`,
				`href="/bmp/remote_bmp_on/edit"`, `action="/bmp/remote_bmp_off/delete"`,
			},
			local: []string{
				"central_station", `href="/bmp/new"`, `class="row-actions"`,
				`href="/bmp/central_station/edit"`, `action="/bmp/central_station/delete"`,
			},
		},
	} {
		t.Run(page.path, func(t *testing.T) {
			remote := env.do(t, http.MethodGet, page.path).Body.String()
			for _, want := range page.reads {
				if !strings.Contains(remote, want) {
					t.Errorf("the remote page does not show %q from the target", want)
				}
			}
			if !strings.Contains(remote, `data-remote="true"`) || !strings.Contains(remote, "Read-only view") {
				t.Error("the remote page does not mark itself as a read-only view")
			}
			for _, forbidden := range page.writes {
				if strings.Contains(remote, forbidden) {
					t.Errorf("the remote page carries the write affordance %q", forbidden)
				}
			}
			if !strings.Contains(remote, "Established") {
				t.Error("the remote page lost the live session state")
			}

			local := env.send(t, http.MethodGet, page.path, 0).Body.String()
			for _, want := range page.local {
				if !strings.Contains(local, want) {
					t.Errorf("the local page lost %q", want)
				}
			}
			if strings.Contains(local, `data-remote="true"`) || strings.Contains(local, "Read-only view") {
				t.Error("the local page claims to be a read-only remote view")
			}
		})
	}
}

func TestRemoteProtectPagesReportFailuresWithoutFallback(t *testing.T) {
	offline := httptest.NewServer(http.NotFoundHandler())
	offlineURL := offline.URL
	offline.Close()

	for _, page := range []struct{ path, api, failure, local string }{
		{path: "/rpki", api: "/api/rpki", failure: remoteRPKIFailure, local: "central_rtr"},
		{path: "/bmp", api: "/api/bmp", failure: remoteBMPFailure, local: "central_station"},
	} {
		for _, tc := range []struct {
			name    string
			url     string
			handler http.HandlerFunc
			want    string
		}{
			{name: "target offline", url: offlineURL, want: "the target refused the connection"},
			{name: "older Birdy login redirect", handler: func(w http.ResponseWriter, r *http.Request) {
				http.Redirect(w, r, "/login", http.StatusSeeOther)
			}, want: "does not offer this read-only view"},
			{name: "unknown path", handler: http.NotFound, want: "does not offer this read-only view"},
			{name: "a login page instead of JSON", handler: func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Content-Type", "text/html")
				_, _ = w.Write([]byte("<html>login</html>"))
			}, want: "does not offer this read-only view"},
			{name: "JSON that is not the view", handler: func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write([]byte(`{"readOnly":true}`))
			}, want: "returned invalid"},
			{name: "over the size limit", handler: func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write([]byte(`"` + strings.Repeat("x", 1<<20) + `"`))
			}, want: "exceeds 1024 KiB"},
		} {
			t.Run(page.path+" "+tc.name, func(t *testing.T) {
				targetURL := tc.url
				if targetURL == "" {
					handler := tc.handler
					target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
						if r.URL.Path != page.api {
							http.NotFound(w, r)
							return
						}
						handler(w, r)
					}))
					defer target.Close()
					targetURL = target.URL
				}
				central := newTestEnv(t, false)
				seedCentralProtect(t, central)
				id, err := central.store.CreateInstance(tc.name, targetURL, remoteTargetToken)
				if err != nil {
					t.Fatal(err)
				}

				body := remoteSelectedAPI(t, central, page.path, id).Body.String()
				if !strings.Contains(body, page.failure) || !strings.Contains(body, tc.want) {
					t.Errorf("the page does not say %q: %s", tc.want, body)
				}
				if strings.Contains(body, page.local) || strings.Contains(body, targetURL) {
					t.Error("the failure page shows this instance's data or the target URL")
				}
				if strings.Contains(body, `href="/rpki/new"`) || strings.Contains(body, `href="/bmp/new"`) {
					t.Error("the failure page offers a write action")
				}

				rec := remoteSelectedAPI(t, central, page.api, id)
				if rec.Code != http.StatusBadGateway || !strings.Contains(rec.Body.String(), page.failure) || strings.Contains(rec.Body.String(), page.local) {
					t.Errorf("the JSON read answers %d with %s", rec.Code, rec.Body)
				}
			})
		}
	}
}

func TestRemoteProtectPagesRefuseAnIncompleteAnswer(t *testing.T) {
	for _, tc := range []struct {
		name  string
		page  string
		api   string
		body  string
		local string
	}{
		{name: "RPKI null", page: "/rpki", api: "/api/rpki", body: `null`, local: "central_rtr"},
		{name: "RPKI empty object", page: "/rpki", api: "/api/rpki", body: `{}`, local: "central_rtr"},
		{name: "RPKI unrelated object", page: "/rpki", api: "/api/rpki", body: `{"protocols":[],"sessionCounters":{}}`, local: "central_rtr"},
		{name: "RPKI without feeds", page: "/rpki", api: "/api/rpki", body: `{"servers":[],"live":{},"policies":[],"hasLogging":false,"invalids":[],"invalidTotal":0,"invalidByTable":[],"invalidsHasMore":false}`, local: "central_rtr"},
		{name: "RPKI without the page facts", page: "/rpki", api: "/api/rpki", body: `{"servers":[],"live":{},"feeds":{},"policies":[],"hasLogging":false}`, local: "central_rtr"},
		{name: "RPKI null server", page: "/rpki", api: "/api/rpki", body: `{"servers":[null],"live":{},"feeds":{},"policies":[],"hasLogging":false,"invalids":[],"invalidTotal":0,"invalidByTable":[],"invalidsHasMore":false}`, local: "central_rtr"},
		{name: "RPKI null invalid route", page: "/rpki", api: "/api/rpki", body: `{"servers":[],"live":{},"feeds":{},"policies":[],"hasLogging":true,"invalids":[null],"invalidTotal":1,"invalidByTable":[],"invalidsHasMore":false}`, local: "central_rtr"},
		{name: "BMP null", page: "/bmp", api: "/api/bmp", body: `null`, local: "central_station"},
		{name: "BMP empty object", page: "/bmp", api: "/api/bmp", body: `{}`, local: "central_station"},
		{name: "BMP without live state", page: "/bmp", api: "/api/bmp", body: `{"stations":[]}`, local: "central_station"},
		{name: "BMP null station", page: "/bmp", api: "/api/bmp", body: `{"stations":[null],"live":{}}`, local: "central_station"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != tc.api {
					http.NotFound(w, r)
					return
				}
				w.Header().Set("Content-Type", "application/json")
				fmt.Fprint(w, tc.body)
			}))
			defer target.Close()

			central := newTestEnv(t, false)
			seedCentralProtect(t, central)
			id, err := central.store.CreateInstance(tc.name, target.URL, remoteTargetToken)
			if err != nil {
				t.Fatal(err)
			}

			body := remoteSelectedAPI(t, central, tc.page, id).Body.String()
			if !strings.Contains(body, "returned invalid") {
				t.Errorf("the page accepted an incomplete answer: %s", body)
			}
			if strings.Contains(body, tc.local) {
				t.Errorf("the page fell back to this instance: it shows %q", tc.local)
			}

			rec := remoteSelectedAPI(t, central, tc.api, id)
			answer := rec.Body.String()
			if rec.Code != http.StatusBadGateway || !strings.Contains(answer, "returned invalid") {
				t.Errorf("the JSON read answers %d with %s", rec.Code, answer)
			}
			if strings.Contains(answer, "cannot unmarshal") || strings.Contains(answer, tc.local) {
				t.Errorf("the JSON answer quotes the decoder or this instance's row: %s", answer)
			}
		})
	}
}

func TestRemoteProtectPagesRenderEmptyCollections(t *testing.T) {
	empty := map[string]string{
		"/api/rpki": `{"servers":null,"live":{},"feeds":{},"policies":null,"hasLogging":false,"invalids":null,"invalidTotal":0,"invalidByTable":null,"invalidsHasMore":false}`,
		"/api/bmp":  `{"stations":null,"live":{}}`,
	}
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, ok := empty[r.URL.Path]
		if !ok {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, body)
	}))
	defer target.Close()

	central := newTestEnv(t, false)
	seedCentralProtect(t, central)
	id, err := central.store.CreateInstance("empty edge", target.URL, remoteTargetToken)
	if err != nil {
		t.Fatal(err)
	}

	for _, tc := range []struct {
		path, row, add string
		localQuery     string
		colspan        int
	}{
		{path: "/rpki", row: "No RTR server.", add: `href="/rpki/new"`, localQuery: "?soffset=100", colspan: 7},
		{path: "/bmp", row: "No BMP station.", add: `href="/bmp/new"`, localQuery: "?offset=100", colspan: 5},
	} {
		t.Run(tc.path, func(t *testing.T) {
			remote := remoteSelectedAPI(t, central, tc.path, id).Body.String()
			if strings.Contains(remote, "returned invalid") {
				t.Errorf("an empty collection was reported as a failure: %s", remote)
			}
			if want := fmt.Sprintf(`colspan="%d" class="empty">`, tc.colspan); !strings.Contains(remote, want) || !strings.Contains(remote, tc.row) {
				t.Errorf("the remote empty row is not %q in a %d-column table", tc.row, tc.colspan)
			}
			if strings.Contains(remote, tc.add) {
				t.Errorf("the remote empty state offers the local write %q", tc.add)
			}

			local := remoteSelectedAPI(t, central, tc.path+tc.localQuery, 0).Body.String()
			if want := fmt.Sprintf(`colspan="%d" class="empty">`, tc.colspan+1); !strings.Contains(local, want) || !strings.Contains(local, tc.add) {
				t.Errorf("the local empty state lost its %d-column row or the write %q", tc.colspan+1, tc.add)
			}
		})
	}
}

func TestProtectAPIsCarryNoSecrets(t *testing.T) {
	env := newTestEnv(t, false)
	if err := env.store.SaveInstanceAPITokenHash(store.HashInstanceAPIToken("protect-read")); err != nil {
		t.Fatal(err)
	}
	seedCentralProtect(t, env)
	const peerSecret = "hunter2-peer-secret"
	if _, err := env.store.CreatePeer(store.Peer{
		Name: localOnlyPeer, Role: store.RoleUpstream, NeighborIP: "192.0.2.9", RemoteASN: 64500,
		Enabled: true, Password: peerSecret,
	}); err != nil {
		t.Fatal(err)
	}

	for _, tc := range []struct{ path, envelope string }{
		{"/api/rpki", `"servers"`},
		{"/api/bmp", `"stations"`},
	} {
		t.Run(tc.path, func(t *testing.T) {
			rec := tokenGet(t, env, tc.path, "protect-read", "")
			if rec.Code != http.StatusOK || rec.Header().Get("Content-Type") != "application/json" {
				t.Fatalf("token read: %d %q", rec.Code, rec.Header().Get("Content-Type"))
			}
			body := rec.Body.String()
			if !strings.Contains(body, tc.envelope) {
				t.Errorf("the answer is not the state view: %s", body)
			}
			if strings.Contains(strings.ToLower(body), "password") || strings.Contains(body, peerSecret) {
				t.Errorf("the state answer carries a session password: %s", body)
			}
		})
	}
}

func TestInstanceTokenReadsTheLocalProtectState(t *testing.T) {
	env := newTestEnv(t, false)
	if err := env.store.SaveInstanceAPITokenHash(store.HashInstanceAPIToken("protect-read")); err != nil {
		t.Fatal(err)
	}
	seedCentralProtect(t, env)
	relay := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Errorf("a token read was relayed to %s", r.URL)
	}))
	defer relay.Close()
	id, err := env.store.CreateInstance("Other", relay.URL, strings.Repeat("c", 40))
	if err != nil {
		t.Fatal(err)
	}
	selection := &http.Cookie{Name: instanceCookieName, Value: fmt.Sprint(id)}

	for _, tc := range []struct{ path, want string }{
		{"/api/rpki", "central_rtr"},
		{"/api/bmp", "central_station"},
	} {
		rec := tokenGet(t, env, tc.path, "protect-read", "", selection)
		if rec.Code != http.StatusOK {
			t.Fatalf("token read of %s: %d %s", tc.path, rec.Code, rec.Body)
		}
		if !strings.Contains(rec.Body.String(), tc.want) {
			t.Errorf("the token read of %s did not answer with this router's state: %s", tc.path, rec.Body)
		}
	}
}
