package configmap

import (
	"strings"

	"github.com/valcryst/birdy-ng/internal/birdcfg"
)

// functionFamily reports the only address family a function tests the current
// route for. BIRD does not fail on the other family: a prefix set never matches
// it and a ROA check returns ROA_UNKNOWN, so the wrong function goes unnoticed.
// Anything that cannot be resolved leaves the function callable from both.
func (i *configIndex) functionFamily(node *birdcfg.Node) string {
	w := functionFamilyWalker{index: i, function: node, visited: map[*birdcfg.Node]bool{node: true}}
	w.nodes(node.Body)
	if w.open {
		return ""
	}
	return w.family
}

type functionFamilyWalker struct {
	index    *configIndex
	function *birdcfg.Node
	visited  map[*birdcfg.Node]bool
	family   string
	open     bool
}

func (w *functionFamilyWalker) add(family string) {
	if family == "" || w.family != "" && w.family != family {
		w.open = true
	}
	w.family = family
}

func (w *functionFamilyWalker) nodes(nodes []*birdcfg.Node) {
	for _, node := range birdcfg.SplicedStatements(nodes) {
		w.expr(node.Expr)
		w.nodes(node.Body)
		w.nodes(node.Else)
	}
}

func (w *functionFamilyWalker) expr(expr birdcfg.Expr) {
	switch e := expr.(type) {
	case *birdcfg.ExprCall:
		w.call(e)
	case *birdcfg.ExprAssign:
		w.expr(e.Value)
	case *birdcfg.ExprBinary:
		if roaIdentifier(e.Left) == "net" {
			w.add(w.index.prefixFamily(e.Right))
			return
		}
		w.expr(e.Left)
		w.expr(e.Right)
	case *birdcfg.ExprUnary:
		w.expr(e.Operand)
	case *birdcfg.ExprGroup:
		w.expr(e.Inner)
	case *birdcfg.ExprMember:
		// A function that asks for net.type handles the families itself.
		if e.Name == "type" && roaIdentifier(e.Object) == "net" {
			w.open = true
		}
		w.expr(e.Object)
	}
}

func (w *functionFamilyWalker) call(call *birdcfg.ExprCall) {
	name := roaIdentifier(call.Callee)
	if name == "roa_check" {
		if table := currentRouteROATable(call); table != "" {
			w.add(w.index.roaTableFamily(table, w.function))
		}
		return
	}
	w.expr(call.Callee)
	for _, arg := range call.Args {
		w.expr(arg)
	}
	refs := w.index.blocks(declaration{kind: declareFunction, name: name})
	if len(refs) > 1 {
		w.open = true
	}
	if len(refs) != 1 || w.visited[refs[0].node] {
		return
	}
	w.visited[refs[0].node] = true
	caller := w.function
	w.function = refs[0].node
	w.nodes(w.function.Body)
	w.function = caller
}

func (i *configIndex) prefixFamily(expr birdcfg.Expr) string {
	switch e := ungroupROAExpr(expr).(type) {
	case *birdcfg.ExprIdent:
		refs := i.blocks(declaration{kind: declareDefine, name: e.Name})
		if len(refs) != 1 {
			return ""
		}
		_, value, ok := defineValue(refs[0].node)
		if !ok {
			return ""
		}
		return prefixTokensFamily(value)
	case *birdcfg.ExprLiteral:
		return prefixTokensFamily([]birdcfg.Token{{Kind: e.Kind, Text: e.Text}})
	case *birdcfg.ExprSet:
		return i.prefixSetFamily(e.Items)
	}
	return ""
}

func (i *configIndex) prefixSetFamily(items []birdcfg.Expr) string {
	family := ""
	for _, item := range items {
		next := i.prefixFamily(item)
		if next == "" || family != "" && family != next {
			return ""
		}
		family = next
	}
	return family
}

func prefixTokensFamily(value []birdcfg.Token) string {
	entries, isList := bracketedEntries(value)
	if !isList {
		entries = [][]birdcfg.Token{value}
	}
	if !allPrefixEntries(entries) {
		return ""
	}
	family := ""
	for _, entry := range entries {
		next := "ipv4"
		if strings.Contains(entry[0].Text, ":") {
			next = "ipv6"
		}
		if family != "" && family != next {
			return ""
		}
		family = next
	}
	return family
}
