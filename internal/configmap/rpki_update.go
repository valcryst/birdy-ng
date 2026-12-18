package configmap

func (u *draftBuilder) updateRPKIChannels(draft RPKIServerDraft, ref blockRef, object string) {
	if draft.ROA4Table == nil && draft.ROA6Table == nil {
		return
	}
	if rpkiHeadInherits(ref.node) {
		u.block(object, "roa4/roa6", rpkiInheritedValues, ref.node.Span)
		return
	}
	roa4, roa6 := childStatements(ref, "roa4"), childStatements(ref, "roa6")
	if !keepsRPKIChannel(draft.ROA4Table, len(roa4) > 0) &&
		!keepsRPKIChannel(draft.ROA6Table, len(roa6) > 0) && len(childStatements(ref, "aspa")) == 0 {
		u.block(object, "roa4/roa6", "a protocol rpki must keep at least one channel", ref.node.Span)
		return
	}
	u.updateRPKIChannel(ref, object, "roa4", draft.ROA4Table)
	u.updateRPKIChannel(ref, object, "roa6", draft.ROA6Table)
}

func keepsRPKIChannel(table *string, present bool) bool {
	if table == nil {
		return present
	}
	return *table != ""
}

func (u *draftBuilder) updateRPKIChannel(ref blockRef, object, family string, table *string) {
	if table == nil {
		return
	}
	var channel RPKIROAChannel
	nodes := childStatements(ref, family)
	for _, node := range nodes {
		projectRPKIChannel(ref.source(), node, &channel)
	}
	if channel.Problem != "" {
		u.block(object, family, channel.Problem, channel.Span)
		return
	}
	if *table == "" {
		if len(nodes) == 0 {
			return
		}
		if channel.RemovalProblem != "" {
			u.block(object, family, channel.RemovalProblem, channel.Span)
			return
		}
		edit := deleteStatement(blockRef{file: ref.file, node: nodes[0]})
		// An inline insertion may sit between the removed channel and the closing brace.
		if anchor, ok := bodyInsertAnchor(ref); ok && anchor.offset >= channel.Span.End.Offset && anchor.offset < edit.Span.End.Offset {
			edit.Span.End = channel.Span.End
		}
		u.edits = append(u.edits, edit)
		return
	}
	if !u.checkRPKITable(family, *table, object, u.index.statementLimit(ref.node)) {
		return
	}
	statement := rpkiChannelStatement(family, *table)
	if len(nodes) == 0 {
		u.insertStatement(ref, statement, object, family)
		return
	}
	channelRef := blockRef{file: ref.file, node: nodes[0]}
	closeAt := closingBraceOffset(ref.source(), nodes[0])
	switch {
	case channel.Table.Origin != 0:
		u.replaceSpan(channelRef, channel.Table.Span, *table, object, family)
	case closeAt < 0:
		u.replaceSpan(channelRef, channel.Span, statement, object, family)
	case len(nodes[0].Body) == 0 && lineStartOffset(ref.source(), closeAt) == lineStartOffset(ref.source(), channel.Span.Start.Offset):
		anchor := insertAnchor{file: ref.file, offset: closeAt, after: " "}
		if ref.source()[closeAt-1] != ' ' && ref.source()[closeAt-1] != '\t' {
			anchor.before = " "
		}
		u.insert(anchor, "table "+*table+";")
	default:
		u.insertStatement(channelRef, "table "+*table+";", object, family)
	}
}
