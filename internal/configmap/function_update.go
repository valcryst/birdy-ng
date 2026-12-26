package configmap

import (
	"strings"

	"github.com/valcryst/birdy-ng/internal/birdcfg"
)

// FunctionDraft writes one named BIRD function. Body is the statements between the
// block's braces as the operator entered them. Signature is everything between the
// name and the opening brace (parameters, return type, local variable
// declarations): only a create carries it, because an update changes the signature
// through Head. File is where a create writes the block and keeps the default of the
// entry file when empty.
type FunctionDraft struct {
	Name      string
	Kind      ChangeKind
	File      string
	Signature *string
	Body      *string
	CloneFrom string `json:",omitempty"`
	SetName   string `json:",omitempty"`

	// Head works like PeerDraft.Head.
	Head *string `json:",omitempty"`
}

// applyFunctions writes or removes the named functions a draft changes. The text is
// code the operator entered, so it is written verbatim and only after the parser has
// read it back as exactly one function block.
func (u *draftBuilder) applyFunctions(functions []FunctionDraft, policies []PolicyDraft) {
	for _, draft := range functions {
		object := "function " + draft.Name
		if !u.claim("function:"+draft.Name, object, "") {
			continue
		}
		switch draft.Kind {
		case ChangeCreate:
			u.createFunction(draft, object, policies)
		case ChangeUpdate:
			u.updateFunction(draft, object)
		case ChangeDelete:
			u.deleteFunction(draft.Name, object)
		default:
			u.block(object, "", reasonKindUnknown, birdcfg.Span{})
		}
	}
}

// createFunction places the block in front of every filter of the draft that calls
// it, in that filter's file; otherwise where a structured filter goes: behind the
// declarations it may read and in front of the sessions whose filters may call it.
// A placement BIRD rejects is refused by the save's bird -p check, not guessed at.
func (u *draftBuilder) createFunction(draft FunctionDraft, object string, policies []PolicyDraft) {
	if draft.SetName != "" {
		draft.Name = draft.SetName
	}
	if !u.newNameWritable(object, draft.Name) {
		return
	}
	if draft.Signature == nil {
		u.block(object, "signature", reasonFunctionSigMissing, birdcfg.Span{})
		return
	}
	signature := strings.TrimSpace(*draft.Signature)
	body, ok := u.functionBodyFor(draft, signature, object)
	if !ok {
		return
	}
	block := FunctionBlockText(draft.Name, signature, body)
	if draft.Head != nil {
		if problem := headProblem(NamedFunction, draft.Name, *draft.Head, body); problem != "" {
			u.block(object, "head", problem, birdcfg.Span{})
			return
		}
		block = DeclaredBlockText(*draft.Head, body)
	}
	if draft.CloneFrom != "" {
		u.insertPolicyClone(declaration{kind: declareFunction, name: draft.CloneFrom}, object, tierFunction, block)
		return
	}
	file, ok := u.filterTargetFile(draft.File, object)
	if !ok {
		return
	}
	if anchor, ok := u.firstCallerAnchor(file, draft.Name, policies); ok {
		u.planAt(anchor).addBlock(tierFunction, block+"\n")
		return
	}
	u.insertBeforeSessions(file, tierFunction, block)
}

// firstCallerAnchor is the earliest point in file in front of a filter of the draft
// that calls name and already stands in that file. A new filter shares the function's
// own anchor, where functions go first. A caller in another file is left to the order
// the files are read in.
func (u *draftBuilder) firstCallerAnchor(file *birdcfg.File, name string, policies []PolicyDraft) (insertAnchor, bool) {
	var first insertAnchor
	found := false
	for _, policy := range policies {
		anchor, ok := u.callerAnchor(file, name, policy)
		if ok && (!found || anchor.offset < first.offset) {
			first, found = anchor, true
		}
	}
	return first, found
}

func (u *draftBuilder) callerAnchor(file *birdcfg.File, name string, policy PolicyDraft) (insertAnchor, bool) {
	if policy.Body == nil || policy.Kind != ChangeUpdate || !bodyCallsFunction(*policy.Body, name) {
		return insertAnchor{}, false
	}
	refs := u.index.blocks(declaration{kind: declareFilter, name: policy.Name})
	if len(refs) == 1 && refs[0].file == file {
		return beforeStatement(file, refs[0].node), true
	}
	return insertAnchor{}, false
}

// deleteFunction removes the block. A name that stays in the merged result is
// refused by refuseSurvivingFunctionReferences, once every change of the draft is
// known: a caller the same draft rewrites or removes does not count.
func (u *draftBuilder) deleteFunction(name, object string) {
	ref, ok := u.resolve(declaration{kind: declareFunction, name: name}, object, "", reasonObjectMissing)
	if !ok {
		return
	}
	u.edits = append(u.edits, deleteStatement(ref))
	u.deletedFunctions = append(u.deletedFunctions, name)
}

// refuseSurvivingFunctionReferences reads what the draft leaves of the config: the
// identifiers outside every rewritten range, and the text the edits write. BIRD
// resolves a name where it stands, so a surviving reference would stop the config
// from parsing.
func (u *draftBuilder) refuseSurvivingFunctionReferences(edits []birdcfg.Edit) {
	for _, name := range u.deletedFunctions {
		if u.nameSurvives(name, edits) {
			u.block("function "+name, "", reasonFunctionInUse, birdcfg.Span{})
		}
	}
}

