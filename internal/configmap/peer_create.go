package configmap

import (
	"slices"
	"strconv"
	"strings"

	"github.com/valcryst/birdy-ng/internal/birdcfg"
)

func (u *draftBuilder) createPeer(draft PeerDraft) {
	if draft.SetTemplate != nil {
		u.block("peer "+draft.Name, "template", "use Template when creating a peer", birdcfg.Span{})
		return
	}
	if draft.SetName != nil {
		u.block("peer "+draft.Name, "name", "a create has no name to change", birdcfg.Span{})
		return
	}
	if draft.CloneSource != nil {
		u.clonePeer(draft)
		return
	}
	if draft.RawBody != nil {
		u.createPeerBody(draft)
		return
	}
	object := "peer " + draft.Name
	if !u.claim("peer:"+draft.Name, object, "") {
		return
	}
	if !u.newNameWritable(object, draft.Name) {
		return
	}
	file, ok := u.peerTargetFile(draft)
	if !ok {
		return
	}
	if draft.Password != nil {
		if reason := u.authFormRefusal(nil, draft.Template); reason != "" {
			u.block(object, "password", reason, birdcfg.Span{})
			return
		}
	}
	statements, ok := u.newPeerStatements(draft)
	if !ok {
		return
	}
	channels, ok := u.newPeerChannels(draft, u.index.endOfFileLimit(file))
	if !ok {
		return
	}
	u.appendBlock(file, renderConfigBlock(peerHeader(draft), slices.Concat(statements, channels)))
}

// newPeerStatements renders the statements of a new peer in the order a hand-written
// block keeps them, the neighbor first.
func (u *draftBuilder) newPeerStatements(draft PeerDraft) ([]string, bool) {
	neighbor, ok := u.neighborStatement(draft)
	if !ok {
		return nil, false
	}
	statements := []string{neighbor}
	if value := draft.localAS(); value != nil {
		if problem := localASProblem(*value); problem != "" {
			u.block("peer "+draft.Name, localASField, problem, birdcfg.Span{})
			return nil, false
		}
		statements = append(statements, "local as "+*value+";")
	}
	session, ok := u.newPeerSessionStatements(draft)
	if !ok {
		return nil, false
	}
	statements = append(statements, session...)
	for _, option := range peerValueOptions(draft) {
		if option.value == nil {
			continue
		}
		text, problem := option.optionText()
		if problem != "" {
			u.block("peer "+draft.Name, option.field, problem, birdcfg.Span{})
			return nil, false
		}
		statements = append(statements, text)
	}
	return statements, true
}

func (u *draftBuilder) newPeerSessionStatements(draft PeerDraft) ([]string, bool) {
	var statements []string
	for _, option := range peerSessionOptions(draft) {
		if option.value == nil {
			continue
		}
		text, problem := option.optionText()
		if problem != "" {
			u.block("peer "+draft.Name, option.field, problem, birdcfg.Span{})
			return nil, false
		}
		statements = append(statements, text)
	}
	return statements, true
}

