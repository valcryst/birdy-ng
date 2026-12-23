package web

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/valcryst/birdy-ng/internal/federation"
	"github.com/valcryst/birdy-ng/internal/store"
)

const (
	adaptiveRemoteSecret = "remote-session-secret"

	adaptiveRemoteMainConf = `router id 10.99.0.1;
define ADAPTIVE_PREFIXES = [ 203.0.113.0/24, 198.51.100.0/24 ];
define ADAPTIVE_AS_SET = [ 64500, 64501..64510 ];
define adaptive_community = (65535, 666);
function adaptive_guard() -> bool {
  return net ~ ADAPTIVE_PREFIXES;
}
filter adaptive_import {
  if adaptive_guard() then accept;
  reject;
}
filter adaptive_export {
  accept;
}
template bgp adaptive_template {
  local as 65547;
  ipv4 {
    import filter adaptive_import;
    export filter adaptive_export;
  };
}
protocol static adaptive_static {
  ipv4;
  route 203.0.113.0/24 via 192.0.2.1;
  route 198.51.100.0/24 blackhole;
}
include "bgp.d/*.conf";
cli "/run/birdy/bird.ctl";
`
	adaptiveRemotePeerConf = `protocol bgp adaptive_remote_peer from adaptive_template {
  neighbor 192.0.2.9 as 64500;
  password "` + adaptiveRemoteSecret + `";
}
`
)

var staleNativeModel = modelFixture{
	prefixSet: "STALE_NATIVE_PREFIXES", asSet: "AS_STALE_NATIVE", asSetSource: "AS-STALE",
	community: "stale_native_community", policy: "STALE_NATIVE_POLICY",
	route: "192.0.2.0/24", nextHop: "192.0.2.254", template: "STALE_NATIVE_TEMPLATE",
	templateImport: "STALE_NATIVE_IN", templateExport: "STALE_NATIVE_OUT", templatePeer: "STALE_NATIVE_PEER",
}

func remoteAdaptiveTarget(t *testing.T) *testEnv {
	t.Helper()
	target, _ := newAdaptiveEnv(t)
	writeAdaptiveFile(t, target.confPath, adaptiveRemoteMainConf)
	writeAdaptiveFile(t, peerFile(target), adaptiveRemotePeerConf)
	adoptAdaptiveConfig(t, target)
	if err := target.store.SaveInstanceAPITokenHash(store.HashInstanceAPIToken(remoteModelToken)); err != nil {
		t.Fatal(err)
	}
	seedModelFixture(t, target, staleNativeModel)
	return target
}

