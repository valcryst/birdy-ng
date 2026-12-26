package configmap

import (
	"crypto/sha256"
	"encoding/hex"
	"slices"
	"strconv"
	"strings"

	"github.com/valcryst/birdy-ng/internal/birdcfg"
)

// An anonymous pipe has no stable BIRD name, so it is addressed by source span.
type Pipe struct {
	File      string
	FileHash  string
	Offset    int
	Name      string
	Template  string
	Head      string
	Body      string
	Table     string
	PeerTable string
}

func protocolHead(kind BlockKind, name, template string) string {
	head := string(kind)
	if name != "" {
		head += " " + name
	}
	if template != "" {
		head += " from " + template
	}
	return head + " {"
}

func (p Pipe) BlockText() string { return p.blockText(PipeBlock) }

// blockText keeps the head as written while it still states the protocol's name and
// template. Otherwise only the comments above the declaration survive.
func (p Pipe) blockText(kind BlockKind) string {
	head := protocolHead(kind, p.Name, p.Template)
	if block, err := ReadDeclaredBlock(kind, p.Head+"\n}"); p.Head != "" && err == nil {
		if block.Name == p.Name && block.Template == p.Template {
			head = p.Head
		} else if at := strings.LastIndex(p.Head, "\n"); at >= 0 && strings.HasPrefix(strings.TrimSpace(p.Head[at+1:]), "protocol") {
			head = p.Head[:at+1] + head
		}
	}
	return DeclaredBlockText(head, p.Body)
}

func ParsePipeBlock(text string) (Pipe, bool) { return parseProtocolBlock(PipeBlock, text) }

func parseProtocolBlock(kind BlockKind, text string) (Pipe, bool) {
	block, err := ReadDeclaredBlock(kind, text)
	if err != nil {
		return Pipe{}, false
	}
	return Pipe{Name: block.Name, Template: block.Template, Head: block.Head, Body: strings.Trim(block.Body, "\r\n")}, true
}

// Templates and brace-less declarations have no body this editor can replace.
func Pipes(parsed *birdcfg.ParsedConfig) []Pipe { return protocolBlocksOf(parsed, PipeBlock) }

func protocolBlocksOf(parsed *birdcfg.ParsedConfig, kind BlockKind) []Pipe {
	if parsed == nil {
		return nil
	}
	var pipes []Pipe
	for _, file := range parsed.Files {
		if file == nil || file.Source == nil {
			continue
		}
		var digest string
		for _, node := range file.Nodes {
			if pipe, ok := projectPipe(file, node, kind); ok {
				if digest == "" {
					digest = pipeFileHash(file.Source.Text)
				}
				pipe.FileHash = digest
				pipes = append(pipes, pipe)
			}
		}
	}
	return pipes
}

// PipeBodyText returns the body of a pipe block, protocol or template.
func PipeBodyText(src string, node *birdcfg.Node) (string, bool) {
	return blockBodyText(src, node)
}

func projectPipe(file *birdcfg.File, node *birdcfg.Node, kind BlockKind) (Pipe, bool) {
	name, template, ok := protocolIdentity(node, kind)
	if !ok {
		return Pipe{}, false
	}
	body, ok := blockBodyText(file.Source.Text, node)
	if !ok {
		return Pipe{}, false
	}
	pipe := Pipe{
		File:     file.Source.Path,
		Offset:   node.Span.Start.Offset,
		Name:     name,
		Template: template,
		Body:     body,
	}
	if open, _, ok := blockBodyOffsets(file.Source.Text, node); ok {
		pipe.Head = file.Source.Text[node.Span.Start.Offset : open+1]
	}
	for _, child := range node.Body {
		words := statementWords(child)
		switch {
		case len(words) == 2 && words[0] == "table":
			pipe.Table = words[1]
		case len(words) == 3 && words[0] == "peer" && words[1] == "table":
			pipe.PeerTable = words[2]
		}
	}
	return pipe, true
}

