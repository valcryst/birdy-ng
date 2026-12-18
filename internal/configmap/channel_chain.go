package configmap

import (
	"strings"

	"github.com/valcryst/birdy-ng/internal/birdcfg"
)

// InlineChainBody keeps the text needed to compare a filter with its regenerated form.
func InlineChainBody(src string, node *birdcfg.Node) (string, bool) {
	if !node.Braced {
		return "", false
	}
	open, closeAt, ok := blockBodyOffsets(src, node)
	if !ok {
		return "", false
	}
	return TrimFilterBody(src[open+1 : closeAt]), true
}

func firstTextLine(body string) string {
	for _, line := range strings.Split(body, "\n") {
		if line = strings.TrimSpace(line); line != "" {
			return line
		}
	}
	return ""
}

// ChannelChainDraft carries callable names separately so the updater can check declaration order.
type ChannelChainDraft struct {
	Body      string
	Functions []string
}

func channelChainText(direction string, chain ChannelChainDraft) string {
	return direction + " filter {\n" + indentLines(chain.Body, chainBodyIndent) + "\n};"
}

// chainBodyIndent is the indentation of the statements inside a filter body, one level
// below the option that opens it.
const chainBodyIndent = "  "

// Check delimiters without rejecting BIRD expressions the structural parser does not understand.
func channelChainProblem(direction string, chain ChannelChainDraft) string {
	if strings.TrimSpace(chain.Body) == "" {
		return reasonFilterBodyMissing
	}
	tokens, diagnostics := birdcfg.LexConfigText("draft inline chain", channelChainText(direction, chain))
	tokens = withoutTrailing(tokens, func(token birdcfg.Token) bool { return token.Kind == birdcfg.TokenEOF })
	if len(diagnostics) != 0 || len(tokens) < 4 || tokens[0].Text != direction || tokens[1].Text != "filter" {
		return reasonChainBodySyntax
	}
	if tokens[len(tokens)-1].Text != ";" || tokens[len(tokens)-2].Text != "}" {
		return reasonChainBodyEscape
	}
	depth := 0
	for at, token := range tokens {
		switch token.Text {
		case "{":
			depth++
		case "}":
			depth--
			if depth < 0 || (depth == 0 && at != len(tokens)-2) {
				return reasonChainBodyEscape
			}
		}
	}
	if depth != 0 {
		return reasonChainBodySyntax
	}
	return ""
}