// peerSessionOptions lists the session options a create writes and an edit may rewrite,
// in the order the block writes them. Each word set is one BIRD accepts for that option,
// so the one choice keeps one spelling in the config.
func peerSessionOptions(draft PeerDraft) []valueOption {
	return []valueOption{
		{field: "role", key: []string{"local", "role"}, kind: valueWord, value: draft.Role, allowed: peerSessionRoles},
		sessionSwitchOption("require roles", draft.RequireRoles),
		sessionSwitchOption("enforce first as", draft.EnforceFirstAS),
		{field: "graceful restart", key: []string{"graceful", "restart"}, kind: valueWord, value: draft.GracefulRestart, allowed: peerSessionGracefulRestart, bare: "on"},
		sessionSwitchOption("deterministic med", draft.DeterministicMED),
		{field: "hold time", key: []string{"hold", "time"}, kind: valueNumber, value: numberText(draft.HoldTime)},
		{field: "keepalive time", key: []string{"keepalive", "time"}, kind: valueNumber, value: numberText(draft.KeepaliveTime)},
		sessionSwitchOption("passive", draft.Passive),
		sessionSwitchOption("bfd", draft.BFD),
		sessionSwitchOption("ttl security", draft.TTLSecurity),
		sessionSwitchOption("rr client", draft.RRClient),
		sessionSwitchOption("rs client", draft.RSClient),
		{field: "interface", key: []string{"interface"}, kind: valueQuoted, value: draft.Interface},
		sessionSwitchOption("onlink", draft.Onlink),
		sessionSwitchOption("check link", draft.CheckLink),
		sessionSwitchOption("strict bind", draft.StrictBind),
		sessionSwitchOption("free bind", draft.FreeBind),
		{field: "connect retry time", key: []string{"connect", "retry", "time"}, kind: valueNumber, value: numberText(draft.ConnectRetryTime)},
		{field: "rr cluster id", key: []string{"rr", "cluster", "id"}, kind: valueRouterID, value: draft.RRClusterID},
		{field: allowLocalASField, key: []string{"allow", "local", "as"}, kind: valueNumber, value: draft.AllowLocalAS, bare: LocalASUnlimited},
	}
}

func sessionSwitchOption(statement string, value *bool) valueOption {
	return valueOption{field: statement, key: strings.Fields(statement), kind: valueWord, value: sessionSwitchText(value), allowed: peerSessionOnOff, bare: "on"}
}

// peerSessionRoles are the BGP roles RFC 9234 defines, peerSessionGracefulRestart the
// states BIRD takes for graceful restart and peerSessionOnOff the valued form of a
// switch.
var (
	peerSessionRoles           = []string{"provider", "rs_server", "rs_client", "customer", "peer"}
	peerSessionGracefulRestart = []string{"on", "off", "aware"}
	peerSessionOnOff           = []string{"on", "off"}
)

// peerSessionStated reports a draft that carries a session option, so a delete or a raw
// body that also states one is refused instead of dropping it.
func peerSessionStated(draft PeerDraft) bool {
	return slices.ContainsFunc(peerSessionOptions(draft), func(option valueOption) bool { return option.value != nil })
}

// sessionSwitchText spells a switch as the valued form, so the one a block turns off
// differs from the one it leaves unsaid.
func sessionSwitchText(value *bool) *string {
	if value == nil {
		return nil
	}
	text := "off"
	if *value {
		text = "on"
	}
	return &text
}

// neighborStatement renders the one statement a neighbor address and its AS share.
// Both are required: a new peer without a neighbor address has no session.
func (u *draftBuilder) neighborStatement(draft PeerDraft) (string, bool) {
	object := "peer " + draft.Name
	if draft.Neighbor == nil {
		u.block(object, "neighbor", reasonCreateNeedsNeighbor, birdcfg.Span{})
		return "", false
	}
	if problem := validateDraftValue(valueAddress, *draft.Neighbor); problem != "" {
		u.block(object, "neighbor", problem, birdcfg.Span{})
		return "", false
	}
	if draft.RemoteAS == nil {
		u.block(object, "remote as", reasonCreateNeedsRemoteAS, birdcfg.Span{})
		return "", false
	}
	as := strconv.FormatInt(*draft.RemoteAS, 10)
	if problem := validateDraftValue(valueNumber, as); problem != "" {
		u.block(object, "remote as", problem, birdcfg.Span{})
		return "", false
	}
	return "neighbor " + *draft.Neighbor + " as " + as + ";", true
}

func (u *draftBuilder) newPeerChannels(draft PeerDraft, readLimit int) ([]string, bool) {
	channels := make([]string, 0, len(draft.Channels))
	for _, channel := range draft.Channels {
		text, ok := u.newPeerChannel(draft, channel, readLimit)
		if !ok {
			return nil, false
		}
		channels = append(channels, text)
	}
	return channels, true
}

