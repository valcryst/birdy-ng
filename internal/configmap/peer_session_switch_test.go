package configmap_test

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/valcryst/birdy-ng/internal/configmap"
)

func TestApplyDraftSetsAndClearsPeerOptions(t *testing.T) {
	const head = "router id 192.0.2.1;\nprotocol device {}\nprotocol bfd {}\ntemplate bgp t {\n  local as 64496;\n  passive;\n  bfd;\n  ipv4 { import all; export none; };\n}\nprotocol bgp a from t {\n  neighbor 192.0.2.2 as 64497;\n"
	tests := []struct {
		name, body, want string
		draft            configmap.PeerDraft
	}{
		{name: "off overrides the template", want: "  passive off;\n", draft: configmap.PeerDraft{Passive: pointer(false)}},
		{name: "bare statement turned off in place", body: "  ttl security; # keep\n", want: "  ttl security off; # keep\n", draft: configmap.PeerDraft{TTLSecurity: pointer(false)}},
		{name: "off statement turned on", body: "  rs client off;\n", want: "  rs client on;\n", draft: configmap.PeerDraft{RSClient: pointer(true)}},
		{name: "cleared override falls back to the template", body: "  passive off;\n", draft: configmap.PeerDraft{ClearOptions: []string{"passive"}}},
		{name: "clearing what the block never stated", draft: configmap.PeerDraft{ClearOptions: []string{"passive"}}},
		{name: "cleared number and text", body: "  hold time 90;\n  description \"old\";\n  multihop 2;\n", draft: configmap.PeerDraft{ClearOptions: []string{"hold time", "description", "multihop"}}},
		{name: "stated value beside a clear", body: "  hold time 90;\n", want: "  hold time 60;\n", draft: configmap.PeerDraft{HoldTime: pointer(int64(60)), ClearOptions: []string{"hold time"}}},
		{name: "description", want: "  description \"Example transit, 10G\";\n", draft: configmap.PeerDraft{Description: pointer("Example transit, 10G")}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			parsed, root := parseConfigFiles(t, map[string]string{"bird.conf": head + tt.body + "}\n"})
			tt.draft.Name, tt.draft.Kind = "a", configmap.ChangeUpdate

			files := applyDraft(t, parsed, root, configmap.Draft{Peers: []configmap.PeerDraft{tt.draft}})

			if want := head + tt.want + "}\n"; files["bird.conf"] != want {
				t.Fatalf("bird.conf = %q, want %q", files["bird.conf"], want)
			}
			_, written := parseConfigFiles(t, files)
			assertEntryParsesInBird(t, filepath.Join(written, "bird.conf"))
		})
	}
}

func TestApplyDraftKeepsStatementsThatSayMoreThanTheOption(t *testing.T) {
	tests := []struct {
		name, body string
		draft      configmap.PeerDraft
	}{
		{name: "bfd block turned off", body: "bfd { interval 300 ms; };", draft: configmap.PeerDraft{BFD: pointer(false)}},
		{name: "bfd block cleared", body: "bfd { interval 300 ms; };", draft: configmap.PeerDraft{ClearOptions: []string{"bfd"}}},
		{name: "restart time behind a cleared restart", body: "graceful restart time 60;", draft: configmap.PeerDraft{ClearOptions: []string{"graceful restart"}}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			parsed, _ := parseConfigFiles(t, map[string]string{"bird.conf": "protocol bgp a {\n  neighbor 192.0.2.2 as 64497;\n  " + tt.body + "\n}\n"})
			tt.draft.Name, tt.draft.Kind = "a", configmap.ChangeUpdate

			edits, err := configmap.ApplyDraft(parsed, configmap.Draft{Peers: []configmap.PeerDraft{tt.draft}})

			if err == nil || !strings.Contains(err.Error(), "shape is not the one birdy writes back") {
				t.Fatalf("ApplyDraft = %v, %v, want a shape refusal", edits, err)
			}
		})
	}
}

func TestProjectConfigReadsPeerSwitches(t *testing.T) {
	tests := []struct {
		name, body, value string
		origin            configmap.ValueOrigin
	}{
		{name: "bare", body: "bfd;", value: "on", origin: configmap.OriginLocal},
		{name: "off", body: "bfd no;", value: "off", origin: configmap.OriginLocal},
		{name: "block", body: "bfd { interval 300 ms; };", value: "on", origin: configmap.OriginUnsupported},
		{name: "graceful", body: "bfd graceful;", value: "on", origin: configmap.OriginUnsupported},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			parsed, _ := parseConfigFiles(t, map[string]string{"bird.conf": "protocol bgp a {\n  neighbor 192.0.2.2 as 64497;\n  " + tt.body + "\n}\n"})
			got := configmap.ProjectConfig(parsed).Peers[0].BFD
			if got.Value != tt.value || got.Origin != tt.origin {
				t.Errorf("bfd = %q origin %v, want %q origin %v", got.Value, got.Origin, tt.value, tt.origin)
			}
		})
	}
}

func TestASDefinesKeepsUnambiguousNumbersOnly(t *testing.T) {
	parsed, _ := parseConfigFiles(t, map[string]string{"bird.conf": "define LOCAL_AS = 64496;\ndefine TWICE = 64497;\ndefine TWICE = 64498;\ndefine NET = 192.0.2.0/24;\n"})
	got := configmap.ASDefines(parsed)
	if len(got) != 1 || got["LOCAL_AS"] != 64496 {
		t.Errorf("ASDefines = %v, want LOCAL_AS only", got)
	}
}
