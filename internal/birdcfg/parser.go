package birdcfg

import (
	"cmp"
	"slices"
	"strconv"
)

// ParseFile never returns nil: a broken file still yields the statements the parser
// could read, so one run shows the whole damage instead of only the first error.
func ParseFile(path, src string) (*File, []Diagnostic) {
	return parseGrammarFile(path, src, kindGlobal)
}

func parseGrammarFile(path, src string, grammar blockKind) (*File, []Diagnostic) {
	tokens, diags := LexConfigText(path, src)
	p := &configParser{path: path, tokens: tokens}
	nodes := p.parseStatementList(listToFileEnd, blockContext{kind: grammar})
	p.checkIncludeDirectives(src, nodes)
	diags = append(diags, p.diagnostics...)
	slices.SortStableFunc(diags, func(a, b Diagnostic) int {
		return cmp.Compare(a.Span.Start.Offset, b.Span.Start.Offset)
	})
	return &File{Source: &SourceFile{Path: path, Text: src}, Nodes: nodes, grammar: grammar}, diags
}

// tokens always ends with an EOF token and the parser never steps past it, so peek
// and next need no bounds check.
type configParser struct {
	path        string
	tokens      []Token
	index       int
	diagnostics []Diagnostic
}

type listEnd uint8

const (
	listToBlockEnd listEnd = iota + 1

	listToFileEnd

	// BIRD 2 allowed an arm to hold several commands without braces, so the arm's
	// end is its label, not a brace.
	listToCaseLabel
)

func (p *configParser) peek() Token { return p.tokens[p.index] }

// Past the end it keeps answering with the EOF token, so callers never index out
// of the stream.
func (p *configParser) peekAt(n int) Token {
	if p.index+n >= len(p.tokens) {
		return p.tokens[len(p.tokens)-1]
	}
	return p.tokens[p.index+n]
}

func (p *configParser) next() Token {
	t := p.tokens[p.index]
	if t.Kind != TokenEOF {
		p.index++
	}
	return t
}

func (p *configParser) lastEnd() Position {
	if p.index == 0 {
		return Position{}
	}
	return p.tokens[p.index-1].Span.End
}

func (p *configParser) report(span Span, message string) {
	p.diagnostics = append(p.diagnostics, Diagnostic{Span: span, Message: message})
}

// Leading holds the bytes before the first token, which Head cannot when the
// statement turns out to be an expression.
func (p *configParser) newNode(kind NodeKind, first Token) *Node {
	return &Node{Kind: kind, Span: Span{File: p.path, Start: first.Span.Start}, Leading: first.Leading}
}

func (p *configParser) finishNode(node *Node) *Node {
	node.Span.End = p.lastEnd()
	return node
}

func (p *configParser) parseStatementList(end listEnd, ctx blockContext) []*Node {
	var nodes []*Node
	for {
		t := p.peek()
		switch {
		case t.Kind == TokenEOF:
			return nodes
		case end == listToCaseLabel && p.atCaseArmLabel():
			return nodes
		case t.Kind == TokenInvalid:
			p.next() // the lexer already reported this byte
		case isSymbol(t, "}"):
			if end != listToFileEnd {
				return nodes
			}
			p.report(t.Span, `syntax error: unexpected "}"`)
			p.next()
		case isSymbol(t, ";"):
			// BIRD reads a stray ';' between top-level entries as an empty
			// entry; inside a block a command needs its own statement.
			if end != listToFileEnd {
				p.report(t.Span, `syntax error: unexpected ";"`)
			}
			p.next()
		default:
			if node := p.parseStatement(ctx); node != nil {
				nodes = append(nodes, node)
			}
		}
	}
}

// Filter bodies hold commands, so they may carry expressions; every other block
// holds option statements.
func (p *configParser) parseStatement(ctx blockContext) *Node {
	if ctx.kind == kindFilter {
		return p.parseFilterCommand()
	}
	return p.parseWordStatement(ctx)
}

// BIRD binds an `else` to the enclosing `if` even when the then-branch is a simple
// statement closed by ';', so an if chain stays one statement here as well.
func (p *configParser) parseWordStatement(ctx blockContext) *Node {
	node := p.newNode(NodeStatement, p.peek())
	head := make([]Token, 0, 8)
	var body []*Node
	sawBlock := false
	for {
		t := p.peek()
		switch {
		case t.Kind == TokenInvalid:
			p.next()
			continue
		case t.Text == "where" && opensWhereClause(ctx, head):
			if clause, ok := p.parseWhereClause(); ok {
				node.Expr = clause.expr
				head = append(head, clause.tokens...)
				return p.finishStatement(node, head, nil, false, ctx)
			}
			head = append(head, p.next())
			sawBlock = false
			continue
		case isSymbol(t, "{"):
			p.next()
			nodes, closed := p.parseBlock(t.Span, childContext(ctx, head))
			body = nodes
			sawBlock = true
			if !closed {
				return p.finishStatement(node, head, body, sawBlock, ctx)
			}
			if next := p.peek(); isSymbol(next, ";") {
				p.next()
			}
		case isSymbol(t, ";") && p.separatesDeclarationHead(head, sawBlock):
			head = append(head, p.next())
			continue
		case isSymbol(t, ";"):
			p.next()
		case t.Kind == TokenEOF || isSymbol(t, "}"):
			p.reportMissingTerminator(head, sawBlock, ctx, t)
			return p.finishStatement(node, head, body, sawBlock, ctx)
		default:
			head = append(head, p.next())
			sawBlock = false
			continue
		}
		if !p.continuesIfChain(head) {
			return p.finishStatement(node, head, body, sawBlock, ctx)
		}
	}
}

