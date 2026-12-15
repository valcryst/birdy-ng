package configmap

import (
	"slices"
	"strconv"

	"github.com/valcryst/birdy-ng/internal/birdcfg"
)

// limitDirections is the order the config writes the three route limits in.
var limitDirections = []string{"import", "receive", "export"}

// limitActions are the actions BIRD takes behind a limit. One of them, disable, is
// also what a limit that names none does.
var limitActions = []string{"warn", "block", "restart", "disable"}

// LimitActions returns a copy of the action vocabulary, so every form offers BIRD's
// full list from one owner.
func LimitActions() []string {
	return append([]string(nil), limitActions...)
}

// ChannelLimitDraft is a number and its action, or "off", the only way a peer switches
// off a template's limit. An empty action keeps the action the channel has, because BIRD
// replaces the whole statement and would otherwise apply its default, disable.
type ChannelLimitDraft struct {
	Value  *int64
	Action *string
	Off    bool
}

func (d ChannelLimitDraft) Empty() bool {
	return d == ChannelLimitDraft{}
}

func (d ChannelDraft) LimitDraft(direction string) ChannelLimitDraft {
	switch direction {
	case "import":
		return ChannelLimitDraft{Value: d.ImportLimit, Action: d.ImportLimitAction, Off: d.ImportLimitOff}
	case "receive":
		return ChannelLimitDraft{Value: d.ReceiveLimit, Action: d.ReceiveLimitAction, Off: d.ReceiveLimitOff}
	case "export":
		return ChannelLimitDraft{Value: d.ExportLimit, Action: d.ExportLimitAction, Off: d.ExportLimitOff}
	}
	return ChannelLimitDraft{}
}

func (d ChannelDraft) LimitRemoved(direction string) bool {
	switch direction {
	case "import":
		return d.RemoveImportLimit
	case "receive":
		return d.RemoveReceiveLimit
	case "export":
		return d.RemoveExportLimit
	}
	return false
}

func (d *ChannelDraft) SetLimitDraft(direction string, limit ChannelLimitDraft) {
	switch direction {
	case "import":
		d.ImportLimit, d.ImportLimitAction, d.ImportLimitOff = limit.Value, limit.Action, limit.Off
	case "receive":
		d.ReceiveLimit, d.ReceiveLimitAction, d.ReceiveLimitOff = limit.Value, limit.Action, limit.Off
	case "export":
		d.ExportLimit, d.ExportLimitAction, d.ExportLimitOff = limit.Value, limit.Action, limit.Off
	}
}

func (d *ChannelDraft) SetLimitRemoved(direction string, removed bool) {
	switch direction {
	case "import":
		d.RemoveImportLimit = removed
	case "receive":
		d.RemoveReceiveLimit = removed
	case "export":
		d.RemoveExportLimit = removed
	}
}

// LimitProblem says why a draft may not change one limit of a channel, or returns ""
// when it may. A limit birdy does not read as a number or off, with one of its four
// actions, stays as written: a rewrite could state a limit, or an action, BIRD does not
// apply. The same holds when the block's template inheritance is unresolved or an
// include may state the limit, because then birdy cannot see what it would replace.
func (s BGPSession) LimitProblem(family, direction string) (string, birdcfg.Span) {
	if s.InheritanceProblem != "" {
		return s.InheritanceProblem, s.Span
	}
	if s.policyHidden != nil {
		return s.policyHidden.Reason, s.policyHidden.Span
	}
	for _, channel := range s.Channels {
		if channel.Family != family {
			continue
		}
		if channel.ImportPolicy.Issue == PolicyIssueIncluded {
			return channel.ImportPolicy.Construct.Reason, channel.ImportPolicy.Construct.Span
		}
		limit := channel.LimitFor(direction)
		if limit.Value.Origin == OriginUnsupported {
			return limit.Value.Reason, limit.Value.Span
		}
	}
	return "", birdcfg.Span{}
}

// limitsWritable refuses a write over a statement birdy cannot read before any part of
// the channel is edited.
func (u *draftBuilder) limitsWritable(object string, node *birdcfg.Node, draft ChannelDraft) bool {
	for _, direction := range limitDirections {
		if draft.LimitDraft(direction).Empty() && !draft.LimitRemoved(direction) {
			continue
		}
		session, ok := u.projectedSession(node)
		if !ok {
			u.block(object, draft.Family+" "+direction+" limit", reasonBlockNoBody, node.Span)
			return false
		}
		if reason, span := session.LimitProblem(draft.Family, direction); reason != "" {
			u.block(object, draft.Family+" "+direction+" limit", reason, span)
			return false
		}
	}
	return true
}

