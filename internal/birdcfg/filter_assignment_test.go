package birdcfg_test

import (
	"testing"

	"github.com/valcryst/birdy-ng/internal/birdcfg"
)

func TestParseFileBindsTheWholeTermToAnAssignmentTarget(t *testing.T) {
	tests := []struct{ name, command, target, value, op string }{
		{name: "logical value", command: "x = true && false;", target: "x", value: "true && false", op: "&&"},
		{name: "comparison value", command: "x = 1 = 1;", target: "x", value: "1 = 1", op: "="},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			src := "function f() { bool x; " + tt.command + " }"

			file, diags := birdcfg.ParseFile("bird.conf", src)

			if len(diags) != 0 {
				t.Fatalf("diagnostics = %v", diags)
			}
			assign, ok := file.Nodes[0].Body[1].Expr.(*birdcfg.ExprAssign)
			if !ok {
				t.Fatalf("command = %T, want an assignment", file.Nodes[0].Body[1].Expr)
			}
			span := assign.Value.ExprSpan()
			value, ok := assign.Value.(*birdcfg.ExprBinary)
			if !ok || value.Op != tt.op || assign.Target.Name != tt.target || src[span.Start.Offset:span.End.Offset] != tt.value {
				t.Errorf("assignment of %q to %q, want %q to %q",
					src[span.Start.Offset:span.End.Offset], assign.Target.Name, tt.value, tt.target)
			}
		})
	}
}

func TestParseFileKeepsEqualsInAConditionAsComparison(t *testing.T) {
	file, diags := birdcfg.ParseFile("bird.conf", "function f(bool x) { if x = true then return true; }")

	if len(diags) != 0 {
		t.Fatalf("diagnostics = %v", diags)
	}
	condition, ok := file.Nodes[0].Body[0].Expr.(*birdcfg.ExprBinary)
	if !ok || condition.Op != "=" {
		t.Errorf("condition = %T, want a comparison", file.Nodes[0].Body[0].Expr)
	}
}