// BIRD separates function parameters, and the local variables of functions and
// filters, with ';' in front of the opening brace.
func (p *configParser) separatesDeclarationHead(head []Token, sawBlock bool) bool {
	if sawBlock || len(head) == 0 {
		return false
	}
	return head[0].Text == "function" ||
		head[0].Text == "filter" && len(head) >= 4 && isLocalDeclaration(lastDeclaration(head[2:])) && p.localsReachBody()
}

func lastDeclaration(tokens []Token) []Token {
	for i := len(tokens) - 1; i >= 0; i-- {
		if isSymbol(tokens[i], ";") {
			return tokens[i+1:]
		}
	}
	return tokens
}

// Without a body behind the declarations, joining them would silently swallow the
// statements that follow a broken filter.
func (p *configParser) localsReachBody() bool {
	var declaration []Token
	for i := 1; ; i++ {
		t := p.peekAt(i)
		switch {
		case t.Kind == TokenIdentifier || t.Kind == TokenKeyword:
			declaration = append(declaration, t)
		case isSymbol(t, ";") && isLocalDeclaration(declaration):
			declaration = declaration[:0]
		default:
			return len(declaration) == 0 && isSymbol(t, "{")
		}
	}
}

// Checking the type keeps a following "filter NAME TYPE NAME;" from passing as one
// more local. Which types may form a set is left to bird -p.
func isLocalDeclaration(words []Token) bool {
	if len(words) < 2 {
		return false
	}
	// BIRD lets a local reuse a keyword as its name.
	if name := words[len(words)-1].Kind; name != TokenIdentifier && name != TokenKeyword {
		return false
	}
	typeWords := words[:len(words)-1]
	switch typeWords[0].Text {
	case "int", "bool", "ip", "rd", "mac", "prefix", "pair", "quad", "ec", "lc", "string",
		"bytestring", "bgpmask", "bgppath", "clist", "eclist", "lclist", "route":
		typeWords = typeWords[1:]
	case "enum":
		if len(typeWords) < 2 {
			return false
		}
		typeWords = typeWords[2:]
	default:
		return false
	}
	return !slices.ContainsFunc(typeWords, func(t Token) bool { return t.Text != "set" })
}

// "filter NAME;" stays unreported: it is a protocol mrt option, and an include
// fragment of such a protocol is read with the global grammar.
func (p *configParser) checkFilterHasBody(node *Node, ctx blockContext) {
	if ctx.kind == kindGlobal && node.Kind == NodeFilter && !node.Braced &&
		len(node.Head) > 2 && isLocalDeclaration(node.Head[2:]) {
		p.report(node.Span, "syntax error: filter declaration has no body")
	}
}

func (p *configParser) finishStatement(node *Node, head []Token, body []*Node, sawBlock bool, ctx blockContext) *Node {
	if len(head) == 0 && !sawBlock {
		return nil
	}
	node.Body = body
	node.Braced = sawBlock
	shape := NodeStatement
	if sawBlock {
		shape = NodeBlock
	}
	node.Kind = classifyNodeKind(shape, head)
	node.Head = head
	p.finishNode(node)
	if len(head) == 0 {
		return node
	}
	if node.Kind == NodeInclude {
		node.grammar = ctx.includeGrammar()
	}
	p.splitOptionKey(node, ctx)
	p.checkIncludeShape(node)
	p.checkFilterHasBody(node, ctx)
	p.parseDefineValue(node, ctx)
	return node
}

// The opening brace is already consumed.
func (p *configParser) parseBlock(open Span, ctx blockContext) (nodes []*Node, closed bool) {
	if ctx.kind == kindCommaList {
		return p.parseCommaListBlock(open)
	}
	nodes = p.parseStatementList(listToBlockEnd, ctx)
	symbol := p.peek()
	if !isSymbol(symbol, "}") {
		p.report(open, `syntax error: unclosed block: expected "}", found `+describeToken(symbol))
		return nodes, false
	}
	p.next()
	return nodes, true
}

