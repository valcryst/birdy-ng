package core

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/valcryst/birdy-ng/labrunner-ng/internal/config"
)

func newService(t *testing.T) *Service {
	t.Helper()
	dir := t.TempDir()
	s, err := New(filepath.Join(dir, "config.yml"), filepath.Join(dir, "data"))
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func TestBuiltinLabsAreUsable(t *testing.T) {
	s := newService(t)
	for _, lab := range s.Labs(true) {
		if _, err := s.Plan(Request{Lab: lab.ID, Action: "up"}); err != nil {
			t.Errorf("%s: %v", lab.ID, err)
		}
		if _, err := s.Plan(Request{Lab: lab.ID, Action: "build"}); err == nil {
			t.Errorf("%s: build without a Birdy-ng origin must fail early", lab.ID)
		}
	}
}

func TestRemovedBuiltinComesBack(t *testing.T) {
	s := newService(t)
	total := len(s.Labs(false))
	if err := s.RemoveLab("mesh-lab"); err != nil {
		t.Fatal(err)
	}
	if len(s.Labs(false)) != total-1 {
		t.Error("lab is still visible")
	}
	if err := s.RestoreLab("mesh-lab"); err != nil {
		t.Fatal(err)
	}
	if len(s.Labs(false)) != total {
		t.Error("lab did not come back")
	}
}

func TestRemovesVolumes(t *testing.T) {
	s := newService(t)
	lab := config.Lab{ID: "x", Root: t.TempDir(), Actions: map[string]config.Action{
		"wipe": {Kind: config.KindCompose, Args: []string{"down", "-v"}},
		"redo": {Kind: config.KindSequence, Steps: []string{"wipe", "up"}},
		"exec": {Kind: config.KindCompose, Args: []string{"exec", "a", "ls", "-v"}},
	}}
	if err := s.AddLabs(lab); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		req  Request
		want bool
	}{
		{Request{Action: "down"}, false},
		{Request{Action: "down", Args: []string{"--volumes"}}, true},
		{Request{Action: "redo"}, true},
		{Request{Action: "exec"}, false},
	} {
		tc.req.Lab = "x"
		if got := s.RemovesVolumes(tc.req); got != tc.want {
			t.Errorf("%s %v: got %v", tc.req.Action, tc.req.Args, got)
		}
	}
}

func TestTopologyLabKeepsUserFiles(t *testing.T) {
	s := newService(t)
	create := func(id string) []byte {
		topo, err := s.NewTopology()
		if err != nil {
			t.Fatal(err)
		}
		text, err := topo.Marshal()
		if err != nil {
			t.Fatal(err)
		}
		if err := s.CreateLab(id, "", text); err != nil {
			t.Fatal(err)
		}
		return text
	}
	text := create("one")
	create("two")
	one, _ := s.Topology("one")
	two, _ := s.Topology("two")
	if one.Subnet == two.Subnet || one.UIPort == two.UIPort {
		t.Error("labs share addresses or ports")
	}

	lab, err := s.Lab("one")
	if err != nil {
		t.Fatal(err)
	}
	read := func(name string) string {
		data, _ := os.ReadFile(filepath.Join(s.Root(lab), name))
		return string(data)
	}
	edited := "nodes/peer1/static.conf"
	if err := os.WriteFile(filepath.Join(s.Root(lab), edited), []byte("# mine\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	changed := "# note\n" + strings.ReplaceAll(string(text), "64502", "64777")
	kept, err := s.UpdateTopology("one", []byte(changed))
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(kept, []string{edited}) || read(edited) != "# mine\n" {
		t.Errorf("kept %q, content %q", kept, read(edited))
	}
	if !strings.Contains(read("nodes/rs1/bgp.conf"), "as 64777;") || !strings.HasPrefix(read("topology.yml"), "# note") {
		t.Error("change did not reach the generated files, or the comment is gone")
	}

	if _, err := s.UpdateTopology("one", []byte("routers: []")); err == nil || !strings.HasPrefix(read("topology.yml"), "# note") {
		t.Error("an invalid topology must not replace the file")
	}
	if err := s.CreateLab("one", "", text); err == nil {
		t.Error("existing lab was overwritten")
	}
}

func TestDownRemovesNetworksOfFormerLinks(t *testing.T) {
	s := newService(t)
	topo, err := s.NewTopology()
	if err != nil {
		t.Fatal(err)
	}
	text, err := topo.Marshal()
	if err != nil {
		t.Fatal(err)
	}
	if err := s.CreateLab("x", "", text); err != nil {
		t.Fatal(err)
	}
	steps, err := s.Plan(Request{Lab: "x", Action: "down"})
	if err != nil {
		t.Fatal(err)
	}
	if len(steps) != 2 || !strings.Contains(steps[1].Command.Display, "network prune --force --filter label=com.docker.compose.project=labrunner-x") {
		t.Errorf("got %+v", steps)
	}
}

func TestBuiltinTopologyCanBeChangedAndReset(t *testing.T) {
	s := newService(t)
	lab, err := s.Lab("mesh-lab")
	if err != nil {
		t.Fatal(err)
	}
	topo, err := s.Topology(lab.ID)
	if err != nil {
		t.Fatal("the map needs the topology before the first start:", err)
	}
	routes := 0
	for _, r := range topo.Routers {
		routes += r.Extra
		want := map[bool]int{true: 0, false: 1500}[r.ASN == 64500]
		if r.Extra != want {
			t.Errorf("%s brings %d routes, want %d", r.Name, r.Extra, want)
		}
	}
	if routes != 15000 || topo.Port("rr2") != 18093 {
		t.Errorf("%d routes, last port %d", routes, topo.Port("rr2"))
	}

	shipped, err := s.TopologyText(lab.ID)
	if err != nil {
		t.Fatal(err)
	}
	config := func() string {
		data, _ := os.ReadFile(filepath.Join(s.Root(lab), "nodes/r1/bgp.conf"))
		return string(data)
	}
	kept, err := s.UpdateTopology(lab.ID, []byte(strings.ReplaceAll(string(shipped), "64501", "64777")))
	if err != nil || len(kept) > 0 {
		t.Fatalf("kept %q, %v", kept, err)
	}
	// Starting the lab must not bring the shipped topology back.
	if _, err := s.Plan(Request{Lab: lab.ID, Action: "up"}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(config(), "as 64777;") {
		t.Error("the change did not reach the generated files")
	}
	if err := s.RestoreLab(lab.ID); err != nil {
		t.Fatal(err)
	}
	if now, err := s.TopologyText(lab.ID); err != nil || string(now) != string(shipped) || strings.Contains(config(), "64777") {
		t.Error("reset did not restore the shipped topology", err)
	}
}
