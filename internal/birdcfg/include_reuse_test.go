package birdcfg_test

import (
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/valcryst/birdy-ng/internal/birdcfg"
)

func TestParseConfigTreeExpandsEveryUseOfAReusedInclude(t *testing.T) {
	root := t.TempDir()
	writeConfigFiles(t, root, map[string]string{
		"bird.conf": "router id 192.0.2.1;\n" +
			"protocol bgp a {\n  local as 64496;\n  neighbor 192.0.2.2 as 64497;\n  include \"options.conf\";\n}\n" +
			"protocol bgp b {\n  local as 64496;\n  neighbor 192.0.2.3 as 64498;\n  include \"options.conf\";\n}\n",
		"options.conf": "include \"timers.conf\";\n",
		"timers.conf":  "hold time 90;\n",
	})

	parsed := birdcfg.ParseConfigTree(root, "/bird.conf")
	if len(parsed.Diagnostics) != 0 {
		t.Fatalf("ParseConfigTree reported %v", parsed.Diagnostics)
	}
	set, err := birdcfg.BuildFileSet(parsed, root, nil)
	if err != nil {
		t.Fatalf("BuildFileSet: %v", err)
	}
	candidate := set.Parse()
	if len(candidate.Diagnostics) != 0 {
		t.Fatalf("candidate reported %v", candidate.Diagnostics)
	}

	paths := make([]string, 0, len(set.Files))
	for _, file := range set.Files {
		paths = append(paths, filepath.ToSlash(file.Path))
	}
	if want := []string{"bird.conf", "options.conf", "timers.conf"}; !slices.Equal(paths, want) {
		t.Errorf("file set = %v, want %v", paths, want)
	}
	if got := strings.Count(candidate.Logical, "hold time 90;"); got != 2 {
		t.Errorf("candidate holds %d hold times, want one per peer:\n%s", got, candidate.Logical)
	}
	if got := len(candidate.Files[1].Nodes[0].Include); got != 1 {
		t.Errorf("nested include resolves to %d files, want 1", got)
	}
}
