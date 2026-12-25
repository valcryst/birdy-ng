package configmap

import "github.com/valcryst/birdy-ng/internal/birdcfg"

// inferBoolResults follows BIRD: without a declared result type the first return
// sets it, and a later return of another type is an error. One return that is
// certainly a bool therefore settles the function.
func (p *Projection) inferBoolResults(files []*birdcfg.File) {
	bodies := make(map[birdcfg.Span][]*birdcfg.Node)
	for _, file := range files {
		for _, node := range file.Nodes {
			if node.Kind == birdcfg.NodeFunction {
				bodies[node.Span] = node.Body
			}
		}
	}
	bools := make(map[string]bool)
	for changed := true; changed; {
		changed = false
		for at := range p.Functions {
			function := &p.Functions[at]
			signature, ok := function.ParsedSignature()
			if !ok || bools[function.Name] {
				continue
			}
			function.inferredBool = signature.ReturnType == "" && returnsBool(bodies[function.Span], bools)
			if function.inferredBool || signature.ReturnType == "bool" {
				bools[function.Name], changed = true, true
			}
		}
	}
}

func returnsBool(nodes []*birdcfg.Node, bools map[string]bool) bool {
	for _, node := range birdcfg.SplicedStatements(nodes) {
		if node.Kind == birdcfg.NodeReturn && isBoolExpr(node.Expr, bools) ||
			returnsBool(node.Body, bools) || returnsBool(node.Else, bools) {
			return true
		}
	}
	return false
}

func isBoolExpr(expr birdcfg.Expr, bools map[string]bool) bool {
	switch e := expr.(type) {
	case *birdcfg.ExprLiteral:
		return e.Text == "true" || e.Text == "false"
	case *birdcfg.ExprIdent:
		return e.Name == "true" || e.Name == "false"
	case *birdcfg.ExprGroup:
		return isBoolExpr(e.Inner, bools)
	case *birdcfg.ExprUnary:
		return e.Op == "!"
	case *birdcfg.ExprBinary:
		switch e.Op {
		case "=", "!=", "<", "<=", ">", ">=", "~", "!~", "&&", "||":
			return true
		}
	case *birdcfg.ExprCall:
		callee, ok := e.Callee.(*birdcfg.ExprIdent)
		return ok && (callee.Name == "defined" || bools[callee.Name])
	}
	return false
}
