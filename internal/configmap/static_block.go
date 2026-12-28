package configmap

import (
	"slices"
	"strconv"
	"strings"
	"unicode"

	"github.com/valcryst/birdy-ng/internal/birdcfg"
)

// StaticBlockDraft changes one protocol static block as a whole. A create and
// an update carry the complete block source; an update and a delete address the
// existing block by its file, digest and offset.
type StaticBlockDraft struct {
	Kind     ChangeKind
	File     string
	FileHash string
	Offset   int

	// Name is the block's name after the change: required for a create, the
	// target name for an update and empty for a delete.
	Name string

	// Block is the complete protocol static source. A value equal to the masked
	// secret literal restores the secret of the block being replaced.
	Block string
}

// StaticBlock is one protocol static block as the adaptive block editor reads it.
// FormProblem names why the structured form cannot edit the block; the source
// editor can still save it unless ReadOnly is true.
type StaticBlock struct {
	File     string
	FileHash string
	Offset   int

	Name   string
	Family string
	Table  string
	// IGPTable is the first igp table statement. A block with separate IPv4
	// and IPv6 IGP tables is valid BIRD config the form does not model: it keeps
	// both tables in Code, carries a FormProblem and stays editable through its
	// source.
	IGPTable  string
	CheckLink string

	Code        string
	Routes      []StaticBlockRoute
	FormProblem string
	// ReadOnly reports that the updater refuses to edit or delete the block, because
	// it carries an include. Every other block can be edited through its source.
	ReadOnly bool
}

// StaticBlockRoute is one route statement of a static block. Clause is the
// source after the prefix up to, but not including, the final semicolon; it
// carries next hops, per-nexthop options, recursive targets and filter blocks.
type StaticBlockRoute struct {
	Prefix string
	Clause string
}

type staticChannel struct {
	kind      string
	node      *birdcfg.Node
	table     string
	tableNode *birdcfg.Node
	problem   string
}

type staticRouteNode struct {
	route       StaticBlockRoute
	node        *birdcfg.Node
	prefixToken birdcfg.Token
	clauseStart int
	clauseEnd   int
}

var staticChannelKinds = map[string]bool{
	"ipv4": true, "ipv6": true, "flow4": true, "flow6": true,
	"roa4": true, "roa6": true, "aspa": true, "mpls": true,
	"neighbors": true, "eth": true, "evpn": true, "vpn4": true, "vpn6": true,
}

// StaticBlocks lists every protocol static block in config order, including a
// block whose form cannot edit it. The file digest matches the one a draft uses
// to address the block.
func StaticBlocks(parsed *birdcfg.ParsedConfig) []StaticBlock {
	if parsed == nil {
		return nil
	}
	var blocks []StaticBlock
	for _, file := range parsed.Files {
		if file == nil || file.Source == nil {
			continue
		}
		var digest string
		for _, node := range file.Nodes {
			if !staticBlockNode(node) || !isBlock(file.Source.Text, node) {
				continue
			}
			block, ok := projectStaticBlock(file, node)
			if !ok {
				continue
			}
			if digest == "" {
				digest = pipeFileHash(file.Source.Text)
			}
			block.FileHash = digest
			blocks = append(blocks, block)
		}
	}
	return blocks
}

// ParseStaticBlock reads one complete protocol static block from editor text.
// It refuses text with another top-level statement, an include or a second
// block, so a draft can never write outside the block it replaces.
func ParseStaticBlock(text string) (StaticBlock, bool) {
	source := strings.TrimSpace(text)
	if source == "" {
		return StaticBlock{}, false
	}
	file, diagnostics := birdcfg.ParseFile("static block editor", source)
	if len(diagnostics) != 0 || len(file.Nodes) != 1 {
		return StaticBlock{}, false
	}
	node := file.Nodes[0]
	if !staticBlockNode(node) || node.Span.End.Offset != len(source) || !isBlock(source, node) {
		return StaticBlock{}, false
	}
	if staticBlockHasInclude(node) {
		return StaticBlock{}, false
	}
	block, ok := projectStaticBlock(file, node)
	if !ok {
		return StaticBlock{}, false
	}
	// A comment above the declaration belongs to the submitted text, not to the node.
	block.Code = source
	return block, true
}

