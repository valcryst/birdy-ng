package web

import (
	"cmp"
	"net/url"
	"slices"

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

// Callers follow include sites, because a call in a fragment belongs to every
// block that splices the fragment in.
func adaptiveFunctionCallers(parsed *birdcfg.ParsedConfig, declared map[string]int) map[string][]adaptiveFunctionUse {
	scan := adaptiveCallerScan{
		declared: declared,
		tokens:   make(map[string][]birdcfg.Token),
		users:    make(map[string][]adaptiveFunctionUse),
	}
	if parsed.Root == nil {
		return scan.users
	}
	for _, file := range parsed.Files {
		tokens, diags := birdcfg.LexConfigText(file.Source.Path, file.Source.Text)
		if len(diags) == 0 {
			scan.tokens[file.Source.Path] = tokens
		}
	}
	for _, owner := range birdcfg.SplicedStatements(parsed.Root.Nodes) {
		scan.statement(owner, owner, make(map[*birdcfg.File]bool))
	}
	return scan.users
}

type adaptiveCallerScan struct {
	declared map[string]int
	tokens   map[string][]birdcfg.Token
	users    map[string][]adaptiveFunctionUse
}

// walked is per owner: a shared fragment counts for each owner, but is read once
// for each, which keeps repeated includes from multiplying the work.
func (s *adaptiveCallerScan) statement(owner, node *birdcfg.Node, walked map[*birdcfg.File]bool) {
	tokens := s.tokens[node.Span.File]
	at, _ := slices.BinarySearchFunc(tokens, node.Span.Start.Offset, func(token birdcfg.Token, offset int) int {
		return cmp.Compare(token.Span.Start.Offset, offset)
	})
	for ; at < len(tokens) && tokens[at].Span.Start.Offset < node.Span.End.Offset; at++ {
		name := tokens[at].Text
		if s.declared[name] != 0 && configmap.FunctionCallAt(tokens, at) && !adaptiveDeclares(node, tokens[at]) {
			s.users[name] = appendFunctionUse(s.users[name], adaptiveFunctionUserOf(owner))
		}
	}
	s.fragments(owner, node, walked)
}

func (s *adaptiveCallerScan) fragments(owner, node *birdcfg.Node, walked map[*birdcfg.File]bool) {
	for _, file := range node.Include {
		if walked[file] {
			continue
		}
		walked[file] = true
		for _, spliced := range file.Nodes {
			s.statement(owner, spliced, walked)
		}
	}
	for _, child := range slices.Concat(node.Body, node.Else) {
		s.fragments(owner, child, walked)
	}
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
