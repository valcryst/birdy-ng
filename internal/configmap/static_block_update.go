package configmap

import (
	"slices"
	"strconv"
	"strings"

	"github.com/valcryst/birdy-ng/internal/birdcfg"
)

func (u *draftBuilder) applyStaticBlocks(blocks []StaticBlockDraft) {
	for _, draft := range blocks {
		object := staticBlockDraftObject(draft)
		switch draft.Kind {
		case ChangeCreate:
			u.createStaticBlock(draft, object)
		case ChangeUpdate:
			u.updateStaticBlock(draft, object)
		case ChangeDelete:
			u.deleteStaticBlock(draft, object)
		default:
			u.block(object, "", reasonStaticBlockKind, birdcfg.Span{})
		}
	}
}

func staticBlockDraftObject(draft StaticBlockDraft) string {
	if draft.Name != "" {
		return "protocol static " + draft.Name
	}
	if draft.File != "" {
		return "protocol static " + draft.File + ":" + strconv.Itoa(draft.Offset)
	}
	return "protocol static"
}

func (u *draftBuilder) createStaticBlock(draft StaticBlockDraft, object string) {
	if draft.Offset != 0 {
		u.block(object, "", reasonPipeCreateOffset, birdcfg.Span{})
		return
	}
	if !u.claim("static-block-name:"+draft.Name, object, "") {
		return
	}
	if !u.newNameWritable(object, draft.Name) {
		return
	}
	file, ok := u.newBlockFile(draft.File, object, reasonPipeCreateFile)
	if !ok {
		return
	}
	restored, err := birdcfg.RestoreConfigSecretMasks("", draft.Block)
	if err != nil {
		u.block(object, "block", reasonMaskedSecret, birdcfg.Span{})
		return
	}
	blockSource := strings.TrimSpace(restored)
	block, problem := submittedStaticBlock(blockSource, draft.Name)
	if problem != "" {
		u.block(object, "block", problem, birdcfg.Span{})
		return
	}
	u.staticBlockNames[draft.Name] = true
	u.appendBlock(file, block.Code)
}

func (u *draftBuilder) updateStaticBlock(draft StaticBlockDraft, object string) {
	if draft.Name != "" && !u.claim("static-block-name:"+draft.Name, object, "name") {
		return
	}
	ref, oldName, ok := u.staticBlockExisting(draft, object)
	if !ok {
		return
	}
	u.staticBlockNames[oldName] = true
	u.staticBlockNames[draft.Name] = true
	original := ref.source()[ref.node.Span.Start.Offset:ref.node.Span.End.Offset]
	restored, err := birdcfg.RestoreConfigSecretMasks(original, draft.Block)
	if err != nil {
		u.block(object, "block", reasonMaskedSecret, ref.node.Span)
		return
	}
	blockSource := strings.TrimSpace(restored)
	block, problem := submittedStaticBlock(blockSource, draft.Name)
	if problem != "" {
		u.block(object, "block", problem, ref.node.Span)
		return
	}
	if oldName != draft.Name {
		if draft.Name != "" && !u.newNameWritable(object, draft.Name) {
			return
		}
		if oldName != "" && u.index.usedByAnother(oldName) {
			u.block(object, "name", reasonNameInUse, ref.node.Span)
			return
		}
	}
	if block.Code == original {
		return
	}
	u.edits = append(u.edits, birdcfg.Edit{Span: ref.node.Span, Text: block.Code})
}

func (u *draftBuilder) deleteStaticBlock(draft StaticBlockDraft, object string) {
	if draft.Name != "" {
		u.block(object, "name", reasonStaticBlockDeleteName, birdcfg.Span{})
		return
	}
	if draft.Block != "" {
		u.block(object, "block", reasonStaticBlockDelete, birdcfg.Span{})
		return
	}
	ref, oldName, ok := u.staticBlockExisting(draft, object)
	if !ok {
		return
	}
	if oldName != "" {
		u.staticBlockNames[oldName] = true
		if u.index.usedByAnother(oldName) {
			u.block(object, "", reasonNameInUse, ref.node.Span)
			return
		}
	}
	u.edits = append(u.edits, deleteStatement(ref))
}

