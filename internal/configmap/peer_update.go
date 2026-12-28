package configmap

import (
	"slices"
	"strconv"

	"github.com/valcryst/birdy-ng/internal/birdcfg"
)

const sourceAddressField = "source address"

// valueOption is one peer or channel option birdy writes as "key value;". allowed lists
// the words BIRD takes for an option whose value is one of a fixed set; empty leaves the
// kind's own shape check alone. bare is what BIRD reads when the key stands without a
// value, empty for an option that needs one.
type valueOption struct {
	field   string
	key     []string
	kind    valueKind
	value   *string
	allowed []string
	bare    string
}

// peerUpdate is one peer or template block a draft changes.
type peerUpdate struct {
	builder  *draftBuilder
	ref      blockRef
	object   string
	template string
}

func (u *draftBuilder) applyPeers(peers []PeerDraft) {
	for _, draft := range peers {
		switch draft.Kind {
		case ChangeCreate:
			u.createPeer(draft)
		case ChangeUpdate:
			u.updatePeer(draft)
		case ChangeDelete:
			u.deletePeer(draft)
		default:
			u.block("peer "+draft.Name, "", reasonKindUnknown, birdcfg.Span{})
		}
	}
}

// peerRef returns the block a draft names: a protocol bgp, or a template bgp when
// the config has no peer of that name. Both carry a name a draft can address, and
// a name that means both is refused instead of guessed at.
func (u *draftBuilder) peerRef(name string) (blockRef, bool) {
	object := "peer " + name
	peers := u.index.blocks(declaration{kind: declareProtocol, proto: "bgp", name: name})
	templates := u.index.blocks(declaration{kind: declareTemplate, proto: "bgp", name: name})
	switch {
	case len(peers) == 1 && len(templates) == 0:
		return peers[0], true
	case len(peers) == 0 && len(templates) == 1:
		return templates[0], true
	case len(peers) == 1 && len(templates) == 1:
		u.block(object, "", reasonPeerAmbiguous, birdcfg.Span{})
	case len(peers) == 0 && len(templates) == 0:
		u.block(object, "", reasonPeerMissing, birdcfg.Span{})
	default:
		u.block(object, "", reasonNameDuplicate, firstBlockSpan(peers, templates))
	}
	return blockRef{}, false
}

func (u *draftBuilder) updatePeer(draft PeerDraft) {
	object := "peer " + draft.Name
	if !u.claim("peer:"+draft.Name, object, "") {
		return
	}
	if draft.Template != "" || draft.LocalAS != nil || draft.CloneSource != nil {
		u.block(object, "", reasonUpdateCreateField, birdcfg.Span{})
		return
	}
	if !peerDraftHasFields(draft) {
		u.block(object, "", reasonUpdateEmpty, birdcfg.Span{})
		return
	}
	ref, ok := u.peerRef(draft.Name)
	if !ok {
		return
	}
	if draft.RawBody != nil {
		u.updatePeerBody(draft, ref)
		return
	}
	peer := peerUpdate{builder: u, ref: ref, object: object, template: peerTemplate(ref)}
	if !peer.setTemplate(draft.SetTemplate) {
		return
	}
	if !peer.setName(draft.SetName) {
		return
	}
	peer.applyNeighbor(draft)
	peer.applyLocalAS(draft)
	peer.applyOptions(draft)
	peer.applyChannels(draft.Channels)
}

func (u *draftBuilder) deletePeer(draft PeerDraft) {
	object := "peer " + draft.Name
	if !u.claim("peer:"+draft.Name, object, "") {
		return
	}
	if peerDraftHasFields(draft) {
		u.block(object, "", reasonDeleteField, birdcfg.Span{})
		return
	}
	ref, ok := u.peerRef(draft.Name)
	if !ok {
		return
	}
	if u.index.usedByAnother(draft.Name) {
		u.block(object, "", reasonNameInUse, ref.node.Span)
		return
	}
	u.edits = append(u.edits, deleteStatement(ref))
}

func peerTemplate(ref blockRef) string {
	_, template, _ := bgpIdentity(ref.node)
	return template
}

