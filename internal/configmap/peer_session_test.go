package configmap_test

import (
	"testing"

	"github.com/valcryst/birdy-ng/internal/configmap"
)

const peerSessionOptionsConfig = `template bgp TRANSIT {
  local role customer;
  require roles;
  hold time 90;
}

protocol bgp AS64500_LAB from TRANSIT {
  neighbor 10.0.0.2 as 64500;
  graceful restart;
}
`

// The form reads each session option where it stands, and an edit writes it back where
// the block states it: an existing bare switch is rewritten, and an option the peer does
// not state is added to the peer without copying the template's statement.
func TestPeerSessionOptionsFollowTheBlockAndItsTemplate(t *testing.T) {
	files := birdConf(peerSessionOptionsConfig)
	parsed, root := parseConfigFiles(t, files)

	merged := configmap.ProjectConfig(parsed).Peers[0]
	assertSessionValue(t, "role", merged.Role, "customer", configmap.OriginInherited, "TRANSIT")
	assertSessionValue(t, "require roles", merged.RequireRoles, "on", configmap.OriginInherited, "TRANSIT")
	assertSessionValue(t, "hold time", merged.HoldTime, "90", configmap.OriginInherited, "TRANSIT")
	assertSessionValue(t, "graceful restart", merged.GracefulRestart, "on", configmap.OriginLocal, "")

	candidate := applyDraft(t, parsed, root, configmap.Draft{Peers: []configmap.PeerDraft{{
		Name: "AS64500_LAB", Kind: configmap.ChangeUpdate,
		Role: pointer("provider"), RequireRoles: pointer(true), EnforceFirstAS: pointer(false),
		GracefulRestart: pointer("aware"), KeepaliveTime: pointer(int64(30)),
	}}})

	want := `template bgp TRANSIT {
  local role customer;
  require roles;
  hold time 90;
}

protocol bgp AS64500_LAB from TRANSIT {
  neighbor 10.0.0.2 as 64500;
  graceful restart aware;
  local role provider;
  require roles on;
  enforce first as off;
  keepalive time 30;
}
`
	if got := candidate["bird.conf"]; got != want {
		t.Errorf("bird.conf after the draft:\n%s\nwant:\n%s", got, want)
	}
}

// A session statement birdy cannot write back is refused, so an edit never adds a
// second statement beside one it could not read.
func TestApplyDraftRefusesASessionStatementItCannotRewrite(t *testing.T) {
	files := birdConf(`protocol bgp AS64500_LAB {
  neighbor 10.0.0.2 as 64500;
  graceful restart time 120;
}
`)
	parsed, _ := parseConfigFiles(t, files)

	assertRefused(t, parsed, configmap.Draft{Peers: []configmap.PeerDraft{{
		Name: "AS64500_LAB", Kind: configmap.ChangeUpdate, GracefulRestart: pointer("off"),
	}}}, "the statement's shape is not the one birdy writes back")
}

func assertSessionValue(t *testing.T, name string, got configmap.ModelValue, value string, origin configmap.ValueOrigin, template string) {
	t.Helper()
	if got.Value != value || got.Origin != origin || got.InheritedFrom != template {
		t.Errorf("%s = %q (%v from %q), want %q (%v from %q)",
			name, got.Value, got.Origin, got.InheritedFrom, value, origin, template)
	}
}