func remoteTargetWrapping(t *testing.T, target *testEnv, override func(http.ResponseWriter, *http.Request) bool) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !override(w, r) {
			target.srv.ServeHTTP(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}

func remoteCentralFor(t *testing.T, targetURL string) (*testEnv, int64) {
	t.Helper()
	central := newTestEnv(t, false)
	seedModelFixture(t, central, centralModel)
	id, err := central.store.CreateInstance("Adaptive edge", targetURL, remoteModelToken)
	if err != nil {
		t.Fatal(err)
	}
	return central, id
}

func TestRemoteAdaptiveModelPagesFollowTheTargetsConfigFiles(t *testing.T) {
	target := remoteAdaptiveTarget(t)
	targetSrv := httptest.NewServer(target.srv)
	t.Cleanup(targetSrv.Close)
	central, id := remoteCentralFor(t, targetSrv.URL)

	for _, c := range federation.AdaptiveModelCollections {
		rec := tokenGet(t, target, c.Path, remoteModelToken, "birdy-sr3:8080")
		if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"source":"adaptive"`) {
			t.Fatalf("%s: %d %s", c.Path, rec.Code, rec.Body)
		}
		for _, secret := range []string{adaptiveRemoteSecret, "password", "return net"} {
			if strings.Contains(rec.Body.String(), secret) {
				t.Errorf("%s carries %q", c.Path, secret)
			}
		}
	}

	pages := []struct {
		path   string
		want   []string
		absent []string
	}{
		{
			path:   "/policies",
			want:   []string{"adaptive_import", "adaptive_export", "adaptive_guard", "CUSTOM", "adaptive_remote_peer", "filter adaptive_import", `<span class="card-title">Filters</span>`},
			absent: []string{staleNativeModel.policy, centralModel.policy, `href="/policies/adaptive_import/edit"`, `action="/policies/adaptive_import/delete"`, `href="/policies/new?direction=import"`, "Used on import only", "Used on export only", "Used in both directions", "Unused"},
		},
		{
			path:   "/library/prefix-sets",
			want:   []string{"ADAPTIVE_PREFIXES", `<td class="num mono">2</td>`},
			absent: []string{staleNativeModel.prefixSet, centralModel.prefixSet, `href="/library/prefix-sets/ADAPTIVE_PREFIXES/edit"`, `action="/library/prefix-sets/ADAPTIVE_PREFIXES/delete"`, `href="/library/prefix-sets/new"`},
		},
		{
			path:   "/library/as-sets",
			want:   []string{"ADAPTIVE_AS_SET", `<td class="num mono">2</td>`},
			absent: []string{staleNativeModel.asSet, centralModel.asSet, `href="/library/as-sets/ADAPTIVE_AS_SET/edit"`, `action="/library/as-sets/ADAPTIVE_AS_SET/delete"`, `href="/library/as-sets/new"`},
		},
		{
			path:   "/library/communities",
			want:   []string{"adaptive_community", "(65535, 666)"},
			absent: []string{staleNativeModel.community, centralModel.community, `href="/library/communities/adaptive_community/edit"`, `action="/library/communities/adaptive_community/delete"`, `href="/library/communities/new"`},
		},
		{
			path:   "/library/static-routes",
			want:   []string{"adaptive_static", "203.0.113.0/24", "via 192.0.2.1", "198.51.100.0/24", "blackhole"},
			absent: []string{staleNativeModel.route, centralModel.route, `href="/library/static-routes/new"`, `action="/library/static-routes/`},
		},
		{
			path:   "/peers/templates",
			want:   []string{"adaptive_template", "ipv4", "in adaptive_import", "out adaptive_export", "1 peer", "adaptive_remote_peer"},
			absent: []string{staleNativeModel.template, centralModel.template, `href="/peers/templates/adaptive_template/edit"`, `action="/peers/templates/adaptive_template/delete"`, `href="/peers/templates/new"`},
		},
	}
	for _, page := range pages {
		t.Run(page.path, func(t *testing.T) {
			body := remoteModelGet(t, central, page.path, id)
			for _, want := range page.want {
				if !strings.Contains(body, want) {
					t.Errorf("the remote page does not show %q from the target's config files", want)
				}
			}
			for _, absent := range append(page.absent, "password=\"", adaptiveRemoteSecret) {
				if strings.Contains(body, absent) {
					t.Errorf("the remote page carries %q", absent)
				}
			}
			if !strings.Contains(body, "Read-only view") || !strings.Contains(body, `data-remote="true"`) {
				t.Error("the remote page is not marked as a read-only view")
			}
		})
	}

	if api := remoteModelGet(t, central, "/api/model/policies", id); !strings.Contains(api, staleNativeModel.policy) {
		t.Errorf("the relayed native model contract changed: %s", api)
	}
	if api := tokenGet(t, target, "/api/model/policies", remoteModelToken, "birdy-sr3:8080"); api.Code != http.StatusOK || !strings.Contains(api.Body.String(), staleNativeModel.policy) {
		t.Errorf("the target's native model contract changed: %d %s", api.Code, api.Body)
	}
}

