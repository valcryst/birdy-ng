package configmap

import (
	"slices"

	"github.com/valcryst/birdy-ng/internal/birdcfg"
)

func parseChannel(src string, node *birdcfg.Node) (Channel, bool) {
	words := statementWords(node)
	if len(words) != 1 {
		return Channel{}, false
	}
	channel := Channel{Family: words[0], Span: node.Span}
	for _, child := range node.Body {
		channel.notePolicy(src, child)
		projectChannelOption(src, child, &channel)
	}
	return channel, true
}

func projectChannelOption(src string, node *birdcfg.Node, channel *Channel) {
	switch key := headKey(node); key {
	case "table":
		projectChannelTable(src, node, channel)
	case "import":
		projectImport(src, node, channel)
	case "export":
		projectExport(src, node, channel)
	case "receive":
		projectChannelLimitOption(src, node, channel, "receive")
	case "next":
		projectNextHop(src, node, channel)
	default:
		reason := reasonNotModeled
		if key == "rpki" {
			reason = reasonRPKIReload
		}
		channel.Unsupported = append(channel.Unsupported, unsupportedOption(src, node, reason))
	}
}

func projectChannelTable(src string, node *birdcfg.Node, channel *Channel) {
	if len(statementTokens(node)) != 2 {
		channel.Unsupported = append(channel.Unsupported, unsupportedOption(src, node, reasonNotModeled))
		return
	}
	table := argumentValue(src, statementTokens(node), 1)
	table.Origin = OriginUnsupported
	table.Reason = reasonChannelTable
	takeValue(&channel.Table, table, &channel.Unsupported, unsupportedOption(src, node, reasonDuplicateOption))
}

func projectImport(src string, node *birdcfg.Node, channel *Channel) {
	if filter, ok := filterFromOption(src, channel.Family, node); ok {
		if filter.Mode == FilterInline && filter.Origin == OriginUnsupported {
			channel.Unsupported = append(channel.Unsupported, unsupportedOption(src, node, reasonInlineFilter))
		}
		takeFilter(&channel.Import, filter, &channel.Unsupported, unsupportedOption(src, node, reasonDuplicateOption))
		return
	}
	args := statementWords(node)[1:]
	switch {
	case len(args) >= 2 && args[0] == "limit":
		projectChannelLimitOption(src, node, channel, "import")
	case len(args) >= 2 && args[0] == "keep" && args[1] == "filtered":
		projectChannelKeepFiltered(src, node, channel)
	case len(args) >= 2 && args[0] == "table":
		channel.Unsupported = append(channel.Unsupported, unsupportedOption(src, node, reasonChannelTable))
	default:
		channel.Unsupported = append(channel.Unsupported, unsupportedOption(src, node, reasonNotModeled))
	}
}

// projectChannelLimitOption reads a number or "off" with one of four actions. Another
// tail stays as written, because birdy cannot say what limit BIRD would then apply.
func projectChannelLimitOption(src string, node *birdcfg.Node, channel *Channel, direction string) {
	target := &channel.ImportLimit
	switch direction {
	case "receive":
		target = &channel.ReceiveLimit
	case "export":
		target = &channel.ExportLimit
	}
	takeLimit(target, channelLimitValue(src, node), &channel.Unsupported, unsupportedOption(src, node, reasonDuplicateOption))
}

// channelLimitValue keeps a symbol, a missing value, an unknown action or a tail beside
// "off" unsupported, because rewriting the number alone would state a limit BIRD does
// not read.
func channelLimitValue(src string, node *birdcfg.Node) ChannelLimit {
	tokens := statementTokens(node)
	value := ChannelLimit{Value: argumentValue(src, tokens, 2)}
	if len(tokens) > 2 {
		// The value is one token, not the rest of the statement, which carries the action.
		value.Value = argumentValue(src, tokens[:3], 2)
	}
	switch {
	case len(tokens) < 3:
		value.Value.Origin, value.Value.Reason = OriginUnsupported, reasonLimitForm
	case tokens[2].Text == "off":
		if len(tokens) != 3 {
			value.Value.Origin, value.Value.Reason = OriginUnsupported, reasonLimitForm
		}
	case len(tokens) == 3 && tokens[2].Kind == birdcfg.TokenNumber:
	case len(tokens) == 5 && tokens[2].Kind == birdcfg.TokenNumber && tokens[3].Text == "action" && slices.Contains(limitActions, tokens[4].Text):
		value.Action = argumentValue(src, tokens, 4)
	default:
		value.Value.Origin, value.Value.Reason = OriginUnsupported, reasonLimitForm
	}
	if value.Value.Origin == OriginUnsupported {
		value.Action = ModelValue{}
	}
	return value
}

