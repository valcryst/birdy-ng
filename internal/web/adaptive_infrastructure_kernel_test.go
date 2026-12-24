package web

import (
	"net/http"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/valcryst/birdy-ng/internal/birdcfg"
	"github.com/valcryst/birdy-ng/internal/configmap"
)

const kernelSyntaxConf = `router id 192.0.2.254;
mpls domain d_probe { label range r_probe { start 20000; length 100; }; };
mpls table t_label;
ipv4 table t_edge;
protocol kernel k_options {
  disabled off;
  debug all;
  mrtdump off;
  router id 192.0.2.9;
  hostname "edge";
  description "probe";
  vrf default;
  restart time 5 s;
  persist;
  scan time 20;
  learn all;
  graceful restart on;
  merge paths on limit 16;
  netlink rx buffer 65536;
  metric 64;
  kernel table 100;
  ipv4 {
    table t_edge;
    debug { states };
    preference 20;
    import filter { accept; };
    export where source = RTS_STATIC;
    import limit 10 action block;
    export limit 10;
    receive limit 10;
    import keep filtered on;
    rpki reload off;
  };
}
protocol kernel k_label {
  kernel table 101;
  mpls { table t_label; export all; domain d_probe; label range r_probe; label policy prefix; };
}
`

func TestKernelSyntaxBIRDAcceptsIsReadWithoutGaps(t *testing.T) {
	entry := filepath.Join(t.TempDir(), "kernel.conf")
	writeAdaptiveFile(t, entry, kernelSyntaxConf)
	assertBirdParses(t, entry)

	parsed := birdcfg.ParseConfigTree(filepath.Dir(entry), "/kernel.conf")
	protocols := configmap.KernelProtocols(parsed)

	if len(parsed.Diagnostics) != 0 || len(protocols) != 2 {
		t.Fatalf("diagnostics %v, protocols %+v", parsed.Diagnostics, protocols)
	}
	for _, protocol := range protocols {
		if protocol.Problem != "" || len(protocol.Unsupported) != 0 {
			t.Errorf("%s: problem %q, unread %v", protocol.Name, protocol.Problem, protocol.Unsupported)
		}
	}
}

const kernelMainChannelConf = `router id 192.0.2.254;
mpls domain d_probe;
mpls table t_label;
mpls table t_later;
protocol kernel k_dual {
  debug { states };
  mrtdump { messages };
  ipv4;
  mpls;
}
`

func TestKernelCardFollowsBIRDMainChannelAndDefaults(t *testing.T) {
	env, _ := newAdaptiveEnv(t)
	entry := filepath.Join(t.TempDir(), "kernel.conf")
	writeAdaptiveFile(t, entry, kernelMainChannelConf)
	assertBirdParses(t, entry)
	parsed := birdcfg.ParseConfigTree(filepath.Dir(entry), "/kernel.conf")

	cards := env.srv.kernelProtocolCards(parsed)

	if len(parsed.Diagnostics) != 0 || len(cards) != 1 || cards[0].Problem != "" {
		t.Fatalf("diagnostics %v, cards %+v", parsed.Diagnostics, cards)
	}
	got := make(map[string]string)
	for _, row := range cards[0].Rows {
		got[row.Setting] = row.Value
	}
	for setting, want := range map[string]string{
		"debug": "{ states }", "mrtdump": "{ messages }",
		"ipv4 channel": "ignored, BIRD runs only the mpls channel", "ipv4 export": "",
		"mpls BIRD table": "t_label", "mpls rpki reload": "on",
		"mpls label range": "dynamic", "mpls label policy": "prefix",
	} {
		if got[setting] != want {
			t.Errorf("%s = %q, want %q", setting, got[setting], want)
		}
	}
}

const kernelSecretConf = `function key(string s) -> bool { return true; }
ipv6 sadr table t_sadr;
protocol direct d_canary {
  ipv6 sadr { rpki reload (key("zz-canary-unread")); };
}
protocol kernel k_canary {
  learn (key("zz-canary-option"));
  ipv4 {
    export filter {
      if key("zz-canary-export") then accept;
      reject;
    };
  };
}
`

