package configmap

import "testing"

func TestSetEntryRefusesCommentInsidePrefixLiteral(t *testing.T) {
	tokens, ok := setEntryTokens("192.0.2.0/ # c\n24")

	if ok {
		t.Fatalf("entry accepted as %d tokens", len(tokens))
	}
}
