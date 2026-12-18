package poller

import (
	"bytes"
	"context"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/valcryst/birdy-ng/internal/birdc"
	"github.com/valcryst/birdy-ng/internal/store"
)

type adaptiveDisabledFixture struct {
	poller   *Poller
	client   *fakeClient
	store    *store.Store
	confPath string
}

func newAdaptiveDisabledFixture(t *testing.T, conf string) adaptiveDisabledFixture {
	t.Helper()
	st := openTestStore(t)
	confPath := filepath.Join(t.TempDir(), "bird.conf")
	if err := os.WriteFile(confPath, []byte(conf), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := st.SaveSettings(store.Settings{}); err != nil {
		t.Fatal(err)
	}
	baseline := store.ConfigBaseline{
		Root:        "/",
		Entry:       confPath,
		Files:       []store.ConfigBaselineFile{{Path: confPath, SHA256: strings.Repeat("a", 64)}},
		LogicalHash: strings.Repeat("b", 64),
	}
	if err := st.AdoptConfigBaseline(baseline); err != nil {
		t.Fatal(err)
	}
	fc := &fakeClient{}
	p := New(fc, st, time.Second, nil)
	p.SetBirdConfPath(confPath)
	return adaptiveDisabledFixture{poller: p, client: fc, store: st, confPath: confPath}
}

func (f adaptiveDisabledFixture) rewriteConfig(t *testing.T, conf string) {
	t.Helper()
	if err := os.WriteFile(f.confPath, []byte(conf), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestAdaptiveDisabledPeerSuppressesDownAndFlap(t *testing.T) {
	const disabledConf = "protocol bgp edge_v4 {\n  disabled;\n}\n"
	const enabledConf = "protocol bgp edge_v4 {\n  disabled off;\n}\n"
	f := newAdaptiveDisabledFixture(t, disabledConf)
	if _, err := f.store.CreatePeer(store.Peer{
		Name: "edge_v4", Role: store.RoleUpstream, Enabled: true,
		NeighborIP: "192.0.2.1", RemoteASN: 64496, ImportLimitAction: "warn",
		GracefulRestart: store.GRAware,
	}); err != nil {
		t.Fatal(err)
	}
	f.client.polls = [][]birdc.ProtocolSummary{
		{bgp("edge_v4", "up", "Established")},
		{bgp("edge_v4", "stop", "Idle")},
		{bgp("edge_v4", "flush", "Flush")},
		{bgp("edge_v4", "down", "")},
		{bgp("edge_v4", "up", "Established")},
	}
	p := f.poller
	p.poll(context.Background())
	if st := p.Snapshot().States["edge_v4"]; st.Disabled {
		t.Error("a session BIRD still runs must not be marked disabled from the config file alone")
	}
	p.poll(context.Background())
	if st := p.Snapshot().States["edge_v4"]; !st.Disabled || st.Up || !st.LastChange.IsZero() {
		t.Errorf("stopping peer state = %+v, want Disabled true, Up false and zero LastChange", st)
	}
	p.poll(context.Background())
	if st := p.Snapshot().States["edge_v4"]; !st.Disabled || st.Up {
		t.Errorf("flushing peer state = %+v, want Disabled true and Up false", st)
	}
	p.poll(context.Background())
	if st := p.Snapshot().States["edge_v4"]; !st.Disabled || st.Up {
		t.Errorf("parked peer state = %+v, want Disabled true and Up false", st)
	}
	f.rewriteConfig(t, enabledConf)
	p.poll(context.Background())
	if kinds := eventKinds(t, f.store); len(kinds) != 1 || kinds[0] != store.EventSessionUp {
		t.Fatalf("events = %v, want [session_up]: a disabled period must not raise down or flap", kinds)
	}
}

func TestAdaptiveEnabledPeerIgnoresStaleNativeDisabledRow(t *testing.T) {
	f := newAdaptiveDisabledFixture(t, "protocol bgp edge_v4 {\n}\n")
	if _, err := f.store.CreatePeer(store.Peer{
		Name: "edge_v4", Role: store.RoleUpstream, Enabled: false,
		NeighborIP: "192.0.2.1", RemoteASN: 64496, ImportLimitAction: "warn",
		GracefulRestart: store.GRAware,
	}); err != nil {
		t.Fatal(err)
	}
	f.client.polls = [][]birdc.ProtocolSummary{
		{bgp("edge_v4", "up", "Established")},
		{bgp("edge_v4", "start", "Connect")},
	}
	p := f.poller
	p.poll(context.Background())
	p.poll(context.Background())
	if st := p.Snapshot().States["edge_v4"]; st.Disabled {
		t.Error("adaptive mode must ignore a stale Native peer row saying disabled")
	}
	if kinds := eventKinds(t, f.store); len(kinds) != 1 || kinds[0] != store.EventSessionDown {
		t.Fatalf("events = %v, want [session_down]", kinds)
	}
}

func TestAdaptiveDisabledSwitchSyntaxAndInheritance(t *testing.T) {
	const peer = "protocol bgp edge_v4 {\n%s\n}\n"
	cases := []struct {
		name         string
		conf         string
		wantDisabled bool
	}{
		{"bare", strings.Replace(peer, "%s", "  disabled;", 1), true},
		{"on", strings.Replace(peer, "%s", "  disabled on;", 1), true},
		{"yes", strings.Replace(peer, "%s", "  disabled yes;", 1), true},
		{"true", strings.Replace(peer, "%s", "  disabled true;", 1), true},
		{"nonzero", strings.Replace(peer, "%s", "  disabled 1;", 1), true},
		{"nonzero decimal with leading zero", strings.Replace(peer, "%s", "  disabled 08;", 1), true},
		{"off", strings.Replace(peer, "%s", "  disabled off;", 1), false},
		{"no", strings.Replace(peer, "%s", "  disabled no;", 1), false},
		{"false", strings.Replace(peer, "%s", "  disabled false;", 1), false},
		{"zero", strings.Replace(peer, "%s", "  disabled 0;", 1), false},
		{"expression", strings.Replace(peer, "%s", "  disabled 1 + 1;", 1), false},
		{"duplicate", strings.Replace(peer, "%s", "  disabled off;\n  disabled on;", 1), false},
		{"template on", "template bgp t {\n  disabled;\n}\nprotocol bgp edge_v4 from t {\n}\n", true},
		{"local off overrides template", "template bgp t {\n  disabled;\n}\nprotocol bgp edge_v4 from t {\n  disabled off;\n}\n", false},
		{"unresolved template", "template bgp mid from base {\n  disabled;\n}\nprotocol bgp edge_v4 from mid {\n}\n", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := newAdaptiveDisabledFixture(t, tc.conf)
			f.client.polls = [][]birdc.ProtocolSummary{
				{bgp("edge_v4", "up", "Established")},
				{bgp("edge_v4", "down", "")},
			}
			f.poller.poll(context.Background())
			f.poller.poll(context.Background())
			st := f.poller.Snapshot().States["edge_v4"]
			if st.Disabled != tc.wantDisabled {
				t.Errorf("Disabled = %v, want %v", st.Disabled, tc.wantDisabled)
			}
			wantDown := 0
			if !tc.wantDisabled {
				wantDown = 1
			}
			down := 0
			for _, kind := range eventKinds(t, f.store) {
				if kind == store.EventSessionDown {
					down++
				}
			}
			if down != wantDown {
				t.Errorf("session_down events = %d, want %d", down, wantDown)
			}
		})
	}
}

func TestAdaptiveDisabledStopAndFlushWithBirdErrorStayVisible(t *testing.T) {
	for _, tc := range []struct {
		name  string
		state string
		info  string
	}{
		{"stop", "stop", "Idle Error: Connection closed"},
		{"flush", "flush", "Flush Automatic shutdown: Route limit exceeded"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newAdaptiveDisabledFixture(t, "protocol bgp edge_v4 {\n  disabled;\n}\n")
			f.client.polls = [][]birdc.ProtocolSummary{
				{bgp("edge_v4", "up", "Established")},
				{bgp("edge_v4", tc.state, tc.info)},
			}
			f.poller.poll(context.Background())
			f.poller.poll(context.Background())
			if st := f.poller.Snapshot().States["edge_v4"]; st.Disabled {
				t.Error("a BIRD error while stopping or flushing must not be marked disabled")
			}
			if kinds := eventKinds(t, f.store); len(kinds) != 1 || kinds[0] != store.EventSessionDown {
				t.Fatalf("events = %v, want [session_down]", kinds)
			}
		})
	}
}

func TestAdaptiveDisabledResetsFlapBasisWhileAlreadyDown(t *testing.T) {
	const enabledConf = "protocol bgp edge_v4 {\n}\n"
	const disabledConf = "protocol bgp edge_v4 {\n  disabled;\n}\n"
	f := newAdaptiveDisabledFixture(t, enabledConf)
	f.client.polls = [][]birdc.ProtocolSummary{
		{bgp("edge_v4", "up", "Established")},
		{bgp("edge_v4", "start", "Connect")},
		{bgp("edge_v4", "down", "")},
		{bgp("edge_v4", "up", "Established")},
	}
	p := f.poller
	p.poll(context.Background())
	p.poll(context.Background())
	f.rewriteConfig(t, disabledConf)
	p.poll(context.Background())
	if st := p.Snapshot().States["edge_v4"]; !st.Disabled || !st.LastChange.IsZero() {
		t.Errorf("state after disabled observation = %+v, want Disabled true and zero LastChange", st)
	}
	f.rewriteConfig(t, enabledConf)
	p.poll(context.Background())
	if kinds := eventKinds(t, f.store); len(kinds) != 2 || kinds[0] != store.EventSessionDown || kinds[1] != store.EventSessionUp {
		t.Fatalf("events = %v, want [session_down session_up]", kinds)
	}
}

func TestAdaptiveDisabledParseFailureLogsNoSecret(t *testing.T) {
	const secret = "s3cret-token"
	conf := "protocol bgp edge_v4 {\n  password \"" + secret + "\";\n}\ninclude \"" + secret + "\";\n"
	f := newAdaptiveDisabledFixture(t, conf)
	var logs bytes.Buffer
	f.poller.log = slog.New(slog.NewTextHandler(&logs, nil))
	f.client.polls = [][]birdc.ProtocolSummary{{bgp("edge_v4", "up", "Established")}}
	f.poller.poll(context.Background())
	text := logs.String()
	if !strings.Contains(text, "could not read adaptive peer configuration") || !strings.Contains(text, "diagnostics=1") {
		t.Fatalf("warning log = %q, want parse failure with diagnostic count", text)
	}
	if strings.Contains(text, secret) || strings.Contains(text, "include error") {
		t.Errorf("warning log leaked raw diagnostic: %q", text)
	}
}

func TestAdaptiveDisabledConfigDoesNotHideRunningPeerFailure(t *testing.T) {
	f := newAdaptiveDisabledFixture(t, "protocol bgp edge_v4 {\n  disabled;\n}\n")
	f.client.polls = [][]birdc.ProtocolSummary{
		{bgp("edge_v4", "up", "Established")},
		{bgp("edge_v4", "start", "Connect")},
		{bgp("edge_v4", "down", "Automatic shutdown: Route limit exceeded")},
	}
	p := f.poller
	p.poll(context.Background())
	p.poll(context.Background())
	if st := p.Snapshot().States["edge_v4"]; st.Disabled {
		t.Error("a running or connecting peer must not be marked disabled by the config file")
	}
	if kinds := eventKinds(t, f.store); len(kinds) != 1 || kinds[0] != store.EventSessionDown {
		t.Fatalf("events = %v, want [session_down]", kinds)
	}
	p.poll(context.Background())
	if st := p.Snapshot().States["edge_v4"]; st.Disabled {
		t.Error("a BGP error down must not be conflated with a config disable")
	}
	if kinds := eventKinds(t, f.store); len(kinds) != 1 {
		t.Fatalf("events = %v, want only the one session_down", kinds)
	}
}
