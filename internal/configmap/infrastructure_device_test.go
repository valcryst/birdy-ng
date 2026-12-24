package configmap_test

import (
	"slices"
	"testing"

	"github.com/valcryst/birdy-ng/internal/configmap"
)

func TestDeviceProtocolsKeepInterfaceBlocksInReadOrder(t *testing.T) {
	parsed, _ := parseConfigFiles(t, map[string]string{
		"bird.conf": `protocol device {
  scan time 5;
  interface "eth0", -"eth*" {
    preferred 192.0.2.1;
    include "preferred.conf";
  };
  include "extra.conf";
  debug all;
}
`,
		"preferred.conf": "preferred 2001:db8::1;\n",
		"extra.conf":     "scan time 10;\ninterface \"*\";\n",
	})
	if len(parsed.Diagnostics) != 0 {
		t.Fatalf("diagnostics = %v", parsed.Diagnostics)
	}

	protocols := configmap.DeviceProtocols(parsed)

	if len(protocols) != 1 || len(protocols[0].Blocks) != 2 {
		t.Fatalf("protocols = %+v, want one with 2 blocks", protocols)
	}
	device := protocols[0]
	assertIncludedValue(t, "scan time", device.Setting("scan time"), includedWant{"10", configmap.OriginIncluded, "extra.conf"})
	first, second := device.Blocks[0], device.Blocks[1]
	var preferred []string
	for _, address := range first.Preferred {
		preferred = append(preferred, address.Value)
	}
	if want := []string{"192.0.2.1", "2001:db8::1"}; !slices.Equal(preferred, want) || first.Pattern.Value != `"eth0", -"eth*"` {
		t.Errorf("first block = %q %q, want %q", first.Pattern.Value, preferred, want)
	}
	assertIncludedValue(t, "included pattern", second.Pattern, includedWant{`"*"`, configmap.OriginIncluded, "extra.conf"})
	if len(device.Unsupported) != 1 || device.Unsupported[0].Keyword != "debug" || device.Problem != "" {
		t.Errorf("unsupported %v, problem %q; want only debug unread", device.Unsupported, device.Problem)
	}
}

func TestDeviceProtocolsFlagWhatBIRDRejects(t *testing.T) {
	parsed, _ := parseConfigFiles(t, map[string]string{
		"bird.conf": "template device base {\n}\nprotocol device lan from base {\n}\n",
	})

	protocols := configmap.DeviceProtocols(parsed)

	if len(protocols) != 2 {
		t.Fatalf("protocols = %+v, want 2", protocols)
	}
	want := "BIRD accepts only one device protocol or template and rejects this one."
	if protocols[0].Problem != "" || protocols[1].Problem != want {
		t.Errorf("problems = %q, %q; want only the second flagged", protocols[0].Problem, protocols[1].Problem)
	}
}
