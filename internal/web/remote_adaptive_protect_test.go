package web

import (
	"errors"
	"html"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/valcryst/birdy-ng/internal/birdc"
	"github.com/valcryst/birdy-ng/internal/poller"
	"github.com/valcryst/birdy-ng/internal/store"
)

const adaptiveRemoteProtectConf = `router id 10.99.0.1;
roa4 table r4;
protocol rpki {
  roa4 { table r4; };
  remote 192.0.2.70 port 3323;
  retry keep 90;
  refresh keep 900;
  expire keep 172800;
}
protocol bmp collector {
  station address ip 198.51.100.70 port 1790;
  monitoring rib in pre_policy;
  monitoring rib in post_policy;
  tx buffer limit 64;
}
filter rpki_import {
  if roa_check(r4, net, bgp_path.last_nonaggregated) = ROA_INVALID then reject;
  accept;
}
include "bgp.d/*.conf";
cli "/run/birdy/bird.ctl";
`

func newAdaptiveFederationTarget(t *testing.T, conf string) *testEnv {
	t.Helper()
	env := localPeerEnv(t)
	writeAdaptiveFile(t, env.confPath, conf)
	adoptValidAdaptiveConfig(t, env)
	if err := env.store.SaveInstanceAPITokenHash(store.HashInstanceAPIToken(remoteTargetToken)); err != nil {
		t.Fatal(err)
	}
	return env
}

