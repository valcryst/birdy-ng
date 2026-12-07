package configmap

import (
	"strings"

	"github.com/valcryst/birdy-ng/internal/birdcfg"
)

func blockBodyText(src string, node *birdcfg.Node) (string, bool) {
	open, closeAt, ok := blockBodyOffsets(src, node)
	if !ok {
		return "", false
	}
	return strings.Trim(src[open+1:closeAt], "\r\n"), true
}

// PeerBodyText excludes the declaration so a round trip cannot change the name or template.
func PeerBodyText(src string, node *birdcfg.Node) (string, bool) {
	return blockBodyText(src, node)
}

func (u *draftBuilder) createPeerBody(draft PeerDraft) {
	object := "peer " + draft.Name
	if !u.claim("peer:"+draft.Name, object, "") {
		return
	}
	if !u.newNameWritable(object, draft.Name) {
		return
	}
	if peerStatementsStated(draft) {
		u.block(object, "", reasonPeerBodyConflict, birdcfg.Span{})
		return
	}
	file, ok := u.peerTargetFile(draft)
	if !ok {
		return
	}
	head := peerHeader(draft) + " {"
	body, ok := u.peerBodyWritable(draft, head, "", object)
	if !ok {
		return
	}
	u.appendBlock(file, peerBodyBlockText(head, body))
}

func (u *draftBuilder) updatePeerBody(draft PeerDraft, ref blockRef) {
	object := "peer " + draft.Name
	if ref.node.Kind == birdcfg.NodeTemplate {
		u.block(object, "", reasonPeerBodyTemplate, ref.node.Span)
		return
	}
	if draft.SetName != nil || draft.SetTemplate != nil {
		u.block(object, "", reasonPeerBodyHead, ref.node.Span)
		return
	}
	if peerStatementsStated(draft) {
		u.block(object, "", reasonPeerBodyConflict, ref.node.Span)
		return
	}
	open, closeAt, ok := blockBodyOffsets(ref.source(), ref.node)
	if !ok {
		u.block(object, "", reasonBlockNoBody, ref.node.Span)
		return
	}
	head := ref.source()[ref.node.Span.Start.Offset : open+1]
	body, ok := u.peerBodyWritable(draft, head, ref.source()[open+1:closeAt], object)
	if !ok {
		return
	}
	u.edits = append(u.edits, birdcfg.Edit{
		Span: editSpan(ref.file.Source.Path, open+1, closeAt),
		Text: "\n" + body + "\n",
	})
}

func peerStatementsStated(draft PeerDraft) bool {
	if draft.Neighbor != nil && draft.CloneSource == nil {
		return true
	}
	if draft.RemoteAS != nil || draft.LocalAS != nil || peerSessionStated(draft) || len(draft.Channels) != 0 {
		return true
	}
	for _, option := range peerValueOptions(draft) {
		if option.value != nil {
			return true
		}
	}
	for _, option := range peerSwitchOptions(draft) {
		if option.value != nil {
			return true
		}
	}
	return false
}

func (u *draftBuilder) peerBodyWritable(draft PeerDraft, head, original, object string) (string, bool) {
	body, err := birdcfg.RestoreConfigSecretMasks(original, *draft.RawBody)
	if err != nil {
		u.block(object, "body", reasonMaskedSecret, birdcfg.Span{})
		return "", false
	}
	if problem := peerBodyProblem(draft.Name, head, body); problem != "" {
		u.block(object, "body", problem, birdcfg.Span{})
		return "", false
	}
	return body, true
}

func peerBodyProblem(name, head, body string) string {
	text := peerBodyBlockText(head, body)
	file, diagnostics := birdcfg.ParseFile("draft peer body", text)
	if len(diagnostics) != 0 {
		return reasonPeerBodySyntax
	}
	if len(file.Nodes) != 1 {
		return reasonPeerBodyEscape
	}
	blockName, _, named := bgpIdentity(file.Nodes[0])
	if !named || blockName != name {
		return reasonPeerBodyEscape
	}
	return ""
}

func peerBodyBlockText(head, body string) string {
	return head + "\n" + body + "\n}"
}

const (
	reasonPeerBodySyntax   = "the body does not parse as statements inside the block"
	reasonPeerBodyEscape   = "the body closes the block and writes outside it"
	reasonPeerBodyConflict = "a raw body carries the block's own statements, so a field beside it would write one of them twice"
	reasonPeerBodyHead     = "a raw body edit keeps the block's name and its from clause, which stand outside the braces"
	reasonPeerBodyTemplate = "a raw body edits protocol bgp blocks; a template bgp block carries its own body editor"
	reasonMaskedSecret     = "enter a new value for any masked secret"
)
