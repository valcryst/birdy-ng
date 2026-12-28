package web

import (
	"maps"
	"slices"
	"strings"

	"github.com/valcryst/birdy-ng/internal/birdcfg"
	"github.com/valcryst/birdy-ng/internal/configmap"
)

const (
	rpkiPolicyKindFilter   = "filter"
	rpkiPolicyKindFunction = "function"

	rpkiUnchecked = "no roa_check"
)

// adaptiveRPKIPolicyRow is one filter or function the config ties to a ROA check.
// Checks names the tables the code proves, never what a branch does with them.
type adaptiveRPKIPolicyRow struct {
	Name   string
	Kind   string
	Checks string
	// Via names the functions on the call path that hold the roa_check themselves.
	Via      []string
	Peers    []adaptivePolicyPeerUse
	CalledBy []string
}

type rpkiCodeObject struct {
	name string
	kind string
	node *birdcfg.Node
}

// rpkiCodeEvidence is what one filter or function proves about itself: the ROA
// tables its code reaches and the declared functions it actually calls.
type rpkiCodeEvidence struct {
	tables          map[string]bool
	functions       map[string]bool
	tableUnresolved bool
}

// adaptiveRPKIPolicyRows lists the filters and functions the config declares
// around roa_check. It follows calls whose callee is a function the same config
// declares; a name alone proves nothing.
func adaptiveRPKIPolicyRows(source adaptiveConfig) []adaptiveRPKIPolicyRow {
	objects := rpkiCodeObjects(source.parsed)
	functions := rpkiFunctionsByName(objects)
	evidence := make(map[*birdcfg.Node]rpkiCodeEvidence, len(objects))
	for _, object := range objects {
		evidence[object.node] = rpkiEvidenceOf(object, functions)
	}
	imports := adaptivePolicyUsers(configmap.ProjectConfig(source.parsed), configmap.Draft{}, "import")
	included := rpkiIncludedObjects(objects, evidence, imports)
	rows := make([]adaptiveRPKIPolicyRow, 0, len(included))
	for _, object := range included {
		rows = append(rows, rpkiPolicyRowOf(object, included, objects, evidence, imports))
	}
	return rows
}

func rpkiCodeObjects(parsed *birdcfg.ParsedConfig) []rpkiCodeObject {
	var objects []rpkiCodeObject
	for _, file := range parsed.Files {
		for _, node := range file.Nodes {
			switch node.Kind {
			case birdcfg.NodeFilter:
				if name := rpkiObjectName(node); name != "" {
					objects = append(objects, rpkiCodeObject{name: name, kind: rpkiPolicyKindFilter, node: node})
				}
			case birdcfg.NodeFunction:
				if name := rpkiObjectName(node); name != "" {
					objects = append(objects, rpkiCodeObject{name: name, kind: rpkiPolicyKindFunction, node: node})
				}
			}
		}
	}
	return objects
}

func rpkiObjectName(node *birdcfg.Node) string {
	if len(node.Head) < 2 {
		return ""
	}
	return node.Head[1].Text
}

func rpkiFunctionsByName(objects []rpkiCodeObject) map[string][]*birdcfg.Node {
	functions := make(map[string][]*birdcfg.Node)
	for _, object := range objects {
		if object.kind == rpkiPolicyKindFunction {
			functions[object.name] = append(functions[object.name], object.node)
		}
	}
	return functions
}

func rpkiIncludedObjects(objects []rpkiCodeObject, evidence map[*birdcfg.Node]rpkiCodeEvidence,
	imports map[string][]adaptivePolicyPeerUse) []rpkiCodeObject {
	var included []rpkiCodeObject
	for _, object := range objects {
		ev := evidence[object.node]
		used := object.kind == rpkiPolicyKindFilter && len(imports[object.name]) > 0
		if len(ev.tables) > 0 || ev.tableUnresolved || used {
			included = append(included, object)
		}
	}
	return included
}

func rpkiPolicyRowOf(object rpkiCodeObject, included, objects []rpkiCodeObject,
	evidence map[*birdcfg.Node]rpkiCodeEvidence, imports map[string][]adaptivePolicyPeerUse) adaptiveRPKIPolicyRow {
	ev := evidence[object.node]
	row := adaptiveRPKIPolicyRow{
		Name:   object.name,
		Kind:   object.kind,
		Checks: rpkiChecksText(ev),
		Via:    rpkiViaFunctions(object, objects, evidence),
	}
	if object.kind == rpkiPolicyKindFilter {
		row.Peers = imports[object.name]
		return row
	}
	row.Peers = rpkiFunctionPeers(object.name, included, evidence, imports)
	row.CalledBy = rpkiFunctionCallers(object.name, included, evidence)
	return row
}

func rpkiChecksText(ev rpkiCodeEvidence) string {
	tables := slices.Sorted(maps.Keys(ev.tables))
	switch {
	case len(tables) > 0:
		return "roa_check " + strings.Join(tables, ", ")
	case ev.tableUnresolved:
		return "roa_check with a table birdy cannot name"
	}
	return rpkiUnchecked
}

