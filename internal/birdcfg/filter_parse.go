package birdcfg

func (p *configParser) parseFilterCommand() *Node {
	switch p.peek().Text {
	case "if":
		return p.parseFilterIf()
	case "case":
		return p.parseFilterCase()
	case "return":
		return p.parseFilterReturn()
	case "for":
		return p.parseFilterFor()
	case "accept", "reject":
		return p.parseFilterOutput()
	case "else":
		// An else from an included file or behind one would otherwise read as a declaration.
		p.report(p.peek().Span, `syntax error: "else" without an "if" in the same file`)
		return p.parseWordStatement(blockContext{kind: kindFilter})
	case "error", "print", "printn":
		return p.parseWordStatement(blockContext{kind: kindFilter})
	case "include":
		// BIRD reserves no such word: without a path it is an ordinary name.
		if p.peekAt(1).Kind == TokenString {
			return p.parseWordStatement(blockContext{kind: kindFilter})
		}
	}
	if isSymbol(p.peek(), "{") {
		return p.parseBracedCommand()
	}
	if p.filterDeclarationWords() > 1 {
		return p.parseFilterDeclaration()
	}
	return p.parseExpressionCommand()
}

func (p *configParser) parseExpressionCommand() *Node {
	node := p.newNode(NodeStatement, p.peek())
	if p.atAssignment() {
		node.Expr = p.parseAssignment()
	} else {
		node.Expr = p.parseExpr(0)
	}
	if node.Expr == nil {
		p.skipToCommandEnd()
		return p.finishNode(node)
	}
	return p.endCommand(node)
}

// BIRD assigns only to a bare name; "x.len = 1;" stays an ordinary expression.
func (p *configParser) atAssignment() bool {
	kind := p.peek().Kind
	return (kind == TokenIdentifier || kind == TokenKeyword) && isSymbol(p.peekAt(1), "=")
}

func (p *configParser) parseAssignment() Expr {
	name := p.next()
	p.next()
	value := p.parseExpr(0)
	if value == nil {
		return nil
	}
	return &ExprAssign{
		exprBase: exprBase{Span: p.spanBetween(name.Span, value.ExprSpan())},
		Target:   &ExprIdent{exprBase: exprBase{Span: name.Span}, Name: name.Text},
		Value:    value,
	}
}

func (p *configParser) filterDeclarationWords() int {
	for i := 0; ; i++ {
		t := p.peekAt(i)
		if t.Kind != TokenIdentifier && t.Kind != TokenKeyword {
			return i
		}
	}
}

func (p *configParser) parseFilterDeclaration() *Node {
	node := p.newNode(NodeStatement, p.peek())
	for range p.filterDeclarationWords() {
		node.Head = append(node.Head, p.next())
	}
	if p.acceptSymbol("=") {
		node.Expr = p.parseExpr(0)
	}
	return p.endCommand(node)
}

func (p *configParser) parseFilterFor() *Node {
	keyword := p.next()
	node := p.newNode(NodeFor, keyword)
	node.Head = []Token{keyword}
	for p.peek().Text != "in" && (p.peek().Kind == TokenIdentifier || p.peek().Kind == TokenKeyword) {
		node.Head = append(node.Head, p.next())
	}
	if len(node.Head) < 2 || !p.acceptWord("in") {
		p.report(p.peek().Span, `syntax error: expected an iterator followed by "in"`)
		p.skipToCommandEnd()
		return p.finishNode(node)
	}
	node.Expr = p.parseExpr(0)
	if !p.acceptWord("do") {
		p.report(p.peek().Span, `syntax error: expected "do", found `+describeToken(p.peek()))
		p.skipToCommandEnd()
		return p.finishNode(node)
	}
	node.Body, node.Braced = p.parseBranch()
	return p.finishNode(node)
}

func (p *configParser) parseBracedCommand() *Node {
	open := p.next()
	node := p.newNode(NodeBlock, open)
	node.Braced = true
	node.Body, _ = p.parseBlock(open.Span, blockContext{kind: kindFilter})
	return p.finishNode(node)
}

func (p *configParser) parseFilterOutput() *Node {
	keyword := p.next()
	node := p.newNode(NodeStatement, keyword)
	node.Head = []Token{keyword}
	if !atCommandEnd(p.peek()) {
		node.Expr = p.parseExpr(0)
		if node.Expr != nil && p.acceptSymbol(",") {
			items := []Expr{node.Expr}
			for {
				if arg := p.parseExpr(0); arg != nil {
					items = append(items, arg)
				}
				if !p.acceptSymbol(",") {
					break
				}
			}
			node.Expr = &ExprTuple{exprBase: exprBase{Span: p.spanBetween(items[0].ExprSpan(), items[len(items)-1].ExprSpan())}, Items: items}
		}
	}
	return p.endCommand(node)
}

func (p *configParser) parseFilterReturn() *Node {
	keyword := p.next()
	node := p.newNode(NodeReturn, keyword)
	node.Head = []Token{keyword}
	if !atCommandEnd(p.peek()) {
		node.Expr = p.parseExpr(0)
	}
	return p.endCommand(node)
}

// The branches are parsed by recursion, which binds an `else` to the nearest open
// `if`, the way BIRD reads it.
func (p *configParser) parseFilterIf() *Node {
	keyword := p.next()
	node := p.newNode(NodeIf, keyword)
	node.Head = []Token{keyword}
	node.Expr = p.parseExpr(0)
	if !p.acceptWord("then") {
		p.report(p.peek().Span, `syntax error: expected "then", found `+describeToken(p.peek()))
		p.skipToCommandEnd()
		return p.finishNode(node)
	}
	node.Body, node.Braced = p.parseBranch()
	if p.peek().Text == "else" && !isSymbol(p.peekAt(1), ":") {
		p.next()
		node.Else, node.ElseBraced = p.parseBranch()
	}
	return p.finishNode(node)
}

