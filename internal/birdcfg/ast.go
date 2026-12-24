// Package birdcfg preserves BIRD source bytes so targeted edits do not rewrite adjacent configuration.
package birdcfg

type NodeKind uint8

const (
	NodeStatement NodeKind = iota + 1
	NodeBlock
	NodeProtocol
	NodeTemplate
	NodeFilter
	NodeFunction
	NodeCLI
	NodeLog
	NodeTable
	NodeDefine
	NodeRouterID
	NodeInclude
	NodeIf
	NodeCase
	NodeCaseArm
	NodeReturn
	NodeFor
)

// Node spans exclude leading trivia but include the terminator, so a replacement can leave adjacent comments untouched.
// Braced preserves the BIRD 2 spelling of case arms that need braces when migrated to BIRD 3.
// Expr of a define stays nil for a value outside the expression grammar; Head always keeps the whole statement.
type Node struct {
	Kind       NodeKind
	Head       []Token
	Values     []Token
	Expr       Expr
	Body       []*Node
	Else       []*Node
	Span       Span
	Leading    []Trivia
	Braced     bool
	ElseBraced bool
	Include    []*File // glob order; populated only on NodeInclude
	grammar    blockKind
}

type SourceFile struct {
	Path string
	Text string
}

type File struct {
	Source  *SourceFile
	Nodes   []*Node
	grammar blockKind
}

// ParsedConfig lists each file once, entry-first, then depth-first at its first include site.
// Root is nil if the entry could not be read; diagnostics do not imply an empty tree.
type ParsedConfig struct {
	Files       []*File
	Root        *File
	Diagnostics []Diagnostic
}