func protocolIdentity(node *birdcfg.Node, kind BlockKind) (name, template string, ok bool) {
	if node.Kind != birdcfg.NodeProtocol || blockKind(node) != kind {
		return "", "", false
	}
	words := statementWords(node)
	rest := words[2:]
	if len(rest) > 0 && rest[0] != "from" {
		name, rest = rest[0], rest[1:]
	}
	if len(rest) == 2 && rest[0] == "from" {
		return name, rest[1], true
	}
	return name, "", len(rest) == 0
}

func (u *draftBuilder) applyPipes(pipes []PipeDraft) {
	for _, draft := range pipes {
		u.applyProtocolBlock(PipeBlock, draft)
	}
}

func (u *draftBuilder) applyProtocolBlock(kind BlockKind, draft PipeDraft) {
	switch draft.Kind {
	case ChangeCreate:
		u.createPipe(kind, draft)
	case 0, ChangeUpdate, ChangeDelete:
		u.changePipe(kind, draft)
	default:
		u.block(kind.object(draft.File+":"+strconv.Itoa(draft.Offset)), "", reasonPipeKind, birdcfg.Span{})
	}
}

// object names the protocol in a refusal: "pipe NAME" for "protocol pipe".
func (kind BlockKind) object(name string) string {
	return strings.TrimPrefix(string(kind), "protocol ") + " " + name
}

func (u *draftBuilder) changePipe(kind BlockKind, draft PipeDraft) {
	object := kind.object(draft.File + ":" + strconv.Itoa(draft.Offset))
	if draft.File == "" || draft.FileHash == "" || draft.Offset < 0 {
		u.block(object, "", reasonPipeIdentity, birdcfg.Span{})
		return
	}
	if draft.Name != "" || draft.SetName != nil && draft.Kind == ChangeDelete {
		u.block(object, "name", reasonPipeNameKind, birdcfg.Span{})
		return
	}
	if !u.claim("pipe:"+object, object, "") {
		return
	}
	if draft.Kind == ChangeDelete {
		u.deletePipe(kind, draft, object)
		return
	}
	u.updatePipe(kind, draft, object)
}

func (u *draftBuilder) deletePipe(kind BlockKind, draft PipeDraft, object string) {
	if draft.Body != "" {
		u.block(object, "body", reasonPipeDeleteBody, birdcfg.Span{})
		return
	}
	refs := u.pipeBlocks(kind, draft)
	switch len(refs) {
	case 0:
		u.block(object, "", reasonPipeMissing, birdcfg.Span{})
	case 1:
		u.edits = append(u.edits, deleteStatement(refs[0]))
	default:
		u.block(object, "", reasonPipeDuplicate, refs[0].node.Span)
	}
}

func (u *draftBuilder) createPipe(kind BlockKind, draft PipeDraft) {
	object := kind.object(draft.Name)
	if draft.SetName != nil {
		u.block(object, "name", reasonPipeNameKind, birdcfg.Span{})
		return
	}
	if draft.Offset != 0 {
		u.block(object, "", reasonPipeCreateOffset, birdcfg.Span{})
		return
	}
	if !u.claim("pipe-name:"+draft.Name, object, "") {
		return
	}
	if !u.newNameWritable(object, draft.Name) {
		return
	}
	file, ok := u.newBlockFile(draft.File, object, reasonPipeCreateFile)
	if !ok {
		return
	}
	body, err := birdcfg.RestoreConfigSecretMasks("", draft.Body)
	if err != nil {
		u.block(object, "body", reasonMaskedSecret, birdcfg.Span{})
		return
	}
	head, template := protocolHead(kind, draft.Name, ""), ""
	if draft.Head != nil {
		head = *draft.Head
		if block, err := ReadDeclaredBlock(kind, head+"\n}"); err == nil {
			template = block.Template
		}
	}
	if problem := pipeBodyProblem(kind, draft.Name, template, head, body); problem != "" {
		u.block(object, "body", problem, birdcfg.Span{})
		return
	}
	u.appendBlock(file, peerBodyBlockText(head, body))
}

