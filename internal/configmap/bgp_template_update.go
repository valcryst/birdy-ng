package configmap

import (
	"errors"
	"strings"

	"github.com/valcryst/birdy-ng/internal/birdcfg"
)

func (u *draftBuilder) applyBGPTemplates(drafts []BGPTemplateDraft) {
	for _, draft := range drafts {
		object := "template " + draft.Name
		if !u.claim(object, object, "") {
			continue
		}
		if draft.Kind == ChangeCreate {
			u.createBGPTemplate(draft, object)
			continue
		}
		decl := declaration{kind: declareTemplate, proto: "bgp", name: draft.Name}
		if ref, ok := u.resolve(decl, object, "", reasonTemplateMissing); ok {
			u.changeBGPTemplate(draft, object, ref)
		}
	}
}

func (u *draftBuilder) createBGPTemplate(draft BGPTemplateDraft, object string) {
	if draft.SetName != nil {
		u.block(object, "name", "a create has no name to change", birdcfg.Span{})
		return
	}
	if !u.newNameWritable(object, draft.Name) || !u.bgpTemplateBodyValid(draft, object) {
		return
	}
	if _, err := birdcfg.RestoreConfigSecretMasks("", draft.Body); err != nil {
		u.block(object, "body", reasonMaskedSecret, birdcfg.Span{})
		return
	}
	file, ok := u.filterTargetFile(draft.File, object)
	if !ok {
		return
	}
	block := bgpTemplateText(draft)
	if draft.Head != nil {
		body := strings.Trim(draft.Body, "\r\n")
		if problem := headProblem(TemplateBlock, draft.Name, *draft.Head, body); problem != "" {
			u.block(object, "head", problem, birdcfg.Span{})
			return
		}
		block = DeclaredBlockText(*draft.Head, body)
	}
	if draft.Parent == "" {
		if anchor, ok := beforeFirstBGPSession(file); ok {
			u.insert(anchor, block+"\n")
			return
		}
	}
	u.appendBlock(file, block)
}

func (u *draftBuilder) changeBGPTemplate(draft BGPTemplateDraft, object string, ref blockRef) {
	switch draft.Kind {
	case ChangeDelete:
		if draft.SetName != nil {
			u.block(object, "name", "a delete carries no name to change", birdcfg.Span{})
			return
		}
		if u.index.usedByAnother(draft.Name) {
			u.block(object, "", reasonNameInUse, ref.node.Span)
			return
		}
		u.edits = append(u.edits, deleteStatement(ref))
	case ChangeUpdate:
		if !u.renameBGPTemplate(draft, object, ref) {
			return
		}
		open, closeAt, ok := blockBodyOffsets(ref.source(), ref.node)
		if !ok {
			u.block(object, "", reasonBlockNoBody, ref.node.Span)
			return
		}
		if !u.bgpTemplateBodyValid(draft, object) {
			return
		}
		body, err := birdcfg.RestoreConfigSecretMasks(ref.source()[open+1:closeAt], BGPTemplateDraftBody(draft))
		if err != nil {
			u.block(object, "body", err.Error(), ref.node.Span)
			return
		}
		if draft.Head != nil {
			name := draft.Name
			if draft.SetName != nil {
				name = *draft.SetName
			}
			if !u.writeHead(ref, TemplateBlock, name, *draft.Head, body, object) {
				return
			}
		}
		u.edits = append(u.edits, birdcfg.Edit{Span: editSpan(ref.file.Source.Path, open+1, closeAt), Text: body})
	default:
		u.block(object, "", reasonKindUnknown, ref.node.Span)
	}
}

func (u *draftBuilder) bgpTemplateBodyValid(draft BGPTemplateDraft, object string) bool {
	if draft.Parent != "" && validateDraftValue(valueWord, draft.Parent) != "" {
		u.block(object, "template", reasonTemplateHead, birdcfg.Span{})
		return false
	}
	text := bgpTemplateText(draft)
	file, diagnostics := birdcfg.ParseFile("draft template", text)
	if len(diagnostics) == 0 && len(file.Nodes) == 1 && file.Nodes[0].Kind == birdcfg.NodeTemplate &&
		file.Nodes[0].Span.End.Offset == len(text) && isBlock(text, file.Nodes[0]) {
		return true
	}
	u.block(object, "body", "enter the options of one BGP template", birdcfg.Span{})
	return false
}

func bgpTemplateText(draft BGPTemplateDraft) string {
	head := "template bgp " + draft.Name
	if draft.Parent != "" {
		head += " from " + draft.Parent
	}
	return head + " {" + BGPTemplateDraftBody(draft) + "}"
}

func BGPTemplateDraftBody(draft BGPTemplateDraft) string {
	if draft.ExactBody {
		return draft.Body
	}
	return "\n" + draft.Body + "\n"
}

// BGPTemplateCloneBody omits authentication because a copy should not share credentials.
func BGPTemplateCloneBody(body string) (string, error) {
	file, diagnostics := birdcfg.ParseFile("clone template", body)
	if len(diagnostics) != 0 {
		return "", errors.New("could not read the template body for cloning")
	}
	var edits []birdcfg.Edit
	var walk func([]*birdcfg.Node) bool
	walk = func(nodes []*birdcfg.Node) bool {
		for _, node := range nodes {
			if node.Kind == birdcfg.NodeInclude {
				return false
			}
			if len(node.Head) == 0 {
				continue
			}
			if key := strings.Trim(node.Head[0].Text, "'"); key == "password" || key == "authentication" || key == "keys" || key == "key" || key == "passwords" {
				edits = append(edits, birdcfg.Edit{Span: node.Span})
			} else if !walk(node.Body) {
				return false
			}
		}
		return true
	}
	if !walk(file.Nodes) {
		return "", errors.New("cannot safely clone a template with includes: the included file may contain credentials")
	}
	cloned, err := birdcfg.ApplyEdits(file, edits)
	if err != nil {
		return "", errors.New("could not safely remove the template authentication statements")
	}
	return birdcfg.MaskConfigSecrets(cloned)
}

func BGPTemplateParts(src string, node *birdcfg.Node) (head, body, tail string, ok bool) {
	open, closeAt, ok := blockBodyOffsets(src, node)
	if !ok {
		return "", "", "", false
	}
	return src[node.Span.Start.Offset : open+1], src[open+1 : closeAt], src[closeAt:node.Span.End.Offset], true
}