func staticBlockNode(node *birdcfg.Node) bool {
	if node == nil || node.Kind != birdcfg.NodeProtocol {
		return false
	}
	tokens := statementTokens(node)
	return len(tokens) >= 2 && tokens[0].Text == "protocol" && tokens[1].Text == "static"
}

func staticNameToken(token birdcfg.Token) bool {
	return token.Kind == birdcfg.TokenIdentifier || token.Kind == birdcfg.TokenKeyword
}

// staticProtocolHead reports whether the protocol inherits from a template, which
// the form does not show.
func staticProtocolHead(node *birdcfg.Node) (name string, inherited, ok bool) {
	if node == nil || node.Kind != birdcfg.NodeProtocol {
		return "", false, false
	}
	tokens := statementTokens(node)
	if len(tokens) < 2 || tokens[0].Text != "protocol" || tokens[1].Text != "static" {
		return "", false, false
	}
	switch len(tokens) {
	case 2:
		return "", false, true
	case 3:
		if !staticNameToken(tokens[2]) {
			return "", false, false
		}
		return tokens[2].Text, false, true
	case 4:
		if tokens[2].Text == "from" && staticNameToken(tokens[3]) {
			return "", true, true
		}
	case 5:
		if staticNameToken(tokens[2]) && tokens[3].Text == "from" && staticNameToken(tokens[4]) {
			return tokens[2].Text, true, true
		}
	}
	return "", false, false
}

func staticBlockHasInclude(node *birdcfg.Node) bool {
	if node.Kind == birdcfg.NodeInclude {
		return true
	}
	for _, child := range node.Body {
		if staticBlockHasInclude(child) {
			return true
		}
	}
	return false
}

type staticBlockParts struct {
	checkLink  string
	igpTable   string
	checkCount int
	igpCount   int
	channels   []staticChannel
	routes     []staticRouteNode

	includeProblem string
	optionProblem  string
	channelProblem string
	routeProblem   string
}

func projectStaticBlock(file *birdcfg.File, node *birdcfg.Node) (StaticBlock, bool) {
	src := file.Source.Text
	name, inherited, ok := staticProtocolHead(node)
	if !ok {
		return StaticBlock{}, false
	}
	block := StaticBlock{
		File:   file.Source.Path,
		Offset: node.Span.Start.Offset,
		Name:   name,
		Code:   src[node.Span.Start.Offset:node.Span.End.Offset],
	}
	parts := collectStaticBlockParts(src, node)
	block.CheckLink, block.IGPTable = parts.checkLink, parts.igpTable
	parts.applyBlock(&block)
	block.ReadOnly = parts.includeProblem != ""
	block.FormProblem = staticBlockFormProblem(block.Family, parts, inherited)
	for _, route := range parts.routes {
		block.Routes = append(block.Routes, route.route)
	}
	return block, true
}

func collectStaticBlockParts(src string, node *birdcfg.Node) staticBlockParts {
	var parts staticBlockParts
	for _, child := range node.Body {
		if staticBlockHasInclude(child) {
			parts.includeProblem = takeStaticProblem(parts.includeProblem, reasonStaticBlockInclude, "")
		}
		words := statementWords(child)
		if len(words) == 0 {
			continue
		}
		switch {
		case staticChannelKinds[words[0]]:
			parts.channels = append(parts.channels, projectStaticBlockChannel(src, child, words))
		case words[0] == "route":
			routeNode, ok := projectStaticRouteNode(src, child)
			if !ok {
				parts.routeProblem = takeStaticProblem(parts.routeProblem, reasonStaticRouteShape, "")
				continue
			}
			parts.routes = append(parts.routes, routeNode)
		case wordsStartWith(words, []string{"check", "link"}):
			parts.collectCheckLink(src, child, words)
		case wordsStartWith(words, []string{"igp", "table"}):
			parts.collectIGPTable(src, child, words)
		}
	}
	return parts
}

func (p *staticBlockParts) collectCheckLink(src string, node *birdcfg.Node, words []string) {
	p.checkCount++
	value, problem := staticCheckLinkWords(words)
	if p.checkCount == 1 {
		p.checkLink = value
	} else {
		p.optionProblem = takeStaticProblem(p.optionProblem, reasonDuplicateOption, "")
	}
	p.optionProblem = takeStaticProblem(p.optionProblem, problem, "")
	if value != "" && value != "on" && value != "off" {
		p.optionProblem = takeStaticProblem(p.optionProblem, reasonStaticBlockOptionShape, "")
	}
	if carriesComment(src, node.Span) {
		p.optionProblem = takeStaticProblem(p.optionProblem, reasonStaticBlockComment, "")
	}
}