// peerDraftHasFields reports a draft that states a value beside its peer's name, so a
// delete that carries one is refused instead of dropping it and an update that states
// nothing is refused as empty.
func peerDraftHasFields(draft PeerDraft) bool {
	return draft.RawBody != nil || draft.SetName != nil || draft.CloneSource != nil || draft.SetTemplate != nil || draft.Neighbor != nil || draft.LocalAS != nil || draft.LocalASText != nil || draft.RemoteAS != nil ||
		draft.SourceAddress != nil || draft.Password != nil || draft.Multihop != nil || draft.Description != nil ||
		len(draft.ClearOptions) != 0 || peerSessionStated(draft) || len(draft.Channels) != 0
}

func (p *peerUpdate) applyOptions(draft PeerDraft) {
	if draft.Password != nil && !p.passwordWritable() {
		return
	}
	for _, option := range slices.Concat(peerSessionOptions(draft), peerValueOptions(draft)) {
		switch {
		case option.value == nil:
			if slices.Contains(draft.ClearOptions, option.field) {
				p.clearOption(option)
			}
		case option.field == sourceAddressField:
			p.setSourceAddress(option)
		default:
			p.setValueOption(option)
		}
	}
}

func (p *peerUpdate) passwordWritable() bool {
	reason := p.builder.authFormRefusal(p.ref.node, p.template)
	if reason == "" {
		return true
	}
	p.builder.block(p.object, "password", reason, p.ref.node.Span)
	return false
}

// applyNeighbor changes only the address and the AS token, wherever the block states
// them. A port, a peer type and a define in place of the AS stay as written.
func (p *peerUpdate) applyNeighbor(draft PeerDraft) {
	if draft.Neighbor != nil {
		stated := func(parts neighborParts) bool { return parts.address != nil }
		if parts, ok := p.neighborStatement("neighbor", stated); !ok || !p.neighborAddress(*draft.Neighbor, parts.address.Span) {
			return
		}
	}
	if draft.RemoteAS != nil {
		stated := func(parts neighborParts) bool { return parts.statesAS }
		if parts, ok := p.neighborStatement("remote as", stated); ok {
			p.neighborAS(draft.RemoteAS, parts)
		}
	}
}

// neighborStatement finds the one neighbor statement that carries a part.
func (p *peerUpdate) neighborStatement(field string, carries func(neighborParts) bool) (neighborParts, bool) {
	var found neighborParts
	var stated *birdcfg.Node
	for _, node := range p.localStatements([]string{"neighbor"}) {
		parts := readNeighbor(node)
		if !carries(parts) {
			continue
		}
		if stated != nil {
			p.builder.block(p.object, field, reasonDuplicateOption, node.Span)
			return found, false
		}
		found, stated = parts, node
	}
	if stated == nil {
		p.builder.block(p.object, field, reasonNeighborInherited, p.ref.node.Span)
		return found, false
	}
	return found, !p.refuseLaterInclude(stated, field, statesKey([]string{"neighbor"}))
}

func (p *peerUpdate) neighborAddress(address string, span birdcfg.Span) bool {
	if problem := validateDraftValue(valueAddress, address); problem != "" {
		p.builder.block(p.object, "neighbor", problem, birdcfg.Span{})
		return false
	}
	p.builder.edits = append(p.builder.edits, birdcfg.Edit{Span: span, Text: address})
	return true
}

func (p *peerUpdate) neighborAS(remoteAS *int64, parts neighborParts) {
	if parts.as == nil {
		p.builder.block(p.object, "remote as", reasonRemoteAS, parts.span)
		return
	}
	text := numberText(remoteAS)
	if problem := validateDraftValue(valueNumber, *text); problem != "" {
		p.builder.block(p.object, "remote as", problem, parts.as.Span)
		return
	}
	p.builder.edits = append(p.builder.edits, birdcfg.Edit{Span: parts.as.Span, Text: *text})
}

