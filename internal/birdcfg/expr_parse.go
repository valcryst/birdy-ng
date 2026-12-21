package birdcfg

import "strings"

// expressionLevels mirrors BIRD's precedence, not C's: && and || share one level,
// so "a || b && c" groups as "(a || b) && c".
var expressionLevels = map[string]int{
	"..": 1,
	"||": 2,
	"&&": 2,
	"=":  3,
	"!=": 3,
	"<":  3,
	"<=": 3,
	">":  3,
	">=": 3,
	"~":  3,
	"!~": 3,
	"|":  4,
	"&":  4,
	"+":  5,
	"-":  5,
	"++": 5,
	"*":  6,
	"/":  6,
	"%":  6,
}

// Comparisons do not chain; every other level does.
func chainsOperators(op string) bool {
	switch op {
	case "=", "!=", "<", "<=", ">", ">=", "~", "!~":
		return false
	}
	return true
}

// parseExpr returns nil only after reporting, so callers resynchronise instead of
// reporting a cascade. minLevel is the lowest operator level still absorbed.
func (p *configParser) parseExpr(minLevel int) Expr {
	return p.parseOperatorTail(p.parseOperand(), minLevel)
}

func (p *configParser) parseOperatorTail(left Expr, minLevel int) Expr {
	blocked := 0
	for left != nil {
		level, ok := expressionLevels[p.peek().Text]
		if !ok || p.peek().Kind != TokenOperator || level < minLevel || level == blocked {
			return left
		}
		op := p.next()
		right := p.parseExpr(level + 1)
		if right == nil {
			return left
		}
		// A level that does not chain blocks only itself: "1 < 2 = true" has to end
		// after the comparison, while "a = b || c = d" still reads both.
		if !chainsOperators(op.Text) {
			blocked = level
		}
		left = &ExprBinary{
			exprBase: exprBase{Span: p.spanBetween(left.ExprSpan(), right.ExprSpan())},
			Op:       op.Text,
			Left:     left,
			Right:    right,
		}
	}
	return left
}

func (p *configParser) parseOperand() Expr {
	if isSymbol(p.peek(), "!") {
		op := p.next()
		operand := p.parseOperand()
		if operand == nil {
			return nil
		}
		return &ExprUnary{
			exprBase: exprBase{Span: p.spanBetween(op.Span, operand.ExprSpan())},
			Op:       op.Text,
			Operand:  operand,
		}
	}
	return p.parsePostfix(p.parsePrimary())
}

func (p *configParser) parsePrimary() Expr {
	t := p.peek()
	if isSymbol(t, "+") || isSymbol(t, "-") {
		if empty := p.parseEmptyCollection(); empty != nil {
			return empty
		}
	}
	switch {
	case isSymbol(t, "("):
		return p.parseGroupOrTuple(false)
	case isSymbol(t, "["):
		return p.parseSet()
	case isSymbol(t, "[="):
		return p.parseBgpmask()
	case isLiteralToken(t.Kind):
		p.next()
		return &ExprLiteral{exprBase: exprBase{Span: t.Span}, Kind: t.Kind, Text: t.Text}
	case t.Kind == TokenIdentifier || t.Kind == TokenKeyword:
		return p.parseName()
	default:
		p.report(t.Span, "syntax error: expected an expression, found "+describeToken(t))
		p.skipBrokenToken()
		return nil
	}
}

func (p *configParser) parseEmptyCollection() Expr {
	start := p.peek()
	width := 1
	if start.Text == "-" {
		for width < 3 && isSymbol(p.peekAt(width), "-") {
			width++
		}
	}
	if p.peekAt(width).Text != "empty" {
		return nil
	}
	for i := 1; i <= width; i++ {
		if !isSymbol(p.peekAt(width+i), start.Text) {
			return nil
		}
	}
	var end Token
	for range 2*width + 1 {
		end = p.next()
	}
	return &ExprLiteral{
		exprBase: exprBase{Span: p.spanBetween(start.Span, end.Span)},
		Kind:     start.Kind,
		Text:     strings.Repeat(start.Text, width) + "empty" + strings.Repeat(start.Text, width),
	}
}

func (p *configParser) parsePostfix(base Expr) Expr {
	for base != nil {
		switch {
		case isSymbol(p.peek(), "."):
			p.next()
			name := p.expectName("after \".\"")
			if name.Kind == TokenEOF {
				return base
			}
			base = &ExprMember{
				exprBase: exprBase{Span: p.spanBetween(base.ExprSpan(), name.Span)},
				Object:   base,
				Name:     name.Text,
			}
		case isSymbol(p.peek(), "("):
			args, closeSpan, ok := p.parseArguments()
			if !ok {
				return base
			}
			base = &ExprCall{
				exprBase: exprBase{Span: p.spanBetween(base.ExprSpan(), closeSpan)},
				Callee:   base,
				Args:     args,
			}
		default:
			return base
		}
	}
	return base
}

func (p *configParser) parseName() Expr {
	t := p.next()
	if t.Text == "unknown" && p.peek().Kind == TokenNumber {
		number := p.next()
		return &ExprCommunityKind{
			exprBase: exprBase{Span: p.spanBetween(t.Span, number.Span)},
			Name:     t.Text,
			Number:   number.Text,
		}
	}
	return &ExprIdent{exprBase: exprBase{Span: t.Span}, Name: t.Text}
}

