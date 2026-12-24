package birdcfg_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/valcryst/birdy-ng/internal/birdcfg"
)

func TestParseFileKeepsFilterLocalsInOneDeclaration(t *testing.T) {
	const filter = "filter export_local\n# scratch\nint hop_count;\nint set seen;\nprefix set nets;\nenum bgp_origin origin;\nint 'hop-limit';\n{\n\thop_count = 1;\n\taccept;\n}"

	file, diags := birdcfg.ParseFile("bird.conf", filter+"\nprotocol device {}\n")

	if len(diags) != 0 || len(file.Nodes) != 2 {
		t.Fatalf("got %d nodes and diagnostics %v, want the filter and the protocol", len(file.Nodes), diags)
	}
	node := file.Nodes[0]
	if got := file.Source.Text[node.Span.Start.Offset:node.Span.End.Offset]; node.Kind != birdcfg.NodeFilter || got != filter {
		t.Errorf("first node kind %d spans %q, want the whole filter", node.Kind, got)
	}
	if len(node.Body) != 2 || node.Body[0].Expr == nil {
		t.Errorf("body holds %d commands, want two parsed as filter commands", len(node.Body))
	}
}

func TestParseConfigTreeAcceptsAFilterOptionFromAnIncludedProtocolFragment(t *testing.T) {
	root := t.TempDir()
	files := map[string]string{
		"bird.conf":       "protocol mrt dump {\n\ttable master4;\n\tfilename \"dump.mrt\";\n\tperiod 60;\n\tinclude \"mrt-filter.conf\";\n}\n",
		"mrt-filter.conf": "filter dump_policy;\n",
	}
	for name, content := range files {
		if err := os.WriteFile(filepath.Join(root, name), []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	parsed := birdcfg.ParseConfigTree(root, "bird.conf")

	if len(parsed.Diagnostics) != 0 || len(parsed.Files) != 2 {
		t.Errorf("got %d files and diagnostics %v, want both files without diagnostics", len(parsed.Files), parsed.Diagnostics)
	}
}

func TestParseFileAcceptsKeywordsAsFilterLocalNames(t *testing.T) {
	const src = "filter k1 int table; { accept; }\nfilter k2 int filter; { accept; }\n"

	file, diags := birdcfg.ParseFile("bird.conf", src)

	if len(diags) != 0 || len(file.Nodes) != 2 || !file.Nodes[0].Braced || !file.Nodes[1].Braced {
		t.Fatalf("got %d nodes and diagnostics %v, want two filters with bodies", len(file.Nodes), diags)
	}
}

func TestParseFileDiagnosesAFilterWithoutBodyAndKeepsTheNextOne(t *testing.T) {
	const src = "filter broken int x;\nfilter other int y;\n{\n  accept;\n}\nprotocol device {}\n"

	file, diags := birdcfg.ParseFile("bird.conf", src)

	if len(file.Nodes) != 3 || file.Nodes[1].Kind != birdcfg.NodeFilter || file.Nodes[1].Head[1].Text != "other" {
		t.Fatalf("got %d nodes, want broken, other and the protocol", len(file.Nodes))
	}
	if len(diags) != 1 || diags[0].Span.Start.Line != 1 {
		t.Errorf("diagnostics %v, want one on the filter without a body", diags)
	}
}

func TestParseFileAcceptsTheGlobalFilterStacksDirective(t *testing.T) {
	file, diags := birdcfg.ParseFile("bird.conf", "filter stacks 32 64;\nprotocol device {}\n")

	if len(diags) != 0 || len(file.Nodes) != 2 {
		t.Errorf("got %d nodes and diagnostics %v, want the directive and the protocol", len(file.Nodes), diags)
	}
}

func TestParseFileDoesNotStretchAFilterHeadOverOtherStatements(t *testing.T) {
	file, _ := birdcfg.ParseFile("bird.conf", "filter broken int hop_count;\nprotocol device {}\n")

	if len(file.Nodes) != 2 || file.Nodes[1].Kind != birdcfg.NodeProtocol {
		t.Errorf("got %d nodes, want the protocol kept apart from the broken filter", len(file.Nodes))
	}
}
