package web

import (
	"net/http"
	"path/filepath"
	"strings"
	"testing"

	"github.com/valcryst/birdy-ng/internal/configmap"
)

const deviceNeighborConf = `define lan_prefixes = [ 192.0.2.0/24 ];

protocol device lan_links {
  scan time 5;
  interface "eth0" {
    preferred 192.0.2.1;  # keep
  };
}
`

func TestAdaptiveDeviceProtocolSurvivesNeighborEdit(t *testing.T) {
	env, drafts := newAdaptiveEnv(t)
	probe := filepath.Join(t.TempDir(), "device.conf")
	writeAdaptiveFile(t, probe, "router id 192.0.2.254;\n"+deviceNeighborConf)
	assertBirdParses(t, probe)
	path := filepath.Join(filepath.Dir(env.confPath), "bgp.d", "device.conf")
	writeAdaptiveFile(t, path, deviceNeighborConf)
	saveTestDraft(t, env, drafts, configmap.Draft{PrefixSets: []configmap.SetDraft{{
		Name: "lan_prefixes", Kind: configmap.ChangeUpdate, Entries: []string{"198.51.100.0/24"},
	}}})

	rec := env.do(t, http.MethodGet, "/internal/device/1", nil)

	page := rec.Body.String()
	for _, want := range []string{"protocol device lan_links {", "preferred 192.0.2.1;  # keep"} {
		if !strings.Contains(page, want) {
			t.Errorf("GET /internal/device/1 = %d, page lacks %q", rec.Code, want)
		}
	}
	source, err := env.srv.readAdaptiveConfig()
	if err != nil {
		t.Fatal(err)
	}
	candidate, blockers, err := env.srv.adaptiveViewCandidate(source)
	if err != nil || len(blockers) != 0 {
		t.Fatalf("candidate: %v %v", err, blockers)
	}
	var changed string
	for _, file := range candidate.parsed.Files {
		if filepath.Base(file.Source.Path) == "device.conf" {
			changed = file.Source.Text
		}
	}
	_, unchangedTail, _ := strings.Cut(deviceNeighborConf, "\n")
	edited, tail, _ := strings.Cut(changed, "\n")
	if !strings.Contains(edited, "198.51.100.0/24") || tail != unchangedTail {
		t.Errorf("candidate changes more than the define:\n%s", changed)
	}
}
