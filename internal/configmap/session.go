package configmap

import (
	"slices"

	"github.com/valcryst/birdy-ng/internal/birdcfg"
)

// sessionOptions dispatches the protocol-level options birdy models. A key
// missing here is not modeled and is reported as unsupported.
var sessionOptions = map[string]func(string, *birdcfg.Node, *BGPSession){
	"neighbor":      projectNeighbor,
	"source":        projectSourceAddress,
	"local":         projectLocal,
	"interface":     projectInterface,
	"description":   projectDescription,
	"disabled":      projectDisabled,
	"multihop":      projectMultihop,
	"direct":        projectDirect,
	"passive":       projectPassive,
	"password":      projectPassword,
	"graceful":      projectGracefulRestart,
	"require":       projectRequireRoles,
	"enforce":       projectEnforceFirstAS,
	"deterministic": projectDeterministicMED,
	"hold":          projectHoldTime,
	"keepalive":     projectKeepaliveTime,
	"bfd":           projectBFD,
	"ttl":           projectTTLSecurity,
	"rr":            projectRRClient,
	"rs":            projectRSClient,
}

func (p *Projection) projectBGPSession(src string, node *birdcfg.Node, isTemplate bool) {
	name, template, ok := bgpIdentity(node)
	if !ok {
		p.Unsupported = append(p.Unsupported, unsupportedWhole(src, node, reasonAnonymous))
		return
	}
	if !isBlock(src, node) {
		p.Unsupported = append(p.Unsupported, unsupportedWhole(src, node, reasonNoBody))
		return
	}
	session := BGPSession{
		Name:     name,
		Template: template,
		Span:     node.Span,
		head:     statementText(src, node),
	}
	projectSessionBody(src, node.Body, &session)
	session.hidePolicies()
	problem := sessionHeadProblem(statementWords(node))
	if isTemplate {
		session.InheritanceProblem = problem
		p.PeerTemplates = append(p.PeerTemplates, session)
		return
	}
	if problem != "" {
		reportTemplateProblem(&session, problem)
	}
	p.Peers = append(p.Peers, session)
}

// sessionHeadProblem accepts the declaration heads whose inheritance the
// projection reads; anything else may hide values birdy does not see.
func sessionHeadProblem(words []string) string {
	if len(words) == 3 || (len(words) == 5 && words[3] == "from") {
		return ""
	}
	return reasonTemplateHead
}

func bgpIdentity(node *birdcfg.Node) (name, template string, ok bool) {
	words := statementWords(node)
	if len(words) < 3 || words[1] != "bgp" || words[2] == "from" {
		return "", "", false
	}
	name = words[2]
	for at := 3; at+1 < len(words); at++ {
		if words[at] == "from" {
			template = words[at+1]
			break
		}
	}
	return name, template, true
}

func projectSessionOption(src string, node *birdcfg.Node, session *BGPSession) {
	if node.Kind == birdcfg.NodeInclude && session.policyHidden == nil {
		construct := unsupportedOption(src, node, reasonPolicyInclude)
		session.policyHidden = &construct
	}
	if statement, ok := classifyPeerSwitch(src, node); ok {
		session.SwitchStatements = append(session.SwitchStatements, statement)
	}
	key := headKey(node)
	if key == "ipv4" || key == "ipv6" {
		projectPeerChannel(src, node, session)
		return
	}
	if handler, ok := sessionOptions[key]; ok {
		handler(src, node, session)
		return
	}
	session.Unsupported = append(session.Unsupported, unsupportedOption(src, node, reasonNotModeled))
}

func projectPeerChannel(src string, node *birdcfg.Node, session *BGPSession) {
	channel, ok := parseChannel(src, node)
	if !ok {
		session.Unsupported = append(session.Unsupported, unsupportedOption(src, node, reasonNotModeled))
		return
	}
	for _, existing := range session.Channels {
		if existing.Family == channel.Family {
			session.Unsupported = append(session.Unsupported, unsupportedOption(src, node, reasonDuplicateOption))
			return
		}
	}
	session.Channels = append(session.Channels, channel)
}