func (u *draftBuilder) updatePipe(kind BlockKind, draft PipeDraft, object string) {
	refs := u.pipeBlocks(kind, draft)
	switch len(refs) {
	case 0:
		u.block(object, "", reasonPipeMissing, birdcfg.Span{})
		return
	case 1:
	default:
		u.block(object, "", reasonPipeDuplicate, refs[0].node.Span)
		return
	}
	ref := refs[0]
	src := ref.source()
	open, closeAt, ok := blockBodyOffsets(src, ref.node)
	if !ok {
		u.block(object, "", reasonBlockNoBody, ref.node.Span)
		return
	}
	original := src[open+1 : closeAt]
	body, err := birdcfg.RestoreConfigSecretMasks(original, draft.Body)
	if err != nil {
		u.block(object, "body", reasonMaskedSecret, ref.node.Span)
		return
	}
	name, template, _ := protocolIdentity(ref.node, kind)
	start := ref.node.Span.Start.Offset
	head := src[start : open+1]
	if draft.SetName != nil && *draft.SetName != name {
		target := *draft.SetName
		if target != "" && (!u.claim("pipe-name:"+target, object, "name") || !u.newNameWritable(object, target)) {
			return
		}
		if name != "" && u.index.usedByAnother(name) {
			u.block(object, "name", reasonNameInUse, ref.node.Span)
			return
		}
		edit := pipeNameEdit(ref.node, name, target)
		head = head[:edit.Span.Start.Offset-start] + edit.Text + head[edit.Span.End.Offset-start:]
		u.edits = append(u.edits, edit)
		name = target
	}
	if draft.Head != nil {
		if !u.writeHead(ref, kind, name, *draft.Head, body, object) {
			return
		}
	} else if problem := pipeBodyProblem(kind, name, template, head, body); problem != "" {
		u.block(object, "body", problem, ref.node.Span)
		return
	}
	unchanged := strings.Trim(original, "\r\n")
	if unchanged != body && (draft.SetName == nil || strings.ReplaceAll(unchanged, "\r\n", "\n") != body) {
		u.replaceBlockBody(ref, body, object)
	}
}

func pipeNameEdit(node *birdcfg.Node, name, target string) birdcfg.Edit {
	tokens := statementTokens(node)
	if name != "" {
		return birdcfg.Edit{Span: tokens[2].Span, Text: target}
	}
	span := tokens[1].Span
	span.Start = span.End
	return birdcfg.Edit{Span: span, Text: " " + target}
}

func (u *draftBuilder) pipeBlocks(kind BlockKind, draft PipeDraft) []blockRef {
	var refs []blockRef
	fileUses := birdcfg.IncludeUseCounts(u.index.files)
	for _, file := range u.index.files {
		if file.Source.Path != draft.File || pipeFileHash(file.Source.Text) != draft.FileHash {
			continue
		}
		for _, node := range file.Nodes {
			if _, _, ok := protocolIdentity(node, kind); ok && node.Span.Start.Offset == draft.Offset {
				refs = append(refs, slices.Repeat([]blockRef{{file: file, node: node}}, max(fileUses[file], 1))...)
			}
		}
	}
	return refs
}

// An early closing brace must not let a body edit write top-level statements.
func pipeBodyProblem(kind BlockKind, name, template, head, body string) string {
	file, diagnostics := birdcfg.ParseFile("draft pipe body", head+"\n"+body+"\n}")
	if len(diagnostics) != 0 {
		return reasonPeerBodySyntax
	}
	if len(file.Nodes) != 1 {
		return reasonPeerBodyEscape
	}
	gotName, gotTemplate, ok := protocolIdentity(file.Nodes[0], kind)
	if !ok || gotName != name || gotTemplate != template {
		return reasonPeerBodyEscape
	}
	return ""
}

func pipeFileHash(text string) string {
	digest := sha256.Sum256([]byte(text))
	return hex.EncodeToString(digest[:])
}

const (
	reasonPipeIdentity  = "the draft needs the file, its digest and the byte offset of the block"
	reasonPipeMissing   = "the config no longer matches the block at this file and offset"
	reasonPipeDuplicate = "the config reads a block at this file and offset more than once"

	reasonPipeKind         = "the draft is a create, an update or a delete"
	reasonPipeNameKind     = "only a create uses Name and only an update uses SetName"
	reasonPipeDeleteBody   = "a delete carries no body"
	reasonPipeCreateOffset = "a create appends to the file and has no offset"
	reasonPipeCreateFile   = "a create needs the path of a file the config parsed"
)
