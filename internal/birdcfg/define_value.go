package birdcfg

import (
	"slices"
	"sort"
	"strings"
)

const missingOperandError = "syntax error: expected an expression, found "

// parseDefineValue reads the value of "define NAME = term;". The expression
// grammar does not cover every BIRD term, so only a missing operand is reported;
// any other mismatch leaves Expr nil rather than rejecting a valid config.
func (p *configParser) parseDefineValue(node *Node, ctx blockContext) {
	if node.Kind != NodeDefine || node.Braced || ctx.kind != kindGlobal || !p.readableDefine(node) {
		return
	}
	head, terminator := node.Head, p.tokens[p.index-1]
	if len(head) < 3 || head[1].Kind != TokenIdentifier && head[1].Kind != TokenKeyword || !isSymbol(head[2], "=") {
		p.report(node.Span, `syntax error: expected "define NAME = value;"`)
		return
	}
	end := Token{Kind: TokenEOF, Span: terminator.Span}
	value := &configParser{path: p.path, tokens: append(slices.Clone(head[3:]), terminator, end)}
	expr := value.parseExpr(0)
	if len(value.diagnostics) == 0 {
		if isSymbol(value.peek(), ";") {
			node.Expr = expr
		}
		return
	}
	// A missing name after "." stays unreported: the lexer splits "192.0.2.1:5" there.
	if first := value.diagnostics[0]; strings.HasPrefix(first.Message, missingOperandError) {
		p.diagnostics = append(p.diagnostics, first)
	}
}

// Without its ";", with a lexer-rejected byte or with a spliced include the
// statement is already reported, and its tokens are not the author's value.
func (p *configParser) readableDefine(node *Node) bool {
	first := sort.Search(p.index, func(i int) bool { return p.tokens[i].Span.Start.Offset >= node.Span.Start.Offset })
	return isSymbol(p.tokens[p.index-1], ";") && !slices.ContainsFunc(p.tokens[first:p.index], func(t Token) bool {
		return t.Kind == TokenInvalid || t.Text == "include"
	})
}
