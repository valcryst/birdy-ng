package birdcfg

import (
	"slices"
	"strings"
)

// includeGrammar is the grammar BIRD reads an included file with at this place.
// Other blocks keep the global grammar, which checks no option names.
func (c blockContext) includeGrammar() blockKind {
	switch c.kind {
	case kindFilter, kindOSPFArea:
		return c.kind
	}
	return kindGlobal
}

// One parsed file holds one AST, so it cannot yet serve two grammars unless it
// has no statements to read differently.
func includeGrammarFits(file *File, grammar blockKind) bool {
	return file.grammar == grammar || len(file.Nodes) == 0
}

const includeGrammarMessage = "include error: %q is included in differing grammar contexts, which is not supported yet"

func (n *Node) nestedNodes() []*Node {
	if len(n.Else) == 0 {
		return n.Body
	}
	return slices.Concat(n.Body, n.Else)
}

// SplicedStatements lists the statements BIRD reads at one level, each include
// replaced by the statements of its files.
func SplicedStatements(nodes []*Node) []*Node {
	var spliced []*Node
	for _, node := range nodes {
		if node.Kind != NodeInclude {
			spliced = append(spliced, node)
			continue
		}
		for _, file := range node.Include {
			spliced = append(spliced, SplicedStatements(file.Nodes)...)
		}
	}
	return spliced
}

// BIRD's lexer splices an include wherever a line starts with the directive, even
// inside a statement. Every directive therefore has to be an include node, and
// the reverse, or a candidate would leave BIRD reading a live file.
func (p *configParser) checkIncludeDirectives(src string, nodes []*Node) {
	directives := includeDirectiveSpans(src, p.tokens)
	included := make(map[int]Span)
	collectIncludeSpans(nodes, included)
	for offset, span := range included {
		if _, ok := directives[offset]; !ok {
			p.report(span, `syntax error: BIRD reads an include only at the start of a line, with ";" on the same line`)
		}
	}
	for offset, span := range directives {
		if _, ok := included[offset]; !ok {
			p.report(span, "include error: an include inside a statement or expression is not supported yet")
		}
	}
}

func includeDirectiveSpans(src string, tokens []Token) map[int]Span {
	spans := make(map[int]Span)
	sameLine := func(a, b Token) bool {
		return strings.Trim(src[a.Span.End.Offset:b.Span.Start.Offset], " \t") == ""
	}
	for i := 0; i+2 < len(tokens); i++ {
		word, path, end := tokens[i], tokens[i+1], tokens[i+2]
		if word.Text != "include" || path.Kind != TokenString || !isSymbol(end, ";") {
			continue
		}
		before := strings.TrimRight(src[:word.Span.Start.Offset], " \t")
		if (before == "" || strings.HasSuffix(before, "\n")) && sameLine(word, path) && sameLine(path, end) {
			spans[word.Span.Start.Offset] = word.Span
		}
	}
	return spans
}

func collectIncludeSpans(nodes []*Node, spans map[int]Span) {
	for _, node := range nodes {
		if node.Kind == NodeInclude {
			spans[node.Span.Start.Offset] = node.Span
		}
		collectIncludeSpans(node.nestedNodes(), spans)
	}
}

// BIRD splices the whole file in place, so without braces only its first command
// would belong to the branch.
func (p *configParser) refuseUnbracedInclude(nodes []*Node) {
	for _, node := range nodes {
		if node.Kind == NodeInclude {
			p.report(node.Span, "include error: an include as an unbraced branch is not supported yet; add braces")
		}
	}
}
