package configmap

import "github.com/valcryst/birdy-ng/internal/birdcfg"

const keepFilteredField = "import keep filtered"

func projectChannelKeepFiltered(src string, node *birdcfg.Node, channel *Channel) {
	value := argumentValue(src, statementTokens(node), 3)
	switch value.Value {
	case "", "on", "yes", "true":
		value.Value = "on"
	case "off", "no", "false":
		value.Value = "off"
	default:
		value.Origin, value.Reason = OriginUnsupported, reasonOptionShape
	}
	if channel.ImportKeepFiltered.Origin != 0 {
		channel.ImportKeepFiltered.Origin, channel.ImportKeepFiltered.Reason = OriginUnsupported, reasonDuplicateOption
	}
	takeValue(&channel.ImportKeepFiltered, value, &channel.Unsupported, unsupportedOption(src, node, reasonDuplicateOption))
}

// KeepFilteredProblem refuses edits where an include, template or ambiguous
// statement prevents the editor from knowing which switch it would override.
func (s BGPSession) KeepFilteredProblem(family string) (string, birdcfg.Span) {
	if s.InheritanceProblem != "" {
		return s.InheritanceProblem, s.Span
	}
	policy := s.channelPolicy(family, "import")
	if policy.Issue == PolicyIssueIncluded {
		return policy.Construct.Reason, policy.Construct.Span
	}
	for _, channel := range s.Channels {
		if channel.Family == family && channel.ImportKeepFiltered.Origin == OriginUnsupported {
			return channel.ImportKeepFiltered.Reason, channel.ImportKeepFiltered.Span
		}
	}
	return "", birdcfg.Span{}
}

func (c *channelEdit) setKeepFiltered(value *bool) bool {
	if value == nil {
		return true
	}
	field := c.family + " " + keepFilteredField
	p := c.peer
	if p.ref.node != nil && !c.keepFilteredWritable(field) {
		return false
	}
	text := keepFilteredField + " off;"
	if *value {
		text = keepFilteredField + " on;"
	}
	if c.hasBlock {
		for _, node := range c.block.node.Body {
			if wordsStartWith(statementWords(node), []string{"import", "keep", "filtered"}) {
				c.replaceStatement(node, text, field)
				return true
			}
		}
	}
	c.added = append(c.added, text)
	return true
}

func (c *channelEdit) keepFilteredWritable(field string) bool {
	p := c.peer
	session, ok := p.builder.projectedSession(p.ref.node)
	if !ok {
		p.builder.block(p.object, field, reasonBlockNoBody, p.ref.node.Span)
		return false
	}
	if reason, span := session.KeepFilteredProblem(c.family); reason != "" {
		p.builder.block(p.object, field, reason, span)
		return false
	}
	return true
}
