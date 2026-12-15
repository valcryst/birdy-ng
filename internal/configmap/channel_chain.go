package configmap

import (
	"strings"

	"github.com/valcryst/birdy-ng/internal/birdcfg"
)

const inlineChainMarkerPrefix = "# birdy-chain: "

// InlineChainComment ties the generated filter to its address family and direction.
func InlineChainComment(family, direction string) string {
	return inlineChainMarkerPrefix + family + " " + direction
}

// InlineChainStated requires the marker on the first nonblank line.
func InlineChainStated(body, family, direction string) bool {
	return firstTextLine(body) == InlineChainComment(family, direction)
}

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
func channelChainProblem(family, direction string, chain ChannelChainDraft) string {
	if !InlineChainStated(chain.Body, family, direction) {
		return reasonChainMarker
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

// Ignore the generated marker, but never discard a comment added by the operator.
func (c *channelEdit) replaceChain(node *birdcfg.Node, statement, marker, field string) bool {
	src := c.block.source()
	if !chainCommentsOnly(src, node.Span, marker) {
		c.peer.builder.block(c.peer.object, field, reasonCommentInSpan, node.Span)
		return false
	}
	if c.reflowInline {
		if c.replaced == nil {
			c.replaced = make(map[*birdcfg.Node]string)
		}
		c.replaced[node] = statement
		return true
	}
	indent := lineIndent(src, node.Span.Start.Offset)
	c.peer.builder.edits = append(c.peer.builder.edits, birdcfg.Edit{Span: node.Span, Text: indentContinuation(statement, indent)})
	return true
}

func chainCommentsOnly(src string, span birdcfg.Span, marker string) bool {
	if span.Start.Offset < 0 || span.End.Offset > len(src) || span.End.Offset < span.Start.Offset {
		return false
	}
	for _, line := range strings.Split(src[span.Start.Offset:span.End.Offset], "\n") {
		line = strings.TrimSpace(line)
		if !strings.Contains(line, "#") && !strings.Contains(line, "/*") {
			continue
		}
		if line != marker {
			return false
		}
	}
	return true
}