func TestRemoteAdaptiveModelHandlesMissingViewsOlderTargetsAndMalformedPayloads(t *testing.T) {
	t.Run("adaptive target without the config-file view", func(t *testing.T) {
		target := remoteAdaptiveTarget(t)
		served := remoteTargetWrapping(t, target, func(w http.ResponseWriter, r *http.Request) bool {
			if strings.HasPrefix(r.URL.Path, "/api/adaptive/model/") {
				http.NotFound(w, r)
				return true
			}
			return false
		})
		central, id := remoteCentralFor(t, served.URL)

		for _, page := range []struct{ path, want string }{
			{"/policies", "Could not read the remote policies:"},
			{"/library/prefix-sets", "Could not read the remote prefix sets:"},
			{"/library/as-sets", "Could not read the remote AS sets:"},
			{"/library/communities", "Could not read the remote communities:"},
			{"/library/static-routes", "Could not read the remote static routes:"},
			{"/peers/templates", "Could not read the remote peer templates:"},
		} {
			body := remoteModelGet(t, central, page.path, id)
			for _, want := range []string{page.want, "does not offer the config-file view"} {
				if !strings.Contains(body, want) {
					t.Errorf("%s does not explain the missing adaptive view: missing %q", page.path, want)
				}
			}
			for _, absent := range []string{staleNativeModel.policy, staleNativeModel.template, centralModel.policy, centralModel.template, adaptiveRemoteSecret} {
				if strings.Contains(body, absent) {
					t.Errorf("%s fell back to native or local data: %q", page.path, absent)
				}
			}
		}
	})

	t.Run("older native target without capabilities", func(t *testing.T) {
		target := newTestEnv(t, false)
		if err := target.store.SaveInstanceAPITokenHash(store.HashInstanceAPIToken(remoteModelToken)); err != nil {
			t.Fatal(err)
		}
		seedModelFixture(t, target, targetModel)
		served := remoteTargetWrapping(t, target, func(w http.ResponseWriter, r *http.Request) bool {
			if r.URL.Path == "/api/capabilities" || strings.HasPrefix(r.URL.Path, "/api/adaptive/model/") {
				http.NotFound(w, r)
				return true
			}
			return false
		})
		central, id := remoteCentralFor(t, served.URL)

		body := remoteModelGet(t, central, "/policies", id)
		if !strings.Contains(body, targetModel.policy) {
			t.Errorf("the older native target's policy is missing: %s", body)
		}
		if strings.Contains(body, centralModel.policy) {
			t.Errorf("the page fell back to this instance: %s", body)
		}
	})

	t.Run("malformed adaptive payload", func(t *testing.T) {
		target := remoteAdaptiveTarget(t)
		served := remoteTargetWrapping(t, target, func(w http.ResponseWriter, r *http.Request) bool {
			if r.URL.Path != "/api/adaptive/model/policies" {
				return false
			}
			w.Header().Set("Content-Type", "application/json")
			fmt.Fprint(w, `{"source":"adaptive","filters":"not a list","functions":[]}`)
			return true
		})
		central, id := remoteCentralFor(t, served.URL)

		body := remoteModelGet(t, central, "/policies", id)
		if !strings.Contains(body, "returned invalid model data") {
			t.Errorf("the page accepted a malformed adaptive payload: %s", body)
		}
		for _, absent := range []string{staleNativeModel.policy, centralModel.policy, "not a list"} {
			if strings.Contains(body, absent) {
				t.Errorf("the malformed page carries %q", absent)
			}
		}
	})

	t.Run("native target refuses the adaptive view", func(t *testing.T) {
		target := newTestEnv(t, false)
		if err := target.store.SaveInstanceAPITokenHash(store.HashInstanceAPIToken(remoteModelToken)); err != nil {
			t.Fatal(err)
		}
		rec := tokenGet(t, target, "/api/adaptive/model/policies", remoteModelToken, "birdy-sr3:8080")
		if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "runs in native mode") {
			t.Errorf("native target adaptive read: %d %s", rec.Code, rec.Body)
		}
	})
}

