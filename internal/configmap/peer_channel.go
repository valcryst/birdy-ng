package configmap

import (
	"strconv"
	"strings"

	"github.com/valcryst/birdy-ng/internal/birdcfg"
)

// channelEdit is one channel a draft changes: the peer's own block for that family
// when it has one, and the statements the draft adds to it. An added statement is
// either written into the peer's own channel block or, when the peer inherits the
// channel from a template, into a block that overrides only what the draft changes.
type channelEdit struct {
	peer     *peerUpdate
	family   string
	block    blockRef
	hasBlock bool
	added    []string

	// readLimit is the reading position every statement of the channel is
	// written at, see configIndex.statementLimit.
	readLimit int

	// base is the block whose channel options BIRD applies when the channel has no
	// block of its own yet: the template a new peer declares from.
	base *birdcfg.Node

	// reflowInline marks a channel block written on one line. Adding a statement
	// rewrites the whole body multiline, because appending at the closing brace
	// would grow that line without bound.
	reflowInline bool
	replaced     map[*birdcfg.Node]string
	removed      map[*birdcfg.Node]bool
}

func (p *peerUpdate) applyChannels(drafts []ChannelDraft) {
	for _, draft := range drafts {
		if !channelFamily(draft.Family) {
			p.builder.block(p.object, "channel", reasonChannelFamily, birdcfg.Span{})
			continue
		}
		if !p.builder.claim("channel:"+p.object+"/"+draft.Family, p.object, "channel "+draft.Family) {
			continue
		}
		p.applyChannel(draft)
	}
}

func (p *peerUpdate) applyChannel(draft ChannelDraft) {
	if draft.ImportKeepFiltered {
		p.builder.block(p.object, "channel "+draft.Family, reasonUpdateCreateField, birdcfg.Span{})
		return
	}
	channel := channelEdit{peer: p, family: draft.Family, readLimit: p.builder.index.statementLimit(p.ref.node)}
	if draft.conflictsWithRemoval() {
		p.builder.block(p.object, "channel "+draft.Family, reasonRemoveAndSet, birdcfg.Span{})
		return
	}
	blocks := p.localChannels(draft.Family)
	if len(blocks) > 1 {
		p.builder.block(p.object, "channel "+draft.Family, reasonDuplicateOption, blocks[1].node.Span)
		return
	}
	if len(blocks) == 1 {
		channel.block, channel.hasBlock = blocks[0], true
		channel.reflowInline = inlineChannelBlock(channel.block.source(), channel.block.node)
	}
	if draft.Present != nil && !*draft.Present {
		p.removeChannel(channel)
		return
	}
	if !p.builder.directionsWritable(p.object, p.ref.node, draft.Family, draft) {
		return
	}
	if !p.builder.limitsWritable(p.object, p.ref.node, draft) {
		return
	}
	if !channel.setFilter("import", draft.Import) || !channel.setFilter("export", draft.Export) ||
		!channel.setChain("import", draft.ImportChain) || !channel.setChain("export", draft.ExportChain) ||
		!channel.setLimits(draft) || !channel.setNextHopSelf(draft.NextHopSelf) || !channel.setKeepFiltered(draft.SetImportKeepFiltered) ||
		!channel.removeOptions(draft) {
		return
	}
	if draft.Present != nil && *draft.Present && !channel.hasBlock && len(channel.added) == 0 {
		p.builder.insertStatement(p.ref, draft.Family+";", p.object, "channel "+draft.Family)
		return
	}
	channel.write()
}

func (p *peerUpdate) removeChannel(channel channelEdit) {
	if p.inheritsChannel(channel.family) {
		p.builder.block(p.object, "channel "+channel.family, "remove the channel from its template to disable it", p.ref.node.Span)
		return
	}
	if channel.hasBlock {
		p.builder.edits = append(p.builder.edits, deleteStatement(channel.block))
	}
}

