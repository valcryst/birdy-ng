package configmap_test

import (
	"slices"
	"testing"

	"github.com/valcryst/birdy-ng/internal/configmap"
)

func TestKernelProtocolsKeepTablesPoliciesAndProvenance(t *testing.T) {
	parsed, _ := parseConfigFiles(t, map[string]string{
		"bird.conf": `ipv4 table t_edge;
template kernel t_sync {
  learn;
  scan time 20;
  ipv4 {
    table t_edge;
    import none;
    export in 198.51.100.0/24 all;
  };
}
protocol kernel k_edge from t_sync {
  kernel table 100;
  learn off;
  include "extra.conf";
  ipv4 {
    export filter {
      krt_prefsrc = 192.0.2.1;
      accept;
    };
    import limit 10 action block;
    import table on;
  };
}
`,
		"extra.conf": "metric 64;\n",
	})

	protocols := configmap.KernelProtocols(parsed)

	if len(protocols) != 2 || len(protocols[1].Channels) != 1 {
		t.Fatalf("protocols = %+v, want template and protocol with one channel", protocols)
	}
	protocol := protocols[1]
	channel := protocol.Channels[0]
	var got []string
	for _, value := range []configmap.ModelValue{
		protocol.Setting("kernel table"), protocol.Setting("learn"), protocol.Setting("scan time"),
		protocol.Setting("metric"), channel.Setting("table"), channel.Setting("import"),
		channel.Setting("export"), channel.Setting("import limit"),
	} {
		got = append(got, value.Value+"|"+value.InheritedFrom)
	}
	want := []string{
		"100|", "off|", "20|t_sync", "64|", "t_edge|t_sync", "none|t_sync",
		"filter {\n      krt_prefsrc = 192.0.2.1;\n      accept;\n    }|", "10 action block|",
	}
	if !slices.Equal(got, want) {
		t.Errorf("values = %q, want %q", got, want)
	}
	if prefilter := channel.Setting("export prefilter"); prefilter.Origin != configmap.OriginUnsupported || prefilter.InheritedFrom != "t_sync" {
		t.Errorf("prefilter = %+v, want the template's to survive the child's export", prefilter)
	}
	assertIncludedValue(t, "metric", protocol.Setting("metric"), includedWant{"64", configmap.OriginIncluded, "extra.conf"})
	if protocol.Problem != "" || len(protocol.Unsupported) != 1 || protocol.Unsupported[0].Text != "import table on" {
		t.Errorf("problem %q, unsupported %v; want only the BGP-only import table unread", protocol.Problem, protocol.Unsupported)
	}
}

func TestKernelProtocolsFlagChannelsBIRDRejects(t *testing.T) {
	tests := []struct {
		name     string
		config   string
		rejected bool
	}{
		{"template without channel", "template kernel t {\n}\n", false},
		{"protocol without channel", "protocol kernel k {\n}\n", true},
		{"two families", "protocol kernel k {\n  ipv4;\n  ipv6;\n}\n", true},
		{"mpls after ip", "mpls table m;\nprotocol kernel k {\n  ipv4;\n  mpls;\n}\n", false},
		{"ip after mpls", "mpls table m;\nprotocol kernel k {\n  mpls;\n  ipv4;\n}\n", true},
		{"mpls without table", "protocol kernel k {\n  mpls;\n}\n", true},
		{"sadr without table", "protocol kernel k {\n  ipv6 sadr;\n}\n", true},
		{"sadr with default table", "ipv6 sadr table s;\nprotocol kernel k {\n  ipv6 sadr;\n}\n", false},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			parsed, _ := parseConfigFiles(t, map[string]string{"bird.conf": test.config})

			protocols := configmap.KernelProtocols(parsed)

			if len(protocols) != 1 || (protocols[0].Problem != "") != test.rejected {
				t.Errorf("protocols = %+v, want rejected %v", protocols, test.rejected)
			}
		})
	}
}