func (u *draftBuilder) nameSurvives(name string, edits []birdcfg.Edit) bool {
	for _, edit := range edits {
		if hasIdentifier(edit.Text, name) {
			return true
		}
	}
	for _, file := range u.index.files {
		tokens, _ := birdcfg.LexConfigText(file.Source.Path, file.Source.Text)
		for _, token := range tokens {
			if token.Kind == birdcfg.TokenIdentifier && token.Text == name &&
				!insideEdit(edits, file.Source.Path, token.Span.Start.Offset) {
				return true
			}
		}
	}
	return false
}

func hasIdentifier(text, name string) bool {
	tokens, _ := birdcfg.LexConfigText("edit text", text)
	for _, token := range tokens {
		if token.Kind == birdcfg.TokenIdentifier && token.Text == name {
			return true
		}
	}
	return false
}

func insideEdit(edits []birdcfg.Edit, path string, offset int) bool {
	for _, edit := range edits {
		if edit.Span.File == path && edit.Span.Start.Offset <= offset && offset < edit.Span.End.Offset {
			return true
		}
	}
	return false
}

// updateFunction replaces the body where the block stands. The head stays as it is
// unless the operator wrote a new one; callers are not followed, so a rename is
// refused while something still names the function.
func (u *draftBuilder) updateFunction(draft FunctionDraft, object string) {
	if draft.Signature != nil {
		u.block(object, "signature", reasonUpdateCreateField, birdcfg.Span{})
		return
	}
	ref, ok := u.resolve(declaration{kind: declareFunction, name: draft.Name}, object, "", reasonObjectMissing)
	if !ok {
		return
	}
	body, ok := u.functionBodyFor(draft, "()", object)
	if !ok {
		return
	}
	name := draft.Name
	if draft.SetName != "" && draft.SetName != name {
		name = draft.SetName
		if !u.newNameWritable(object, name) {
			return
		}
		if u.index.usedByAnother(draft.Name) {
			u.block(object, "name", reasonNameInUse, ref.node.Span)
			return
		}
		u.edits = append(u.edits, birdcfg.Edit{Span: ref.node.Head[1].Span, Text: name})
	}
	if draft.Head != nil && !u.writeHead(ref, NamedFunction, name, *draft.Head, body, object) {
		return
	}
	u.replaceBlockBody(ref, body, object)
}

// functionBodyFor reads the body a create or update writes and proves, with the
// signature the block will carry, that body and signature stay inside the block.
func (u *draftBuilder) functionBodyFor(draft FunctionDraft, signature, object string) (string, bool) {
	if draft.Body == nil {
		u.block(object, "body", reasonFunctionBodyMissing, birdcfg.Span{})
		return "", false
	}
	body := TrimFilterBody(*draft.Body)
	if draft.Kind == ChangeCreate {
		if problem := functionSignatureProblem(draft.Name, signature); problem != "" {
			u.block(object, "signature", problem, birdcfg.Span{})
			return "", false
		}
	}
	if problem := functionBlockProblem(draft.Name, signature, body); problem != "" {
		u.block(object, "body", problem, birdcfg.Span{})
		return "", false
	}
	return body, true
}

// functionSignatureProblem refuses a signature the parser does not read back as the
// text between the function's name and the block's own opening brace. Comments
// stay allowed, because the parser skips them; a brace outside one, or a line
// comment that runs into the brace, ends the head early.
func functionSignatureProblem(name, signature string) string {
	if signature == "" {
		return reasonFunctionSigMissing
	}
	text := FunctionBlockText(name, signature, "")
	file, diagnostics := birdcfg.ParseFile("draft function", text)
	if len(diagnostics) != 0 || len(file.Nodes) != 1 || file.Nodes[0].Kind != birdcfg.NodeFunction {
		return reasonFunctionSigShape
	}
	node := file.Nodes[0]
	if len(node.Head) < 2 || node.Head[1].Text != name {
		return reasonFunctionSigSyntax
	}
	open, _, ok := blockBodyOffsets(text, node)
	if !ok || strings.TrimSpace(text[node.Head[1].Span.End.Offset:open]) != signature {
		return reasonFunctionSigShape
	}
	return ""
}

// functionBlockProblem parses the text as the block it will become. Exactly one
// top-level node, a function, proves the body neither breaks out of the block nor
// leaves it unbalanced; BIRD's own symbol and type checks still run at the save and
// at the apply.
func functionBlockProblem(name, signature, body string) string {
	file, diagnostics := birdcfg.ParseFile("draft function", FunctionBlockText(name, signature, body))
	if len(diagnostics) != 0 {
		return reasonFunctionBodySyntax
	}
	if len(file.Nodes) != 1 || file.Nodes[0].Kind != birdcfg.NodeFunction {
		return reasonFunctionBodyEscape
	}
	if len(file.Nodes[0].Head) < 2 || file.Nodes[0].Head[1].Text != name {
		return reasonFunctionSigSyntax
	}
	return ""
}
