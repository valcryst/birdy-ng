package configmap

import (
	"cmp"
	"errors"
	"fmt"
	"net/netip"
	"slices"
	"strings"

	"github.com/valcryst/birdy-ng/internal/birdcfg"
)

// Build renders the block from the form fields, or returns the parsed block with
// only the requested edits applied, keeping every other statement, channel option
// and comment byte for byte. A zero value renders a new named block.
func (b StaticBlock) Build(name, family, table, igpTable, checkLink string, routes []StaticBlockRoute) (string, error) {
	name = strings.TrimSpace(name)
	family = strings.TrimSpace(family)
	table = strings.TrimSpace(table)
	igpTable = strings.TrimSpace(igpTable)
	checkLink = strings.TrimSpace(checkLink)
	canonicalCheck, problem := staticBlockBuildFields(name, family, table, igpTable, checkLink)
	if problem != "" {
		return "", errors.New("static block build: " + problem)
	}
	normalized, problem := normalizeStaticBlockRoutes(family, routes)
	if problem != "" {
		return "", errors.New("static block build: " + problem)
	}
	source := strings.TrimSpace(b.Code)
	if source == "" {
		if name == "" {
			return "", errors.New("static block build: " + reasonStaticBlockCreateName)
		}
		return renderNewStaticBlock(name, family, table, igpTable, canonicalCheck, normalized), nil
	}
	file, node, existing, problem := readStaticBlockSource(source)
	if problem != "" {
		return "", errors.New("static block build: " + problem)
	}
	if existing.FormProblem != "" {
		return "", errors.New("static block build: " + existing.FormProblem)
	}
	editor := newStaticBlockEdit(file, node)
	if err := editor.applyFields(existing, name, family, table, igpTable, canonicalCheck, normalized); err != nil {
		return "", err
	}
	return editor.finish(name, family, table, igpTable, canonicalCheck, normalized)
}

func staticBlockBuildFields(name, family, table, igpTable, checkLink string) (string, string) {
	if name != "" {
		if problem := validateDraftValue(valueWord, name); problem != "" {
			return "", problem
		}
	}
	if family != "ipv4" && family != "ipv6" {
		return "", reasonStaticBlockFamily
	}
	if table != "" {
		if problem := validateDraftValue(valueWord, table); problem != "" {
			return "", problem
		}
	}
	if igpTable != "" {
		if problem := validateDraftValue(valueWord, igpTable); problem != "" {
			return "", problem
		}
	}
	if checkLink == "" {
		return "", ""
	}
	canonical := canonicalCheckLink(checkLink)
	if canonical != "on" && canonical != "off" {
		return "", reasonValueChoice
	}
	return canonical, ""
}

func normalizeStaticBlockRoutes(family string, routes []StaticBlockRoute) ([]StaticBlockRoute, string) {
	out := make([]StaticBlockRoute, 0, len(routes))
	for _, route := range routes {
		prefix := strings.TrimSpace(route.Prefix)
		clause := strings.TrimSpace(route.Clause)
		if problem := staticRouteProbeProblem(prefix, clause, family); problem != "" {
			return nil, problem
		}
		out = append(out, StaticBlockRoute{Prefix: prefix, Clause: clause})
	}
	return out, ""
}

func staticRoutePrefixProblem(prefix, family string) string {
	if problem := validateDraftValue(valuePrefix, prefix); problem != "" {
		return problem
	}
	parsed, err := netip.ParsePrefix(prefix)
	if err != nil || parsed != parsed.Masked() {
		return reasonValuePrefix
	}
	if family == "ipv4" && !parsed.Addr().Is4() || family == "ipv6" && !parsed.Addr().Is6() {
		return reasonStaticFamily
	}
	return ""
}