func TestRemoteProtectPagesUseAdaptiveTargetConfigSource(t *testing.T) {
	targetEnv := newAdaptiveFederationTarget(t, adaptiveRemoteProtectConf)
	if _, err := targetEnv.store.CreateRPKIServer(store.RPKIServer{
		Name: "stale_rtr", Host: "203.0.113.90", Port: 3323, Enabled: true,
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := targetEnv.store.CreateBMPStation(store.BMPStation{
		Name: "stale_bmp", Address: "203.0.113.91", Port: 1790, Enabled: true,
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := targetEnv.store.CreatePolicy(store.Policy{
		Name: "stale_policy", Direction: store.DirImport, DefaultRoute: store.DefaultReject,
		BogonASNs: store.BogonASNsAll, ROV: store.ROVLog,
	}); err != nil {
		t.Fatal(err)
	}
	targetEnv.fc.protocols = append(targetEnv.fc.protocols,
		birdc.ProtocolSummary{Name: "rpki1", Proto: "RPKI", Table: "---", State: "up", Since: "2026-12-10", Info: "Established"},
		birdc.ProtocolSummary{Name: "collector", Proto: "BMP", Table: "---", State: "up", Since: "2026-12-10", Info: "Established"})
	targetEnv.fc.details["rpki1"] = birdc.ProtocolDetail{
		RPKI: &birdc.RPKICache{Status: "Established", Version: 2, VersionReported: true, SessionID: 4242, Serial: 9,
			CacheServer: "192.0.2.70", CachePort: 3323, Transport: "Unprotected over TCP"},
		Channels: []birdc.ChannelDetail{{AFI: "roa4", State: "UP", RoutesImported: 123, RoutesReported: true}},
	}
	targetEnv.srv.poller.Run(cancelledCtx())
	for _, tc := range []struct{ path, stale string }{
		{"/api/rpki", "stale_rtr"},
		{"/api/bmp", "stale_bmp"},
	} {
		rec := tokenGet(t, targetEnv, tc.path, remoteTargetToken, "")
		if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), tc.stale) {
			t.Errorf("target's native %s contract changed: %d %s", tc.path, rec.Code, rec.Body)
		}
	}
	target := httptest.NewServer(targetEnv.srv)
	defer target.Close()

	central := newTestEnv(t, false)
	seedCentralProtect(t, central)
	id, err := central.store.CreateInstance("Adaptive edge", target.URL, remoteTargetToken)
	if err != nil {
		t.Fatal(err)
	}

	rpkiPage := html.UnescapeString(remoteSelectedAPI(t, central, "/rpki", id).Body.String())
	for _, want := range []string{
		"192.0.2.70", ":3323", "rpki1", "Established", "session 4242", "serial 9", "RTR v2",
		"rpki_import", "roa_check r4", "no peer imports it",
	} {
		if !strings.Contains(rpkiPage, want) {
			t.Errorf("adaptive remote RPKI page lacks %q", want)
		}
	}
	for _, forbidden := range []string{"stale_rtr", "stale_policy", "203.0.113.90", "Unmanaged RTR sessions", "does not model"} {
		if strings.Contains(rpkiPage, forbidden) {
			t.Errorf("adaptive remote RPKI page still shows native model data %q", forbidden)
		}
	}
	rpkiAPI := remoteSelectedAPI(t, central, "/api/rpki", id).Body.String()
	for _, want := range []string{`"source":"adaptive"`, `"rpki1"`, `192.0.2.70`, `"roa_check r4"`} {
		if !strings.Contains(rpkiAPI, want) {
			t.Errorf("adaptive remote RPKI API lacks %q: %s", want, rpkiAPI)
		}
	}
	for _, forbidden := range []string{"stale_rtr", "stale_policy"} {
		if strings.Contains(rpkiAPI, forbidden) {
			t.Errorf("adaptive remote RPKI API still carries %q", forbidden)
		}
	}

	bmpPage := html.UnescapeString(remoteSelectedAPI(t, central, "/bmp", id).Body.String())
	for _, want := range []string{"collector", "198.51.100.70", ":1790", "pre-policy", "post-policy", "Established"} {
		if !strings.Contains(bmpPage, want) {
			t.Errorf("adaptive remote BMP page lacks %q", want)
		}
	}
	for _, forbidden := range []string{"stale_bmp", "203.0.113.91"} {
		if strings.Contains(bmpPage, forbidden) {
			t.Errorf("adaptive remote BMP page still shows native model data %q", forbidden)
		}
	}
	bmpAPI := remoteSelectedAPI(t, central, "/api/bmp", id).Body.String()
	for _, want := range []string{`"source":"adaptive"`, `"collector"`, `198.51.100.70`} {
		if !strings.Contains(bmpAPI, want) {
			t.Errorf("adaptive remote BMP API lacks %q: %s", want, bmpAPI)
		}
	}
	if strings.Contains(bmpAPI, "stale_bmp") {
		t.Error("adaptive remote BMP API still carries the stale native station")
	}
}

func TestRemoteAdaptiveProtectPagesRefuseUnreadableConfig(t *testing.T) {
	targetEnv := localPeerEnv(t)
	writeAdaptiveFile(t, targetEnv.confPath, `router id 10.99.0.1;
protocol rpki {
  remote 192.0.2.70 port 3323;
`)
	if err := targetEnv.store.SaveInstanceAPITokenHash(store.HashInstanceAPIToken(remoteTargetToken)); err != nil {
		t.Fatal(err)
	}
	if _, err := targetEnv.store.CreateRPKIServer(store.RPKIServer{
		Name: "stale_rtr", Host: "203.0.113.90", Port: 3323, Enabled: true,
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := targetEnv.store.CreateBMPStation(store.BMPStation{
		Name: "stale_bmp", Address: "203.0.113.91", Port: 1790, Enabled: true,
	}); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ path string }{
		{"/api/adaptive/model/rpki"},
		{"/api/adaptive/model/bmp"},
	} {
		rec := tokenGet(t, targetEnv, tc.path, remoteTargetToken, "")
		if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), adaptiveModelUnreadableMessage) {
			t.Errorf("target %s answered %d with %s, want a fixed refusal", tc.path, rec.Code, rec.Body)
		}
		for _, forbidden := range []string{"stale_rtr", "stale_bmp", targetEnv.confPath, "parse"} {
			if strings.Contains(rec.Body.String(), forbidden) {
				t.Errorf("target %s leaked %q", tc.path, forbidden)
			}
		}
	}
	for _, tc := range []struct{ path, stale string }{
		{"/api/rpki", "stale_rtr"},
		{"/api/bmp", "stale_bmp"},
	} {
		rec := tokenGet(t, targetEnv, tc.path, remoteTargetToken, "")
		if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), tc.stale) {
			t.Errorf("target's native %s contract changed: %d %s", tc.path, rec.Code, rec.Body)
		}
	}

	target := httptest.NewServer(targetEnv.srv)
	defer target.Close()
	central := newTestEnv(t, false)
	seedCentralProtect(t, central)
	id, err := central.store.CreateInstance("Broken adaptive edge", target.URL, remoteTargetToken)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ path, failure, stale string }{
		{"/rpki", remoteRPKIFailure, "stale_rtr"},
		{"/bmp", remoteBMPFailure, "stale_bmp"},
	} {
		body := remoteSelectedAPI(t, central, tc.path, id).Body.String()
		if !strings.Contains(body, tc.failure) || !strings.Contains(body, adaptiveModelUnreadableMessage) {
			t.Errorf("%s does not report the target refusal: %s", tc.path, body)
		}
		for _, forbidden := range []string{tc.stale, targetEnv.confPath, "parse"} {
			if strings.Contains(body, forbidden) {
				t.Errorf("%s leaked %q", tc.path, forbidden)
			}
		}
	}
}