// takeLimit reports a duplicate instead of silently replacing the value the AST still
// carries.
func takeLimit(dst *ChannelLimit, value ChannelLimit, duplicates *[]UnsupportedConstruct, entry UnsupportedConstruct) {
	if dst.Value.Origin != 0 {
		dst.Value.Origin, dst.Value.Reason = OriginUnsupported, reasonDuplicateOption
		dst.Action = ModelValue{}
		*duplicates = append(*duplicates, entry)
		return
	}
	*dst = value
}

func projectExport(src string, node *birdcfg.Node, channel *Channel) {
	if filter, ok := filterFromOption(src, channel.Family, node); ok {
		if filter.Mode == FilterInline && filter.Origin == OriginUnsupported {
			channel.Unsupported = append(channel.Unsupported, unsupportedOption(src, node, reasonInlineFilter))
		}
		takeFilter(&channel.Export, filter, &channel.Unsupported, unsupportedOption(src, node, reasonDuplicateOption))
		return
	}
	if args := statementWords(node)[1:]; len(args) >= 2 && args[0] == "limit" {
		projectChannelLimitOption(src, node, channel, "export")
		return
	}
	channel.Unsupported = append(channel.Unsupported, unsupportedOption(src, node, reasonNotModeled))
}

// filterFromOption reads the "all", "none", "filter NAME" and inline "filter
// { ... }" shapes an import or export option can take, through the classifier the
// updater uses.
func filterFromOption(src, family string, node *birdcfg.Node) (ChannelFilter, bool) {
	statement := classifyDirectionStatement(src, family, node)
	if statement.form != formModeled && statement.form != formInline && statement.form != formInlineChain {
		return ChannelFilter{}, false
	}
	return statement.filter, true
}

// projectNextHop reads the switch birdy writes back. Every other next hop option stays
// as written.
func projectNextHop(src string, node *birdcfg.Node, channel *Channel) {
	tokens := statementTokens(node)
	words := tokenTexts(tokens)
	if len(words) < 3 || words[1] != "hop" || words[2] != "self" {
		channel.Unsupported = append(channel.Unsupported, unsupportedOption(src, node, reasonNextHopForm))
		return
	}
	value := argumentValue(src, tokens, 2)
	switch {
	case len(tokens) > 4:
		value.Origin, value.Reason = OriginUnsupported, reasonOptionShape
	case len(tokens) == 3:
		value.Value = nextHopSelfOn
	case len(tokens) == 4:
		if normalized, ok := nextHopSelfWord(words[3]); ok {
			value.Value = normalized
		} else {
			value.Origin, value.Reason = OriginUnsupported, reasonOptionShape
		}
	}
	takeValue(&channel.NextHop, value, &channel.Unsupported, unsupportedOption(src, node, reasonDuplicateOption))
}

const (
	nextHopSelfOn  = "on"
	nextHopSelfOff = "off"
)

// nextHopSelfWord folds BIRD's spellings into the two words birdy writes, so one choice
// keeps one spelling in the config.
func nextHopSelfWord(word string) (string, bool) {
	switch word {
	case "on", "yes", "true":
		return nextHopSelfOn, true
	case "off", "no", "false":
		return nextHopSelfOff, true
	case "ibgp", "ebgp":
		return word, true
	}
	return "", false
}

func takeFilter(dst *ChannelFilter, value ChannelFilter, duplicates *[]UnsupportedConstruct, entry UnsupportedConstruct) {
	if dst.Mode != FilterUnset {
		*duplicates = append(*duplicates, entry)
		return
	}
	*dst = value
}