func (p *configParser) parseBranch() ([]*Node, bool) {
	if isSymbol(p.peek(), "{") {
		open := p.next()
		nodes, _ := p.parseBlock(open.Span, blockContext{kind: kindFilter})
		return nodes, true
	}
	if atCommandEnd(p.peek()) {
		p.report(p.peek().Span, `syntax error: expected a command, found `+describeToken(p.peek()))
		return nil, false
	}
	nodes := []*Node{p.parseFilterCommand()}
	p.refuseUnbracedInclude(nodes)
	return nodes, false
}

func (p *configParser) parseFilterCase() *Node {
	keyword := p.next()
	node := p.newNode(NodeCase, keyword)
	node.Head = []Token{keyword}
	node.Braced = true
	node.Expr = p.parseExpr(0)
	if _, ok := p.expectSymbol("{", "after a case expression"); !ok {
		p.skipToCommandEnd()
		return p.finishNode(node)
	}
	node.Body = p.parseCaseArms()
	return p.finishNode(node)
}

func (p *configParser) parseCaseArms() []*Node {
	var arms []*Node
	for {
		t := p.peek()
		switch {
		case isSymbol(t, "}"):
			p.next()
			return arms
		case t.Kind == TokenEOF:
			p.report(t.Span, `syntax error: unclosed block: expected "}", found end of file`)
			return arms
		case isSymbol(t, ";"):
			p.report(t.Span, `syntax error: unexpected ";"`)
			p.next()
		case p.atCaseArmLabel():
			arms = append(arms, p.parseCaseArm())
		default:
			p.report(t.Span, `syntax error: expected a case label, found `+describeToken(t))
			p.skipToCommandEnd()
		}
	}
}

func (p *configParser) parseCaseArm() *Node {
	first := p.peek()
	arm := p.newNode(NodeCaseArm, first)
	labelStart := p.index
	if first.Text == "else" {
		p.next()
	} else {
		arm.Expr = p.parseSetItem()
		for p.acceptSymbol(",") {
			p.parseSetItem()
		}
	}
	if _, ok := p.expectSymbol(":", "after a case label"); !ok {
		p.skipToCommandEnd()
		return p.finishNode(arm)
	}
	arm.Head = append([]Token(nil), p.tokens[labelStart:p.index]...)
	arm.Body, arm.Braced = p.parseCaseArmBody()
	return p.finishNode(arm)
}

// BIRD 3 needs braces as soon as an arm holds several commands; BIRD 2 read them
// until the next label, so an unbraced arm ends at the label or at the closing brace.
func (p *configParser) parseCaseArmBody() ([]*Node, bool) {
	if isSymbol(p.peek(), "{") {
		open := p.next()
		nodes, _ := p.parseBlock(open.Span, blockContext{kind: kindFilter})
		return nodes, true
	}
	nodes := p.parseStatementList(listToCaseLabel, blockContext{kind: kindFilter})
	p.refuseUnbracedInclude(nodes)
	return nodes, false
}

// A filter command has no colon of its own outside a nested block, whose ';', '{'
// or '}' ends the scan first.
func (p *configParser) atCaseArmLabel() bool {
	if p.peek().Text == "else" {
		return isSymbol(p.peekAt(1), ":")
	}
	depth := 0
	for i := 0; ; i++ {
		t := p.peekAt(i)
		switch {
		case t.Kind == TokenEOF:
			return false
		case isSymbol(t, "(") || isSymbol(t, "["):
			depth++
		case isSymbol(t, ")") || isSymbol(t, "]"):
			depth--
		case depth > 0:
		case isSymbol(t, ":"):
			return true
		case isSymbol(t, ";") || isSymbol(t, "{") || isSymbol(t, "}"):
			return false
		}
	}
}

// A missing ';' is reported once and the parser skips to the next command, so one
// broken command does not swallow the rest of the body.
func (p *configParser) endCommand(node *Node) *Node {
	if !p.acceptSymbol(";") {
		p.report(p.peek().Span, `syntax error: expected ";", found `+describeToken(p.peek()))
		p.skipToCommandEnd()
	}
	return p.finishNode(node)
}

func atCommandEnd(t Token) bool {
	return t.Kind == TokenEOF || isSymbol(t, ";") || isSymbol(t, "}")
}

func opensWhereClause(ctx blockContext, head []Token) bool {
	inPipe := ctx.kind == kindProtocol && ctx.proto == protocolPipe
	if ctx.kind != kindChannel && !inPipe || len(head) == 0 {
		return false
	}
	switch head[0].Text {
	case "import":
		return len(head) == 1 || inPipe && len(head) >= 3 && head[1].Text == "in"
	case "export":
		return len(head) == 1 || len(head) >= 3 && head[1].Text == "in"
	}
	return false
}

type whereClause struct {
	tokens []Token
	expr   Expr
}

// An expression outside our grammar must not make an otherwise valid config unreadable.
func (p *configParser) parseWhereClause() (whereClause, bool) {
	start, reported := p.index, len(p.diagnostics)
	p.next()
	expr := p.parseExpr(0)
	if expr != nil && len(p.diagnostics) == reported && isSymbol(p.peek(), ";") {
		clause := whereClause{tokens: append([]Token(nil), p.tokens[start:p.index]...), expr: expr}
		p.next()
		return clause, true
	}
	p.index, p.diagnostics = start, p.diagnostics[:reported]
	return whereClause{}, false
}
