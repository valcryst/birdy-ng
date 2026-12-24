package configmap_test

import (
	"cmp"
	"path/filepath"
	"testing"

	"github.com/valcryst/birdy-ng/internal/configmap"
)

func TestProjectConfigResolvesRSClient(t *testing.T) {
	tests := []struct {
		name, template, peer, value string
		origin                      configmap.ValueOrigin
		from                        string
		parent                      string
	}{
		{name: "not stated", peer: "local role rs_server;"},
		{name: "bare statement means on", peer: "rs client;", value: "on", origin: configmap.OriginLocal},
		{name: "template supplies the switch", template: "rs client yes;", value: "on", origin: configmap.OriginInherited, from: "t"},
		{name: "local off overrides template on", template: "rs client;", peer: "rs client off;", value: "off", origin: configmap.OriginLocal},
		{name: "template include supplies the switch", template: "include \"rs.conf\";\n", value: "on", origin: configmap.OriginInherited, from: "t"},
		{name: "duplicate stays unknown", peer: "rs client; rs client off;", origin: configmap.OriginUnsupported},
		{name: "absent under unresolved parent stays unknown", parent: "gone", origin: configmap.OriginUnsupported},
		{name: "included survives unresolved parent", parent: "gone", peer: "include \"rs.conf\";\n", value: "on", origin: configmap.OriginIncluded},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			parsed, root := parseConfigFiles(t, map[string]string{
				"bird.conf": "router id 192.0.2.1;\ntemplate bgp t {\n  local as 64496;\n  ipv4 { import all; export none; };\n  " + tt.template + "\n}\nprotocol bgp a from " + cmp.Or(tt.parent, "t") + " {\n  neighbor 192.0.2.2 as 64497;\n  " + tt.peer + "\n}\n",
				"rs.conf":   "rs client;\n",
			})

			// BIRD rejects a missing template, so those fixtures cannot be checked.
			if tt.parent == "" {
				assertEntryParsesInBird(t, filepath.Join(root, "bird.conf"))
			}

			peer := configmap.ProjectConfig(parsed).Peers[0]
			got := peer.EffectiveRSClient()
			if got.Value != tt.value || got.Origin != tt.origin || got.InheritedFrom != tt.from {
				t.Errorf("rs client = %q origin %v from %q, want %q origin %v from %q",
					got.Value, got.Origin, got.InheritedFrom, tt.value, tt.origin, tt.from)
			}
			assertEqual(t, "rr client", peer.RRClient.Value, "")
		})
	}
}
