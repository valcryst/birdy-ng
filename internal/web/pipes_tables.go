package web

import (
	"fmt"
	"path/filepath"
	"slices"
	"strings"

	"github.com/valcryst/birdy-ng/internal/birdcfg"
	"github.com/valcryst/birdy-ng/internal/configmap"
)

type pipeTableValue struct {
	Name, Template, Include string
	Unknown                 bool
}

func (t pipeTableValue) source() string {
	if t.Include == "" {
		return t.Template
	}
	if t.Template == "" {
		return t.Include
	}
	return t.Template + " via " + t.Include
}

type pipeTableSlot struct {
	effective pipeTableValue
	// fallback is what BIRD uses once the pipe's own statement is removed.
	fallback pipeTableValue
	stated   bool
	// shadowed means an include read after the pipe's own statement replaces it.
	shadowed bool
}

func (s *pipeTableSlot) state(value pipeTableValue, own bool) {
	s.effective = value
	if own {
		s.stated, s.shadowed = true, false
		return
	}
	s.fallback, s.shadowed = value, s.stated
}

func (s pipeTableSlot) name(local string) string {
	switch {
	case s.shadowed:
		return s.effective.Name
	case local != "":
		return local
	}
	return s.fallback.Name
}

type pipeTableResolution struct{ primary, peer pipeTableSlot }

// The last statement wins, so includes are read where they stand.
func (r *pipeTableResolution) read(block *birdcfg.Node, from pipeTableValue, local bool) {
	for _, node := range birdcfg.SplicedStatements(block.Body) {
		value := from
		if node.Span.File != block.Span.File {
			value.Include = filepath.Base(node.Span.File)
		}
		if slot, stated, ok := r.tableStatement(node, value); ok {
			slot.state(stated, local && value.Include == "")
		}
	}
}

func (r *pipeTableResolution) tableStatement(node *birdcfg.Node, from pipeTableValue) (*pipeTableSlot, pipeTableValue, bool) {
	// A fragment parses without the pipe grammar, so the name may sit in Head or in Values.
	words := slices.Concat(node.Head, node.Values)
	var slot *pipeTableSlot
	var nameAt int
	switch {
	case len(words) >= 1 && words[0].Text == "table":
		slot, nameAt = &r.primary, 1
	case len(words) >= 2 && words[0].Text == "peer" && words[1].Text == "table":
		slot, nameAt = &r.peer, 2
	default:
		return nil, from, false
	}
	if len(words) == nameAt+1 && words[nameAt].Kind == birdcfg.TokenIdentifier && !node.Braced {
		from.Name = words[nameAt].Text
	} else {
		from.Unknown = true
	}
	return slot, from, true
}

func findPipeTemplate(order *readOrder, target int, name string) *birdcfg.Node {
	var found *birdcfg.Node
	for _, file := range order.effective {
		for _, node := range file.Nodes {
			if (node.Kind == birdcfg.NodeTemplate || node.Kind == birdcfg.NodeProtocol) && node.Braced &&
				len(node.Head) >= 3 && node.Head[1].Text == "pipe" && node.Head[2].Text == name && order.before(node.Span, target) {
				found = node
			}
		}
	}
	return found
}

func (r *pipeTableResolution) inherit(order *readOrder, target int, parent string) {
	if parent == "" {
		return
	}
	found := findPipeTemplate(order, target, parent)
	if found == nil {
		unknown := pipeTableValue{Template: parent, Unknown: true}
		r.primary.state(unknown, false)
		r.peer.state(unknown, false)
		return
	}
	if len(found.Head) == 5 && found.Head[3].Text == "from" {
		at, _ := order.at(found.Span)
		r.inherit(order, at, found.Head[4].Text)
	}
	r.read(found, pipeTableValue{Template: parent}, false)
}

func resolvePipeTables(order *readOrder, file string, offset int, parent string) pipeTableResolution {
	var resolved pipeTableResolution
	at, ok := order.at(birdcfg.Span{File: file, Start: birdcfg.Position{Offset: offset}})
	if !ok {
		return resolved
	}
	resolved.inherit(order, at, parent)
	for _, node := range order.effective[file].Nodes {
		if node.Span.Start.Offset == offset {
			resolved.read(node, pipeTableValue{}, true)
		}
	}
	return resolved
}

// Live rows report effective tables, so listing and anonymous pipe matching need the resolved ones too.
func resolvePipeRowTables(parsed *birdcfg.ParsedConfig, rows []pipeConfigRow) {
	if len(rows) == 0 {
		return
	}
	order := newReadOrder(parsed.Files)
	for i := range rows {
		row := &rows[i]
		resolved := resolvePipeTables(order, row.File, row.Offset, row.Template)
		var notes []string
		for _, side := range []struct {
			label string
			table *string
			value pipeTableValue
		}{
			{"table", &row.Table, resolved.primary.effective},
			{"peer table", &row.PeerTable, resolved.peer.effective},
		} {
			switch {
			case side.value.Unknown:
				*side.table = ""
				notes = append(notes, side.label+" unknown")
			case side.value.source() != "":
				*side.table = side.value.Name
				notes = append(notes, side.label+" from "+side.value.source())
			}
		}
		row.Inherited = strings.Join(notes, ", ")
	}
}

func (b pipeEditBuilder) effectiveTables(fields configmap.PipeFields) (primary, peer string) {
	return b.tables.primary.name(fields.Table), b.tables.peer.name(fields.PeerTable)
}

// A shadowed statement can still be removed, but editing it would change nothing.
func (b pipeEditBuilder) checkShadowedTables(fields, stored configmap.PipeFields) error {
	for _, side := range []struct {
		slot           pipeTableSlot
		wanted, stored string
	}{
		{b.tables.primary, fields.Table, stored.Table},
		{b.tables.peer, fields.PeerTable, stored.PeerTable},
	} {
		if side.slot.shadowed && side.wanted != "" && side.wanted != side.stored {
			return fmt.Errorf("The include %s sets this table after the pipe's own statement. Edit the include instead.", side.slot.effective.Include)
		}
	}
	return nil
}

func (v pipePage) PipeTableLabel(primary bool) string {
	if v.New {
		return "Choose a table"
	}
	slot := v.Edit.tables.peer
	if primary {
		slot = v.Edit.tables.primary
	}
	switch value := slot.fallback; {
	case value.Unknown:
		return "Unknown (cannot resolve " + value.source() + ")"
	case value.Name != "":
		return "Inherited: " + value.Name + " (from " + value.source() + ")"
	}
	return "Not set locally"
}

// PipeDirectionNote names the effective tables on each side, since inherited ones are not selected in the form.
func (v pipePage) PipeDirectionNote() string {
	primary, peer := v.Edit.effectiveTables(v.Form.Fields)
	var notes []string
	for _, slot := range []pipeTableSlot{v.Edit.tables.primary, v.Edit.tables.peer} {
		if slot.shadowed && !slot.effective.Unknown {
			notes = append(notes, slot.effective.source()+" overrides the local statement with "+slot.effective.Name+".")
		}
	}
	if primary == "" || peer == "" {
		if v.Edit.tables.primary.effective.Unknown || v.Edit.tables.peer.effective.Unknown {
			return "The effective tables are unknown."
		}
		return strings.Join(notes, " ")
	}
	return strings.Join(append([]string{"Export: " + primary + " → " + peer + ". Import: " + peer + " → " + primary + "."}, notes...), " ")
}