func rpkiViaFunctions(object rpkiCodeObject, objects []rpkiCodeObject,
	evidence map[*birdcfg.Node]rpkiCodeEvidence) []string {
	var via []string
	reached := evidence[object.node].functions
	for _, candidate := range objects {
		if candidate.kind != rpkiPolicyKindFunction || candidate.name == object.name {
			continue
		}
		if reached[candidate.name] && len(evidence[candidate.node].tables) > 0 {
			via = append(via, candidate.name)
		}
	}
	return via
}

func rpkiFunctionPeers(name string, included []rpkiCodeObject,
	evidence map[*birdcfg.Node]rpkiCodeEvidence, imports map[string][]adaptivePolicyPeerUse) []adaptivePolicyPeerUse {
	var peers []adaptivePolicyPeerUse
	seen := make(map[string]bool)
	for _, object := range included {
		if object.kind != rpkiPolicyKindFilter || !evidence[object.node].functions[name] {
			continue
		}
		for _, use := range imports[object.name] {
			if seen[use.Name] {
				continue
			}
			seen[use.Name] = true
			peers = append(peers, use)
		}
	}
	return peers
}

func rpkiFunctionCallers(name string, included []rpkiCodeObject,
	evidence map[*birdcfg.Node]rpkiCodeEvidence) []string {
	var callers []string
	for _, object := range included {
		if object.name != name && evidence[object.node].functions[name] {
			callers = append(callers, object.name)
		}
	}
	return callers
}

func stagedPeerDrafts(pending configmap.Draft) map[string]configmap.PeerDraft {
	staged := make(map[string]configmap.PeerDraft, len(pending.Peers))
	for _, peer := range pending.Peers {
		staged[peer.Name] = peer
	}
	return staged
}

// rpkiEvidenceOf walks one filter or function. A call is followed only when the
// callee is a function this config declares exactly once; an ambiguous or
// undeclared name stays a word in the code.
func rpkiEvidenceOf(object rpkiCodeObject, functions map[string][]*birdcfg.Node) rpkiCodeEvidence {
	walker := rpkiCodeWalker{
		functions: functions,
		evidence: rpkiCodeEvidence{
			tables:    make(map[string]bool),
			functions: make(map[string]bool),
		},
		visited: make(map[string]bool),
	}
	if object.kind == rpkiPolicyKindFunction {
		walker.visited[object.name] = true
	}
	walker.node(object.node)
	return walker.evidence
}

type rpkiCodeWalker struct {
	functions map[string][]*birdcfg.Node
	evidence  rpkiCodeEvidence
	visited   map[string]bool
}

func (w *rpkiCodeWalker) node(node *birdcfg.Node) {
	w.expr(node.Expr)
	for _, child := range node.Body {
		w.node(child)
	}
	for _, child := range node.Else {
		w.node(child)
	}
	for _, file := range node.Include {
		for _, child := range file.Nodes {
			w.node(child)
		}
	}
}

func (w *rpkiCodeWalker) expr(expr birdcfg.Expr) {
	switch e := expr.(type) {
	case *birdcfg.ExprCall:
		w.call(e)
	case *birdcfg.ExprAssign:
		w.expr(e.Value)
	case *birdcfg.ExprBinary:
		w.expr(e.Left)
		w.expr(e.Right)
	case *birdcfg.ExprUnary:
		w.expr(e.Operand)
	case *birdcfg.ExprGroup:
		w.expr(e.Inner)
	case *birdcfg.ExprMember:
		w.expr(e.Object)
	case *birdcfg.ExprTuple:
		for _, item := range e.Items {
			w.expr(item)
		}
	case *birdcfg.ExprSet:
		for _, item := range e.Items {
			w.expr(item)
		}
	}
}

func (w *rpkiCodeWalker) call(call *birdcfg.ExprCall) {
	if callee, ok := call.Callee.(*birdcfg.ExprIdent); ok {
		if callee.Name == "roa_check" {
			w.roaCheck(call.Args)
		} else {
			w.follow(callee.Name)
		}
	}
	w.expr(call.Callee)
	for _, arg := range call.Args {
		w.expr(arg)
	}
}

func (w *rpkiCodeWalker) follow(name string) {
	nodes := w.functions[name]
	if len(nodes) != 1 || w.visited[name] {
		return
	}
	w.visited[name] = true
	w.evidence.functions[name] = true
	w.node(nodes[0])
}

func (w *rpkiCodeWalker) roaCheck(args []birdcfg.Expr) {
	if len(args) == 0 {
		w.evidence.tableUnresolved = true
		return
	}
	switch table := args[0].(type) {
	case *birdcfg.ExprIdent:
		w.evidence.tables[table.Name] = true
	case *birdcfg.ExprLiteral:
		w.evidence.tables[table.Text] = true
	default:
		w.evidence.tableUnresolved = true
	}
}