func (p *peerUpdate) inheritsChannel(family string) bool {
	for _, template := range p.builder.projection.PeerTemplates {
		if template.Name != p.template {
			continue
		}
		for _, channel := range template.Channels {
			if channel.Family == family {
				return true
			}
		}
	}
	return false
}

func (d ChannelDraft) conflictsWithRemoval() bool {
	if (d.RemoveImport && (d.Import != nil || d.ImportChain != nil)) ||
		(d.RemoveExport && (d.Export != nil || d.ExportChain != nil)) ||
		(d.RemoveNextHopSelf && d.NextHopSelf != nil) {
		return true
	}
	if (d.Import != nil && d.ImportChain != nil) || (d.Export != nil && d.ExportChain != nil) {
		return true
	}
	for _, direction := range limitDirections {
		if d.LimitRemoved(direction) && !d.LimitDraft(direction).Empty() {
			return true
		}
	}
	return false
}

// removeOptions deletes the statements the draft takes out of the channel's own
// block. Setting and removing an option are mutually exclusive, so the edits never
// touch the same statement.
func (c *channelEdit) removeOptions(draft ChannelDraft) bool {
	if draft.RemoveImport && !c.removeFilter("import") {
		return false
	}
	if draft.RemoveExport && !c.removeFilter("export") {
		return false
	}
	for _, direction := range limitDirections {
		if draft.LimitRemoved(direction) && !c.removeLimit(direction) {
			return false
		}
	}
	return !draft.RemoveNextHopSelf || c.removeNextHopSelf()
}

// localChannels returns the peer's blocks for a family. Only a head that is the
// family word alone counts: "ipv4 multicast" and the other variants are channels
// of their own that a unicast draft must never edit.
func (p *peerUpdate) localChannels(family string) []blockRef {
	var blocks []blockRef
	for _, child := range p.ref.node.Body {
		if words := statementWords(child); len(words) == 1 && words[0] == family {
			blocks = append(blocks, blockRef{file: p.ref.file, node: child})
		}
	}
	return blocks
}

// write schedules the statements the draft adds. A peer's own channel block takes
// them one by one; a channel the peer has not written itself becomes a block of its
// own, which overrides the template's options and keeps the rest inherited. A bare
// "ipv4;" channel becomes the block that carries them.
func (c *channelEdit) write() {
	if c.reflowInline {
		c.writeInline()
		return
	}
	if len(c.added) == 0 {
		return
	}
	indent := bodyIndent(c.peer.ref)
	if !c.hasBlock {
		c.peer.builder.insertStatement(c.peer.ref, channelBlockText(c.family, c.added, indent), c.peer.object, "channel "+c.family)
		return
	}
	if !isBlock(c.block.source(), c.block.node) {
		c.peer.rewrite(c.block.node, channelBlockText(c.family, c.added, indent), "channel "+c.family)
		return
	}
	for _, statement := range c.added {
		c.peer.builder.insertStatement(c.block, indentContinuation(statement, bodyIndent(c.block)), c.peer.object, "channel "+c.family)
	}
}

// writeInline either keeps an inline block on one line when the draft only rewrites
// or removes what it already states, or rewrites its body multiline so added
// statements do not extend that line.
func (c *channelEdit) writeInline() {
	if len(c.added) == 0 {
		c.flushInlineEdits()
		return
	}
	src := c.block.source()
	open, closeAt, ok := blockBodyOffsets(src, c.block.node)
	if !ok {
		return
	}
	outer := lineIndent(src, c.block.node.Span.Start.Offset)
	inner := outer + "  "
	lines := make([]string, 0, len(c.block.node.Body)+len(c.added))
	for _, child := range c.block.node.Body {
		if c.removed[child] {
			continue
		}
		if text, ok := c.replaced[child]; ok {
			lines = append(lines, indentLines(text, inner))
			continue
		}
		// Continuation lines of an existing statement already carry the indentation
		// they keep in the multiline block; only its first line sat behind the brace.
		lines = append(lines, inner+src[child.Span.Start.Offset:child.Span.End.Offset])
	}
	for _, statement := range c.added {
		lines = append(lines, indentLines(statement, inner))
	}
	text := "\n" + strings.Join(lines, "\n") + "\n" + outer
	c.peer.builder.edits = append(c.peer.builder.edits, birdcfg.Edit{
		Span: editSpan(c.peer.ref.file.Source.Path, open+1, closeAt),
		Text: text,
	})
}