func TestRemoteModelPagesPropagateCapabilityErrorsWithoutNativeFallback(t *testing.T) {
	target := newTestEnv(t, false)
	if err := target.store.SaveInstanceAPITokenHash(store.HashInstanceAPIToken(remoteModelToken)); err != nil {
		t.Fatal(err)
	}
	seedModelFixture(t, target, targetModel)
	if _, err := target.store.CreateRPKIServer(store.RPKIServer{
		Name: "target_rtr", Host: "192.0.2.80", Port: 3323, Enabled: true,
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := target.store.CreateBMPStation(store.BMPStation{
		Name: "target_bmp", Address: "192.0.2.81", Port: 1790, Enabled: true,
	}); err != nil {
		t.Fatal(err)
	}
	served := remoteTargetWrapping(t, target, func(w http.ResponseWriter, r *http.Request) bool {
		if r.URL.Path != "/api/capabilities" {
			return false
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusInternalServerError)
		fmt.Fprint(w, `{"error":"capability-read-marker"}`)
		return true
	})
	central, id := remoteCentralFor(t, served.URL)

	for _, tc := range []struct {
		path, want string
		absent     []string
	}{
		{path: "/policies", want: "Could not read the remote policies: remote Birdy returned HTTP 500", absent: []string{targetModel.policy, centralModel.policy, "capability-read-marker"}},
		{path: "/rpki", want: "Could not read the remote RPKI state: remote Birdy returned HTTP 500", absent: []string{"target_rtr", "capability-read-marker"}},
		{path: "/bmp", want: "Could not read the remote BMP state: remote Birdy returned HTTP 500", absent: []string{"target_bmp", "capability-read-marker"}},
	} {
		t.Run(tc.path, func(t *testing.T) {
			body := remoteModelGet(t, central, tc.path, id)
			if !strings.Contains(body, tc.want) {
				t.Errorf("%s does not report the capability failure %q", tc.path, tc.want)
			}
			for _, absent := range tc.absent {
				if strings.Contains(body, absent) {
					t.Errorf("%s fell back to native data %q", tc.path, absent)
				}
			}
		})
	}
}

func TestRemoteAdaptiveModelHTMLAndAPIAccessTheRightContract(t *testing.T) {
	t.Run("adaptive HTML fetches only the adaptive view", func(t *testing.T) {
		target := remoteAdaptiveTarget(t)
		var mu sync.Mutex
		var paths []string
		served := remoteTargetWrapping(t, target, func(w http.ResponseWriter, r *http.Request) bool {
			mu.Lock()
			paths = append(paths, r.URL.Path)
			mu.Unlock()
			return false
		})
		central, id := remoteCentralFor(t, served.URL)

		body := remoteModelGet(t, central, "/policies", id)
		if !strings.Contains(body, "adaptive_import") || strings.Contains(body, staleNativeModel.policy) {
			t.Fatalf("the adaptive page did not render the config-file view: %s", body)
		}
		mu.Lock()
		got := append([]string(nil), paths...)
		mu.Unlock()
		if want := []string{"/api/capabilities", "/api/adaptive/model/policies"}; !slices.Equal(got, want) {
			t.Errorf("adaptive HTML requested %v, want %v", got, want)
		}
	})

	t.Run("native API relay ignores the adaptive view", func(t *testing.T) {
		target := remoteAdaptiveTarget(t)
		const marker = "adaptive-relay-marker"
		var mu sync.Mutex
		var paths []string
		served := remoteTargetWrapping(t, target, func(w http.ResponseWriter, r *http.Request) bool {
			mu.Lock()
			paths = append(paths, r.URL.Path)
			mu.Unlock()
			if r.URL.Path != "/api/adaptive/model/policies" {
				return false
			}
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusInternalServerError)
			fmt.Fprint(w, `{"error":"`+marker+`"}`)
			return true
		})
		central, id := remoteCentralFor(t, served.URL)

		body := remoteModelGet(t, central, "/api/model/policies", id)
		if !strings.Contains(body, staleNativeModel.policy) || strings.Contains(body, marker) {
			t.Errorf("the native API relay depends on the adaptive view: %s", body)
		}
		mu.Lock()
		got := append([]string(nil), paths...)
		mu.Unlock()
		if want := []string{"/api/model/policies"}; !slices.Equal(got, want) {
			t.Errorf("native API relay requested %v, want %v", got, want)
		}
	})
}