// setLimits leaves removals to removeOptions.
func (c *channelEdit) setLimits(draft ChannelDraft) bool {
	for _, direction := range limitDirections {
		if !c.setLimit(direction, draft.LimitDraft(direction)) {
			return false
		}
	}
	return true
}

func (c *channelEdit) setLimit(direction string, draft ChannelLimitDraft) bool {
	if draft.Empty() {
		return true
	}
	field := c.family + " " + direction + " limit"
	text, problem := c.limitStatement(direction, draft)
	if problem != "" {
		c.peer.builder.block(c.peer.object, field, problem, birdcfg.Span{})
		return false
	}
	switch nodes := c.limitStatements(direction); len(nodes) {
	case 0:
		c.added = append(c.added, text)
	case 1:
		if !limitShapeMatches(direction, nodes[0]) {
			c.peer.builder.block(c.peer.object, field, reasonOptionShape, nodes[0].Span)
			return false
		}
		c.replaceStatement(nodes[0], text, field)
	default:
		c.peer.builder.block(c.peer.object, field, reasonDuplicateOption, nodes[1].Span)
		return false
	}
	return true
}

// limitStatement renders one limit as the config spells it. A draft that names no
// action keeps the one the channel applies today, so a rewrite never falls back to
// BIRD's default unnoticed.
func (c *channelEdit) limitStatement(direction string, draft ChannelLimitDraft) (string, string) {
	key := statementFromWords(limitKeys[direction]...)
	if draft.Off && draft.Value != nil {
		return "", reasonLimitValue
	}
	if draft.Off {
		if draft.Action != nil {
			return "", reasonLimitOffAction
		}
		return key + " off;", ""
	}
	if draft.Value == nil {
		return "", reasonLimitNoValue
	}
	number := strconv.FormatInt(*draft.Value, 10)
	if problem := validateDraftValue(valueNumber, number); problem != "" {
		return "", problem
	}
	action := ""
	if draft.Action != nil {
		action = *draft.Action
	} else if stated, ok := c.statedLimitAction(direction); ok {
		action = stated
	}
	switch {
	case action != "" && !slices.Contains(limitActions, action):
		return "", reasonLimitAction
	case action == "" || action == LimitActionDefault:
		return key + " " + number + ";", ""
	}
	return key + " " + number + " action " + action + ";", ""
}

// LimitActionDefault is the action BIRD applies to a limit that names none. Writing it
// out would say the same thing, so birdy leaves it off.
const LimitActionDefault = "disable"

func (c *channelEdit) statedLimitAction(direction string) (string, bool) {
	session, ok := c.statedSession()
	if !ok {
		return "", false
	}
	for _, channel := range session.Channels {
		if channel.Family != c.family {
			continue
		}
		return channel.LimitFor(direction).Action.Value, true
	}
	return "", false
}

func (c *channelEdit) statedSession() (BGPSession, bool) {
	node := c.base
	if node == nil {
		node = c.peer.ref.node
	}
	if node == nil {
		return BGPSession{}, false
	}
	return c.peer.builder.projectedSession(node)
}

// limitShapeMatches accepts the key words, the value and, when stated, the action. A
// comment inside the statement is refused by the rewrite itself, not read here.
func limitShapeMatches(direction string, node *birdcfg.Node) bool {
	tokens := statementTokens(node)
	if !wordsStartWith(tokenTexts(tokens), limitKeys[direction]) {
		return false
	}
	return len(tokens) == 3 || (len(tokens) == 5 && tokens[3].Text == "action")
}

func (c *channelEdit) limitStatements(direction string) []*birdcfg.Node {
	if !c.hasBlock {
		return nil
	}
	var nodes []*birdcfg.Node
	for _, child := range c.block.node.Body {
		if wordsStartWith(statementWords(child), limitKeys[direction]) {
			nodes = append(nodes, child)
		}
	}
	return nodes
}

func (c *channelEdit) removeLimit(direction string) bool {
	nodes := c.limitStatements(direction)
	if len(nodes) == 0 {
		c.peer.builder.block(c.peer.object, c.family+" "+direction+" limit", reasonRemoveNothing, birdcfg.Span{})
		return false
	}
	return c.removeStatement(nodes[0], c.family+" "+direction+" limit", "")
}