func (c *channelEdit) flushInlineEdits() {
	src := c.block.source()
	for node, statement := range c.replaced {
		indent := lineIndent(src, node.Span.Start.Offset)
		c.peer.builder.edits = append(c.peer.builder.edits, birdcfg.Edit{
			Span: node.Span,
			Text: indentContinuation(statement, indent),
		})
	}
	for node := range c.removed {
		ref := blockRef{file: c.peer.ref.file, node: node}
		c.peer.builder.edits = append(c.peer.builder.edits, deleteStatement(ref))
	}
}

// inlineChannelBlock reports whether a channel block shares its closing brace line
// with its statements and carries no loose comment between them.
func inlineChannelBlock(src string, node *birdcfg.Node) bool {
	open, closeAt, ok := blockBodyOffsets(src, node)
	if !ok || strings.TrimSpace(src[lineStartOffset(src, closeAt):closeAt]) == "" {
		return false
	}
	cursor := open + 1
	for _, child := range node.Body {
		if child.Span.Start.Offset < cursor || child.Span.End.Offset > closeAt || hasComment(src, cursor, child.Span.Start.Offset) {
			return false
		}
		cursor = child.Span.End.Offset
	}
	return !hasComment(src, cursor, closeAt)
}

func hasComment(src string, start, end int) bool {
	if start < 0 || end > len(src) || end < start {
		return true
	}
	text := src[start:end]
	return strings.Contains(text, "#") || strings.Contains(text, "/*")
}

// replaceStatement schedules a replacement inside the channel block. An inline
// block holds it until write knows whether the draft also adds statements.
func (c *channelEdit) replaceStatement(node *birdcfg.Node, statement, field string) {
	src := c.block.source()
	if !c.reflowInline {
		indent := lineIndent(src, node.Span.Start.Offset)
		c.peer.rewrite(node, indentContinuation(statement, indent), field)
		return
	}
	if carriesComment(src, node.Span) {
		c.peer.builder.block(c.peer.object, field, reasonCommentInSpan, node.Span)
		return
	}
	if c.replaced == nil {
		c.replaced = make(map[*birdcfg.Node]string)
	}
	c.replaced[node] = statement
}

// channelBlockText renders a channel block whose first line the caller indents. The
// statement lines and the closing brace carry the channel's own indentation
// themselves, which keeps a caller that only indents the first line correct. A
// statement of several lines indents its continuation lines the same way, so an
// inline filter reads as code and not as one long line.
func channelBlockText(family string, statements []string, indent string) string {
	inner := indent + "  "
	var out strings.Builder
	out.WriteString(family + " {\n")
	for _, statement := range statements {
		out.WriteString(indentLines(statement, inner) + "\n")
	}
	out.WriteString(indent + "};")
	return out.String()
}

// indentLines writes the first line of a statement with its indent and every further
// line behind the same one.
func indentLines(statement, prefix string) string {
	return prefix + indentContinuation(statement, prefix)
}

// indentContinuation leaves the first line alone and gives every further line of a
// statement the indent the statement's own line carries.
func indentContinuation(statement, prefix string) string {
	if prefix == "" {
		return statement
	}
	return strings.ReplaceAll(statement, "\n", "\n"+prefix)
}

