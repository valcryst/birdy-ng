package configmap_test

import (
	"path/filepath"
	"testing"

	"github.com/valcryst/birdy-ng/internal/configmap"
)

type includedWant struct {
	value  string
	origin configmap.ValueOrigin
	file   string
}

func assertIncludedValue(t *testing.T, field string, got configmap.ModelValue, want includedWant) {
	t.Helper()
	if got.Value != want.value || got.Origin != want.origin || filepath.Base(got.Span.File) != want.file {
		t.Errorf("%s = %q origin %d in %q, want %q origin %d in %q",
			field, got.Value, got.Origin, filepath.Base(got.Span.File), want.value, want.origin, want.file)
	}
}

func assertIncludedFilter(t *testing.T, field string, got configmap.ChannelFilter, mode configmap.FilterMode, origin configmap.ValueOrigin, file string) {
	t.Helper()
	if got.Mode != mode || got.Origin != origin || filepath.Base(got.Span.File) != file {
		t.Errorf("%s = mode %d origin %d in %q, want mode %d origin %d in %q",
			field, got.Mode, got.Origin, filepath.Base(got.Span.File), mode, origin, file)
	}
}

func TestProjectConfigReadsPeerValuesFromIncludedFragments(t *testing.T) {
	parsed, _ := parseConfigFiles(t, map[string]string{
		"bird.conf":    "protocol bgp a {\n  include \"session.conf\";\n  ipv4 {\n    include \"channel.conf\";\n  };\n}\n",
		"session.conf": "disabled;\nlocal as 64496;\nneighbor 192.0.2.2 as 64497;\ninclude \"timers.conf\";\nipv6 {\n  import none;\n};\n",
		"timers.conf":  "hold time 90;\n",
		"channel.conf": "table t4;\nimport all;\nexport filter f;\nimport limit 10 action warn;\nnext hop self;\n",
	})

	projection := configmap.ProjectConfig(parsed)

	if len(projection.Unsupported) != 0 {
		t.Errorf("top level lists nested fragments: %v", projection.Unsupported)
	}
	if !configmap.AdaptiveDisabledPeerNames(parsed)["a"] {
		t.Error("peer a is not reported disabled")
	}
	peer := projection.Peers[0]
	assertIncludedValue(t, "local as", peer.LocalAS, includedWant{"64496", configmap.OriginIncluded, "session.conf"})
	assertIncludedValue(t, "neighbor", peer.Neighbor, includedWant{"192.0.2.2", configmap.OriginIncluded, "session.conf"})
	assertIncludedValue(t, "remote as", peer.RemoteAS, includedWant{"64497", configmap.OriginIncluded, "session.conf"})
	assertIncludedValue(t, "hold time", peer.HoldTime, includedWant{"90", configmap.OriginIncluded, "timers.conf"})
	if len(peer.Channels) != 2 {
		t.Fatalf("channels = %+v, want ipv4 and ipv6", peer.Channels)
	}
	ipv4, ipv6 := peer.Channels[0], peer.Channels[1]
	assertIncludedValue(t, "table", ipv4.Table, includedWant{"t4", configmap.OriginUnsupported, "channel.conf"})
	assertIncludedValue(t, "import limit", ipv4.ImportLimit.Value, includedWant{"10", configmap.OriginIncluded, "channel.conf"})
	assertIncludedValue(t, "next hop self", ipv4.NextHop, includedWant{"on", configmap.OriginIncluded, "channel.conf"})
	assertIncludedFilter(t, "import", ipv4.Import, configmap.FilterAll, configmap.OriginIncluded, "channel.conf")
	assertIncludedFilter(t, "export", ipv4.Export, configmap.FilterNamed, configmap.OriginIncluded, "channel.conf")
	assertIncludedFilter(t, "ipv6 import", ipv6.Import, configmap.FilterNone, configmap.OriginIncluded, "session.conf")
	for _, channel := range peer.Channels {
		if channel.ImportPolicy.Issue != configmap.PolicyIssueIncluded {
			t.Errorf("%s import is not guarded against writes", channel.Family)
		}
	}
}