// newPeerChannel renders one channel of a new peer. A channel without options stays
// the bare "ipv4;" declaration, which is how the config states a session that takes
// every default.
func (u *draftBuilder) newPeerChannel(draft PeerDraft, channel ChannelDraft, readLimit int) (string, bool) {
	if !channelFamily(channel.Family) {
		u.block("peer "+draft.Name, "channel", reasonChannelFamily, birdcfg.Span{})
		return "", false
	}
	object := "peer " + draft.Name
	if !u.claim("channel:"+object+"/"+channel.Family, object, "channel "+channel.Family) {
		return "", false
	}
	if !u.newPeerPolicyWritable(draft, channel) {
		return "", false
	}
	edit := channelEdit{peer: &peerUpdate{builder: u, object: object}, family: channel.Family, readLimit: readLimit}
	if draft.Template != "" {
		template, ok := u.templateForPeer(draft)
		if !ok {
			return "", false
		}
		edit.base = template.node
		if !u.limitsWritable(object, template.node, channel) {
			return "", false
		}
	}
	if !edit.setFilter("import", channel.Import) {
		return "", false
	}
	if !edit.setFilter("export", channel.Export) {
		return "", false
	}
	if !edit.setChain("import", channel.ImportChain) {
		return "", false
	}
	if !edit.setChain("export", channel.ExportChain) {
		return "", false
	}
	if !edit.setLimits(channel) {
		return "", false
	}
	if !edit.setNextHopSelf(channel.NextHopSelf) {
		return "", false
	}
	keep := channel.SetImportKeepFiltered
	if keep == nil && channel.ImportKeepFiltered {
		on := true
		keep = &on
	}
	if !edit.setKeepFiltered(keep) {
		return "", false
	}
	if len(edit.added) == 0 {
		return channel.Family + ";", true
	}
	return channelBlockText(channel.Family, edit.added, "  "), true
}

// newPeerPolicyWritable checks a new channel against the template, whose own
// statements BIRD applies or merges with the new ones. A block without a template
// inherits nothing and is left to the check BIRD runs on the candidate.
func (u *draftBuilder) newPeerPolicyWritable(draft PeerDraft, channel ChannelDraft) bool {
	if draft.Template == "" {
		return true
	}
	template, ok := u.templateForPeer(draft)
	if !ok {
		return false
	}
	object := "peer " + draft.Name
	if !u.directionsWritable(object, template.node, channel.Family, channel) {
		return false
	}
	return draft.localAS() != nil || u.ebgpPolicyStated(draft, template.node, channel)
}

// ebgpPolicyStated refuses a channel BIRD would reject: on an eBGP session every
// channel needs an import and an export policy, from the draft or the template
// chain, and there is no default to fall back on. It speaks only when the template
// chain is read in full and the session is provably eBGP; an include or a local AS
// that is not a plain number leave the answer to the check BIRD runs on the
// candidate.
func (u *draftBuilder) ebgpPolicyStated(draft PeerDraft, template *birdcfg.Node, channel ChannelDraft) bool {
	session, ok := u.projectedSession(template)
	if !ok || session.InheritanceProblem != "" || session.policyHidden != nil || draft.RemoteAS == nil {
		return true
	}
	if !providesEBGP(*draft.RemoteAS, u.templateChainNodes(template)...) {
		return true
	}
	object := "peer " + draft.Name
	stated := true
	for _, side := range []struct {
		direction string
		draft     *ChannelFilterRef
		chain     *ChannelChainDraft
	}{{"import", channel.Import, channel.ImportChain}, {"export", channel.Export, channel.ExportChain}} {
		policy := session.channelPolicy(channel.Family, side.direction)
		if side.draft == nil && side.chain == nil && policy.Issue == PolicyIssueNone && !policy.stated {
			u.block(object, channel.Family+" "+side.direction, reasonEBGPPolicyMissing, birdcfg.Span{})
			stated = false
		}
	}
	return stated
}