// setFilter writes one direction of a channel: the option that names a filter, not
// the "import limit" or "import keep filtered" statement beside it.
func (c *channelEdit) setFilter(direction string, ref *ChannelFilterRef) bool {
	if ref == nil {
		return true
	}
	field := c.family + " " + direction
	text, problem := filterOptionText(*ref)
	if problem != "" {
		c.peer.builder.block(c.peer.object, field, problem, birdcfg.Span{})
		return false
	}
	if ref.Mode == FilterNamed && !c.peer.builder.resolveFilter(filterBinding{
		object: c.peer.object, field: field, name: ref.Name, family: c.family, direction: direction, limit: c.readLimit,
	}) {
		return false
	}
	return c.writePolicy(direction, direction+" "+text+";", field)
}

// setChain writes one direction of a channel from an inline chain: the statement the
// draft rendered replaces the one the channel states, or is added when it states none.
func (c *channelEdit) setChain(direction string, chain *ChannelChainDraft) bool {
	if chain == nil {
		return true
	}
	field := c.family + " " + direction
	if problem := channelChainProblem(c.family, direction, *chain); problem != "" {
		c.peer.builder.block(c.peer.object, field, problem, birdcfg.Span{})
		return false
	}
	for _, name := range chain.Functions {
		if !c.peer.builder.resolveChainFunction(c.peer.object, field, name, c.family, direction, c.readLimit) {
			return false
		}
	}
	return c.writePolicy(direction, channelChainText(direction, *chain), field)
}

// writePolicy writes one direction's option: over the statement the channel states
// itself, or as a statement the channel block gains.
func (c *channelEdit) writePolicy(direction, statement, field string) bool {
	nodes := c.policyStatements(direction)
	if len(nodes) == 0 {
		c.added = append(c.added, statement)
		return true
	}
	if classifyDirectionStatement(c.block.source(), c.family, nodes[0]).form == formInlineChain {
		return c.replaceChain(nodes[0], statement, InlineChainComment(c.family, direction), field)
	}
	c.replaceStatement(nodes[0], statement, field)
	return true
}

// directionsWritable checks the directions a draft changes, and only those: the
// peer's template chain has to resolve, and the statement BIRD applies, the
// channel's own or the template's, has to be a plain all, none or filter NAME.
// An override written on a guess could contradict what the config says elsewhere.
// A create passes the template's node, whose statement BIRD applies or merges with
// the new one.
func (u *draftBuilder) directionsWritable(object string, node *birdcfg.Node, family string, draft ChannelDraft) bool {
	writable := true
	if draft.Import != nil || draft.ImportChain != nil || draft.RemoveImport {
		writable = u.policyWritable(object, node, family, "import") && writable
	}
	if draft.Export != nil || draft.ExportChain != nil || draft.RemoveExport {
		writable = u.policyWritable(object, node, family, "export") && writable
	}
	return writable
}

// policyWritable applies the one rule an edit and a create share: the policy BIRD
// ends up with for a direction, read from the projection of the block that supplies
// it, has to be a plain all, none or filter NAME.
func (u *draftBuilder) policyWritable(object string, node *birdcfg.Node, family, direction string) bool {
	field := family + " " + direction
	session, ok := u.projectedSession(node)
	if !ok {
		u.block(object, field, reasonBlockNoBody, node.Span)
		return false
	}
	if session.InheritanceProblem != "" {
		u.block(object, field, session.InheritanceProblem, session.Span)
		return false
	}
	if verdict := session.channelPolicy(family, direction); verdict.Issue != PolicyIssueNone {
		u.block(object, field, verdict.Construct.Reason, verdict.Construct.Span)
		return false
	}
	return true
}

// policyStatements returns the statements of the channel's own block that set the
// direction's policy; policyWritable has already ruled out every form but one
// plain statement.
func (c *channelEdit) policyStatements(direction string) []*birdcfg.Node {
	if !c.hasBlock {
		return nil
	}
	var nodes []*birdcfg.Node
	for _, child := range c.block.node.Body {
		if statement := classifyDirectionStatement(c.block.source(), c.family, child); statement.direction == direction && statement.form != formNotPolicy {
			nodes = append(nodes, child)
		}
	}
	return nodes
}