// A derived session can inherit authentication from its template, and either block
// can take it from an include.
func (u *draftBuilder) authFormRefusal(block *birdcfg.Node, template string) string {
	var own []*birdcfg.Node
	if block != nil {
		own = block.Body
	}
	files := make(map[*birdcfg.File]bool)
	if reason := authStatementsRefusal(own, files); reason != "" {
		return reason
	}
	seen := make(map[string]bool)
	for template != "" && !seen[template] {
		seen[template] = true
		refs := u.index.blocks(declaration{kind: declareTemplate, proto: "bgp", name: template})
		if len(refs) != 1 {
			return ""
		}
		if reason := authStatementsRefusal(refs[0].node.Body, files); reason != "" {
			return reason
		}
		_, parent, _ := bgpIdentity(refs[0].node)
		template = parent
	}
	return ""
}

// BIRD pairs a plain password with MD5, not a TCP-AO key block.
func authStatementsRefusal(nodes []*birdcfg.Node, files map[*birdcfg.File]bool) string {
	for _, child := range nodes {
		for _, file := range child.Include {
			if files[file] {
				continue
			}
			files[file] = true
			if reason := authStatementsRefusal(file.Nodes, files); reason != "" {
				return reason
			}
		}
		words := statementWords(child)
		if len(words) == 0 {
			continue
		}
		switch words[0] {
		case "keys":
			return reasonAuthKeys
		case "authentication":
			if len(words) != 2 || words[1] != "md5" {
				return reasonAuthType
			}
		}
	}
	return ""
}

// peerValueOptions lists the peer options birdy writes as one value statement, in
// the order a created block writes them.
func peerValueOptions(draft PeerDraft) []valueOption {
	return []valueOption{
		{field: sourceAddressField, key: []string{"source", "address"}, kind: valueAddress, value: draft.SourceAddress},
		{field: "password", key: []string{"password"}, kind: valueQuoted, value: draft.Password},
		{field: "multihop", key: []string{"multihop"}, kind: valueNumber, value: numberText(draft.Multihop)},
		{field: "description", key: []string{"description"}, kind: valueQuoted, value: draft.Description},
	}
}

// numberText spells a draft number as the config spells it, and nil when the draft
// leaves the option alone.
func numberText(value *int64) *string {
	if value == nil {
		return nil
	}
	text := strconv.FormatInt(*value, 10)
	return &text
}

// optionText renders one value option as a statement, or names why the draft value
// cannot stand in the config.
func (o valueOption) optionText() (string, string) {
	if problem := o.valueProblem(); problem != "" {
		return "", problem
	}
	if o.field == "multihop" && *o.value == "0" {
		return DirectSession + ";", ""
	}
	if o.field == allowLocalASField && *o.value == LocalASUnlimited {
		return statementFromWords(o.key...) + ";", ""
	}
	return statementFromWords(o.key...) + " " + renderedValue(o.kind, *o.value) + ";", ""
}

// valueProblem names why the draft value cannot stand in the config as this option: the
// shape its kind demands, and the words BIRD takes for an option that accepts only a
// fixed set.
func (o valueOption) valueProblem() string {
	if o.field == allowLocalASField && *o.value == LocalASUnlimited {
		return ""
	}
	if problem := validateDraftValue(o.kind, *o.value); problem != "" {
		return problem
	}
	if len(o.allowed) != 0 && !slices.Contains(o.allowed, *o.value) {
		return reasonValueChoice
	}
	return ""
}

func statementFromWords(words ...string) string {
	text := ""
	for at, word := range words {
		if at != 0 {
			text += " "
		}
		text += word
	}
	return text
}

func (p *peerUpdate) setValueOption(option valueOption) {
	statement, problem := option.optionText()
	if problem != "" {
		p.builder.block(p.object, option.field, problem, birdcfg.Span{})
		return
	}
	statements := p.optionStatements(option)
	switch len(statements) {
	case 0:
		p.builder.insertStatement(p.ref, statement, p.object, option.field)
	case 1:
		if !option.statementShape(statements[0]) {
			p.builder.block(p.object, option.field, reasonOptionShape, statements[0].Span)
			return
		}
		if p.refuseLaterInclude(statements[0], option.field, statesValueOption(option)) {
			return
		}
		p.rewrite(statements[0], statement, option.field)
	default:
		p.builder.block(p.object, option.field, reasonDuplicateOption, statements[1].Span)
	}
}