func (u *draftBuilder) staticBlockExisting(draft StaticBlockDraft, object string) (blockRef, string, bool) {
	if draft.File == "" || draft.FileHash == "" || draft.Offset < 0 {
		u.block(object, "", reasonStaticBlockIdentity, birdcfg.Span{})
		return blockRef{}, "", false
	}
	if !u.claim("static-block:"+draft.File+":"+strconv.Itoa(draft.Offset), object, "") {
		return blockRef{}, "", false
	}
	ref, ok := u.staticBlockRef(draft, object)
	if !ok {
		return blockRef{}, "", false
	}
	oldName, inherited, headOK := staticProtocolHead(ref.node)
	if !headOK {
		u.block(object, "", reasonStaticBlockSyntax, ref.node.Span)
		return blockRef{}, "", false
	}
	if inherited || staticBlockOtherTypeChannels(staticBlockChannels(ref.source(), ref.node)) {
		u.block(object, "", reasonStaticBlockReadOnly, ref.node.Span)
		return blockRef{}, "", false
	}
	if staticBlockHasInclude(ref.node) {
		u.block(object, "", reasonStaticBlockInclude, ref.node.Span)
		return blockRef{}, "", false
	}
	return ref, oldName, true
}

func (u *draftBuilder) staticBlockRef(draft StaticBlockDraft, object string) (blockRef, bool) {
	var refs []blockRef
	fileUses := birdcfg.IncludeUseCounts(u.index.files)
	for _, file := range u.index.files {
		if file.Source == nil || file.Source.Path != draft.File || pipeFileHash(file.Source.Text) != draft.FileHash {
			continue
		}
		for _, node := range file.Nodes {
			if staticBlockNode(node) && isBlock(file.Source.Text, node) && node.Span.Start.Offset == draft.Offset {
				refs = append(refs, slices.Repeat([]blockRef{{file: file, node: node}}, max(fileUses[file], 1))...)
			}
		}
	}
	switch len(refs) {
	case 1:
		return refs[0], true
	case 0:
		u.block(object, "", reasonStaticBlockMissing, birdcfg.Span{})
	default:
		u.block(object, "", reasonStaticBlockDuplicate, refs[0].node.Span)
	}
	return blockRef{}, false
}

func submittedStaticBlock(source, name string) (StaticBlock, string) {
	if source == "" {
		return StaticBlock{}, reasonStaticBlockSyntax
	}
	_, node, block, problem := readStaticBlockSource(source)
	if problem != "" {
		return StaticBlock{}, problem
	}
	if block.Name != name {
		return StaticBlock{}, reasonStaticBlockName
	}
	if _, inherited, ok := staticProtocolHead(node); !ok || inherited {
		return StaticBlock{}, reasonStaticBlockReadOnly
	}
	if problem := submittedStaticBlockShapeProblem(source, node, block); problem != "" {
		return StaticBlock{}, problem
	}
	return block, ""
}

func submittedStaticBlockShapeProblem(source string, node *birdcfg.Node, block StaticBlock) string {
	channels := staticBlockChannels(source, node)
	switch len(channels) {
	case 0:
		return reasonStaticBlockNoChannel
	case 1:
	default:
		return reasonStaticChannels
	}
	channel := channels[0]
	if channel.kind != "ipv4" && channel.kind != "ipv6" {
		return reasonStaticBlockReadOnly
	}
	if channel.problem != "" && channel.problem != reasonStaticBlockComment && channel.problem != reasonDuplicateOption {
		return channel.problem
	}
	if problem := submittedStaticBlockOptionsProblem(node, block); problem != "" {
		return problem
	}
	return submittedStaticBlockRouteProblem(source, node, channel.kind)
}

func submittedStaticBlockOptionsProblem(node *birdcfg.Node, block StaticBlock) string {
	for _, child := range node.Body {
		words := statementWords(child)
		switch {
		case wordsStartWith(words, []string{"check", "link"}):
			if _, problem := staticCheckLinkWords(words); problem != "" {
				return problem
			}
		case wordsStartWith(words, []string{"igp", "table"}):
			if _, problem := staticIGPTableWords(words); problem != "" {
				return problem
			}
		}
	}
	return staticCheckLinkProblem(block.CheckLink)
}

func submittedStaticBlockRouteProblem(source string, node *birdcfg.Node, family string) string {
	for _, child := range node.Body {
		if headKey(child) != "route" {
			continue
		}
		route, ok := projectStaticRouteNode(source, child)
		if !ok {
			return reasonStaticBlockRouteShape
		}
		if problem := staticRouteProbeProblem(route.route.Prefix, route.route.Clause, family); problem != "" {
			return problem
		}
	}
	return ""
}

func staticCheckLinkProblem(value string) string {
	if value == "" || value == "on" || value == "off" {
		return ""
	}
	return reasonValueChoice
}
