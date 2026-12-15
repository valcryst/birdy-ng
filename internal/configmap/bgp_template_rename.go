package configmap

import "github.com/valcryst/birdy-ng/internal/birdcfg"

// renameBGPTemplate rewrites the declaration and every BGP head that inherits from
// it. A name that appears in any other place stays refused, because a draft cannot
// know what that other statement meant by it.
func (u *draftBuilder) renameBGPTemplate(draft BGPTemplateDraft, object string, ref blockRef) bool {
	if draft.SetName == nil || *draft.SetName == draft.Name {
		return true
	}
	target := *draft.SetName
	if !u.newNameWritable(object, target) {
		return false
	}
	current, _, ok := bgpIdentity(ref.node)
	if !ok || current == "" {
		u.block(object, "name", reasonAnonymous, ref.node.Span)
		return false
	}
	spans := []birdcfg.Span{statementTokens(ref.node)[2].Span}
	for _, file := range u.index.files {
		for _, node := range file.Nodes {
			if node.Kind != birdcfg.NodeProtocol && node.Kind != birdcfg.NodeTemplate {
				continue
			}
			_, parent, ok := bgpIdentity(node)
			if !ok || parent != current {
				continue
			}
			spans = append(spans, templateParentToken(node).Span)
		}
	}
	if u.index.uses[current] != len(spans) {
		u.block(object, "name", reasonNameInUse, ref.node.Span)
		return false
	}
	for _, span := range spans {
		u.edits = append(u.edits, birdcfg.Edit{Span: span, Text: target})
	}
	return true
}

func templateParentToken(node *birdcfg.Node) birdcfg.Token {
	tokens := statementTokens(node)
	for at := 3; at+1 < len(tokens); at++ {
		if tokens[at].Text == "from" {
			return tokens[at+1]
		}
	}
	return birdcfg.Token{}
}
