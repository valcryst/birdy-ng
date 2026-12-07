package web

import (
	"net/url"

	"github.com/valcryst/birdy-ng/internal/birdcfg"
	"github.com/valcryst/birdy-ng/internal/configmap"
)

type adaptiveFunctionRow struct {
	Name  string
	Users []adaptiveFunctionUse
	// ReadOnlyReason names why no draft can address this row; empty when the name
	// is declared exactly once.
	ReadOnlyReason string
	// PendingCreate marks a function only the pending draft declares; the files do
	// not hold it yet. PendingEdit and PendingRemoval mark what the draft stages for
	// a function the files declare.
	PendingCreate  bool
	PendingEdit    bool
	PendingRemoval bool
}

// adaptiveFunctionUse is a top-level block whose code calls a function. Href is
// empty for blocks that have no page of their own.
type adaptiveFunctionUse struct {
	Label string
	Href  string
}

// adaptiveFunctionRows lists every function the files declare, in read order, then
// the ones only the pending draft creates. A use is a call in code, so a name in a
// comment or a string proves nothing.
func adaptiveFunctionRows(parsed *birdcfg.ParsedConfig, pending configmap.Draft) []adaptiveFunctionRow {
	var rows []adaptiveFunctionRow
	declared := make(map[string]int)
	seen := make(map[string]bool)
	for _, file := range parsed.Files {
		if file.Source == nil || seen[file.Source.Path] {
			continue
		}
		seen[file.Source.Path] = true
		for _, node := range file.Nodes {
			if node.Kind == birdcfg.NodeFunction && len(node.Head) >= 2 {
				declared[node.Head[1].Text]++
				rows = append(rows, adaptiveFunctionRow{Name: node.Head[1].Text})
			}
		}
	}
	users := adaptiveFunctionCallers(parsed, declared)
	staged := stagedFunctions(pending)
	for at := range rows {
		rows[at].Users = users[rows[at].Name]
		if declared[rows[at].Name] > 1 {
			rows[at].ReadOnlyReason = adaptivePolicyDuplicateProblem(rows[at].Name)
		}
		change := staged[rows[at].Name]
		rows[at].PendingEdit = change.Kind == configmap.ChangeUpdate
		rows[at].PendingRemoval = change.Kind == configmap.ChangeDelete
	}
	for _, change := range pending.Functions {
		if change.Kind == configmap.ChangeCreate && declared[change.Name] == 0 {
			rows = append(rows, adaptiveFunctionRow{Name: change.Name, PendingCreate: true})
		}
	}
	return rows
}

func adaptiveFunctionCallers(parsed *birdcfg.ParsedConfig, declared map[string]int) map[string][]adaptiveFunctionUse {
	users := make(map[string][]adaptiveFunctionUse)
	seen := make(map[string]bool)
	for _, file := range parsed.Files {
		if file.Source == nil || seen[file.Source.Path] {
			continue
		}
		seen[file.Source.Path] = true
		tokens, diags := birdcfg.LexConfigText(file.Source.Path, file.Source.Text)
		if len(diags) != 0 {
			continue
		}
		for at := 0; at+1 < len(tokens); at++ {
			name := tokens[at].Text
			if declared[name] == 0 || !configmap.FunctionCallAt(tokens, at) {
				continue
			}
			node := adaptiveNodeAt(file, tokens[at].Span.Start.Offset)
			if node == nil || adaptiveDeclares(node, tokens[at]) {
				continue
			}
			users[name] = appendFunctionUse(users[name], adaptiveFunctionUserOf(node))
		}
	}
	return users
}

func adaptiveNodeAt(file *birdcfg.File, offset int) *birdcfg.Node {
	for _, node := range file.Nodes {
		if node.Span.Start.Offset <= offset && offset < node.Span.End.Offset {
			return node
		}
	}
	return nil
}

func adaptiveDeclares(node *birdcfg.Node, name birdcfg.Token) bool {
	return node.Kind == birdcfg.NodeFunction && len(node.Head) >= 2 &&
		node.Head[1].Span.Start.Offset == name.Span.Start.Offset
}

func adaptiveFunctionUserOf(node *birdcfg.Node) adaptiveFunctionUse {
	if len(node.Head) == 0 {
		return adaptiveFunctionUse{Label: "statement"}
	}
	keyword := node.Head[0].Text
	switch node.Kind {
	case birdcfg.NodeFilter, birdcfg.NodeFunction:
		if len(node.Head) >= 2 {
			name := node.Head[1].Text
			href := "/policies/" + url.PathEscape(name) + "/edit"
			if node.Kind == birdcfg.NodeFunction {
				href = "/policies/functions/" + url.PathEscape(name) + "/edit"
			}
			return adaptiveFunctionUse{Label: keyword + " " + name, Href: href}
		}
	case birdcfg.NodeProtocol, birdcfg.NodeTemplate:
		if len(node.Head) >= 3 {
			return adaptiveFunctionUse{Label: keyword + " " + node.Head[2].Text}
		}
	}
	return adaptiveFunctionUse{Label: keyword}
}

func appendFunctionUse(uses []adaptiveFunctionUse, use adaptiveFunctionUse) []adaptiveFunctionUse {
	for _, existing := range uses {
		if existing == use {
			return uses
		}
	}
	return append(uses, use)
}