func projectNeighbor(src string, node *birdcfg.Node, session *BGPSession) {
	tokens := statementTokens(node)
	words := tokenTexts(tokens)
	if len(words) < 2 || (tokens[1].Kind != birdcfg.TokenIPv4 && tokens[1].Kind != birdcfg.TokenIPv6) {
		session.Unsupported = append(session.Unsupported, unsupportedOption(src, node, reasonNotModeled))
		// An unread neighbor form still overrides the template in BIRD.
		if len(words) > 1 && words[1] != "as" {
			takeUnreadValue(src, node, &session.Neighbor, reasonNotModeled, session)
		}
		if slices.Contains(words, "as") {
			takeUnreadValue(src, node, &session.RemoteAS, reasonRemoteAS, session)
		}
		return
	}
	takeEffectiveValue(&session.Neighbor, ModelValue{Value: tokens[1].Text, Origin: OriginLocal, Span: tokens[1].Span}, &session.Unsupported, unsupportedOption(src, node, reasonDuplicateOption))

	at := slices.Index(words, "as")
	if at < 0 || at+1 >= len(words) {
		if len(words) > 2 {
			session.Unsupported = append(session.Unsupported, unsupportedOption(src, node, reasonNeighborExtra))
		}
		return
	}
	remote := ModelValue{Value: tokens[at+1].Text, Origin: OriginLocal, Span: tokens[at+1].Span}
	if !editableNeighborAS(tokens[at+1]) {
		remote.Origin = OriginUnsupported
		remote.Reason = reasonRemoteAS
	}
	takeEffectiveValue(&session.RemoteAS, remote, &session.Unsupported, unsupportedOption(src, node, reasonDuplicateOption))
	if at != 2 || len(words) != at+2 {
		session.Unsupported = append(session.Unsupported, unsupportedOption(src, node, reasonNeighborExtra))
	}
}

func editableNeighborAS(token birdcfg.Token) bool {
	return token.Kind == birdcfg.TokenNumber || token.Kind == birdcfg.TokenIdentifier
}

func projectSourceAddress(src string, node *birdcfg.Node, session *BGPSession) {
	tokens := statementTokens(node)
	words := tokenTexts(tokens)
	if len(words) != 3 || words[1] != "address" {
		session.Unsupported = append(session.Unsupported, unsupportedOption(src, node, reasonNotModeled))
		takeUnreadValue(src, node, &session.SourceAddress, reasonNotModeled, session)
		return
	}
	takeEffectiveValue(&session.SourceAddress, ModelValue{Value: tokens[2].Text, Origin: OriginLocal, Span: tokens[2].Span}, &session.Unsupported, unsupportedOption(src, node, reasonDuplicateOption))
}

func projectLocal(src string, node *birdcfg.Node, session *BGPSession) {
	tokens := statementTokens(node)
	words := tokenTexts(tokens)
	if len(words) >= 2 && words[1] == "role" {
		projectLocalRole(src, node, session)
		return
	}
	if len(words) < 2 {
		session.Unsupported = append(session.Unsupported, unsupportedOption(src, node, reasonNotModeled))
		return
	}
	reason := ""
	for at := 1; at < len(words); at++ {
		if words[at] == "as" {
			value, ok := localASValue(tokens, at)
			if !ok {
				// Keep the field from falling back to the template's AS as if this
				// block stated none.
				session.LocalAS = ModelValue{Origin: OriginUnsupported, Reason: reasonLocalAS}
				reason = reasonLocalAS
				continue
			}
			if session.LocalAS.Origin != 0 {
				session.localASRepeated = true
			}
			takeValue(&session.LocalAS, value, &session.Unsupported, unsupportedOption(src, node, reasonDuplicateOption))
			at++
			continue
		}
		switch word := projectLocalWord(src, node, tokens[at], session); {
		case word == reasonLocalAS:
			reason = word
		case reason == "":
			reason = word
		}
	}
	if reason != "" {
		session.Unsupported = append(session.Unsupported, unsupportedOption(src, node, reason))
	}
}

// localASValue is the AS a local statement names, when it is one plain number or
// symbol and nothing but an optional "port" follows it. Anything else stays unread,
// so the statement shows up as unsupported instead of half-read.
func localASValue(tokens []birdcfg.Token, at int) (ModelValue, bool) {
	if at+1 >= len(tokens) {
		return ModelValue{}, false
	}
	value := tokens[at+1]
	if value.Kind != birdcfg.TokenNumber && value.Kind != birdcfg.TokenIdentifier {
		return ModelValue{}, false
	}
	if at+2 < len(tokens) && tokens[at+2].Text != "port" {
		return ModelValue{}, false
	}
	return ModelValue{Value: value.Text, Origin: OriginLocal, Span: value.Span}, true
}