func staticRouteProbeProblem(prefix, clause, family string) string {
	if problem := staticRoutePrefixProblem(prefix, family); problem != "" {
		return problem
	}
	if clause == "" {
		return reasonStaticBlockRouteShape
	}
	if problem := staticClauseHeadProblem(clause); problem != "" {
		return problem
	}
	text := "protocol static __block_probe {\n  " + family + ";\n  route " + prefix + " " + clause + staticRouteTerminator(clause) + "\n}\n"
	file, diagnostics := birdcfg.ParseFile("static block route probe", text)
	if len(diagnostics) != 0 {
		return reasonStaticBlockRouteSyntax
	}
	if len(file.Nodes) != 1 || !staticBlockNode(file.Nodes[0]) || !isBlock(text, file.Nodes[0]) {
		return reasonStaticBlockRouteEscape
	}
	node := file.Nodes[0]
	if len(node.Body) != 2 || staticBlockHasInclude(node) {
		return reasonStaticBlockRouteEscape
	}
	var routeNode *birdcfg.Node
	for _, child := range node.Body {
		if headKey(child) == "route" {
			routeNode = child
		}
	}
	if routeNode == nil || !nodeEndsWithSemicolon(text, routeNode) {
		return reasonStaticBlockRouteSyntax
	}
	parsed, ok := projectStaticRouteNode(text, routeNode)
	if !ok || parsed.route.Prefix != prefix || parsed.route.Clause != clause {
		return reasonStaticBlockRouteEscape
	}
	return ""
}

func nodeEndsWithSemicolon(src string, node *birdcfg.Node) bool {
	end := node.Span.End.Offset
	return end > node.Span.Start.Offset && end <= len(src) && src[end-1] == ';'
}

func renderNewStaticBlock(name, family, table, igpTable, checkLink string, routes []StaticBlockRoute) string {
	var out strings.Builder
	out.WriteString("protocol static " + name + " {\n")
	if table == "" {
		out.WriteString("  " + family + ";\n")
	} else {
		out.WriteString("  " + family + " { table " + table + "; };\n")
	}
	if checkLink != "" {
		out.WriteString("  check link " + checkLink + ";\n")
	}
	if igpTable != "" {
		out.WriteString("  igp table " + igpTable + ";\n")
	}
	for _, route := range routes {
		out.WriteString("  " + renderStaticRoute(route) + "\n")
	}
	out.WriteString("}")
	return out.String()
}

func renderStaticRoute(route StaticBlockRoute) string {
	return "route " + route.Prefix + " " + route.Clause + staticRouteTerminator(route.Clause)
}

// A clause may end in a line comment, which would swallow a semicolon on the
// same line.
func staticRouteTerminator(clause string) string {
	tokens, _ := birdcfg.LexConfigText("static route end", clause+";")
	for i := len(tokens) - 1; i >= 0; i-- {
		if tokens[i].Kind == birdcfg.TokenEOF {
			continue
		}
		if tokens[i].Text == ";" {
			return ";"
		}
		break
	}
	return "\n;"
}

func readStaticBlockSource(source string) (*birdcfg.File, *birdcfg.Node, StaticBlock, string) {
	file, diagnostics := birdcfg.ParseFile("static block editor", source)
	if len(diagnostics) != 0 {
		return nil, nil, StaticBlock{}, reasonStaticBlockSyntax
	}
	if len(file.Nodes) != 1 {
		return file, nil, StaticBlock{}, reasonStaticBlockEscape
	}
	node := file.Nodes[0]
	if !staticBlockNode(node) {
		return file, node, StaticBlock{}, reasonStaticBlockSyntax
	}
	if node.Span.Start.Offset != 0 || node.Span.End.Offset != len(source) || !isBlock(source, node) {
		return file, node, StaticBlock{}, reasonStaticBlockEscape
	}
	if staticBlockHasInclude(node) {
		return file, node, StaticBlock{}, reasonStaticBlockInclude
	}
	block, ok := projectStaticBlock(file, node)
	if !ok {
		return file, node, StaticBlock{}, reasonStaticBlockSyntax
	}
	return file, node, block, ""
}

type staticBlockEdit struct {
	file    *birdcfg.File
	source  string
	node    *birdcfg.Node
	edits   []birdcfg.Edit
	inserts map[insertAnchor]*insertPlan
}

func newStaticBlockEdit(file *birdcfg.File, node *birdcfg.Node) *staticBlockEdit {
	return &staticBlockEdit{
		file:    file,
		source:  file.Source.Text,
		node:    node,
		inserts: make(map[insertAnchor]*insertPlan),
	}
}

func (e *staticBlockEdit) addEdit(span birdcfg.Span, text string) {
	e.edits = append(e.edits, birdcfg.Edit{Span: span, Text: text})
}

