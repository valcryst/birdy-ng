package core

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/valcryst/birdy-ng/labrunner-ng/internal/labs"
	"github.com/valcryst/birdy-ng/labrunner-ng/internal/topology"
)

var bgpBlock = regexp.MustCompile(`(?s)protocol bgp (\S+) .*?\n}`)

// The map and the neighbors follow topology.yml, the routers in these labs do
// not: a session has to match in both.
func TestHandwrittenRoutersMatchTheirTopology(t *testing.T) {
	s := newService(t)
	for id, routers := range map[string][]string{"fulltable-lab": {"bgw1"}, "backbone-lab": {"fra1", "iad1", "sin1"}} {
		shipped, err := labs.Files(id)
		if err != nil {
			t.Fatal(err)
		}
		lab, err := s.Lab(id)
		if err != nil {
			t.Fatal(err)
		}
		topo, err := topology.Parse(shipped[lab.Topology])
		if err != nil {
			t.Fatal(err)
		}
		if w := topo.Warnings(); len(w) > 0 {
			t.Errorf("%s: %q", id, w)
		}
		generated, err := topo.Generate("img")
		if err != nil {
			t.Fatal(err)
		}
		files, err := s.topologyFiles(lab, shipped, true)
		if err != nil {
			t.Fatal(err)
		}
		for _, router := range routers {
			dir := "nodes/" + router + "/"
			if _, ok := files[dir+"filters.conf"]; ok {
				t.Errorf("%s: unused generated files are left", router)
			}
			if _, ok := files[dir+"custom.d/00-empty.conf"]; !ok {
				t.Errorf("%s: the include of custom.d matches nothing", router)
			}
			own := map[string]string{}
			for name, data := range shipped {
				if strings.HasPrefix(name, dir) {
					for _, m := range bgpBlock.FindAllStringSubmatch(string(data), -1) {
						own[m[1]] = m[0]
					}
				}
			}
			want := bgpBlock.FindAllStringSubmatch(string(generated[dir+"bgp.conf"]), -1)
			if len(want) != len(own) {
				t.Errorf("%s has %d sessions, the topology %d", router, len(own), len(want))
			}
			for _, m := range want {
				if own[m[1]] == "" {
					t.Errorf("%s lacks %s", router, m[1])
					continue
				}
				if strings.Contains(m[0], "tpl_ibgp") {
					continue // runs between loopbacks
				}
				for _, line := range regexp.MustCompile(`(?m)^  (?:local|neighbor) [0-9a-f.:]+`).FindAllString(m[0], -1) {
					if !strings.Contains(own[m[1]], line) {
						t.Errorf("%s: %s lacks %q", router, m[1], line)
					}
				}
			}
		}
	}
}

func TestPOPsShareTheirPolicy(t *testing.T) {
	shipped, err := labs.Files("backbone-lab")
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"network.conf", "policy.conf", "internal/kernel.conf"} {
		for _, pop := range []string{"iad1", "sin1"} {
			if string(shipped["nodes/"+pop+"/"+name]) != string(shipped["nodes/fra1/"+name]) {
				t.Errorf("%s of %s differs from fra1", name, pop)
			}
		}
	}
}

func TestBuildFindsItsDump(t *testing.T) {
	s := newService(t)
	lab, err := s.Lab("fulltable-lab")
	if err != nil {
		t.Fatal(err)
	}
	planned := func() bool {
		t.Helper()
		step, err := s.feedStep(lab)
		return err == nil && step.Func != nil
	}
	if !planned() {
		t.Error("without a dump the step has to download one")
	}
	set := func(path string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, nil, 0o600); err != nil {
			t.Fatal(err)
		}
		if err := s.SetDump(path); err != nil {
			t.Fatal(err)
		}
		if !planned() {
			t.Errorf("%s was not accepted", path)
		}
		if err := os.Remove(path); err != nil {
			t.Fatal(err)
		}
	}
	set(s.downloadedDump())
	if !planned() {
		t.Error("a deleted download can be repeated")
	}
	set(filepath.Join(t.TempDir(), "own.gz"))
	if planned() {
		t.Error("a missing file of the user must be reported, not replaced")
	}
	if err := s.SetDump(filepath.Join(t.TempDir(), "missing")); err == nil {
		t.Error("a missing dump was accepted")
	}

	mesh, err := s.Lab("mesh-lab")
	if err != nil {
		t.Fatal(err)
	}
	if step, err := s.feedStep(mesh); err != nil || step.Func != nil {
		t.Errorf("a lab without feeds needs no dump: %v", err)
	}
}
