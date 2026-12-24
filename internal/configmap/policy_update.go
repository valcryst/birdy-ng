package configmap

import (
	"strings"

	"github.com/valcryst/birdy-ng/internal/birdcfg"
)

func (u *draftBuilder) checkPolicyCloneSources(draft Draft) {
	removed := make(map[declaration]bool)
	for _, function := range draft.Functions {
		if function.Kind == ChangeDelete {
			removed[declaration{kind: declareFunction, name: function.Name}] = true
		}
	}
	for _, filter := range draft.Policies {
		if filter.Kind == ChangeDelete {
			removed[declaration{kind: declareFilter, name: filter.Name}] = true
		}
	}
	for _, function := range draft.Functions {
		if function.Kind == ChangeCreate && removed[declaration{kind: declareFunction, name: function.CloneFrom}] {
			u.block("function "+function.Name, "", reasonCloneSourceRemoved, birdcfg.Span{})
		}
	}
	for _, filter := range draft.Policies {
		if filter.Kind == ChangeCreate && removed[declaration{kind: declareFilter, name: filter.CloneFrom}] {
			u.block("filter "+filter.Name, "", reasonCloneSourceRemoved, birdcfg.Span{})
		}
	}
}

const reasonCloneSourceRemoved = "apply the clone before removing its source; the copy is placed next to the original"

// applyPolicies writes or removes the named filters a draft changes. The body is
// code the operator entered, so it is written verbatim and only after the parser
// has read it back as exactly one filter block.
func (u *draftBuilder) applyPolicies(policies []PolicyDraft) {
	for _, draft := range policies {
		object := "filter " + draft.Name
		if !u.claim("filter:"+draft.Name, object, "") {
			continue
		}
		switch draft.Kind {
		case ChangeCreate:
			u.createFilter(draft, object)
		case ChangeUpdate:
			u.updateFilter(draft, object)
		case ChangeDelete:
			u.deleteNamedBlock(declaration{kind: declareFilter, name: draft.Name}, object, reasonFilterInUse)
		default:
			u.block(object, "", reasonKindUnknown, birdcfg.Span{})
		}
	}
}

// createFilter writes a new block into the chosen file. A filter can only name what
// is read before it and can only be used by statements read after it, so the file
// and the block's kind decide where it goes: an operator's body opens the file,
// while a structured body follows the declarations it reads and stays in front of the
// BGP sessions that may name it. A placement BIRD rejects is refused by the save's
// bird -p check, not guessed at here.
func (u *draftBuilder) createFilter(draft PolicyDraft, object string) {
	if draft.SetName != "" {
		draft.Name = draft.SetName
	}
	if !u.newNameWritable(object, draft.Name) {
		return
	}
	body, ok := u.filterBodyFor(draft, object)
	if !ok {
		return
	}
	if draft.CloneFrom != "" {
		source := declaration{kind: declareFilter, name: draft.CloneFrom}
		block := FilterDeclarationText(draft.Name, u.declaredFilterHeader(source), body)
		u.insertPolicyClone(source, object, tierFilter, block)
		return
	}
	file, ok := u.filterTargetFile(draft.File, object)
	if !ok {
		return
	}
	if draft.Structured {
		u.writeStructuredFilter(file, draft.Name, body)
		return
	}
	u.planAt(beforeFirstStatement(file)).addBlock(tierFilter, FilterBlockText(draft.Name, body)+"\n")
}

// A missing or ambiguous source yields nothing; insertPolicyClone refuses it.
func (u *draftBuilder) declaredFilterHeader(source declaration) FilterHeader {
	refs := u.index.blocks(source)
	if len(refs) != 1 {
		return FilterHeader{}
	}
	return filterHeader(refs[0].source(), refs[0].node)
}

func (u *draftBuilder) insertPolicyClone(source declaration, object string, tier blockTier, block string) {
	ref, ok := u.resolve(source, object, "", "the clone source is no longer declared")
	if !ok {
		return
	}
	// The source declaration is where the copied code's dependencies are already in scope.
	u.planAt(beforeStatement(ref.file, ref.node)).addBlock(tier, block+"\n")
}

// writeStructuredFilter puts a filter in front of the file's first BGP protocol or
// template, or behind its last statement when it holds neither. The rendered body
// names the config's sets and ROA tables, so the block has to follow those
// declarations and stay in front of the sessions that name it.
func (u *draftBuilder) writeStructuredFilter(file *birdcfg.File, name, body string) {
	u.insertBeforeSessions(file, tierFilter, FilterBlockText(name, body))
}

// insertBeforeSessions writes a block in front of the file's first BGP session, or
// behind its last statement when it holds none.
func (u *draftBuilder) insertBeforeSessions(file *birdcfg.File, tier blockTier, block string) {
	if anchor, ok := beforeFirstBGPSession(file); ok {
		u.planAt(anchor).addBlock(tier, block+"\n")
		return
	}
	u.appendPlan(file).addBlock(tier, block)
}

