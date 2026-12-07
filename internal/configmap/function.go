package configmap

import (
	"strings"

	"github.com/valcryst/birdy-ng/internal/birdcfg"
)

// FunctionBlockText renders a named function the way a create writes it, which is
// also the block the form previews. The signature is written as the operator gave
// it; a parameter list follows the name directly, the way BIRD configs spell it.
func FunctionBlockText(name, signature, body string) string {
	head := "function " + name
	if signature != "" && !strings.HasPrefix(signature, "(") {
		head += " "
	}
	head += signature + " {"
	if body == "" {
		return head + "\n}"
	}
	return head + "\n" + body + "\n}"
}

func (p *Projection) projectFunction(src string, node *birdcfg.Node) {
	words := statementWords(node)
	open, closeAt, ok := blockBodyOffsets(src, node)
	if len(words) < 2 || !ok {
		p.Unsupported = append(p.Unsupported, unsupportedWhole(src, node, reasonNotModeled))
		return
	}
	nameEnd := node.Head[1].Span.End.Offset
	p.Functions = append(p.Functions, Function{
		Name:      words[1],
		Span:      node.Span,
		Signature: strings.TrimSpace(src[nameEnd:open]),
		Text:      TrimFilterBody(src[open+1 : closeAt]),
		Body:      unsupportedConstruct(src, node, UnsupportedBlock, reasonFilterCode),
	})
}