func (e *staticBlockEdit) insertAt(anchor insertAnchor, statement string) {
	plan, ok := e.inserts[anchor]
	if !ok {
		plan = &insertPlan{}
		e.inserts[anchor] = plan
	}
	plan.addStatement(statement)
}

func (e *staticBlockEdit) applyFields(existing StaticBlock, name, family, table, igpTable, checkLink string, routes []StaticBlockRoute) error {
	if err := e.setName(name); err != nil {
		return err
	}
	if err := e.applyChannel(family, table); err != nil {
		return err
	}
	if checkLink != existing.CheckLink {
		if err := e.applyCheckLink(checkLink); err != nil {
			return err
		}
	}
	if igpTable != existing.IGPTable {
		if err := e.applyIGPTable(igpTable); err != nil {
			return err
		}
	}
	return e.applyRoutes(staticBlockRouteNodes(e.source, e.node), routes)
}

func (e *staticBlockEdit) setName(name string) error {
	current, inherited, ok := staticProtocolHead(e.node)
	if !ok || inherited {
		return errors.New("static block build: " + reasonStaticBlockInherited)
	}
	if name == current {
		return nil
	}
	tokens := statementTokens(e.node)
	switch {
	case current == "":
		if len(tokens) != 2 {
			return errors.New("static block build: " + reasonStaticBlockOptionShape)
		}
		offset := tokens[1].Span.End.Offset
		e.addEdit(editSpan(e.file.Source.Path, offset, offset), " "+name)
	case name == "":
		if len(tokens) < 3 {
			return errors.New("static block build: " + reasonStaticBlockOptionShape)
		}
		gapStart, nameEnd := tokens[1].Span.End.Offset, tokens[2].Span.End.Offset
		if strings.TrimSpace(e.source[gapStart:tokens[2].Span.Start.Offset]) != "" {
			return errors.New("static block build: " + reasonStaticBlockComment)
		}
		e.addEdit(editSpan(e.file.Source.Path, gapStart, nameEnd), "")
	default:
		if len(tokens) < 3 {
			return errors.New("static block build: " + reasonStaticBlockOptionShape)
		}
		e.addEdit(tokens[2].Span, name)
	}
	return nil
}

func staticBlockChannels(src string, node *birdcfg.Node) []staticChannel {
	var channels []staticChannel
	for _, child := range node.Body {
		words := statementWords(child)
		if len(words) != 0 && staticChannelKinds[words[0]] {
			channels = append(channels, projectStaticBlockChannel(src, child, words))
		}
	}
	return channels
}

func (e *staticBlockEdit) applyChannel(family, table string) error {
	channels := staticBlockChannels(e.source, e.node)
	if len(channels) != 1 {
		return errors.New("static block build: " + reasonStaticBlockNoChannel)
	}
	channel := channels[0]
	if channel.kind != "ipv4" && channel.kind != "ipv6" {
		return errors.New("static block build: " + reasonStaticBlockReadOnly)
	}
	if channel.kind == family && channel.table == table {
		return nil
	}
	if e.collapseChannelToBare(channel, family, table) {
		return nil
	}
	if channel.kind != family {
		tokens := statementTokens(channel.node)
		if len(tokens) == 0 {
			return errors.New("static block build: " + reasonStaticBlockOptionShape)
		}
		e.addEdit(tokens[0].Span, family)
	}
	if channel.table == table {
		return nil
	}
	return e.applyChannelTable(channel, table)
}

func (e *staticBlockEdit) collapseChannelToBare(channel staticChannel, family, table string) bool {
	if table != "" || channel.tableNode == nil || len(channel.node.Body) != 1 || !isBlock(e.source, channel.node) {
		return false
	}
	if carriesComment(e.source, channel.node.Span) {
		return false
	}
	e.addEdit(channel.node.Span, family+";")
	return true
}