// updateFilter replaces the body of a block where it stands and leaves the head
// untouched, so an edit changes only the code the form showed. The span is that
// body verbatim, so a comment inside it was part of the edit; carriesComment
// guards a rewrite birdy generates, not text the operator saw and submitted.
func (u *draftBuilder) updateFilter(draft PolicyDraft, object string) {
	ref, ok := u.resolve(declaration{kind: declareFilter, name: draft.Name}, object, "", reasonObjectMissing)
	if !ok {
		return
	}
	body, ok := u.filterBodyFor(draft, object)
	if !ok {
		return
	}
	if draft.SetName != "" && draft.SetName != draft.Name {
		if !u.renameFilter(ref, object, draft.Name, draft.SetName) {
			return
		}
		if open, closeAt, ok := blockBodyOffsets(ref.source(), ref.node); ok {
			original := TrimFilterBody(ref.source()[open+1 : closeAt])
			if strings.ReplaceAll(original, "\r\n", "\n") == strings.ReplaceAll(body, "\r\n", "\n") {
				return
			}
		}
	}
	if draft.KeepBodyPadding {
		u.replaceFilterBodyText(ref, body, object)
		return
	}
	u.replaceBlockBody(ref, body, object)
}

func (u *draftBuilder) replaceFilterBodyText(ref blockRef, body, object string) {
	open, closeAt, ok := blockBodyOffsets(ref.source(), ref.node)
	if !ok {
		u.block(object, "", reasonBlockNoBody, ref.node.Span)
		return
	}
	original := ref.source()[open+1 : closeAt]
	start := len(original) - len(strings.TrimLeft(original, "\r\n"))
	end := len(strings.TrimRight(original, " \t\r\n"))
	u.edits = append(u.edits, birdcfg.Edit{Span: editSpan(ref.file.Source.Path, open+1+start, open+1+end), Text: body})
}

// replaceBlockBody rewrites what stands between the braces of a block and nothing
// else of it.
func (u *draftBuilder) replaceBlockBody(ref blockRef, body, object string) {
	open, closeAt, ok := blockBodyOffsets(ref.source(), ref.node)
	if !ok {
		u.block(object, "", reasonBlockNoBody, ref.node.Span)
		return
	}
	text := ""
	if body != "" {
		text = "\n" + body + "\n"
	}
	u.edits = append(u.edits, birdcfg.Edit{Span: editSpan(ref.file.Source.Path, open+1, closeAt), Text: text})
}

// deleteNamedBlock removes a filter or function block no other statement names.
// BIRD resolves such a name where it stands, so a channel, a pipe or a call that
// still refers to it would stop the config from parsing.
func (u *draftBuilder) deleteNamedBlock(decl declaration, object, inUse string) {
	ref, ok := u.resolve(decl, object, "", reasonObjectMissing)
	if !ok {
		return
	}
	if u.index.usedByAnother(decl.name) {
		u.block(object, "", inUse, ref.node.Span)
		return
	}
	u.edits = append(u.edits, deleteStatement(ref))
}

// filterBodyFor reads the body a create or update writes. The body is spliced
// between the braces, so it has to parse as filter statements that stay inside
// them: a stray closing brace would otherwise write config the form never showed.
func (u *draftBuilder) filterBodyFor(draft PolicyDraft, object string) (string, bool) {
	if draft.Body == nil {
		u.block(object, "body", reasonFilterBodyMissing, birdcfg.Span{})
		return "", false
	}
	body := TrimFilterBody(*draft.Body)
	if problem := filterBodyProblem(draft.Name, body); problem != "" {
		u.block(object, "body", problem, birdcfg.Span{})
		return "", false
	}
	return body, true
}

func (u *draftBuilder) filterTargetFile(path, object string) (*birdcfg.File, bool) {
	return u.newBlockFile(path, object, reasonFilterFile)
}

// newBlockFile refuses a file BIRD reads more than once, because a block added
// there would be declared once per use.
func (u *draftBuilder) newBlockFile(path, object, missingReason string) (*birdcfg.File, bool) {
	file, ok := u.fileAt(path)
	if !ok {
		u.block(object, "file", missingReason, birdcfg.Span{})
		return nil, false
	}
	if birdcfg.IncludeUseCounts(u.index.files)[file] > 1 {
		u.block(object, "file", reasonRepeatedFile, birdcfg.Span{})
		return nil, false
	}
	return file, true
}

// fileAt returns the config file at path, or the entry file for an empty path.
func (u *draftBuilder) fileAt(path string) (*birdcfg.File, bool) {
	if path == "" {
		return u.index.entry(), true
	}
	for _, file := range u.index.files {
		if file.Source != nil && file.Source.Path == path {
			return file, true
		}
	}
	return nil, false
}

// filterBodyProblem parses a body as the block it will become. Exactly one
// top-level node, a filter, proves the body neither breaks out of the block nor
// leaves it unbalanced; the probe is birdy's parser, so BIRD's own symbol and
// ordering checks still run at the save and at the apply.
func filterBodyProblem(name, body string) string {
	file, diagnostics := birdcfg.ParseFile("draft filter", FilterBlockText(name, body))
	if len(diagnostics) != 0 {
		return reasonFilterBodySyntax
	}
	if len(file.Nodes) != 1 || file.Nodes[0].Kind != birdcfg.NodeFilter {
		return reasonFilterBodyEscape
	}
	return ""
}