func (p *staticBlockParts) collectIGPTable(src string, node *birdcfg.Node, words []string) {
	p.igpCount++
	value, problem := staticIGPTableWords(words)
	if p.igpCount == 1 {
		p.igpTable = value
	}
	p.optionProblem = takeStaticProblem(p.optionProblem, problem, "")
	if carriesComment(src, node.Span) {
		p.optionProblem = takeStaticProblem(p.optionProblem, reasonStaticBlockComment, "")
	}
}

func (p *staticBlockParts) applyBlock(block *StaticBlock) {
	if len(p.channels) != 0 {
		block.Family = p.channels[0].kind
		block.Table = p.channels[0].table
		for _, channel := range p.channels {
			p.channelProblem = takeStaticProblem(p.channelProblem, channel.problem, "")
			if block.Table == "" && channel.table != "" {
				block.Table = channel.table
			}
		}
		if len(p.channels) > 1 && p.channelProblem == "" {
			p.channelProblem = reasonStaticChannels
		}
	} else if p.channelProblem == "" {
		p.channelProblem = reasonStaticBlockNoChannel
	}
}

func staticBlockFormProblem(family string, parts staticBlockParts, inherited bool) string {
	if !inherited && parts.includeProblem == "" && !staticBlockOtherTypeChannels(parts.channels) && parts.channelProblem == "" {
		parts.routeProblem = validateStaticBlockRoutes(parts, family)
	}
	switch {
	case inherited:
		return reasonStaticBlockInherited
	case parts.includeProblem != "":
		return parts.includeProblem
	case staticBlockOtherTypeChannels(parts.channels):
		return reasonStaticBlockReadOnly
	case parts.channelProblem != "":
		return parts.channelProblem
	case parts.optionProblem != "":
		return parts.optionProblem
	case parts.igpCount > 1:
		return reasonStaticBlockIGPTables
	}
	return parts.routeProblem
}

func validateStaticBlockRoutes(parts staticBlockParts, family string) string {
	for _, route := range parts.routes {
		if problem := staticRoutePrefixProblem(route.route.Prefix, family); problem != "" {
			return problem
		}
		if problem := staticClauseHeadProblem(route.route.Clause, family); problem != "" {
			return problem
		}
	}
	return parts.routeProblem
}

func takeStaticProblem(current, next, duplicate string) string {
	if current != "" {
		return current
	}
	if next != "" {
		return next
	}
	return duplicate
}

func staticBlockOtherTypeChannels(channels []staticChannel) bool {
	for _, channel := range channels {
		if !staticBlockFormFamily(channel.kind) {
			return true
		}
	}
	return false
}

func staticBlockFormFamily(kind string) bool {
	return kind == "ipv4" || kind == "ipv6" || staticROAFamily(kind)
}

func staticROAFamily(kind string) bool {
	return kind == "roa4" || kind == "roa6"
}

func projectStaticBlockChannel(src string, node *birdcfg.Node, words []string) staticChannel {
	channel := staticChannel{kind: words[0], node: node}
	if len(words) != 1 {
		channel.problem = reasonStaticBlockOptionShape
	}
	if !isBlock(src, node) {
		return channel
	}
	for _, child := range node.Body {
		childWords := statementWords(child)
		if len(childWords) == 0 || childWords[0] != "table" {
			continue
		}
		if channel.tableNode != nil {
			channel.problem = takeStaticProblem(channel.problem, reasonDuplicateOption, "")
			continue
		}
		if len(childWords) != 2 {
			channel.problem = takeStaticProblem(channel.problem, reasonStaticBlockOptionShape, "")
			continue
		}
		channel.table = childWords[1]
		channel.tableNode = child
		if carriesComment(src, child.Span) {
			channel.problem = takeStaticProblem(channel.problem, reasonStaticBlockComment, "")
		}
	}
	return channel
}

func staticCheckLinkWords(words []string) (string, string) {
	switch len(words) {
	case 2:
		return "on", ""
	case 3:
		return canonicalCheckLink(words[2]), ""
	}
	return "", reasonStaticBlockOptionShape
}

