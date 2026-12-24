package web

import (
	"testing"

	"github.com/valcryst/birdy-ng/internal/birdcfg"
)

func TestRPKIEvidenceFollowsAssignedValues(t *testing.T) {
	file, diags := birdcfg.ParseFile("bird.conf", "function f() { bool x; x = roa_check(r4) = ROA_INVALID; }")
	if len(diags) != 0 {
		t.Fatalf("diagnostics = %v", diags)
	}

	evidence := rpkiEvidenceOf(rpkiCodeObject{kind: rpkiPolicyKindFunction, name: "f", node: file.Nodes[0]}, nil)

	if !evidence.tables["r4"] {
		t.Errorf("tables = %v, want r4", evidence.tables)
	}
}

func TestTemplateExpressionTextSpacesAnAssignment(t *testing.T) {
	const src = "filter f { bgp_med=5; }"
	file, diags := birdcfg.ParseFile("bird.conf", src)
	if len(diags) != 0 {
		t.Fatalf("diagnostics = %v", diags)
	}

	got := templateExpressionText(src, file.Nodes[0].Body[0].Expr)

	if got != "bgp_med = 5" {
		t.Errorf("text = %q, want %q", got, "bgp_med = 5")
	}
}
