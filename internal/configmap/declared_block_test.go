package configmap_test

import (
	"strings"
	"testing"

	"github.com/valcryst/birdy-ng/internal/configmap"
)

func TestReadDeclaredBlockSplitsTheTextWithoutChangingIt(t *testing.T) {
	const text = "# uplink\nprotocol bgp /* v4 */ EDGE from BASE # note {\n{\n  hold time 90; # }\n}"
	block, err := configmap.ReadDeclaredBlock(configmap.PeerBlock, text)
	if err != nil {
		t.Fatal(err)
	}
	if block.Name != "EDGE" || block.Template != "BASE" {
		t.Errorf("read %q from %q, want EDGE from BASE", block.Name, block.Template)
	}
	if got := block.Head + block.Body + "}"; got != text {
		t.Errorf("the parts join to %q, want %q", got, text)
	}
	want := strings.Replace(block.Head, "EDGE", "CORE", 1)
	if got := configmap.RenameDeclaration(configmap.PeerBlock, block.Head, "CORE"); got != want {
		t.Errorf("RenameDeclaration = %q, want %q", got, want)
	}
}

func TestReadDeclaredBlockRefusesWhatNoSingleObjectCanHold(t *testing.T) {
	for name, tc := range map[string]struct {
		kind       configmap.BlockKind
		text, want string
	}{
		"two blocks":     {configmap.NamedFilter, "filter a { accept; }\nfilter b { accept; }", "write exactly one filter block"},
		"another kind":   {configmap.NamedFilter, "function a() { return true; }", "write exactly one filter block"},
		"a template":     {configmap.PeerBlock, "template bgp A { }", "write exactly one protocol bgp block"},
		"text behind it": {configmap.PeerBlock, "protocol bgp A { } # note", "nothing may follow the closing brace"},
		"no name":        {configmap.PeerBlock, "protocol bgp from BASE { }", "the declaration needs a name"},
		"unclosed":       {configmap.NamedFunction, "function a() {\n  return true;", "line "},
	} {
		if _, err := configmap.ReadDeclaredBlock(tc.kind, tc.text); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: err = %v, want %q", name, err, tc.want)
		}
	}
}
