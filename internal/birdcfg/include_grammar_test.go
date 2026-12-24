package birdcfg_test

import (
	"strings"
	"testing"

	"github.com/valcryst/birdy-ng/internal/birdcfg"
)

func TestIncludedFragmentsAreReadWithTheGrammarOfTheirSite(t *testing.T) {
	root := t.TempDir()
	writeConfigFiles(t, root, map[string]string{
		"bird.conf": "router id 192.0.2.1;\n" +
			"filter edge {\n  if net ~ 192.0.2.0/24 then {\n    accept;\n  } else {\n    include \"rest.conf\";\n  }\n}\n" +
			"protocol ospf v2 core {\n  area 0 {\n    include \"area.conf\";\n  };\n}\n",
		"rest.conf": "if net ~ 198.51.100.0/24 then accept;\nreject; # done",
		"area.conf": "interface \"eth0\" {\n  cost 5;\n};\n",
	})

	parsed := birdcfg.ParseConfigTree(root, "/bird.conf")
	if len(parsed.Diagnostics) != 0 {
		t.Fatalf("ParseConfigTree reported %v", parsed.Diagnostics)
	}
	verdict := parsed.Files[1].Nodes[1]
	set, err := birdcfg.BuildFileSet(parsed, root, []birdcfg.Edit{{Span: verdict.Span, Text: "accept;"}})
	if err != nil {
		t.Fatalf("BuildFileSet: %v", err)
	}
	candidate := set.Parse()
	if len(candidate.Diagnostics) != 0 {
		t.Fatalf("candidate reported %v", candidate.Diagnostics)
	}
	if want := "if net ~ 198.51.100.0/24 then accept;\naccept; # done"; set.Files[1].Content != want {
		t.Errorf("fragment = %q, want %q", set.Files[1].Content, want)
	}
	if strings.Contains(candidate.Logical, "include") {
		t.Errorf("candidate still includes a live file:\n%s", candidate.Logical)
	}
}

func TestParseConfigTreeRefusesIncludesItCannotRepresent(t *testing.T) {
	tests := []struct {
		name, main, fragment, want string
	}{
		{"inside an expression", "filter a {\n  if net ~\n  include \"f.conf\";\n}\n", "[ 192.0.2.0/24 ] then accept;\n", "inside a statement or expression"},
		{"behind other text on the line", "filter a { include \"f.conf\"; }\n", "accept;\n", "only at the start of a line"},
		{"semicolon on the next line", "filter a {\n  include \"f.conf\"\n  ;\n}\n", "accept;\n", "only at the start of a line"},
		{"unbraced branch", "filter a {\n  if true then\n  include \"f.conf\";\n}\n", "accept;\n", "unbraced branch"},
		{"else from the included file", "filter a {\n  if true then accept;\n  include \"f.conf\";\n}\n", "else reject;\n", `"else" without an "if"`},
		{"unknown ospf area option", "protocol ospf v2 o {\n  area 0 {\n    include \"f.conf\";\n  };\n}\n", "hold time 5;\n", "not known for an ospf area"},
		{"two grammars for one file", "include \"f.conf\";\nfilter a {\n  include \"f.conf\";\n}\n", "define X = 1;\n", "differing grammar contexts"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			root := t.TempDir()
			writeConfigFiles(t, root, map[string]string{"bird.conf": tt.main, "f.conf": tt.fragment})

			parsed := birdcfg.ParseConfigTree(root, "/bird.conf")

			for _, diagnostic := range parsed.Diagnostics {
				if strings.Contains(diagnostic.Message, tt.want) {
					return
				}
			}
			t.Errorf("diagnostics = %v, want one with %q", parsed.Diagnostics, tt.want)
		})
	}
}