// projectLocalWord takes a source address and returns the reason any other word
// of a local statement is not modeled. The caller handles the "as" option itself.
func projectLocalWord(src string, node *birdcfg.Node, token birdcfg.Token, session *BGPSession) string {
	switch {
	case token.Text == "port":
		return reasonLocalPort
	case token.Kind == birdcfg.TokenIPv4 || token.Kind == birdcfg.TokenIPv6:
		takeEffectiveValue(&session.SourceAddress, ModelValue{Value: token.Text, Origin: OriginLocal, Span: token.Span}, &session.Unsupported, unsupportedOption(src, node, reasonDuplicateOption))
		return ""
	}
	return reasonNotModeled
}

func projectInterface(src string, node *birdcfg.Node, session *BGPSession) {
	// "interface range" sets the pattern of a dynamic peer, not this field.
	if words := statementWords(node); len(words) > 1 && words[1] == "range" {
		session.Unsupported = append(session.Unsupported, unsupportedOption(src, node, reasonNotModeled))
		return
	}
	takeSessionArgument(src, node, &session.Interface, session)
}

func projectDescription(src string, node *birdcfg.Node, session *BGPSession) {
	takeSessionArgument(src, node, &session.Description, session)
}

func projectPassword(src string, node *birdcfg.Node, session *BGPSession) {
	takeSessionArgument(src, node, &session.Password, session)
}

// takeSessionArgument projects an option of the form "key value".
func takeSessionArgument(src string, node *birdcfg.Node, target *ModelValue, session *BGPSession) {
	tokens := statementTokens(node)
	if len(tokens) != 2 {
		session.Unsupported = append(session.Unsupported, unsupportedOption(src, node, reasonNotModeled))
		takeUnreadValue(src, node, target, reasonNotModeled, session)
		return
	}
	takeEffectiveValue(target, ModelValue{Value: tokens[1].Text, Origin: OriginLocal, Span: tokens[1].Span}, &session.Unsupported, unsupportedOption(src, node, reasonDuplicateOption))
}

// takeUnreadValue claims the field for a statement birdy cannot read, so no
// template value shows in its place.
func takeUnreadValue(src string, node *birdcfg.Node, target *ModelValue, reason string, session *BGPSession) {
	value := ModelValue{Origin: OriginUnsupported, Reason: reason, Span: node.Span}
	takeEffectiveValue(target, value, &session.Unsupported, unsupportedOption(src, node, reasonDuplicateOption))
}

func projectPassive(src string, node *birdcfg.Node, session *BGPSession) {
	takeSessionSwitch(src, node, []string{"passive"}, &session.Passive, session)
}

func projectBFD(src string, node *birdcfg.Node, session *BGPSession) {
	takeSessionSwitch(src, node, []string{"bfd"}, &session.BFD, session)
}

// takeSessionSwitch projects a BGP switch: Value is empty for on and "off" for
// off. Only the bare statement is one birdy rewrites.
func takeSessionSwitch(src string, node *birdcfg.Node, key []string, target *ModelValue, session *BGPSession) {
	bare := len(statementTokens(node)) == len(key) && !isBlock(src, node)
	value := ModelValue{Origin: OriginLocal, Span: node.Span}
	if !bare {
		reason := reasonNotModeled
		if headKey(node) == "bfd" {
			reason = reasonBFDBlock
		}
		session.Unsupported = append(session.Unsupported, unsupportedOption(src, node, reason))
		value = valuedSessionSwitch(src, node, key)
	}
	takeEffectiveValue(target, value, &session.Unsupported, unsupportedOption(src, node, reasonDuplicateOption))
}

func valuedSessionSwitch(src string, node *birdcfg.Node, key []string) ModelValue {
	value := ModelValue{Origin: OriginLocal, Span: node.Span}
	// A bfd block and "bfd graceful" both enable BFD.
	if key[0] == "bfd" && (isBlock(src, node) || slices.Equal(statementWords(node), []string{"bfd", "graceful"})) {
		return value
	}
	switch word, ok := booleanSwitchValue(src, node, key); {
	case !ok:
		value.Origin, value.Reason = OriginUnsupported, reasonSwitchForm
	case word == "off":
		value.Value = word
	}
	return value
}

// BIRD stores "direct" and "multihop" in one hop count field.
func projectDirect(src string, node *birdcfg.Node, session *BGPSession) {
	session.Unsupported = append(session.Unsupported, unsupportedOption(src, node, reasonNotModeled))
	takeUnreadValue(src, node, &session.Multihop, ReasonDirectSession, session)
}