func TestInfrastructureCardsMaskSecretsInConfigSource(t *testing.T) {
	env, _ := newAdaptiveEnv(t)
	probe := filepath.Join(t.TempDir(), "secret.conf")
	writeAdaptiveFile(t, probe, "router id 192.0.2.254;\n"+kernelSecretConf)
	assertBirdParses(t, probe)
	writeAdaptiveFile(t, filepath.Join(filepath.Dir(env.confPath), "bgp.d", "secret.conf"), kernelSecretConf)

	rec := env.do(t, http.MethodGet, "/changes", nil)

	page := rec.Body.String()
	for _, want := range []string{"protocol kernel k_canary", "protocol direct d_canary", "rpki reload (key(", birdcfg.MaskedSecret} {
		if !strings.Contains(page, want) {
			t.Errorf("GET /changes = %d, page lacks %q", rec.Code, want)
		}
	}
	if strings.Contains(page, "zz-canary") {
		t.Error("the page carries a secret literal")
	}
}

const kernelNeighborConf = `define lan_prefixes = [ 192.0.2.0/24 ];
ipv4 table t_edge;

template kernel t_sync {
  scan time 20;
  ipv4 { table t_edge; import none; export in 198.51.100.0/24 all; };
}

protocol kernel k_edge from t_sync {
  kernel table 100;  # keep
  ipv4 {
    export filter {
      krt_prefsrc = 192.0.2.1;
      accept;
    };
  };
}
`

func TestAdaptiveKernelProtocolSurvivesNeighborEdit(t *testing.T) {
	env, drafts := newAdaptiveEnv(t)
	probe := filepath.Join(t.TempDir(), "kernel.conf")
	writeAdaptiveFile(t, probe, "router id 192.0.2.254;\n"+kernelNeighborConf)
	assertBirdParses(t, probe)
	path := filepath.Join(filepath.Dir(env.confPath), "bgp.d", "kernel.conf")
	writeAdaptiveFile(t, path, kernelNeighborConf)
	saveTestDraft(t, env, drafts, configmap.Draft{PrefixSets: []configmap.SetDraft{{
		Name: "lan_prefixes", Kind: configmap.ChangeUpdate, Entries: []string{"203.0.113.0/24"},
	}}})

	rec := env.do(t, http.MethodGet, "/changes", nil)

	page := rec.Body.String()
	for _, want := range []string{
		"protocol kernel k_edge", "ipv4 BIRD table", "ipv4 export prefilter", "krt_prefsrc = 192.0.2.1;",
		"inherited from t_sync, bgp.d/kernel.conf:5", "bgp.d/kernel.conf:10",
	} {
		if !strings.Contains(page, want) {
			t.Errorf("GET /changes = %d, page lacks %q", rec.Code, want)
		}
	}
	source, err := env.srv.readAdaptiveConfig()
	if err != nil {
		t.Fatal(err)
	}
	cards := env.srv.kernelProtocolCards(source.parsed)
	kernelTable := infrastructureRow{Setting: "kernel table", Value: "100", Source: "bgp.d/kernel.conf:10"}
	birdTable := infrastructureRow{Setting: "ipv4 BIRD table", Value: "t_edge", Source: "inherited from t_sync, bgp.d/kernel.conf:6"}
	if len(cards) != 2 || !slices.Contains(cards[1].Rows, kernelTable) || !slices.Contains(cards[1].Rows, birdTable) {
		t.Errorf("cards = %+v, want %+v and %+v", cards, kernelTable, birdTable)
	}
	candidate, blockers, err := env.srv.adaptiveViewCandidate(source)
	if err != nil || len(blockers) != 0 {
		t.Fatalf("candidate: %v %v", err, blockers)
	}
	var changed string
	for _, file := range candidate.parsed.Files {
		if filepath.Base(file.Source.Path) == "kernel.conf" {
			changed = file.Source.Text
		}
	}
	_, unchangedTail, _ := strings.Cut(kernelNeighborConf, "\n")
	edited, tail, _ := strings.Cut(changed, "\n")
	if !strings.Contains(edited, "203.0.113.0/24") || tail != unchangedTail {
		t.Errorf("candidate changes more than the define:\n%s", changed)
	}
}
