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

// ChannelChainDraft carries callable names separately so the updater can check declaration order.
type ChannelChainDraft struct {
	Body      string
	Functions []string
}

func channelChainText(direction string, chain ChannelChainDraft) string {
	return direction + " filter {\n" + indentLines(chain.Body, chainBodyIndent) + "\n};"
}

// channelWhereText writes a chain as the where clause it is equivalent to. BIRD reads
// "where X" as "if X then accept; else reject;", so only that shape fits.
func channelWhereText(direction, body string) (string, bool) {
	src := "filter chain {\n" + body + "\n}"
	file, diagnostics := birdcfg.ParseFile("inline chain", src)
	if len(diagnostics) != 0 || len(file.Nodes) != 1 || len(file.Nodes[0].Body) != 2 {
		return "", false
	}
	rule, fallback := file.Nodes[0].Body[0], file.Nodes[0].Body[1]
	if rule.Kind != birdcfg.NodeIf || rule.Expr == nil || len(rule.Body) != 1 || len(rule.Else) != 0 ||
		!isPlainVerdict(rule.Body[0], "accept") || !isPlainVerdict(fallback, "reject") {
		return "", false
	}
	condition := rule.Expr
	if group, ok := condition.(*birdcfg.ExprGroup); ok {
		condition = group.Inner
	}
	span := condition.ExprSpan()
	return direction + " where " + src[span.Start.Offset:span.End.Offset] + ";", true
}

func isPlainVerdict(node *birdcfg.Node, verdict string) bool {
	return node.Kind == birdcfg.NodeStatement && node.Expr == nil && len(node.Head) == 1 && node.Head[0].Text == verdict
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
