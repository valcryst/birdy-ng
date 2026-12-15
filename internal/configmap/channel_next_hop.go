package configmap

import (
	"slices"

	"github.com/valcryst/birdy-ng/internal/birdcfg"
)

// nextHopSelfField names the statement in a refusal, so a message greps back to the
// option it is about.
const nextHopSelfField = "next hop self"

var nextHopSelfWords = []string{nextHopSelfOn, nextHopSelfOff, "ibgp", "ebgp"}

// NextHopSelfProblem says why a draft may not change next hop self of a channel, or
// returns "" when it may: the block's template inheritance has to resolve, an include
// must not stand in the channel, and the statement has to be one birdy reads.
func (s BGPSession) NextHopSelfProblem(family string) (string, birdcfg.Span) {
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
		if channel.NextHop.Origin == OriginUnsupported {
			return channel.NextHop.Reason, channel.NextHop.Span
		}
	}
	return "", birdcfg.Span{}
}

// setNextHopSelf writes the switch into the channel's own block, or adds it. The
// channel's value stays read-only when birdy cannot see which switch it would
// override.
func (c *channelEdit) setNextHopSelf(value *string) bool {
	if value == nil {
		return true
	}
	field := c.family + " " + nextHopSelfField
	if !slices.Contains(nextHopSelfWords, *value) {
		c.peer.builder.block(c.peer.object, field, reasonOptionShape, birdcfg.Span{})
		return false
	}
	if c.peer.ref.node != nil && !c.nextHopSelfWritable(field) {
		return false
	}
	text := nextHopSelfField + " " + *value + ";"
	if node := c.nextHopSelfStatement(); node != nil {
		if len(statementTokens(node)) < 3 || len(statementTokens(node)) > 4 {
			c.peer.builder.block(c.peer.object, field, reasonOptionShape, node.Span)
			return false
		}
		c.replaceStatement(node, text, field)
		return true
	}
	c.added = append(c.added, text)
	return true
}

func (c *channelEdit) nextHopSelfWritable(field string) bool {
	p := c.peer
	session, ok := p.builder.projectedSession(p.ref.node)
	if !ok {
		p.builder.block(p.object, field, reasonBlockNoBody, p.ref.node.Span)
		return false
	}
	if reason, span := session.NextHopSelfProblem(c.family); reason != "" {
		p.builder.block(p.object, field, reason, span)
		return false
	}
	return true
}

func (c *channelEdit) nextHopSelfStatement() *birdcfg.Node {
	if !c.hasBlock {
		return nil
	}
	for _, child := range c.block.node.Body {
		if wordsStartWith(statementWords(child), []string{"next", "hop", "self"}) {
			return child
		}
	}
	return nil
}

func (c *channelEdit) removeNextHopSelf() bool {
	node := c.nextHopSelfStatement()
	if node == nil {
		c.peer.builder.block(c.peer.object, c.family+" "+nextHopSelfField, reasonRemoveNothing, birdcfg.Span{})
		return false
	}
	return c.removeStatement(node, c.family+" "+nextHopSelfField, "")
}