func projectMultihop(src string, node *birdcfg.Node, session *BGPSession) {
	tokens := statementTokens(node)
	if len(tokens) != 2 || tokens[1].Kind != birdcfg.TokenNumber {
		session.Unsupported = append(session.Unsupported, unsupportedOption(src, node, reasonNotModeled))
		takeUnreadValue(src, node, &session.Multihop, reasonNotModeled, session)
		return
	}
	takeEffectiveValue(&session.Multihop, ModelValue{Value: tokens[1].Text, Origin: OriginLocal, Span: tokens[1].Span}, &session.Unsupported, unsupportedOption(src, node, reasonDuplicateOption))
}

func projectGracefulRestart(src string, node *birdcfg.Node, session *BGPSession) {
	// "graceful restart time" is a separate BIRD setting.
	if wordsStartWith(statementWords(node), []string{"graceful", "restart", "time"}) {
		session.Unsupported = append(session.Unsupported, unsupportedOption(src, node, reasonNotModeled))
		return
	}
	projectSessionSwitch(src, node, []string{"graceful", "restart"}, &session.GracefulRestart, session)
}

func projectRequireRoles(src string, node *birdcfg.Node, session *BGPSession) {
	// "require as4" and its siblings are other settings.
	if !wordsStartWith(statementWords(node), []string{"require", "roles"}) {
		session.Unsupported = append(session.Unsupported, unsupportedOption(src, node, reasonNotModeled))
		return
	}
	projectSessionSwitch(src, node, []string{"require", "roles"}, &session.RequireRoles, session)
}

func projectEnforceFirstAS(src string, node *birdcfg.Node, session *BGPSession) {
	projectSessionSwitch(src, node, []string{"enforce", "first", "as"}, &session.EnforceFirstAS, session)
}

func projectDeterministicMED(src string, node *birdcfg.Node, session *BGPSession) {
	projectSessionSwitch(src, node, []string{"deterministic", "med"}, &session.DeterministicMED, session)
}

func projectHoldTime(src string, node *birdcfg.Node, session *BGPSession) {
	projectSessionTime(src, node, []string{"hold", "time"}, &session.HoldTime, session)
}

func projectKeepaliveTime(src string, node *birdcfg.Node, session *BGPSession) {
	projectSessionTime(src, node, []string{"keepalive", "time"}, &session.KeepaliveTime, session)
}

// A role birdy does not write stays unread, so the form never rewrites the statement to
// another name.
func projectLocalRole(src string, node *birdcfg.Node, session *BGPSession) {
	tokens := statementTokens(node)
	words := tokenTexts(tokens)
	value := ModelValue{Origin: OriginUnsupported, Reason: reasonRoleForm}
	if !isBlock(src, node) && len(tokens) == 3 && slices.Contains(peerSessionRoles, words[2]) {
		value = ModelValue{Value: words[2], Origin: OriginLocal, Span: tokens[2].Span}
	} else {
		session.Unsupported = append(session.Unsupported, unsupportedOption(src, node, reasonRoleForm))
	}
	takeEffectiveValue(&session.Role, value, &session.Unsupported, unsupportedOption(src, node, reasonDuplicateOption))
}

// The bare key is BIRD's own spelling of on, so it reads as that value instead of being
// rewritten as a second statement.
func projectSessionSwitch(src string, node *birdcfg.Node, key []string, target *ModelValue, session *BGPSession) {
	value, ok := SessionSwitchValue(src, node, key)
	if !ok {
		session.Unsupported = append(session.Unsupported, unsupportedOption(src, node, reasonSwitchForm))
		takeEffectiveValue(target, ModelValue{Origin: OriginUnsupported, Reason: reasonSwitchForm}, &session.Unsupported, unsupportedOption(src, node, reasonDuplicateOption))
		return
	}
	takeEffectiveValue(target, ModelValue{Value: value, Origin: OriginLocal, Span: node.Span}, &session.Unsupported, unsupportedOption(src, node, reasonDuplicateOption))
}

// The bare key means on; its other true and false spellings fold into the two words
// birdy writes.
func SessionSwitchValue(src string, node *birdcfg.Node, key []string) (string, bool) {
	if isBlock(src, node) {
		return "", false
	}
	words := statementWords(node)
	switch {
	case len(words) == len(key):
		return "on", true
	case len(words) != len(key)+1:
		return "", false
	}
	switch words[len(key)] {
	case "on", "yes", "true":
		return "on", true
	case "off", "no", "false":
		return "off", true
	}
	return "", false
}