// providesEBGP reports whether the local AS the blocks state is a plain number that
// differs from the remote one. The first block that states a local AS decides, so
// the peer goes before its template and a template before its parent. A confederation
// member is interior to BIRD whatever the numbers say, so it counts as unknown, like
// any block whose local AS is not one plain number.
func providesEBGP(remoteAS int64, blocks ...*birdcfg.Node) bool {
	local, found := int64(0), false
	for _, block := range blocks {
		if block == nil {
			continue
		}
		number, stated, known := plainLocalAS(block)
		if !known {
			return false
		}
		if stated && !found {
			local, found = number, true
		}
	}
	return found && local != remoteAS
}

// Nearest first: a child's local AS takes precedence over its parent's.
func (u *draftBuilder) templateChainNodes(template *birdcfg.Node) []*birdcfg.Node {
	var chain []*birdcfg.Node
	seen := make(map[string]bool)
	for template != nil {
		name, parent, ok := bgpIdentity(template)
		if !ok {
			chain = append(chain, template)
			break
		}
		if seen[name] {
			break
		}
		seen[name] = true
		chain = append(chain, template)
		if parent == "" {
			break
		}
		refs := u.index.blocks(declaration{kind: declareTemplate, proto: "bgp", name: parent})
		if len(refs) != 1 {
			break
		}
		template = refs[0].node
	}
	return chain
}

// plainLocalAS returns the AS of the block's "local ... as N" statement. known is
// false for a confederation, a second local statement or an AS that is not a plain
// number.
func plainLocalAS(block *birdcfg.Node) (as int64, stated, known bool) {
	for _, child := range block.Body {
		tokens := statementTokens(child)
		words := tokenTexts(tokens)
		switch {
		case len(words) > 0 && words[0] == "confederation":
			return 0, false, false
		case len(words) == 0 || words[0] != "local":
			continue
		}
		at := slices.Index(words, "as")
		if at < 0 {
			continue
		}
		if stated || at+1 >= len(words) || tokens[at+1].Kind != birdcfg.TokenNumber {
			return 0, false, false
		}
		if at+2 < len(words) && words[at+2] != "port" {
			return 0, false, false
		}
		number, err := strconv.ParseInt(words[at+1], 10, 64)
		if err != nil {
			return 0, false, false
		}
		as, stated = number, true
	}
	return as, stated, true
}

func peerHeader(draft PeerDraft) string {
	if draft.Template == "" {
		return "protocol bgp " + draft.Name
	}
	return "protocol bgp " + draft.Name + " from " + draft.Template
}

// peerTargetFile is the file a new peer is appended to: the file that holds the
// template it declares from, or the entry file. Appending to the entry file puts the
// block behind every include, so templates and filters it may name are defined.
func (u *draftBuilder) peerTargetFile(draft PeerDraft) (*birdcfg.File, bool) {
	if draft.Template == "" {
		return u.index.entry(), true
	}
	ref, ok := u.templateForPeer(draft)
	if !ok {
		return nil, false
	}
	return ref.file, true
}

// templateForPeer returns the template bgp block a new peer declares from. A name
// that belongs to a peer instead is refused, because "from" only takes a template.
func (u *draftBuilder) templateForPeer(draft PeerDraft) (blockRef, bool) {
	object := "peer " + draft.Name
	templates := u.index.blocks(declaration{kind: declareTemplate, proto: "bgp", name: draft.Template})
	switch len(templates) {
	case 1:
		return templates[0], true
	case 0:
		if len(u.index.blocks(declaration{kind: declareProtocol, proto: "bgp", name: draft.Template})) != 0 {
			u.block(object, "template", reasonTemplateNotBGP, birdcfg.Span{})
			return blockRef{}, false
		}
		u.block(object, "template", reasonTemplateMissing, birdcfg.Span{})
	default:
		u.block(object, "template", reasonNameDuplicate, templates[0].node.Span)
	}
	return blockRef{}, false
}
