package web

import "testing"

func TestFilterPatchKeepsCommentInsidePrefixLiteral(t *testing.T) {
	existing := "if net = 192.0.2.0/ /* c */ 24 then accept;"
	replacement := "if net = 198.51.100.0/24 then accept;"

	text, ok := patchFilterTokens(existing, replacement)

	if ok {
		t.Fatalf("patch accepted and lost the comment: %q", text)
	}
}