// BIRD takes an expression there; birdy rewrites only the plain number.
func projectSessionTime(src string, node *birdcfg.Node, key []string, target *ModelValue, session *BGPSession) {
	tokens := statementTokens(node)
	value := ModelValue{Origin: OriginUnsupported, Reason: reasonTimeForm}
	if !isBlock(src, node) && len(tokens) == len(key)+1 && tokens[len(key)].Kind == birdcfg.TokenNumber {
		value = ModelValue{Value: tokens[len(key)].Text, Origin: OriginLocal, Span: tokens[len(key)].Span}
	} else {
		session.Unsupported = append(session.Unsupported, unsupportedOption(src, node, reasonTimeForm))
	}
	takeEffectiveValue(target, value, &session.Unsupported, unsupportedOption(src, node, reasonDuplicateOption))
}

func projectTTLSecurity(src string, node *birdcfg.Node, session *BGPSession) {
	if !wordsStartWith(statementWords(node), []string{"ttl", "security"}) {
		session.Unsupported = append(session.Unsupported, unsupportedOption(src, node, reasonNotModeled))
		return
	}
	takeSessionSwitch(src, node, []string{"ttl", "security"}, &session.GTSM, session)
}

func projectRRClient(src string, node *birdcfg.Node, session *BGPSession) {
	if !wordsStartWith(statementWords(node), []string{"rr", "client"}) {
		session.Unsupported = append(session.Unsupported, unsupportedOption(src, node, reasonNotModeled))
		return
	}
	takeSessionSwitch(src, node, []string{"rr", "client"}, &session.RRClient, session)
}

// hidePolicies applies a session-level include to every channel the session lists.
func (s *BGPSession) hidePolicies() {
	if s.policyHidden == nil {
		return
	}
	for at := range s.Channels {
		s.Channels[at].hidePolicy(*s.policyHidden)
	}
}

func mergePeerWithTemplate(peer, template BGPSession) BGPSession {
	merged := peer
	name := template.Name
	merged.Neighbor = inheritValue(peer.Neighbor, template.Neighbor, name)
	merged.RemoteAS = inheritValue(peer.RemoteAS, template.RemoteAS, name)
	merged.LocalAS = inheritValue(peer.LocalAS, template.LocalAS, name)
	merged.localASRepeated = peer.localASRepeated
	if peer.LocalAS.Origin == 0 {
		merged.localASRepeated = template.localASRepeated
	}
	merged.SourceAddress = inheritValue(peer.SourceAddress, template.SourceAddress, name)
	merged.Interface = inheritValue(peer.Interface, template.Interface, name)
	merged.Description = inheritValue(peer.Description, template.Description, name)
	merged.Disabled = inheritValue(peer.Disabled, template.Disabled, name)
	merged.Multihop = inheritValue(peer.Multihop, template.Multihop, name)
	merged.Passive = inheritValue(peer.Passive, template.Passive, name)
	merged.Password = inheritValue(peer.Password, template.Password, name)
	merged.Role = inheritValue(peer.Role, template.Role, name)
	merged.RequireRoles = inheritValue(peer.RequireRoles, template.RequireRoles, name)
	merged.EnforceFirstAS = inheritValue(peer.EnforceFirstAS, template.EnforceFirstAS, name)
	merged.GracefulRestart = inheritValue(peer.GracefulRestart, template.GracefulRestart, name)
	merged.DeterministicMED = inheritValue(peer.DeterministicMED, template.DeterministicMED, name)
	merged.HoldTime = inheritValue(peer.HoldTime, template.HoldTime, name)
	merged.KeepaliveTime = inheritValue(peer.KeepaliveTime, template.KeepaliveTime, name)
	merged.BFD = inheritValue(peer.BFD, template.BFD, name)
	merged.GTSM = inheritValue(peer.GTSM, template.GTSM, name)
	merged.RRClient = inheritValue(peer.RRClient, template.RRClient, name)
	merged.RSClient = inheritValue(peer.RSClient, template.RSClient, name)
	merged.Channels = mergeChannels(peer.Channels, template.Channels, name)
	merged.SwitchStatements = make([]PeerSwitchStatement, 0, len(peer.SwitchStatements)+len(template.SwitchStatements))
	merged.SwitchStatements = append(merged.SwitchStatements, peer.SwitchStatements...)
	merged.SwitchStatements = append(merged.SwitchStatements, inheritedSwitchStatements(template.SwitchStatements, name)...)
	if merged.policyHidden == nil && template.policyHidden != nil {
		inherited := *template.policyHidden
		inherited.Origin = OriginInherited
		if inherited.InheritedFrom == "" {
			inherited.InheritedFrom = name
		}
		merged.policyHidden = &inherited
	}
	merged.hidePolicies()
	merged.Unsupported = make([]UnsupportedConstruct, 0, len(peer.Unsupported)+len(template.Unsupported))
	merged.Unsupported = append(merged.Unsupported, peer.Unsupported...)
	merged.Unsupported = append(merged.Unsupported, inheritedConstructs(template.Unsupported, name)...)
	return merged
}