func TestProjectConfigReportsRestatedSessionSettingsUnknown(t *testing.T) {
	parsed, _ := parseConfigFiles(t, map[string]string{
		"bird.conf": "template bgp t {\n  multihop 4;\n}\nprotocol bgp a from t {\n  multihop 2;\n  include \"o.conf\";\n" +
			"  hold time 60;\n  hold time 90;\n  ipv4 {\n    import none;\n    include \"c.conf\";\n    export none;\n  };\n}\n",
		"o.conf": "multihop 3;\ndirect;\n",
		"c.conf": "import where net.len > 8;\nexport all;\n",
	})

	peer := configmap.ProjectConfig(parsed).Peers[0]

	for field, got := range map[string]configmap.ModelValue{"multihop": peer.Multihop, "hold time": peer.HoldTime} {
		if got.Value != "" || got.Origin != configmap.OriginUnsupported {
			t.Errorf("%s = %+v, want unknown", field, got)
		}
	}
	if mode := peer.Channels[0].Import.Mode; mode != configmap.FilterUnset {
		t.Errorf("import mode = %d, want unset behind an unreadable include statement", mode)
	}
	assertIncludedFilter(t, "export", peer.Channels[0].Export, configmap.FilterNone, configmap.OriginLocal, "bird.conf")
}

func TestProjectConfigIgnoresAnIncludeOverriddenByALaterRestatement(t *testing.T) {
	parsed, _ := parseConfigFiles(t, map[string]string{
		"bird.conf": "protocol bgp a {\n  ipv4 {\n    import limit 5;\n    export filter first;\n" +
			"    include \"c.conf\";\n    import limit 20;\n    export filter last;\n  };\n}\n",
		"c.conf": "import limit 10;\nexport filter middle;\n",
	})

	channel := configmap.ProjectConfig(parsed).Peers[0].Channels[0]

	if limit := channel.ImportLimit.Value; limit.Value != "" || limit.Origin != configmap.OriginUnsupported {
		t.Errorf("import limit = %+v, want unknown", limit)
	}
	if channel.Export.Name != "last" || channel.Export.Origin != configmap.OriginLocal {
		t.Errorf("export = %+v, want the local filter last", channel.Export)
	}
	if channel.ExportPolicy.Issue == configmap.PolicyIssueNone {
		t.Error("restated export is not guarded against writes")
	}
}

func TestProjectConfigLetsALocalFragmentOverrideTheTemplateSwitch(t *testing.T) {
	parsed, _ := parseConfigFiles(t, map[string]string{
		"bird.conf": "template bgp t {\n  passive;\n}\nprotocol bgp a from t {\n  include \"o.conf\";\n}\n",
		"o.conf":    "passive off;\n",
	})

	peer := configmap.ProjectConfig(parsed).Peers[0]

	assertIncludedValue(t, "passive", peer.Passive, includedWant{"off", configmap.OriginIncluded, "o.conf"})
}

func TestProjectConfigInheritsTemplateValuesFromIncludedFragments(t *testing.T) {
	parsed, _ := parseConfigFiles(t, map[string]string{
		"bird.conf": "template bgp t {\n  include \"o.conf\";\n}\nprotocol bgp a from t {\n  neighbor 192.0.2.2 as 64497;\n}\n",
		"o.conf":    "local as 64496;\ndisabled;\nipv4 {\n  import all;\n};\n",
	})

	peer := configmap.ProjectConfig(parsed).Peers[0]

	assertIncludedValue(t, "local as", peer.LocalAS, includedWant{"64496", configmap.OriginInherited, "o.conf"})
	if peer.LocalAS.InheritedFrom != "t" {
		t.Errorf("inherited from %q, want t", peer.LocalAS.InheritedFrom)
	}
	assertIncludedFilter(t, "import", peer.Channels[0].Import, configmap.FilterAll, configmap.OriginInherited, "o.conf")
}

func TestProjectConfigKeepsTopLevelFragmentsGlobal(t *testing.T) {
	parsed, _ := parseConfigFiles(t, map[string]string{
		"bird.conf":  "include \"peers.conf\";\n",
		"peers.conf": "include \"one.conf\";\n",
		"one.conf":   "protocol bgp a {\n  include \"o.conf\";\n}\nprotocol device {\n}\n",
		"o.conf":     "description \"example\";\n",
	})

	projection := configmap.ProjectConfig(parsed)

	if len(projection.Peers) != 1 || len(projection.Unsupported) != 1 {
		t.Errorf("peers = %d, unsupported = %v", len(projection.Peers), projection.Unsupported)
	}
}