func (e *staticBlockEdit) applyChannelTable(channel staticChannel, table string) error {
	if channel.table != "" && table != "" {
		if channel.tableNode == nil {
			return errors.New("static block build: " + reasonStaticBlockOptionShape)
		}
		tokens := statementTokens(channel.tableNode)
		if len(tokens) != 2 {
			return errors.New("static block build: " + reasonStaticBlockOptionShape)
		}
		e.addEdit(tokens[1].Span, table)
		return nil
	}
	if channel.table != "" {
		if carriesComment(e.source, channel.tableNode.Span) {
			return errors.New("static block build: " + reasonStaticBlockComment)
		}
		e.edits = append(e.edits, deleteStatement(blockRef{file: e.file, node: channel.tableNode}))
		return nil
	}
	if isBlock(e.source, channel.node) {
		anchor, ok := bodyInsertAnchor(blockRef{file: e.file, node: channel.node})
		if !ok {
			return errors.New("static block build: " + reasonBlockNoBody)
		}
		e.insertAt(anchor, "table "+table+";")
		return nil
	}
	semicolon := nodeSemicolonOffset(e.source, channel.node)
	if semicolon < 0 {
		return errors.New("static block build: " + reasonStaticBlockOptionShape)
	}
	e.addEdit(editSpan(e.file.Source.Path, semicolon, semicolon), " { table "+table+"; }")
	return nil
}

func nodeSemicolonOffset(src string, node *birdcfg.Node) int {
	start, end := node.Span.Start.Offset, node.Span.End.Offset
	if start < 0 || end > len(src) || end < start {
		return -1
	}
	tokens, _ := birdcfg.LexConfigText(node.Span.File, src[start:end])
	for i := len(tokens) - 1; i >= 0; i-- {
		if tokens[i].Kind == birdcfg.TokenEOF {
			continue
		}
		if tokens[i].Kind == birdcfg.TokenPunctuation && tokens[i].Text == ";" {
			return start + tokens[i].Span.Start.Offset
		}
		return -1
	}
	return -1
}

func (e *staticBlockEdit) optionNodes(key ...string) []*birdcfg.Node {
	var nodes []*birdcfg.Node
	for _, child := range e.node.Body {
		if wordsStartWith(statementWords(child), key) {
			nodes = append(nodes, child)
		}
	}
	return nodes
}

func (e *staticBlockEdit) optionAnchor() (insertAnchor, bool) {
	for _, child := range e.node.Body {
		if headKey(child) == "route" {
			return beforeNodeAnchor(e.file, child), true
		}
	}
	return bodyInsertAnchor(blockRef{file: e.file, node: e.node})
}

func beforeNodeAnchor(file *birdcfg.File, node *birdcfg.Node) insertAnchor {
	src := file.Source.Text
	lineStart := lineStartOffset(src, node.Span.Start.Offset)
	if strings.TrimSpace(src[lineStart:node.Span.Start.Offset]) == "" {
		indent := lineIndent(src, node.Span.Start.Offset)
		return insertAnchor{file: file, offset: lineStart, before: indent, between: "\n" + indent, after: "\n"}
	}
	return insertAnchor{file: file, offset: node.Span.Start.Offset, between: " ", after: " "}
}

func (e *staticBlockEdit) applyCheckLink(desired string) error {
	nodes := e.optionNodes("check", "link")
	switch len(nodes) {
	case 0:
		if desired == "" {
			return nil
		}
		anchor, ok := e.optionAnchor()
		if !ok {
			return errors.New("static block build: " + reasonBlockNoBody)
		}
		e.insertAt(anchor, "check link "+desired+";")
		return nil
	case 1:
		return e.rewriteCheckLink(nodes[0], desired)
	}
	return errors.New("static block build: " + reasonDuplicateOption)
}

func (e *staticBlockEdit) rewriteCheckLink(node *birdcfg.Node, desired string) error {
	if desired == "" {
		if carriesComment(e.source, node.Span) {
			return errors.New("static block build: " + reasonStaticBlockComment)
		}
		e.edits = append(e.edits, deleteStatement(blockRef{file: e.file, node: node}))
		return nil
	}
	tokens := statementTokens(node)
	switch len(tokens) {
	case 2:
		if desired == "on" {
			return nil
		}
		return e.addValueBeforeSemicolon(node, tokens[1], desired)
	case 3:
		if canonicalCheckLink(tokens[2].Text) == desired {
			return nil
		}
		e.addEdit(tokens[2].Span, desired)
		return nil
	}
	return errors.New("static block build: " + reasonStaticBlockOptionShape)
}

