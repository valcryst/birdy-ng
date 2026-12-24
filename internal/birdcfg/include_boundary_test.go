package birdcfg_test

import (
	"strings"
	"testing"

	"github.com/valcryst/birdy-ng/internal/birdcfg"
)

func TestFileSetParseJoinsIncludeBoundariesAsBIRDReadsThem(t *testing.T) {
	tests := []struct {
		name, main, fragment, logical string
		refused                       bool
	}{
		{"text behind the directive", "include \"f.conf\";define B = 2;\n", "define A = 1;", "define A = 1; define B = 2;\n", false},
		{"comment ending on the directive line", "include \"f.conf\"; # main\ndefine B = 2;\n", "define A = 1; # tail", "define A = 1; # tail # main\ndefine B = 2;\n", false},
		{"comment swallowing a command", "include \"f.conf\"; define B = 2;\n", "define A = 1; # tail", "", true},
		{"comment swallowing an opener", "include \"f.conf\"; /*\ndefine B = 2;\n*/\n", "# tail", "", true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			root := t.TempDir()
			writeConfigFiles(t, root, map[string]string{"bird.conf": tt.main, "f.conf": tt.fragment})
			set, err := birdcfg.BuildFileSet(birdcfg.ParseConfigTree(root, "/bird.conf"), root, nil)
			if err != nil {
				t.Fatalf("BuildFileSet: %v", err)
			}

			candidate := set.Parse()

			refused := strings.Contains(strings.Join(diagnosticStrings(candidate), "\n"), "line comment left open")
			if refused != tt.refused || candidate.Logical != tt.logical {
				t.Errorf("refused = %v, logical = %q, diagnostics = %v", refused, candidate.Logical, candidate.Diagnostics)
			}
		})
	}
}

func TestParseFileReadsIncludeWithoutAPathAsAName(t *testing.T) {
	src := "function include() {\n  print 1;\n}\n" +
		"filter f {\n  int include;\n  include = 1;\n  include();\n  accept;\n}\n"

	file, diagnostics := birdcfg.ParseFile("bird.conf", src)

	if len(diagnostics) != 0 || birdcfg.ContainsInclude(file.Nodes) {
		t.Errorf("diagnostics = %v, ContainsInclude = %v", diagnostics, birdcfg.ContainsInclude(file.Nodes))
	}
}