// filterOptionText returns the option text of a filter reference, or names why
// the reference cannot be written.
func filterOptionText(ref ChannelFilterRef) (string, string) {
	switch ref.Mode {
	case FilterNamed:
		if problem := validateDraftValue(valueWord, ref.Name); problem != "" {
			return "", problem
		}
	case FilterAll, FilterNone:
		if ref.Name != "" {
			return "", reasonChannelFilterRef
		}
	default:
		return "", reasonChannelFilterRef
	}
	return ref.CanonicalText(), ""
}

// removeFilter deletes the channel's own import or export statement. policyWritable
// has already ruled out every form but one plain statement, so no filter code is
// ever deleted.
func (c *channelEdit) removeFilter(direction string) bool {
	field := c.family + " " + direction
	nodes := c.policyStatements(direction)
	if len(nodes) == 0 {
		c.peer.builder.block(c.peer.object, field, reasonRemoveNothing, birdcfg.Span{})
		return false
	}
	if !c.ebgpPolicyRemains(direction) {
		return false
	}
	return c.removeStatement(nodes[0], field, InlineChainComment(c.family, direction))
}

// removeStatement deletes one statement of the channel's own block. marker names the one
// comment that may stand in it: an inline chain birdy wrote carries its own marker line,
// which is no comment an operator added, so a chain the form shows as rows can be taken
// out again.
func (c *channelEdit) removeStatement(node *birdcfg.Node, field, marker string) bool {
	ref := blockRef{file: c.peer.ref.file, node: node}
	if !chainCommentsOnly(ref.source(), node.Span, marker) && carriesComment(ref.source(), node.Span) {
		c.peer.builder.block(c.peer.object, field, reasonCommentInSpan, node.Span)
		return false
	}
	if c.reflowInline {
		if c.removed == nil {
			c.removed = make(map[*birdcfg.Node]bool)
		}
		c.removed[node] = true
		return true
	}
	c.peer.builder.edits = append(c.peer.builder.edits, deleteStatement(ref))
	return true
}

// ebgpPolicyRemains refuses to delete a policy statement when the session is
// provably eBGP and no template statement takes its place: BIRD 3 rejects an eBGP
// channel without an explicit policy and has no default to fall back on. Like
// ebgpPolicyStated it speaks only for a session it reads in full; a symbolic AS, an
// include or an unresolved template leave the verdict to the check BIRD runs on the
// candidate.
func (c *channelEdit) ebgpPolicyRemains(direction string) bool {
	p := c.peer
	session, ok := p.builder.projectedSession(p.ref.node)
	if !ok || session.RemoteAS.Origin == OriginUnsupported {
		return true
	}
	remoteAS, err := strconv.ParseInt(session.RemoteAS.Value, 10, 64)
	if err != nil {
		return true
	}
	var template *birdcfg.Node
	var inherited PolicyBlock
	if p.template != "" {
		refs := p.builder.index.blocks(declaration{kind: declareTemplate, proto: "bgp", name: p.template})
		if len(refs) != 1 {
			return true
		}
		templateSession, ok := p.builder.projectedSession(refs[0].node)
		if !ok || templateSession.InheritanceProblem != "" || templateSession.policyHidden != nil {
			return true
		}
		template, inherited = refs[0].node, templateSession.channelPolicy(c.family, direction)
	}
	if !providesEBGP(remoteAS, p.ref.node, template) {
		return true
	}
	if inherited.Issue == PolicyIssueNone && !inherited.stated {
		p.builder.block(p.object, c.family+" "+direction, reasonEBGPPolicyRemoval, birdcfg.Span{})
		return false
	}
	return true
}