func (e *staticBlockEdit) addValueBeforeSemicolon(node *birdcfg.Node, last birdcfg.Token, value string) error {
	semicolon := nodeSemicolonOffset(e.source, node)
	if semicolon < last.Span.End.Offset {
		return errors.New("static block build: " + reasonStaticBlockOptionShape)
	}
	if strings.TrimSpace(e.source[last.Span.End.Offset:semicolon]) == "" {
		e.addEdit(editSpan(e.file.Source.Path, last.Span.End.Offset, semicolon), " "+value)
		return nil
	}
	e.addEdit(editSpan(e.file.Source.Path, semicolon, semicolon), " "+value)
	return nil
}

func (e *staticBlockEdit) applyIGPTable(desired string) error {
	nodes := e.optionNodes("igp", "table")
	switch len(nodes) {
	case 0:
		if desired == "" {
			return nil
		}
		anchor, ok := e.optionAnchor()
		if !ok {
			return errors.New("static block build: " + reasonBlockNoBody)
		}
		e.insertAt(anchor, "igp table "+desired+";")
		return nil
	case 1:
		return e.rewriteIGPTable(nodes[0], desired)
	}
	return errors.New("static block build: " + reasonDuplicateOption)
}

func (e *staticBlockEdit) rewriteIGPTable(node *birdcfg.Node, desired string) error {
	if desired == "" {
		if carriesComment(e.source, node.Span) {
			return errors.New("static block build: " + reasonStaticBlockComment)
		}
		e.edits = append(e.edits, deleteStatement(blockRef{file: e.file, node: node}))
		return nil
	}
	tokens := statementTokens(node)
	if len(tokens) != 3 {
		return errors.New("static block build: " + reasonStaticBlockOptionShape)
	}
	e.addEdit(tokens[2].Span, desired)
	return nil
}

func staticBlockRouteNodes(src string, node *birdcfg.Node) []staticRouteNode {
	var routes []staticRouteNode
	for _, child := range node.Body {
		if headKey(child) != "route" {
			continue
		}
		if route, ok := projectStaticRouteNode(src, child); ok {
			routes = append(routes, route)
		}
	}
	return routes
}

func (e *staticBlockEdit) applyRoutes(existing []staticRouteNode, desired []StaticBlockRoute) error {
	matches := staticRouteMatches(existing, desired)
	existingAt, desiredAt := 0, 0
	for _, match := range matches {
		if err := e.applyRouteGap(existing, desired, existingAt, match[0], desiredAt, match[1]); err != nil {
			return err
		}
		existingAt, desiredAt = match[0]+1, match[1]+1
	}
	return e.applyRouteGap(existing, desired, existingAt, len(existing), desiredAt, len(desired))
}

func staticRouteMatches(existing []staticRouteNode, desired []StaticBlockRoute) [][2]int {
	rows, cols := len(existing), len(desired)
	lengths := make([][]int, rows+1)
	for i := range lengths {
		lengths[i] = make([]int, cols+1)
	}
	for i := rows - 1; i >= 0; i-- {
		for j := cols - 1; j >= 0; j-- {
			if sameStaticRoute(existing[i].route, desired[j]) {
				lengths[i][j] = lengths[i+1][j+1] + 1
			} else {
				lengths[i][j] = max(lengths[i+1][j], lengths[i][j+1])
			}
		}
	}
	var matches [][2]int
	for i, j := 0, 0; i < rows && j < cols; {
		switch {
		case sameStaticRoute(existing[i].route, desired[j]):
			matches = append(matches, [2]int{i, j})
			i++
			j++
		case lengths[i+1][j] >= lengths[i][j+1]:
			i++
		default:
			j++
		}
	}
	return matches
}

func sameStaticRoute(a, b StaticBlockRoute) bool {
	return a.Prefix == b.Prefix && a.Clause == b.Clause
}

func (e *staticBlockEdit) applyRouteGap(existing []staticRouteNode, desired []StaticBlockRoute, fromExisting, toExisting, fromDesired, toDesired int) error {
	pairs := min(toExisting-fromExisting, toDesired-fromDesired)
	for offset := 0; offset < pairs; offset++ {
		old := existing[fromExisting+offset]
		next := desired[fromDesired+offset]
		if err := e.changeRoute(old, next); err != nil {
			return err
		}
	}
	for at := fromExisting + pairs; at < toExisting; at++ {
		e.edits = append(e.edits, deleteStatement(blockRef{file: e.file, node: existing[at].node}))
	}
	if fromDesired+pairs >= toDesired {
		return nil
	}
	anchor, ok := e.routeInsertAnchor(existing, toExisting)
	if !ok {
		return errors.New("static block build: " + reasonBlockNoBody)
	}
	for at := fromDesired + pairs; at < toDesired; at++ {
		e.insertAt(anchor, renderStaticRoute(desired[at]))
	}
	return nil
}