// clearOption removes the block's own statement of an option. A shape birdy does not
// write stays, because it may carry more than the option the draft names.
func (p *peerUpdate) clearOption(option valueOption) {
	statements := p.optionStatements(option)
	switch {
	case len(statements) == 0:
		return
	case len(statements) > 1:
		p.builder.block(p.object, option.field, reasonDuplicateOption, statements[1].Span)
		return
	case !option.statementShape(statements[0]):
		p.builder.block(p.object, option.field, reasonOptionShape, statements[0].Span)
		return
	}
	if p.refuseAnyInclude(option.field, statesValueOption(option)) {
		return
	}
	p.builder.edits = append(p.builder.edits, deleteStatement(blockRef{file: p.ref.file, node: statements[0]}))
}

// statementShape accepts the statement birdy writes back, and for a switch the bare key
// BIRD reads as on, so changing it rewrites that one statement instead of adding a
// second one beside it.
func (o valueOption) statementShape(node *birdcfg.Node) bool {
	if node.Braced {
		return false
	}
	if o.field == "multihop" && slices.Equal(statementWords(node), []string{DirectSession}) {
		return true
	}
	if statementHasShape(node, len(o.key)+1) {
		return true
	}
	return o.bare != "" && statementHasShape(node, len(o.key))
}

// setSourceAddress edits the address of a "local IP ..." statement in place, because
// BIRD stores it in the same field as "source address" and a second statement would
// leave two spellings of one setting. Only the address token changes, so an AS or port
// on that statement survives.
func (p *peerUpdate) setSourceAddress(option valueOption) {
	var addresses []birdcfg.Token
	var stated *birdcfg.Node
	for _, node := range p.localStatements([]string{"local"}) {
		for _, token := range localAddressTokens(node) {
			addresses, stated = append(addresses, token), node
		}
	}
	if len(addresses) == 0 {
		p.setValueOption(option)
		return
	}
	if len(addresses) > 1 || len(p.localStatements(option.key)) != 0 {
		p.builder.block(p.object, option.field, reasonDuplicateOption, addresses[0].Span)
		return
	}
	if problem := validateDraftValue(option.kind, *option.value); problem != "" {
		p.builder.block(p.object, option.field, problem, addresses[0].Span)
		return
	}
	if p.refuseLaterInclude(stated, option.field, statesValueOption(option)) {
		return
	}
	p.builder.edits = append(p.builder.edits, birdcfg.Edit{Span: addresses[0].Span, Text: *option.value})
}

// localAddressTokens returns the addresses a "local" statement names.
func localAddressTokens(node *birdcfg.Node) []birdcfg.Token {
	tokens := statementTokens(node)
	if len(tokens) == 0 || tokens[0].Text != "local" {
		return nil
	}
	var addresses []birdcfg.Token
	for _, token := range tokens[1:] {
		if token.Kind == birdcfg.TokenIPv4 || token.Kind == birdcfg.TokenIPv6 {
			addresses = append(addresses, token)
		}
	}
	return addresses
}

// rewrite replaces one statement of the block with the text the draft asks for. The
// statement's indentation and a comment on its line stay where they are, because
// neither is part of its span.
func (p *peerUpdate) rewrite(node *birdcfg.Node, statement, field string) {
	ref := blockRef{file: p.ref.file, node: node}
	p.builder.replaceSpan(ref, node.Span, statement, p.object, field)
}

// localStatements returns the block's own statements that set one option, in source
// order. A statement whose words begin with the key belongs to it, so "import
// limit" and "import filter" are found by the word they share.
func (p *peerUpdate) localStatements(key []string) []*birdcfg.Node {
	var statements []*birdcfg.Node
	for _, child := range p.ref.node.Body {
		if wordsStartWith(statementWords(child), key) {
			statements = append(statements, child)
		}
	}
	return statements
}

// optionStatements also finds "direct" for a hop count: beside a new "multihop" it would
// be a second value for the same field.
func (p *peerUpdate) optionStatements(option valueOption) []*birdcfg.Node {
	statements := p.localStatements(option.key)
	if option.field == "multihop" {
		statements = append(statements, p.localStatements([]string{DirectSession})...)
	}
	return statements
}

func firstBlockSpan(refs ...[]blockRef) birdcfg.Span {
	for _, set := range refs {
		if len(set) != 0 {
			return set[0].node.Span
		}
	}
	return birdcfg.Span{}
}