func TestRemoteAdaptiveProtectPagesRefuseAnAdaptiveTargetWithoutTheView(t *testing.T) {
	targetEnv := newAdaptiveFederationTarget(t, adaptiveRemoteProtectConf)
	if _, err := targetEnv.store.CreateRPKIServer(store.RPKIServer{
		Name: "stale_rtr", Host: "203.0.113.90", Port: 3323, Enabled: true,
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := targetEnv.store.CreateBMPStation(store.BMPStation{
		Name: "stale_bmp", Address: "203.0.113.91", Port: 1790, Enabled: true,
	}); err != nil {
		t.Fatal(err)
	}
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/api/adaptive/model/") {
			http.NotFound(w, r)
			return
		}
		targetEnv.srv.ServeHTTP(w, r)
	}))
	defer target.Close()
	central := newTestEnv(t, false)
	seedCentralProtect(t, central)
	id, err := central.store.CreateInstance("Older adaptive edge", target.URL, remoteTargetToken)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ path, failure, stale string }{
		{"/rpki", remoteRPKIFailure, "stale_rtr"},
		{"/bmp", remoteBMPFailure, "stale_bmp"},
	} {
		body := remoteSelectedAPI(t, central, tc.path, id).Body.String()
		if !strings.Contains(body, tc.failure) || !strings.Contains(body, "does not offer the config-file view") {
			t.Errorf("%s does not explain the missing adaptive view: %s", tc.path, body)
		}
		for _, forbidden := range []string{tc.stale, "Unmanaged RTR sessions"} {
			if strings.Contains(body, forbidden) {
				t.Errorf("%s fell back to native data %q", tc.path, forbidden)
			}
		}
	}
}

const adaptiveRemoteFreshnessConf = `router id 10.99.0.1;
roa4 table r4;
protocol rpki RTR_A {
  roa4 { table r4; };
  remote 192.0.2.70 port 3323;
}
protocol bmp collector {
  station address ip 198.51.100.70 port 1790;
  monitoring rib in pre_policy;
  monitoring rib in post_policy;
}
include "bgp.d/*.conf";
cli "/run/birdy/bird.ctl";
`

func remoteAdaptiveFreshnessCentral(t *testing.T, targetEnv *testEnv) (*testEnv, int64) {
	t.Helper()
	target := httptest.NewServer(targetEnv.srv)
	t.Cleanup(target.Close)
	central := newTestEnv(t, false)
	seedCentralProtect(t, central)
	id, err := central.store.CreateInstance("Adaptive edge", target.URL, remoteTargetToken)
	if err != nil {
		t.Fatal(err)
	}
	return central, id
}

