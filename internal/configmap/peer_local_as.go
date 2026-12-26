package configmap

import (
	"slices"

	"github.com/valcryst/birdy-ng/internal/birdcfg"
)

const localASField = "local as"

// applyLocalAS changes only the AS of a local statement, because an address or a port
// can stand on the same statement.
func (p *peerUpdate) applyLocalAS(draft PeerDraft) {
	value := draft.LocalASText
	if value == nil && !slices.Contains(draft.ClearOptions, localASField) {
		return
	}
	if value != nil {
		if problem := localASProblem(*value); problem != "" {
			p.builder.block(p.object, localASField, problem, birdcfg.Span{})
			return
		}
	}
	statements := slices.DeleteFunc(p.localStatements([]string{"local"}), func(node *birdcfg.Node) bool { return !statesLocalAS(node) })
	switch {
	case len(statements) > 1:
		p.builder.block(p.object, localASField, reasonDuplicateOption, statements[1].Span)
	case len(statements) == 1:
		p.rewriteLocalAS(statements[0], value)
	case value != nil:
		p.builder.insertStatement(p.ref, "local as "+*value+";", p.object, localASField)
	}
}

func (p *peerUpdate) rewriteLocalAS(node *birdcfg.Node, value *string) {
	tokens := statementTokens(node)
	at := slices.Index(tokenTexts(tokens), "as")
	if _, ok := localASValue(tokens, at); !ok {
		p.builder.block(p.object, localASField, reasonOptionShape, node.Span)
		return
	}
	if value != nil {
		if !p.refuseLaterInclude(node, localASField, statesLocalAS) {
			p.builder.edits = append(p.builder.edits, birdcfg.Edit{Span: tokens[at+1].Span, Text: *value})
		}
		return
	}
	if p.refuseAnyInclude(localASField, statesLocalAS) {
		return
	}
	if len(tokens) == 3 {
		p.builder.edits = append(p.builder.edits, deleteStatement(blockRef{file: p.ref.file, node: node}))
		return
	}
	span := editSpan(p.ref.file.Source.Path, tokens[at-1].Span.End.Offset, tokens[at+1].Span.End.Offset)
	p.builder.edits = append(p.builder.edits, birdcfg.Edit{Span: span})
}

func (d PeerDraft) localAS() *string {
	if d.LocalASText != nil {
		return d.LocalASText
	}
	return numberText(d.LocalAS)
}

func localASProblem(value string) string {
	if validateDraftValue(valueNumber, value) == "" {
		return ""
	}
	return validateDraftValue(valueWord, value)
}

func statesLocalAS(node *birdcfg.Node) bool {
	words := statementWords(node)
	return len(words) > 1 && words[0] == "local" && slices.Contains(words, "as")
}