// A cli block is the one place where BIRD 2 accepted the last command without its ';'.
func (p *configParser) reportMissingTerminator(head []Token, sawBlock bool, ctx blockContext, at Token) {
	if len(head) == 0 || sawBlock || ctx.kind == kindCLI {
		return
	}
	p.report(at.Span, `syntax error: expected ";", found `+describeToken(at))
}

// Only an if continues across a terminator: the `else:` of a case arm starts a
// statement of its own.
func (p *configParser) continuesIfChain(head []Token) bool {
	if len(head) == 0 || head[0].Text != "if" {
		return false
	}
	return p.peek().Text == "else"
}

// Those items are separated by commas and have no terminator, so they cannot be
// statements; they become one child statement that keeps their tokens.
func (p *configParser) parseCommaListBlock(open Span) ([]*Node, bool) {
	var items []Token
	for {
		t := p.peek()
		switch {
		case t.Kind == TokenInvalid:
			p.next()
		case isSymbol(t, "}"):
			p.next()
			return p.mergeListItems(items), true
		case t.Kind == TokenEOF:
			p.report(open, `syntax error: unclosed block: expected "}", found `+describeToken(t))
			return p.mergeListItems(items), false
		default:
			items = append(items, p.next())
		}
	}
}

func (p *configParser) mergeListItems(items []Token) []*Node {
	if len(items) == 0 {
		return nil
	}
	node := &Node{
		Kind:    NodeStatement,
		Head:    items,
		Span:    Span{File: p.path, Start: items[0].Span.Start, End: items[len(items)-1].Span.End},
		Leading: items[0].Leading,
	}
	return []*Node{node}
}

func classifyNodeKind(base NodeKind, head []Token) NodeKind {
	switch firstTokenText(head) {
	case "protocol":
		return NodeProtocol
	case "template":
		return NodeTemplate
	case "filter":
		return NodeFilter
	case "function":
		return NodeFunction
	case "cli":
		return NodeCLI
	case "log":
		return NodeLog
	}
	return declarationKind(base, head)
}

func declarationKind(base NodeKind, head []Token) NodeKind {
	switch firstTokenText(head) {
	case "define":
		return NodeDefine
	case "table":
		return NodeTable
	case "router":
		if secondTokenIs(head, "id") {
			return NodeRouterID
		}
	case "include":
		if len(head) == 2 && head[1].Kind == TokenString {
			return NodeInclude
		}
	case "ipv4", "ipv6", "roa4", "roa6", "aspa", "mpls":
		if secondTokenIs(head, "table") || secondTokenIs(head, "sadr") && len(head) > 2 && head[2].Text == "table" {
			return NodeTable
		}
	}
	return base
}

func secondTokenIs(head []Token, word string) bool {
	return len(head) > 1 && head[1].Text == word
}

// A typo in an include path must not become an unknown top-level statement.
func (p *configParser) checkIncludeShape(node *Node) {
	if firstTokenText(node.Head) != "include" || node.Kind == NodeInclude {
		return
	}
	p.report(node.Span, "syntax error: include expects a quoted path")
}

func (p *configParser) expectSymbol(symbol, expectation string) (Span, bool) {
	t := p.peek()
	if isSymbol(t, symbol) {
		return p.next().Span, true
	}
	p.report(t.Span, `syntax error: expected "`+symbol+`" `+expectation+`, found `+describeToken(t))
	return t.Span, false
}

func (p *configParser) expectName(expectation string) Token {
	t := p.peek()
	if t.Kind == TokenIdentifier || t.Kind == TokenKeyword {
		return p.next()
	}
	p.report(t.Span, "syntax error: expected a name "+expectation+", found "+describeToken(t))
	return Token{Kind: TokenEOF, Span: t.Span}
}

func (p *configParser) acceptSymbol(symbol string) bool {
	if !isSymbol(p.peek(), symbol) {
		return false
	}
	p.next()
	return true
}

// Keywords, identifiers and operators all count, because BIRD reserves few words and
// reads the rest by position.
func (p *configParser) acceptWord(word string) bool {
	if p.peek().Text != word {
		return false
	}
	p.next()
	return true
}

// It stops before '}' so the enclosing block still sees its brace.
func (p *configParser) skipToCommandEnd() {
	for {
		t := p.peek()
		switch {
		case t.Kind == TokenEOF, isSymbol(t, "}"):
			return
		case isSymbol(t, ";"):
			p.next()
			return
		default:
			p.next()
		}
	}
}

// The wording follows BIRD's own error messages, which is what a config author compares against.
func describeToken(t Token) string {
	if t.Kind == TokenEOF {
		return "end of file"
	}
	return strconv.Quote(t.Text)
}

func isSymbol(t Token, symbol string) bool {
	return (t.Kind == TokenPunctuation || t.Kind == TokenOperator) && t.Text == symbol
}

func firstTokenText(head []Token) string {
	if len(head) == 0 {
		return ""
	}
	return head[0].Text
}
