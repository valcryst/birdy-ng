package birdcfg

import (
	"slices"
	"testing"
)

func TestPrefixLiteralSyntax(t *testing.T) {
	tests := []struct {
		name  string
		src   string
		kind  TokenKind
		diags []string
	}{
		{name: "comment after slash", src: "192.0.2.0/ /* c */ 24", kind: TokenPrefix},
		{name: "line comment before plus", src: "192.0.2.0/24 # c\n+", kind: TokenPrefixRange},
		{name: "comments inside range at the upper bound", src: "192.0.2.0/32 /*a*/{/*b*/32/*c*/,/*d*/32/*e*/}",
			kind: TokenPrefixRange},
		{name: "IPv4 length too long", src: "192.0.2.0/33", kind: TokenPrefix,
			diags: []string{"lex error: invalid prefix length 33"}},
		{name: "range reversed", src: "192.0.2.0/24{25,24}", kind: TokenPrefixRange,
			diags: []string{"lex error: invalid prefix pattern range: {25, 24}"}},
		{name: "range above IPv6 maximum", src: "2001:db8::/32{32,129}", kind: TokenPrefixRange,
			diags: []string{"lex error: invalid prefix pattern range: {32, 129}"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tokens, diags := LexConfigText("bird.conf", "[ "+tt.src+"]")

			var messages []string
			for _, diag := range diags {
				messages = append(messages, diag.Message)
			}
			if tokens[1].Kind != tt.kind || tokens[1].Text != tt.src || !slices.Equal(messages, tt.diags) {
				t.Fatalf("token = %d %q, diagnostics = %q", tokens[1].Kind, tokens[1].Text, messages)
			}
		})
	}
}

func TestPrefixLiteralLeavesNeighbourSyntaxAlone(t *testing.T) {
	tokens, _ := LexConfigText("bird.conf", "192.0.2.1 /* c */ + 1; 192.0.2.0/24 /* d */ ; 192.0.2.0/ /* /* n */ 24")

	var texts []string
	for _, token := range tokens[:7] {
		texts = append(texts, token.Text)
	}
	want := []string{"192.0.2.1", "+", "1", ";", "192.0.2.0/24", ";", "192.0.2.0"}
	if !slices.Equal(texts, want) {
		t.Fatalf("tokens = %q, want %q", texts, want)
	}
}