// A wildcard must occupy an entire tuple item, not an arithmetic operand.
func (p *configParser) parseTupleItem(wildcards bool, index int) Expr {
	t := p.peek()
	if wildcards && isSymbol(t, "*") && (isSymbol(p.peekAt(1), ")") && index > 0 || isSymbol(p.peekAt(1), ",")) {
		p.next()
		return &ExprLiteral{exprBase: exprBase{Span: t.Span}, Kind: t.Kind, Text: t.Text}
	}
	return p.parseExpr(0)
}

func (p *configParser) parseSetItem() Expr {
	if !isSymbol(p.peek(), "(") {
		return p.parseExpr(0)
	}
	return p.parseOperatorTail(p.parseGroupOrTuple(true), 0)
}

// A one-element list is a group, so the author's parentheses survive.
func (p *configParser) parseGroupOrTuple(wildcards bool) Expr {
	open := p.next()
	first := p.parseTupleItem(wildcards, 0)
	if !isSymbol(p.peek(), ",") {
		closeSpan, ok := p.expectSymbol(")", "to close the expression")
		if !ok || first == nil {
			return nil
		}
		return &ExprGroup{exprBase: exprBase{Span: p.spanBetween(open.Span, closeSpan)}, Inner: first}
	}
	items := []Expr{first}
	for isSymbol(p.peek(), ",") {
		p.next()
		items = append(items, p.parseTupleItem(wildcards, len(items)))
	}
	closeSpan, ok := p.expectSymbol(")", "to close the list")
	if !ok {
		return nil
	}
	return &ExprTuple{exprBase: exprBase{Span: p.spanBetween(open.Span, closeSpan)}, Items: items}
}

func (p *configParser) parseSet() Expr {
	open := p.next()
	items, closeSpan, ok := p.parseList("]", "to close the set", p.parseSetItem)
	if !ok {
		return nil
	}
	return &ExprSet{exprBase: exprBase{Span: p.spanBetween(open.Span, closeSpan)}, Items: items}
}

// A path mask [= ... =] holds ASNs, ranges, sets and wildcards. birdy keeps the mask
// opaque instead of modelling its grammar, so the elements never reach the
// expression parser and "*" or the "+" loop marker stay mask text.
func (p *configParser) parseBgpmask() Expr {
	open := p.next()
	tokens := []Token{open}
	depth := 0
	for {
		t := p.peek()
		switch {
		case t.Kind == TokenEOF:
			p.report(open.Span, `syntax error: unclosed bgpmask: expected "=]", found `+describeToken(t))
			return nil
		case depth == 0 && isSymbol(t, "=]"):
			tokens = append(tokens, p.next())
			// No literal token carries a mask, so Kind names the token that opens it.
			return &ExprLiteral{
				exprBase: exprBase{Span: p.spanBetween(open.Span, t.Span)},
				Kind:     open.Kind,
				Text:     tokenRangeText(tokens),
			}
		case isSymbol(t, "["), isSymbol(t, "("):
			depth++
		case isSymbol(t, "]"), isSymbol(t, ")"):
			if depth > 0 {
				depth--
			}
		}
		tokens = append(tokens, p.next())
	}
}

// Leading trivia holds every byte between two tokens, so a token range reproduces
// the source text byte for byte.
func tokenRangeText(tokens []Token) string {
	var text strings.Builder
	for i, token := range tokens {
		if i > 0 {
			for _, trivia := range token.Leading {
				text.WriteString(trivia.Text)
			}
		}
		text.WriteString(token.Text)
	}
	return text.String()
}

// The opening parenthesis must be the token at the cursor.
func (p *configParser) parseArguments() ([]Expr, Span, bool) {
	p.next()
	return p.parseList(")", "to close the argument list", p.parseValue)
}

// A missing closing token is reported and the items read so far come back with false.
func (p *configParser) parseList(closing, expectation string, parseItem func() Expr) ([]Expr, Span, bool) {
	var items []Expr
	for !isSymbol(p.peek(), closing) {
		item := parseItem()
		if item == nil {
			return items, p.peek().Span, false
		}
		items = append(items, item)
		if !isSymbol(p.peek(), ",") {
			break
		}
		p.next()
	}
	closeSpan, ok := p.expectSymbol(closing, expectation)
	return items, closeSpan, ok
}

func (p *configParser) parseValue() Expr {
	return p.parseExpr(0)
}

func isLiteralToken(kind TokenKind) bool {
	switch kind {
	case TokenString, TokenBytestring, TokenNumber, TokenIPv4, TokenIPv6, TokenPrefix, TokenPrefixRange:
		return true
	}
	return false
}

// A terminator stays, because the caller still has to see it.
func (p *configParser) skipBrokenToken() {
	t := p.peek()
	if t.Kind == TokenEOF || isSymbol(t, ";") || isSymbol(t, "}") || isSymbol(t, "{") {
		return
	}
	p.next()
}

func (p *configParser) spanBetween(from, to Span) Span {
	return Span{File: p.path, Start: from.Start, End: to.End}
}
