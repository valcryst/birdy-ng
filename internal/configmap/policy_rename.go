package configmap

import (
	"strings"

	"github.com/valcryst/birdy-ng/internal/birdcfg"
)

func (u *draftBuilder) renameFilter(ref blockRef, object, old, name string) bool {
	if !u.newNameWritable(object, name) {
		return false
	}
	head := ref.node.Head[1].Span
	edits := []birdcfg.Edit{{Span: head, Text: name}}
	for _, file := range u.index.files {
		tokens, _ := birdcfg.LexConfigText(file.Source.Path, file.Source.Text)
		for i, token := range tokens {
			if token.Span == head || token.Kind != birdcfg.TokenIdentifier || strings.Trim(token.Text, "'") != old {
				continue
			}
			// Only named channel and pipe bindings can be followed without resolving local symbols.
			if i < 2 || i+1 >= len(tokens) || tokens[i-1].Text != "filter" || tokens[i+1].Text != ";" ||
				(tokens[i-2].Text != "import" && tokens[i-2].Text != "export") {
				u.block(object, "name", "the filter name is used outside a supported import or export binding", token.Span)
				return false
			}
			edits = append(edits, birdcfg.Edit{Span: token.Span, Text: name})
		}
	}
	u.edits = append(u.edits, edits...)
	return true
}
