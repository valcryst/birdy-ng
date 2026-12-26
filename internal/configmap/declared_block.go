package configmap

import (
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/valcryst/birdy-ng/internal/birdcfg"
)

// BlockKind is a declaration an operator can write as a whole.
type BlockKind string

const (
	PeerBlock     BlockKind = "protocol bgp"
	TemplateBlock BlockKind = "template bgp"
	PipeBlock     BlockKind = "protocol pipe"
	KernelBlock   BlockKind = "protocol kernel"
	DeviceBlock   BlockKind = "protocol device"
	DirectBlock   BlockKind = "protocol direct"
	NamedFilter   BlockKind = "filter"
	NamedFunction BlockKind = "function"
)

// DeclaredBlock is a declaration split where a draft stores it. Head runs up to and
// including the opening brace and keeps comments above the declaration; Head, Body and
// "}" join to the text as written.
type DeclaredBlock struct {
	Name      string
	Template  string
	Signature string
	Header    FilterHeader
	Head      string
	Body      string
}

// ReadDeclaredBlock accepts exactly one declaration of the kind. A second one would
// belong to an object the draft does not name.
func ReadDeclaredBlock(kind BlockKind, text string) (DeclaredBlock, error) {
	text = strings.TrimSpace(text)
	file, diagnostics := birdcfg.ParseFile("block", text)
	if len(diagnostics) != 0 {
		return DeclaredBlock{}, fmt.Errorf("line %d: %s", diagnostics[0].Span.Start.Line, diagnostics[0].Message)
	}
	if len(file.Nodes) != 1 || blockKind(file.Nodes[0]) != kind {
		return DeclaredBlock{}, fmt.Errorf("write exactly one %s block", kind)
	}
	node := file.Nodes[0]
	open, closeAt, ok := blockBodyOffsets(text, node)
	if !ok {
		return DeclaredBlock{}, fmt.Errorf("write exactly one %s block", kind)
	}
	if closeAt+1 != len(text) {
		return DeclaredBlock{}, errors.New("nothing may follow the closing brace; put a comment above or inside the block")
	}
	block := DeclaredBlock{Head: text[:open+1], Body: text[open+1 : closeAt]}
	switch kind {
	case PeerBlock, TemplateBlock:
		if block.Name, block.Template, ok = bgpIdentity(node); !ok {
			return DeclaredBlock{}, errors.New("the declaration needs a name")
		}
		return block, nil
	case PipeBlock, KernelBlock, DeviceBlock, DirectBlock:
		// BIRD names an anonymous protocol itself, so a missing name is valid here.
		if block.Name, block.Template, ok = protocolIdentity(node, kind); !ok {
			return DeclaredBlock{}, fmt.Errorf("write the declaration as %s NAME from TEMPLATE", kind)
		}
		return block, nil
	}
	if len(node.Head) < 2 || node.Head[1].Span.Start.Offset > open {
		return DeclaredBlock{}, errors.New("the declaration needs a name")
	}
	block.Name = node.Head[1].Text
	block.Header = filterHeader(text, node)
	block.Signature = strings.TrimSpace(text[node.Head[1].Span.End.Offset:open])
	return block, nil
}

func blockKind(node *birdcfg.Node) BlockKind {
	words := statementWords(node)
	switch node.Kind {
	case birdcfg.NodeFilter:
		return NamedFilter
	case birdcfg.NodeFunction:
		return NamedFunction
	case birdcfg.NodeProtocol, birdcfg.NodeTemplate:
		if len(words) > 1 {
			kind := BlockKind(words[0] + " " + words[1])
			switch kind {
			case PeerBlock, TemplateBlock, PipeBlock, KernelBlock, DeviceBlock, DirectBlock:
				return kind
			}
		}
	}
	return ""
}

// DeclaredBlockText joins a head as written and a body.
func DeclaredBlockText(head, body string) string {
	if body == "" {
		return head + "\n}"
	}
	return head + "\n" + body + "\n}"
}

// RenameDeclaration replaces the name in a head as written and leaves the rest alone.
func RenameDeclaration(kind BlockKind, head, name string) string {
	file, _ := birdcfg.ParseFile("block head", head+"}")
	if len(file.Nodes) != 1 {
		return head
	}
	at := 1
	if kind == PeerBlock || kind == TemplateBlock {
		at = 2
	}
	tokens := statementTokens(file.Nodes[0])
	if len(tokens) <= at {
		return head
	}
	span := tokens[at].Span
	return head[:span.Start.Offset] + name + head[span.End.Offset:]
}

// ChangePeerHead writes a name and, when one is given, a from clause into a head as
// written. Comments between those words are lost, comments above the block are not.
func ChangePeerHead(head, name string, template *string) string {
	file, _ := birdcfg.ParseFile("block head", head+"}")
	if len(file.Nodes) != 1 {
		return head
	}
	tokens := statementTokens(file.Nodes[0])
	if len(tokens) < 3 {
		return head
	}
	if template == nil {
		return RenameDeclaration(PeerBlock, head, name)
	}
	draft := PeerDraft{Name: name, Template: *template}
	return head[:tokens[0].Span.Start.Offset] + peerHeader(draft) + " {"
}

// headProblem proves that head and body still form the one block the draft addresses.
func headProblem(kind BlockKind, name, head, body string) string {
	block, err := ReadDeclaredBlock(kind, DeclaredBlockText(head, body))
	if err != nil {
		return err.Error()
	}
	if block.Name != name {
		return reasonHeadName
	}
	return ""
}

// writeHead replaces the declaration up to its opening brace. A rename has already
// edited the name inside that range, so those edits give way to the head.
func (u *draftBuilder) writeHead(ref blockRef, kind BlockKind, name, head, body, object string) bool {
	if problem := headProblem(kind, name, head, body); problem != "" {
		u.block(object, "head", problem, ref.node.Span)
		return false
	}
	open, _, ok := blockBodyOffsets(ref.source(), ref.node)
	if !ok {
		u.block(object, "", reasonBlockNoBody, ref.node.Span)
		return false
	}
	path, start := ref.file.Source.Path, ref.node.Span.Start.Offset
	u.edits = slices.DeleteFunc(u.edits, func(edit birdcfg.Edit) bool {
		return edit.Span.File == path && edit.Span.Start.Offset >= start && edit.Span.End.Offset <= open
	})
	u.edits = append(u.edits, birdcfg.Edit{Span: editSpan(path, start, open+1), Text: head})
	return true
}

const reasonHeadName = "the declaration names another object than the draft"
