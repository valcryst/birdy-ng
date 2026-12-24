package birdcfg_test

import (
	"fmt"
	"strings"
	"testing"

	"github.com/valcryst/birdy-ng/internal/birdcfg"
)

func TestParseConfigTreeRefusesAnExponentialInclude(t *testing.T) {
	root := t.TempDir()
	files := map[string]string{"level8.conf": ""}
	entry := "bird.conf"
	for level := 1; level <= 8; level++ {
		files[entry] = strings.Repeat(fmt.Sprintf("include \"level%d.conf\";\n", level), 10)
		entry = fmt.Sprintf("level%d.conf", level)
	}
	writeConfigFiles(t, root, files)

	parsed := birdcfg.ParseConfigTree(root, "/bird.conf")

	if len(parsed.Diagnostics) != 1 || !strings.Contains(parsed.Diagnostics[0].Message, "expands to more than 10000 file reads") {
		t.Fatalf("diagnostics = %v, want one include budget refusal", parsed.Diagnostics)
	}
	if _, err := birdcfg.BuildFileSet(parsed, root, nil); err == nil {
		t.Error("BuildFileSet accepted an incomplete tree")
	}
}

func TestFileSetParseRefusesAMultipliedLargeSnippet(t *testing.T) {
	root := t.TempDir()
	writeConfigFiles(t, root, map[string]string{
		"bird.conf": "include \"big.conf\";\n",
		"big.conf":  "# " + strings.Repeat("x", 1<<20) + "\n",
	})
	parsed := birdcfg.ParseConfigTree(root, "/bird.conf")
	set, err := birdcfg.BuildFileSet(parsed, root, nil)
	if err != nil {
		t.Fatalf("BuildFileSet: %v", err)
	}
	set.Files[0].Content = strings.Repeat("include \"big.conf\";\n", 100)

	candidate := set.Parse()

	if len(candidate.Diagnostics) != 1 || !strings.Contains(candidate.Diagnostics[0].Message, "or 64 MiB") {
		t.Fatalf("diagnostics = %v, want one include budget refusal", candidate.Diagnostics)
	}
	if candidate.Logical != "" {
		t.Errorf("a refused candidate still holds %d bytes of config", len(candidate.Logical))
	}
}
