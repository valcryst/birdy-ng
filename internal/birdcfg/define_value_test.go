package birdcfg_test

import (
	"fmt"
	"strings"
	"testing"

	"github.com/valcryst/birdy-ng/internal/birdcfg"
)

func TestParseFileBuildsDefineValueExpression(t *testing.T) {
	tests := []struct{ name, value, want string }{
		{"precedence", "1 + 2 * 3", "*birdcfg.ExprBinary"},
		{"wildcard set", "[ (OWNAS, 1, *), (OWNAS, 2, 1..5) ]", "*birdcfg.ExprSet"},
		{"prefix set with commented range", "[ 192.0.2.0/24{25,28}, 203.0.113.0/24+ # last\n]", "*birdcfg.ExprSet"},
		{"path mask", "[= 64496 * ? + =]", "*birdcfg.ExprLiteral"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			src := "define SAMPLE = " + tt.value + ";\n"

			file, diags := birdcfg.ParseFile("/bird.conf", src)

			node := file.Nodes[0]
			if got := fmt.Sprintf("%T", node.Expr); got != tt.want || len(diags) != 0 {
				t.Fatalf("Expr = %s, diagnostics = %v, want %s", got, diags, tt.want)
			}
			span := node.Expr.ExprSpan()
			if got := src[span.Start.Offset:span.End.Offset]; got != tt.value {
				t.Errorf("Expr source = %q, want %q", got, tt.value)
			}
			if head := node.Head; head[0].Text != "define" || head[1].Text != "SAMPLE" || head[2].Text != "=" ||
				head[3].Span.Start.Offset != 16 {
				t.Errorf("Head = %v, want the unsplit statement", head)
			}
		})
	}
}

func TestParseFileKeepsUnmodelledDefineValuesRaw(t *testing.T) {
	values := []string{
		"192.0.2.1:5",
		"192.0.2.0/24 max 28 as 64496",
		"flow4 { dst 192.0.2.0/24; }",
	}
	for _, value := range values {
		t.Run(value, func(t *testing.T) {
			file, diags := birdcfg.ParseFile("/bird.conf", "define SAMPLE = "+value+";\n")

			if len(diags) != 0 || file.Nodes[0].Expr != nil {
				t.Errorf("Expr = %#v, diagnostics = %v, want neither", file.Nodes[0].Expr, diags)
			}
		})
	}
}

func TestParseFileDiagnosesABrokenDefineAndReadsTheNext(t *testing.T) {
	const shape = `syntax error: expected "define NAME = value;"`
	const operand = "syntax error: expected an expression, found "
	tests := []struct{ statement, want string }{
		{"define A 1;", shape},
		{"define A = 1 >;", operand + `";"`},
		{"define A = @;", `lex error: unknown character "@"`},
	}
	for _, tt := range tests {
		t.Run(tt.statement, func(t *testing.T) {
			file, diags := birdcfg.ParseFile("/bird.conf", tt.statement+"\ndefine B = 2;\n")

			if len(diags) != 1 || diags[0].Message != tt.want || diags[0].Span.Start.Line != 1 {
				t.Fatalf("diagnostics = %v, want %q on line 1", diags, tt.want)
			}
			if len(file.Nodes) != 2 || file.Nodes[0].Expr != nil || file.Nodes[1].Expr == nil {
				t.Errorf("nodes = %s, want the broken define raw and the next parsed", strings.TrimSpace(fmt.Sprint(file.Nodes)))
			}
		})
	}
}
