package configmap

import "github.com/valcryst/birdy-ng/internal/birdcfg"

// A lookup for a different prefix does not constrain the channel. Neither does
// a policy that explicitly checks the current route against both table types.
func (i *configIndex) roaPolicyFamily(node *birdcfg.Node) string {
	family := ""
	for _, stmt := range birdcfg.SplicedStatements(node.Body) {
		if stmt.Kind != birdcfg.NodeIf {
			continue
		}
		table := routeROATable(stmt.Expr)
		if table == "" {
			continue
		}
		refs := i.blocks(declaration{kind: declareTable, name: table})
		if len(refs) != 1 || !i.readsBefore(refs[0].node, i.statementLimit(node)) {
			return ""
		}
		kind, _ := tableDeclaration(refs[0].node)
		var next string
		switch kind {
		case "roa4":
			next = "ipv4"
		case "roa6":
			next = "ipv6"
		default:
			return ""
		}
		if family != "" && family != next {
			return ""
		}
		family = next
	}
	return family
}

func routeROATable(expr birdcfg.Expr) string {
	cmp, ok := ungroupROAExpr(expr).(*birdcfg.ExprBinary)
	if !ok || cmp.Op != "=" || roaIdentifier(cmp.Right) != "ROA_INVALID" {
		return ""
	}
	call, ok := ungroupROAExpr(cmp.Left).(*birdcfg.ExprCall)
	if !ok || roaIdentifier(call.Callee) != "roa_check" {
		return ""
	}
	switch len(call.Args) {
	case 1:
	case 3:
		if roaIdentifier(call.Args[1]) != "net" {
			return ""
		}
	default:
		return ""
	}
	return roaIdentifier(call.Args[0])
}

func roaIdentifier(expr birdcfg.Expr) string {
	if ident, ok := ungroupROAExpr(expr).(*birdcfg.ExprIdent); ok {
		return ident.Name
	}
	return ""
}

func ungroupROAExpr(expr birdcfg.Expr) birdcfg.Expr {
	for {
		group, ok := expr.(*birdcfg.ExprGroup)
		if !ok {
			return expr
		}
		expr = group.Inner
	}
}
