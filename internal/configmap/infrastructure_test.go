package configmap_test

import (
	"slices"
	"testing"

	"github.com/valcryst/birdy-ng/internal/configmap"
)

func TestDirectProtocolsMergeTemplateChainInBIRDOrder(t *testing.T) {
	parsed, _ := parseConfigFiles(t, map[string]string{
		"bird.conf": `ipv4 table t4;
template direct t_base {
  check link;
  interface "eth0", -"eth*";
  ipv4 { table t4; import none; };
}
template direct edge from t_base {
  interface 192.0.2.0/24;
}
protocol direct lan from edge {
  check link off;
  include "extra.conf";
  interface "*";
  ipv4 { import where net ~ 198.51.100.0/24; };
  ipv6;
  debug all;
}
protocol direct orphan from nowhere {
  ipv4;
}
`,
		"extra.conf": "interface -\"lo\";\n",
	})

	protocols := configmap.DirectProtocols(parsed)

	if len(protocols) != 4 {
		t.Fatalf("protocols = %d, want 4", len(protocols))
	}
	lan := protocols[2]
	var clauses []string
	for _, clause := range lan.Interfaces {
		clauses = append(clauses, clause.Value+"|"+clause.InheritedFrom)
	}
	want := []string{`"eth0", -"eth*"|t_base`, "192.0.2.0/24|edge", `-"lo"|`, `"*"|`}
	if !slices.Equal(clauses, want) {
		t.Errorf("interface clauses = %q, want %q", clauses, want)
	}
	assertIncludedValue(t, "included interface", lan.Interfaces[2], includedWant{`-"lo"`, configmap.OriginIncluded, "extra.conf"})
	assertIncludedValue(t, "check link", lan.Setting("check link"), includedWant{"off", configmap.OriginLocal, "bird.conf"})
	ipv4 := lan.Channels[0]
	assertIncludedValue(t, "table", ipv4.Setting("table"), includedWant{"t4", configmap.OriginInherited, "bird.conf"})
	assertIncludedValue(t, "import", ipv4.Setting("import"), includedWant{"where net ~ 198.51.100.0/24", configmap.OriginLocal, "bird.conf"})
	if len(lan.Channels) != 2 || lan.Problem != "" || len(lan.Unsupported) != 1 || lan.Unsupported[0].Keyword != "debug" {
		t.Errorf("channels %d, problem %q, unsupported %v; want 2 channels and debug unread", len(lan.Channels), lan.Problem, lan.Unsupported)
	}
	if got := protocols[0].Channels[0].Setting("import").Value; got != "none" {
		t.Errorf("template import = %q after the child overrode it, want none", got)
	}
	if protocols[3].Problem == "" {
		t.Error("a missing parent is not reported")
	}
}