func inheritValue(local, inherited ModelValue, template string) ModelValue {
	if local.Origin != 0 {
		return local
	}
	if inherited.Origin == 0 {
		return local
	}
	out := inherited
	// A resolved parent already names the template whose statement it is.
	if out.InheritedFrom == "" {
		out.InheritedFrom = template
	}
	if out.Origin != OriginUnsupported {
		out.Origin = OriginInherited
	}
	return out
}

func mergeChannels(local, inherited []Channel, template string) []Channel {
	merged := make([]Channel, 0, len(local)+len(inherited))
	byFamily := make(map[string]int, len(local)+len(inherited))
	for _, channel := range inherited {
		byFamily[channel.Family] = len(merged)
		merged = append(merged, mergeChannel(Channel{}, channel, template))
	}
	for _, channel := range local {
		if at, ok := byFamily[channel.Family]; ok {
			merged[at] = mergeChannel(channel, merged[at], template)
			continue
		}
		byFamily[channel.Family] = len(merged)
		merged = append(merged, channel)
	}
	return merged
}

func mergeChannel(local, inherited Channel, template string) Channel {
	merged := local
	if merged.Family == "" {
		merged.Family = inherited.Family
	}
	if merged.Span.File == "" {
		merged.Span = inherited.Span
	}
	merged.Table = inheritValue(local.Table, inherited.Table, template)
	merged.Import = inheritFilter(local.Import, inherited.Import, template)
	merged.Export = inheritFilter(local.Export, inherited.Export, template)
	merged.NextHop = inheritValue(local.NextHop, inherited.NextHop, template)
	merged.ImportLimit = inheritLimit(local.ImportLimit, inherited.ImportLimit, template)
	merged.ReceiveLimit = inheritLimit(local.ReceiveLimit, inherited.ReceiveLimit, template)
	merged.ExportLimit = inheritLimit(local.ExportLimit, inherited.ExportLimit, template)
	merged.ImportKeepFiltered = inheritValue(local.ImportKeepFiltered, inherited.ImportKeepFiltered, template)
	merged.ImportTable = inheritImportTable(local.ImportTable, inherited.ImportTable, template)
	merged.ImportPolicy = inheritPolicy(local.ImportPolicy, inherited.ImportPolicy, template)
	merged.ExportPolicy = inheritPolicy(local.ExportPolicy, inherited.ExportPolicy, template)
	merged.Unsupported = make([]UnsupportedConstruct, 0, len(local.Unsupported)+len(inherited.Unsupported))
	merged.Unsupported = append(merged.Unsupported, local.Unsupported...)
	merged.Unsupported = append(merged.Unsupported, inheritedConstructs(inherited.Unsupported, template)...)
	return merged
}

// inheritLimit takes the template's limit as a whole when the peer states none. BIRD
// copies the statement, so a peer that overrode only the number would also override the
// template's action with its own default.
func inheritLimit(local, inherited ChannelLimit, template string) ChannelLimit {
	if local.Value.Origin != 0 || inherited.Value.Origin == 0 {
		return local
	}
	return ChannelLimit{
		Value:  inheritValue(ModelValue{}, inherited.Value, template),
		Action: inheritValue(ModelValue{}, inherited.Action, template),
	}
}

func inheritFilter(local, inherited ChannelFilter, template string) ChannelFilter {
	if local.Mode != FilterUnset {
		return local
	}
	if inherited.Mode == FilterUnset {
		return local
	}
	out := inherited
	if out.InheritedFrom == "" {
		out.InheritedFrom = template
	}
	if out.Origin != OriginUnsupported {
		out.Origin = OriginInherited
	}
	return out
}

// LocalASAmbiguous reports whether the block that supplies the local AS states it more
// than once, so the value in LocalAS is not the one BIRD uses.
func (s BGPSession) LocalASAmbiguous() bool {
	return s.localASRepeated
}
