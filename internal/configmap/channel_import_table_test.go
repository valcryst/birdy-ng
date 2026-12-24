package configmap_test

import (
	"path/filepath"
	"testing"

	"github.com/valcryst/birdy-ng/internal/configmap"
)

func TestProjectConfigResolvesImportTablePerChannel(t *testing.T) {
	tests := []struct {
		name, base, template, peer, value string
		origin                            configmap.ValueOrigin
		from                              string
	}{
		{name: "bare statement means on", peer: "import table;", value: "on", origin: configmap.OriginLocal},
		{name: "included fragment overrides earlier statement", peer: "import table on;\ninclude \"off.conf\";\n", value: "off", origin: configmap.OriginIncluded},
		{name: "template supplies the switch", template: "import table off;", value: "off", origin: configmap.OriginInherited, from: "t"},
		{name: "local off cannot clear a template on", template: "import table on;", peer: "import table off;", value: "on", origin: configmap.OriginInherited, from: "t"},
		{name: "statement after the fragment wins", peer: "\ninclude \"off.conf\";\nimport table on;\n", value: "on", origin: configmap.OriginLocal},
		{name: "intermediate template cannot clear the root", base: "import table on;", template: "import table off;", peer: "import table off;", value: "on", origin: configmap.OriginInherited, from: "upper"},
		{name: "duplicate stays unknown", peer: "import table on; import table off;", origin: configmap.OriginUnsupported},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// BIRD rejects an off under a table that is on.
			keepFiltered := ""
			if tt.value == "off" {
				keepFiltered = "import keep filtered off; "
			}
			parsed, root := parseConfigFiles(t, map[string]string{
				"bird.conf": "router id 192.0.2.1;\nipv4 table T4;\ntemplate bgp upper {\n  local as 64496;\n  ipv4 { import all; export none; " + tt.base + " };\n}\ntemplate bgp t from upper {\n  ipv4 { " + tt.template + " };\n}\nprotocol bgp a from t {\n  neighbor 192.0.2.2 as 64497;\n  ipv4 { table T4; " + keepFiltered + tt.peer + " };\n}\n",
				"off.conf":  "import table off;\n",
			})

			assertEntryParsesInBird(t, filepath.Join(root, "bird.conf"))

			peer := configmap.ProjectConfig(parsed).Peers[0]
			channel := peer.Channels[0]
			assertEqual(t, "effective import table", peer.EffectiveImportTable("ipv4").Value, tt.value)

			got := channel.ImportTable
			if got.Value != tt.value || got.Origin != tt.origin || got.InheritedFrom != tt.from {
				t.Errorf("import table = %q origin %v from %q, want %q origin %v from %q",
					got.Value, got.Origin, got.InheritedFrom, tt.value, tt.origin, tt.from)
			}
			assertEqual(t, "table name", channel.Table.Value, "T4")
			if keepFiltered != "" {
				assertEqual(t, "import keep filtered", channel.ImportKeepFiltered.Value, "off")
			}
		})
	}
}
