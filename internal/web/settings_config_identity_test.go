package web

import (
	"net/url"
	"strings"
	"testing"

	"github.com/valcryst/birdy-ng/internal/store"
)

// The adaptive files are the source of truth; the database may still hold an
// older identity. The page must show what the config files state and leave the
// database values in their own form.
func TestAdaptiveSettingsShowsTheConfigIdentity(t *testing.T) {
	env, _ := newAdaptiveEnv(t)
	if err := env.store.SaveSettings(store.Settings{
		RouterID:       "192.0.2.1",
		LocalASN:       nullInt(64501),
		BirdSocketPath: "/run/birdy/bird.ctl",
		ListenAddr:     "127.0.0.1:8080",
	}); err != nil {
		t.Fatal(err)
	}
	writeAdaptiveFile(t, env.confPath,
		"define OWNAS = 65547;\nrouter id 10.99.0.2;\nrouter id 10.99.0.3;\ninclude \"bgp.d/*.conf\";\ncli \"/run/birdy/bird.ctl\";\n")
	writeAdaptiveFile(t, peerFile(env),
		"template bgp upstream {\n  local as OWNAS;\n}\n\nprotocol bgp AS702_SR3_V4 from upstream {\n  neighbor 10.77.3.3 as 702;\n}\n")

	page := env.do(t, "GET", "/settings?tab=general", nil).Body.String()
	for _, want := range []string{
		"From your config files",
		"65547",
		"not proven",
		"the config states more than one router id",
		`value="64501"`,
	} {
		if !strings.Contains(page, want) {
			t.Errorf("the settings page should contain %q", want)
		}
	}
	for _, unwanted := range []string{"10.99.0.2", "10.99.0.3"} {
		if strings.Contains(page, unwanted) {
			t.Errorf("the settings page must not guess the config router id %q", unwanted)
		}
	}
}

func TestAdaptiveSettingsHidesAndKeepsNativeValues(t *testing.T) {
	env, _ := newAdaptiveEnv(t)
	stored, _, err := env.store.GetSettings()
	if err != nil {
		t.Fatal(err)
	}
	stored.RouterID, stored.LocalASN = "192.0.2.1", nullInt(64501)
	stored.RRClusterID, stored.KernelPrefSrcV4, stored.KernelPrefSrcV6 = "192.0.2.9", "203.0.113.1", "2001:db8::1"
	stored.KernelExportBGPV4, stored.KernelNetlinkRxBufferMB = true, 32
	if err := env.store.SaveSettings(stored); err != nil {
		t.Fatal(err)
	}

	page := env.do(t, "GET", "/settings?tab=bogons", nil).Body.String()
	for _, unwanted := range []string{`name="routerId"`, `name="rrClusterId"`, `name="kernelPrefsrcV4"`, `name="kernelExportBgpV4"`,
		`name="kernelNetlinkRxBufferMb"`, `name="bogonsV4"`, `data-tab="bogons"`} {
		if strings.Contains(page, unwanted) {
			t.Errorf("adaptive settings should not offer %s", unwanted)
		}
	}

	env.do(t, "POST", "/settings/identity", url.Values{"routerLabel": {"edge1"}, "localAsn": {"64502"}})
	got, _, err := env.store.GetSettings()
	if err != nil {
		t.Fatal(err)
	}
	want := stored
	want.RouterLabel, want.LocalASN = "edge1", nullInt(64502)
	if changes := routerSettingsChanges(want, got); len(changes) != 0 {
		t.Errorf("saving the adaptive form changed hidden values: %v", changes)
	}
}

func TestAdaptiveSettingsLoadsTheIdentityWhenAnotherTabOpensFirst(t *testing.T) {
	env, _ := newAdaptiveEnv(t)
	const deferred = `data-tab-panel="general" hidden data-tab-load`
	if page := env.do(t, "GET", "/settings?tab=access", nil).Body.String(); !strings.Contains(page, deferred) {
		t.Error("the General tab must load on click while its config identity is missing")
	}
	if page := env.do(t, "GET", "/settings?tab=general", nil).Body.String(); strings.Contains(page, "data-tab-load") {
		t.Error("a General tab with its identity needs no second load")
	}
}

func TestNativeSettingsDoesNotShowConfigIdentity(t *testing.T) {
	env := newTestEnv(t, false)
	if err := env.store.SaveSettings(store.Settings{
		RouterID:       "192.0.2.1",
		LocalASN:       nullInt(64501),
		BirdSocketPath: "/run/birdy/bird.ctl",
		ListenAddr:     "127.0.0.1:8080",
	}); err != nil {
		t.Fatal(err)
	}

	page := env.do(t, "GET", "/settings?tab=general", nil).Body.String()
	if strings.Contains(page, "From your config files") {
		t.Error("the native settings page must not show an adaptive config identity")
	}
	if !strings.Contains(page, "Router ID and local AS number written at the top of the generated config") {
		t.Error("the native identity text should be unchanged")
	}
}
