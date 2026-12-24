package birdcfg

import (
	"slices"
	"strings"
)

const includeCommentMessage = "include error: a line comment left open at the end of an included file would swallow the following text; end that file with a newline"

// ContainsInclude reports whether an include directive stands anywhere in nodes,
// as opposed to the word "include" used as a name.
func ContainsInclude(nodes []*Node) bool {
	return slices.ContainsFunc(nodes, func(node *Node) bool {
		return node.Kind == NodeInclude || ContainsInclude(node.nestedNodes())
	})
}

// joinIncludeBoundary prepares the output for text BIRD reads from another buffer.
// BIRD keeps its comment state across that switch, and a swallowed "/*" would turn
// lines this parser takes for a comment into live commands and includes, so that
// case is refused. No newline is added: it would end the comment and could move an
// "include" to a line start, where BIRD reads it as a directive.
func (e *candidateExpander) joinIncludeBoundary(at Span, next string) {
	line, _, _ := strings.Cut(next, "\n")
	line = strings.TrimLeft(line, " \t")
	if e.openComment && line != "" && line[0] != '#' {
		e.report(at, includeCommentMessage)
	}
	out := e.out.String()
	if out != "" && next != "" && !isSpaceByte(out[len(out)-1]) && !isSpaceByte(next[0]) {
		e.out.WriteByte(' ')
	}
}

// noteFileEnd records whether BIRD leaves file inside a line comment.
func (e *candidateExpander) noteFileEnd(file *File) {
	end, endsWithInclude := 0, false
	if count := len(file.Nodes); count > 0 {
		last := file.Nodes[count-1]
		end, endsWithInclude = last.Span.End.Offset, last.Kind == NodeInclude
	}
	tail := file.Source.Text[end:]
	tokens, _ := LexConfigText(file.Source.Path, tail)
	trivia := tokens[len(tokens)-1].Leading
	open := len(trivia) > 0 && trivia[len(trivia)-1].Kind == TriviaLineComment
	inherits := (len(file.Nodes) == 0 || endsWithInclude) && !strings.Contains(tail, "\n")
	e.openComment = open || inherits && e.openComment
}
