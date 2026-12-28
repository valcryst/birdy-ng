package birdcfg

import "strings"

// blockKind selects how a block's statements are parsed and which option table applies.
type blockKind uint8

const (
	kindGlobal blockKind = iota + 1

	// kindFilter covers function bodies and inline "import filter { ... }": commands with expressions.
	kindFilter

	kindProtocol

	kindChannel

	// The ospf and radv nested blocks take their own option tables, not the protocol's.
	kindOSPFArea
	kindOSPFInterface
	kindRAdvInterface
	kindRAdvPrefix

	// BIRD 2 accepted the single cli command without a terminating ';'.
	kindCLI

	// kindCommaList holds a comma-separated list (log, debug, mrtdump), not statements.
	kindCommaList

	// kindGeneric keeps everything as tokens and reports nothing: there is no option list to check against.
	kindGeneric
)

type blockContext struct {
	kind  blockKind
	proto protocolType
	mpls  bool
}

func childContext(parent blockContext, head []Token) blockContext {
	if opensFlagList(parent, head) {
		return blockContext{kind: kindCommaList}
	}
	if opensFilterBody(parent, head) {
		return blockContext{kind: kindFilter}
	}
	switch parent.kind {
	case kindGlobal:
		return globalChildContext(head)
	case kindFilter:
		return blockContext{kind: kindFilter}
	case kindProtocol, kindChannel:
		return protocolChildContext(parent, head)
	case kindOSPFArea:
		if firstTokenText(head) == "interface" {
			return blockContext{kind: kindOSPFInterface}
		}
	case kindRAdvInterface:
		if firstTokenText(head) == "prefix" {
			return blockContext{kind: kindRAdvPrefix}
		}
	}
	return blockContext{kind: kindGeneric}
}

func globalChildContext(head []Token) blockContext {
	switch firstTokenText(head) {
	case "protocol", "template":
		// "protocol bgp X" and "template bgp X" both name the type second.
		return blockContext{kind: kindProtocol, proto: protocolTypeOf(head)}
	case "filter", "function":
		return blockContext{kind: kindFilter}
	case "cli":
		return blockContext{kind: kindCLI}
	case "log", "debug", "mrtdump":
		return blockContext{kind: kindCommaList}
	}
	return blockContext{kind: kindGeneric}
}

func protocolChildContext(parent blockContext, head []Token) blockContext {
	if parent.kind == kindProtocol && parent.proto == protocolBGP {
		if count, ok := matchOptionKey(head, bgpChannelDeclarationKeys); ok && count == len(head) {
			return blockContext{kind: kindChannel, proto: protocolBGP}
		}
	}
	switch firstTokenText(head) {
	case "ipv4", "ipv6", "roa4", "roa6", "aspa":
		return blockContext{kind: kindChannel}
	case "mpls":
		return blockContext{kind: kindChannel, mpls: true}
	case "area":
		if parent.proto == protocolOSPF {
			return blockContext{kind: kindOSPFArea}
		}
	case "interface":
		if parent.proto == protocolRAdv {
			return blockContext{kind: kindRAdvInterface}
		}
	}
	return blockContext{kind: kindGeneric}
}

// "debug { states };" and "disable after cease { cease };" hold comma-separated flags, not statements.
func opensFlagList(parent blockContext, head []Token) bool {
	if parent.proto == protocolBGP && parent.kind == kindProtocol && strings.Join(tokenTexts(head), " ") == "disable after cease" {
		return true
	}
	return (parent.kind == kindProtocol || parent.kind == kindChannel) && len(head) == 1 &&
		(head[0].Text == "debug" || head[0].Text == "mrtdump")
}

// BIRD's inline "import filter { ... }" and "export filter { ... }" hold commands, not options.
func opensFilterBody(parent blockContext, head []Token) bool {
	return len(head) >= 2 && (head[0].Text == "import" || head[0].Text == "export") &&
		(head[1].Text == "filter" || (head[0].Text == "export" || parent.proto == protocolPipe) &&
			head[1].Text == "in" && len(head) >= 4 && head[3].Text == "filter")
}

func protocolTypeOf(head []Token) protocolType {
	if len(head) < 2 {
		return protocolUnknown
	}
	return protocolTypeNamed(head[1].Text)
}

// A key the option table did not match stays whole in Head: splitting it would
// invent a boundary BIRD does not have.
func (p *configParser) splitOptionKey(node *Node, ctx blockContext) {
	// BIRD splices an include wherever it stands, so it is no option of the block
	// it appears in; a broken include is reported by checkIncludeShape alone.
	if firstTokenText(node.Head) == "include" {
		return
	}
	keys, owner, ok := ctx.optionTables()
	if !ok {
		return
	}
	count, matched := matchOptionKey(node.Head, keys...)
	if !matched {
		p.report(node.Span, "option error: "+describeToken(node.Head[0])+" is not known for "+owner)
		return
	}
	node.Values = append([]Token(nil), node.Head[count:]...)
	node.Head = node.Head[:count]
}

// matchOptionKey returns the longest matching key, so "peer table T" splits as
// "peer table" | "T" and not as "table" | "peer table T".
func matchOptionKey(head []Token, keySets ...[]string) (int, bool) {
	longest := 0
	for _, keys := range keySets {
		for _, key := range keys {
			count := strings.Count(key, " ") + 1
			if count <= longest || count > len(head) {
				continue
			}
			if strings.Join(tokenTexts(head[:count]), " ") == key {
				longest = count
			}
		}
	}
	return longest, longest > 0
}

func tokenTexts(tokens []Token) []string {
	texts := make([]string, 0, len(tokens))
	for _, token := range tokens {
		texts = append(texts, token.Text)
	}
	return texts
}

// optionTables reports false for a block the parser does not model: there is no
// list to check, so nothing is reported.
func (c blockContext) optionTables() ([][]string, string, bool) {
	switch c.kind {
	case kindProtocol:
		keys, known := protocolOptionKeys[c.proto]
		if !known {
			return nil, "", false
		}
		if c.proto == protocolBGP {
			return [][]string{keys, channelDeclarationKeys, bgpChannelDeclarationKeys, commonProtocolKeys, bgpSessionOptionKeys}, protocolKindName[c.proto], true
		}
		return [][]string{keys, channelDeclarationKeys, commonProtocolKeys}, protocolKindName[c.proto], true
	case kindChannel:
		if c.proto == protocolBGP {
			return [][]string{channelOptionKeys, bgpChannelOptionKeys}, "a channel", true
		}
		if c.mpls {
			return [][]string{channelOptionKeys, mplsChannelOptionKeys}, "a channel", true
		}
		return [][]string{channelOptionKeys}, "a channel", true
	case kindOSPFArea:
		return [][]string{ospfAreaOptionKeys}, "an ospf area", true
	case kindOSPFInterface:
		return [][]string{ospfInterfaceOptionKeys}, "an ospf interface", true
	case kindRAdvInterface:
		return [][]string{radvOptionKeys}, "a radv interface", true
	case kindRAdvPrefix:
		return [][]string{radvPrefixOptionKeys}, "a radv prefix", true
	}
	return nil, "", false
}