func canonicalCheckLink(value string) string {
	switch strings.ToLower(value) {
	case "on", "yes", "true":
		return "on"
	case "off", "no", "false":
		return "off"
	}
	if number, err := strconv.Atoi(value); err == nil {
		if number == 0 {
			return "off"
		}
		return "on"
	}
	return value
}

func staticIGPTableWords(words []string) (string, string) {
	if len(words) != 3 {
		return "", reasonStaticBlockOptionShape
	}
	if problem := validateDraftValue(valueWord, words[2]); problem != "" {
		return "", problem
	}
	return words[2], ""
}

func projectStaticRouteNode(src string, node *birdcfg.Node) (staticRouteNode, bool) {
	tokens := statementTokens(node)
	if len(tokens) < 2 || tokens[0].Text != "route" {
		return staticRouteNode{}, false
	}
	prefix := tokens[1]
	if prefix.Kind == birdcfg.TokenPunctuation || prefix.Kind == birdcfg.TokenOperator || prefix.Kind == birdcfg.TokenInvalid {
		return staticRouteNode{}, false
	}
	clauseEnd := staticRouteClauseEnd(src, node)
	clauseStart := prefix.Span.End.Offset
	if clauseEnd < clauseStart {
		clauseEnd = clauseStart
	}
	textStart, textEnd := trimStaticClauseBounds(src, clauseStart, clauseEnd)
	route := StaticBlockRoute{Prefix: prefix.Text, Clause: src[textStart:textEnd]}
	return staticRouteNode{
		route:       route,
		node:        node,
		prefixToken: prefix,
		clauseStart: textStart,
		clauseEnd:   textEnd,
	}, true
}

func trimStaticClauseBounds(src string, start, end int) (int, int) {
	segment := src[start:end]
	left := strings.TrimLeftFunc(segment, unicode.IsSpace)
	trimmed := strings.TrimRightFunc(left, unicode.IsSpace)
	if trimmed == "" {
		return start, start
	}
	textStart := end - len(left)
	return textStart, textStart + len(trimmed)
}

func staticRouteClauseEnd(src string, node *birdcfg.Node) int {
	start, end := node.Span.Start.Offset, node.Span.End.Offset
	if start < 0 || end > len(src) || end < start {
		return start
	}
	tokens, _ := birdcfg.LexConfigText(node.Span.File, src[start:end])
	for i := len(tokens) - 1; i >= 0; i-- {
		token := tokens[i]
		if token.Kind == birdcfg.TokenEOF {
			continue
		}
		if token.Kind == birdcfg.TokenPunctuation && token.Text == ";" {
			return start + token.Span.Start.Offset
		}
		break
	}
	return end
}

// staticClauseHeadProblem rejects a route clause that does not start with one of
// BIRD's documented static route actions, or in a ROA block with "max N as ASN".
func staticClauseHeadProblem(clause, family string) string {
	tokens, diagnostics := birdcfg.LexConfigText("draft route clause", strings.TrimSpace(clause))
	if len(diagnostics) != 0 {
		return reasonStaticBlockRouteSyntax
	}
	words := make([]string, 0, len(tokens))
	for _, token := range tokens {
		if token.Kind == birdcfg.TokenEOF {
			break
		}
		if token.Kind == birdcfg.TokenPunctuation && token.Text == "{" {
			break
		}
		if token.Kind == birdcfg.TokenPunctuation && (token.Text == ";" || token.Text == "}") {
			return reasonStaticBlockRouteSyntax
		}
		words = append(words, token.Text)
	}
	if staticROAFamily(family) {
		if at := slices.Index(words, "as"); at < 2 || at == len(words)-1 || words[0] != "max" {
			return reasonStaticBlockROAShape
		}
		return ""
	}
	if len(words) == 0 {
		return reasonStaticBlockRouteShape
	}
	switch words[0] {
	case "via", "recursive":
		if len(words) < 2 {
			return reasonStaticBlockRouteShape
		}
		return ""
	case "blackhole", "unreachable", "prohibit", "drop", "reject":
		if len(words) != 1 {
			return reasonStaticBlockRouteShape
		}
		return ""
	case "mpls":
		if len(words) < 3 {
			return reasonStaticBlockRouteShape
		}
		return ""
	}
	return reasonStaticAction
}