func (e *staticBlockEdit) routeInsertAnchor(existing []staticRouteNode, next int) (insertAnchor, bool) {
	if next < len(existing) {
		return beforeNodeAnchor(e.file, existing[next].node), true
	}
	return bodyInsertAnchor(blockRef{file: e.file, node: e.node})
}

func (e *staticBlockEdit) changeRoute(old staticRouteNode, next StaticBlockRoute) error {
	if old.route.Prefix != next.Prefix {
		e.addEdit(old.prefixToken.Span, next.Prefix)
	}
	if old.route.Clause != next.Clause {
		clause := next.Clause
		if end := staticRouteTerminator(clause); end != ";" {
			clause += strings.TrimSuffix(end, ";")
		}
		e.addEdit(editSpan(e.file.Source.Path, old.clauseStart, old.clauseEnd), clause)
	}
	return nil
}

func (e *staticBlockEdit) finish(name, family, table, igpTable, checkLink string, desired []StaticBlockRoute) (string, error) {
	edits := e.mergedEdits()
	if len(edits) == 0 {
		return e.source, nil
	}
	result, err := birdcfg.ApplyEdits(e.file, edits)
	if err != nil {
		return "", fmt.Errorf("static block build: %w", err)
	}
	if problem := verifyStaticBlockResult(result, name, family, table, igpTable, checkLink, desired); problem != "" {
		return "", errors.New("static block build: " + problem)
	}
	return result, nil
}

func (e *staticBlockEdit) mergedEdits() []birdcfg.Edit {
	edits := slices.Clone(e.edits)
	anchors := make([]insertAnchor, 0, len(e.inserts))
	for anchor := range e.inserts {
		anchors = append(anchors, anchor)
	}
	slices.SortFunc(anchors, compareInsertAnchors)
	for _, anchor := range anchors {
		insert := anchor.edit(e.inserts[anchor].ordered())
		edits = mergeStaticBlockInsert(edits, insert)
	}
	return edits
}

func compareInsertAnchors(a, b insertAnchor) int {
	for _, order := range []int{
		cmp.Compare(a.offset, b.offset),
		strings.Compare(a.before, b.before),
		strings.Compare(a.between, b.between),
		strings.Compare(a.after, b.after),
	} {
		if order != 0 {
			return order
		}
	}
	return 0
}

// mergeStaticBlockInsert folds an insertion at an edited statement's anchor into
// that edit, so the same bytes never carry both a deletion and an insertion.
func mergeStaticBlockInsert(edits []birdcfg.Edit, insert birdcfg.Edit) []birdcfg.Edit {
	offset := insert.Span.Start.Offset
	for at := range edits {
		span := edits[at].Span
		if span.Start.Offset <= offset && offset < span.End.Offset {
			edits[at].Text = insert.Text + edits[at].Text
			return edits
		}
	}
	for at := range edits {
		span := edits[at].Span
		if span.Start.Offset == offset && span.End.Offset == offset {
			edits[at].Text += insert.Text
			return edits
		}
	}
	return append(edits, insert)
}

func verifyStaticBlockResult(result, name, family, table, igpTable, checkLink string, desired []StaticBlockRoute) string {
	_, _, block, problem := readStaticBlockSource(strings.TrimSpace(result))
	if problem != "" {
		return problem
	}
	if block.FormProblem != "" {
		return block.FormProblem
	}
	if block.Name != name || block.Family != family || block.Table != table || block.IGPTable != igpTable || block.CheckLink != checkLink {
		return "the edit did not preserve the requested block fields"
	}
	if len(block.Routes) != len(desired) {
		return "the edit did not preserve the requested routes"
	}
	for at := range desired {
		if !sameStaticRoute(block.Routes[at], desired[at]) {
			return "the edit did not preserve the requested routes"
		}
	}
	return ""
}