func TestRemoteAdaptiveProtectPagesReportUnknownWithoutAPoll(t *testing.T) {
	targetEnv := newAdaptiveFederationTarget(t, adaptiveRemoteFreshnessConf)
	targetEnv.srv.poller = poller.New(targetEnv.fc, targetEnv.store, time.Hour, targetEnv.srv.log)
	central, id := remoteAdaptiveFreshnessCentral(t, targetEnv)

	for _, tc := range []struct{ path, row string }{
		{"/rpki", "RTR_A"},
		{"/bmp", "collector"},
	} {
		body := remoteSelectedAPI(t, central, tc.path, id).Body.String()
		row := tableRowNaming(t, body, tc.row)
		if !strings.Contains(row, ">unknown<") {
			t.Errorf("%s row is not unknown before a poll: %s", tc.path, row)
		}
		for _, unwanted := range []string{"not running", "not applied", "not rendered", "Established"} {
			if strings.Contains(row, unwanted) {
				t.Errorf("%s row claims %q without a poll: %s", tc.path, unwanted, row)
			}
		}
	}
}

func TestRemoteAdaptiveProtectPagesForgetLiveDataAfterAFailedPoll(t *testing.T) {
	targetEnv := newAdaptiveFederationTarget(t, adaptiveRemoteFreshnessConf)
	targetEnv.fc.protocols = append(targetEnv.fc.protocols,
		birdc.ProtocolSummary{Name: "RTR_A", Proto: "RPKI", Table: "---", State: "up", Since: "2026-12-10", Info: "Established"},
		birdc.ProtocolSummary{Name: "collector", Proto: "BMP", Table: "---", State: "up", Since: "2026-12-10", Info: "Established"})
	targetEnv.fc.details["RTR_A"] = birdc.ProtocolDetail{
		RPKI: &birdc.RPKICache{Status: "Established", Version: 2, VersionReported: true, SessionID: 4242, Serial: 9,
			CacheServer: "192.0.2.70", CachePort: 3323, Transport: "Unprotected over TCP"},
		Channels: []birdc.ChannelDetail{{AFI: "roa4", State: "UP", RoutesImported: 123, RoutesReported: true}},
	}
	targetEnv.srv.poller.Run(cancelledCtx())
	targetEnv.fc.protocolsErr = errors.New("bird: connection refused")
	targetEnv.srv.poller.Run(cancelledCtx())
	central, id := remoteAdaptiveFreshnessCentral(t, targetEnv)

	for _, tc := range []struct {
		path, row string
		stale     []string
	}{
		{"/rpki", "RTR_A", []string{"Established", "session 4242", "serial 9"}},
		{"/bmp", "collector", []string{"Established"}},
	} {
		body := remoteSelectedAPI(t, central, tc.path, id).Body.String()
		row := tableRowNaming(t, body, tc.row)
		if !strings.Contains(row, ">unknown<") {
			t.Errorf("%s row is not unknown after a failed poll: %s", tc.path, row)
		}
		for _, unwanted := range append(tc.stale, "not running", "not applied", "not rendered") {
			if strings.Contains(row, unwanted) {
				t.Errorf("%s row claims %q after a failed poll: %s", tc.path, unwanted, row)
			}
		}
	}
}

func TestRemoteAdaptiveProtectPagesSayNotRunningOnConfirmedAbsence(t *testing.T) {
	targetEnv := newAdaptiveFederationTarget(t, adaptiveRemoteFreshnessConf)
	targetEnv.fc.protocols = append(targetEnv.fc.protocols, birdc.ProtocolSummary{
		Name: "edge_v4", Proto: "BGP", Table: "master4", State: "up", Since: "2026-12-10", Info: "Established"})
	targetEnv.srv.poller.Run(cancelledCtx())
	central, id := remoteAdaptiveFreshnessCentral(t, targetEnv)

	for _, tc := range []struct{ path, row string }{
		{"/rpki", "RTR_A"},
		{"/bmp", "collector"},
	} {
		body := remoteSelectedAPI(t, central, tc.path, id).Body.String()
		row := tableRowNaming(t, body, tc.row)
		if !strings.Contains(row, ">not running<") {
			t.Errorf("%s row does not say not running: %s", tc.path, row)
		}
		for _, unwanted := range []string{"not applied", "not rendered", ">unknown<", "Established"} {
			if strings.Contains(row, unwanted) {
				t.Errorf("%s row claims %q on a confirmed absence: %s", tc.path, unwanted, row)
			}
		}
	}
}
