package configmap

import (
	"errors"
	"slices"
	"strings"

	"github.com/valcryst/birdy-ng/internal/birdc"
	"github.com/valcryst/birdy-ng/internal/birdcfg"
)

type PipeFilterKind string

const (
	PipeFilterUnset  PipeFilterKind = ""
	PipeFilterAll    PipeFilterKind = "all"
	PipeFilterNone   PipeFilterKind = "none"
	PipeFilterNamed  PipeFilterKind = "filter"
	PipeFilterInline PipeFilterKind = "chain"
	PipeFilterWhere  PipeFilterKind = "where"
	PipeFilterKeep   PipeFilterKind = "keep"
)

type PipeFilter struct {
	Kind PipeFilterKind
	Name string
	// Written is the statement behind PipeFilterKeep, shown so the operator sees what stays.
	Written string
}

// Keep the AST and source together because the policy node's spans refer to the wrapped body.
type PipePolicy struct {
	Source, Prefix, Expression string
	Node                       *birdcfg.Node
	Filter                     PipeFilter
}

type PipeOption struct {
	Key, Value, Action, Written string
}

var pipeOptionKeys = []string{
	"import limit", "export limit", "max generation", "rpki reload",
	"description", "disabled", "debug", "mrtdump", "restart time", "router id", "hostname", "vrf", "thread group",
}

type PipeFields struct {
	Table, PeerTable string
	Import, Export   PipeFilter
}

const (
	pipeBodyPrefix = "protocol pipe fields {\n"
	pipeBodySuffix = "\n}"
)

// pipeSlot is one directive the form owns; a body that states a slot twice has no single value to show.
type pipeSlot struct {
	name  string
	nodes []*birdcfg.Node
}

type pipeBodyView struct {
	src     string
	table   pipeSlot
	peer    pipeSlot
	in      pipeSlot
	out     pipeSlot
	options []pipeSlot
	other   []string
}

func (v *pipeBodyView) slots() []*pipeSlot {
	return []*pipeSlot{&v.table, &v.peer, &v.in, &v.out}
}

func (v *pipeBodyView) readOptions(nodes []*birdcfg.Node) {
	v.options = make([]pipeSlot, len(pipeOptionKeys))
	for i, key := range pipeOptionKeys {
		v.options[i].name = key
	}
	for _, node := range nodes {
		key := strings.Join(tokenTexts(node.Head), " ")
		at := slices.Index(pipeOptionKeys, key)
		if at >= 0 {
			v.options[at].nodes = append(v.options[at].nodes, node)
		} else if slot := v.slotOf(statementWords(node)); slot == nil {
			v.other = append(v.other, v.nodeText(node))
		}
	}
}

func readPipeBodyView(body string) (pipeBodyView, error) {
	src := pipeBodyPrefix + body + pipeBodySuffix
	file, diagnostics := birdcfg.ParseFile("pipe fields", src)
	if len(diagnostics) != 0 || len(file.Nodes) != 1 {
		return pipeBodyView{}, errors.New("the pipe body does not parse as statements")
	}
	view := pipeBodyView{
		src:   src,
		table: pipeSlot{name: "table"},
		peer:  pipeSlot{name: "peer table"},
		in:    pipeSlot{name: "import"},
		out:   pipeSlot{name: "export"},
	}
	for _, child := range file.Nodes[0].Body {
		if slot := view.slotOf(statementWords(child)); slot != nil {
			slot.nodes = append(slot.nodes, child)
		}
	}
	for _, slot := range view.slots() {
		if len(slot.nodes) > 1 {
			return pipeBodyView{}, errors.New("the pipe states " + slot.name + " more than once")
		}
	}
	view.readOptions(file.Nodes[0].Body)
	return view, nil
}

// import limit, import keep filtered and export limit are other directives that merely share the keyword.
func (v *pipeBodyView) slotOf(words []string) *pipeSlot {
	switch {
	case len(words) >= 1 && words[0] == "table":
		return &v.table
	case len(words) >= 2 && words[0] == "peer" && words[1] == "table":
		return &v.peer
	case len(words) >= 2 && (words[1] == "limit" || words[1] == "keep"):
		return nil
	case len(words) >= 1 && words[0] == "import":
		return &v.in
	case len(words) >= 1 && words[0] == "export":
		return &v.out
	}
	return nil
}

func ParsePipeFields(body string) (PipeFields, error) {
	view, err := readPipeBodyView(body)
	if err != nil {
		return PipeFields{}, err
	}
	return view.fields()
}

func (v *pipeBodyView) fields() (fields PipeFields, err error) {
	if fields.Table, err = v.symbolValue(&v.table, 2); err != nil {
		return PipeFields{}, err
	}
	if fields.PeerTable, err = v.symbolValue(&v.peer, 3); err != nil {
		return PipeFields{}, err
	}
	fields.Import = v.filterValue(&v.in)
	fields.Export = v.filterValue(&v.out)
	return fields, nil
}

func (v *pipeBodyView) symbolValue(slot *pipeSlot, wordCount int) (string, error) {
	if len(slot.nodes) == 0 {
		return "", nil
	}
	words := statementWords(slot.nodes[0])
	if len(words) != wordCount || !birdc.SymbolName(words[wordCount-1]) || len(slot.nodes[0].Body) != 0 {
		return "", errors.New("the pipe states " + slot.name + " in a form the fields cannot show")
	}
	return words[wordCount-1], nil
}

func (v *pipeBodyView) filterValue(slot *pipeSlot) PipeFilter {
	if len(slot.nodes) == 0 {
		return PipeFilter{}
	}
	node := slot.nodes[0]
	words := statementWords(node)
	switch {
	case node.Braced:
	case len(words) == 2 && words[1] == "all":
		return PipeFilter{Kind: PipeFilterAll}
	case len(words) == 2 && words[1] == "none":
		return PipeFilter{Kind: PipeFilterNone}
	case len(words) == 3 && words[1] == "filter" && birdc.SymbolName(words[2]):
		return PipeFilter{Kind: PipeFilterNamed, Name: words[2]}
	}
	return PipeFilter{Kind: PipeFilterKeep, Written: v.nodeText(node)}
}

func (v *pipeBodyView) nodeText(node *birdcfg.Node) string {
	return strings.TrimSuffix(v.src[node.Span.Start.Offset:node.Span.End.Offset], ";")
}

func ParsePipePolicies(body string) ([2]PipePolicy, error) {
	view, err := readPipeBodyView(body)
	if err != nil {
		return [2]PipePolicy{}, err
	}
	return [2]PipePolicy{view.policy(&view.in), view.policy(&view.out)}, nil
}

func (v *pipeBodyView) policy(slot *pipeSlot) PipePolicy {
	filter := v.filterValue(slot)
	policy := PipePolicy{Source: v.src, Filter: filter}
	if len(slot.nodes) == 0 {
		return policy
	}
	node := slot.nodes[0]
	policy.Node = node
	if birdcfg.SpanHasComment(v.src, node.Span) {
		policy.Filter = PipeFilter{Kind: PipeFilterKeep, Written: v.nodeText(node)}
		return policy
	}
	if filter.Kind != PipeFilterKeep {
		return policy
	}
	tokens := statementTokens(node)[1:]
	if len(tokens) >= 3 && tokens[0].Text == "in" {
		policy.Prefix = tokens[1].Text
		tokens = tokens[2:]
	}
	words := tokenTexts(tokens)
	switch {
	case node.Braced && slices.Equal(words, []string{"filter"}):
		policy.Filter.Kind = PipeFilterInline
	case node.Expr != nil && len(words) >= 2 && words[0] == "where":
		policy.Filter.Kind = PipeFilterWhere
		span := node.Expr.ExprSpan()
		policy.Expression = v.src[span.Start.Offset:span.End.Offset]
	case slices.Equal(words, []string{"all"}), slices.Equal(words, []string{"none"}):
		policy.Filter.Kind = PipeFilterKind(words[0])
	case len(words) == 2 && words[0] == "filter" && birdc.SymbolName(words[1]):
		policy.Filter.Kind, policy.Filter.Name = PipeFilterNamed, words[1]
	}
	return policy
}

func ParsePipeOptions(body string) (options []PipeOption, other []string, err error) {
	view, err := readPipeBodyView(body)
	if err != nil {
		return nil, nil, err
	}
	other = view.other
	for _, slot := range view.options {
		option := PipeOption{Key: slot.name}
		switch len(slot.nodes) {
		case 0:
		case 1:
			node := slot.nodes[0]
			if birdcfg.SpanHasComment(view.src, node.Span) || node.Braced && slot.name != "debug" && slot.name != "mrtdump" {
				option.Written = view.nodeText(node)
				break
			}
			option.Value = strings.TrimSpace(strings.TrimPrefix(view.nodeText(node), sourceText(view.src, node.Head)))
			if slot.name == "import limit" || slot.name == "export limit" {
				tokens := node.Values
				if end := len(tokens); end >= 3 && tokens[end-2].Text == "action" {
					option.Value = sourceText(view.src, tokens[:end-2])
					option.Action = tokens[end-1].Text
				}
			}
			if option.Value == "" {
				option.Value = "on"
			}
		default:
			var statements []string
			for _, node := range slot.nodes {
				statements = append(statements, view.nodeText(node))
			}
			option.Written = strings.Join(statements, "; ")
		}
		options = append(options, option)
	}
	return options, other, nil
}

// ApplyPipeBuilder uses already validated replacements, matched against the source rather than posted offsets.
func ApplyPipeBuilder(body string, fields PipeFields, replacements map[string]string) (string, error) {
	return applyPipeFields(body, fields, replacements)
}

type pipeEdit struct {
	start, end int
	text       string
}

// Splice only the owned directives so applying the form does not rewrite surrounding policy.
func ApplyPipeFields(body string, fields PipeFields) (string, error) {
	return applyPipeFields(body, fields, nil)
}

func applyPipeFields(body string, fields PipeFields, replacements map[string]string) (string, error) {
	view, err := readPipeBodyView(body)
	if err != nil {
		return "", err
	}
	current, err := view.fields()
	if err != nil {
		return "", err
	}
	if _, ok := replacements["import"]; ok {
		fields.Import = current.Import
	}
	if _, ok := replacements["export"]; ok {
		fields.Export = current.Export
	}
	if err := checkPipeKeep(current, fields); err != nil {
		return "", err
	}
	type wantedSlot struct {
		slot      *pipeSlot
		text      string
		unchanged bool
	}
	wants := []wantedSlot{
		{&view.table, pipeSymbolStatement("table", fields.Table), current.Table == fields.Table},
		{&view.peer, pipeSymbolStatement("peer table", fields.PeerTable), current.PeerTable == fields.PeerTable},
		{&view.in, pipeFilterStatement("import", fields.Import), sameBodyFilter(current.Import, fields.Import)},
		{&view.out, pipeFilterStatement("export", fields.Export), sameBodyFilter(current.Export, fields.Export)},
	}
	for _, slot := range append([]pipeSlot{view.in, view.out}, view.options...) {
		if text, replace := replacements[slot.name]; replace {
			if len(slot.nodes) > 1 {
				return "", errors.New("the pipe states " + slot.name + " more than once")
			}
			wants = append(wants, wantedSlot{&slot, text, len(slot.nodes) == 0 && text == ""})
		}
	}
	var edits []pipeEdit
	var appended []string
	for _, want := range wants {
		switch {
		case want.unchanged:
		case want.text == "":
			edits = append(edits, removePipeStatement(view.src, want.slot.nodes[0]))
		case len(want.slot.nodes) == 0:
			appended = append(appended, want.text)
		default:
			node := want.slot.nodes[0]
			edits = append(edits, pipeEdit{node.Span.Start.Offset, node.Span.End.Offset, want.text})
		}
	}
	return finishPipeBody(view.src, edits, appended), nil
}

// Written is display text only, so it never decides whether a statement changed.
func sameBodyFilter(a, b PipeFilter) bool {
	return a.Kind == b.Kind && a.Name == b.Name
}

// A keep request without a statement to keep is a stale form, not an instruction to invent one.
func checkPipeKeep(current, wanted PipeFields) error {
	if wanted.Import.Kind == PipeFilterKeep && current.Import.Kind != PipeFilterKeep {
		return errors.New("the pipe has no import statement to keep")
	}
	if wanted.Export.Kind == PipeFilterKeep && current.Export.Kind != PipeFilterKeep {
		return errors.New("the pipe has no export statement to keep")
	}
	for _, name := range []string{wanted.Table, wanted.PeerTable} {
		if name != "" && !birdc.SymbolName(name) {
			return errors.New("a table name is not a plain BIRD symbol")
		}
	}
	for _, filter := range []PipeFilter{wanted.Import, wanted.Export} {
		if filter.Kind == PipeFilterNamed && !birdc.SymbolName(filter.Name) {
			return errors.New("a filter name is not a plain BIRD symbol")
		}
	}
	return nil
}

func pipeSymbolStatement(keyword, name string) string {
	if name == "" {
		return ""
	}
	return keyword + " " + name + ";"
}

// Keep has no text of its own: the existing statement stays, so it yields the empty text and the caller skips the slot.
func pipeFilterStatement(keyword string, filter PipeFilter) string {
	switch filter.Kind {
	case PipeFilterAll, PipeFilterNone:
		return keyword + " " + string(filter.Kind) + ";"
	case PipeFilterNamed:
		return keyword + " filter " + filter.Name + ";"
	}
	return ""
}

// A statement alone on its line takes the line with it, so removing it leaves no blank gap.
func removePipeStatement(src string, node *birdcfg.Node) pipeEdit {
	start, end := node.Span.Start.Offset, node.Span.End.Offset
	lineStart := strings.LastIndexAny(src[:start], "\n") + 1
	lineEnd := end
	for lineEnd < len(src) && (src[lineEnd] == ' ' || src[lineEnd] == '\t') {
		lineEnd++
	}
	if strings.TrimLeft(src[lineStart:start], " \t") == "" {
		switch {
		case lineEnd < len(src)-len(pipeBodySuffix) && src[lineEnd] == '\n':
			return pipeEdit{lineStart, lineEnd + 1, ""}
		// The newline before the wrapper's closing brace is the wrapper's, so the line goes together with the newline in front of it.
		case lineEnd == len(src)-len(pipeBodySuffix) && lineStart > len(pipeBodyPrefix):
			return pipeEdit{lineStart - 1, lineEnd, ""}
		case lineEnd == len(src)-len(pipeBodySuffix):
			return pipeEdit{lineStart, lineEnd, ""}
		}
	}
	return pipeEdit{start, end, ""}
}

func finishPipeBody(src string, edits []pipeEdit, appended []string) string {
	slices.SortFunc(edits, func(a, b pipeEdit) int { return b.start - a.start })
	// Removing two neighboring lines can include their shared newline in both spans.
	lastStart := len(src)
	for _, edit := range edits {
		src = src[:edit.start] + edit.text + src[min(edit.end, lastStart):]
		lastStart = edit.start
	}
	body := strings.TrimSuffix(strings.TrimPrefix(src, pipeBodyPrefix), pipeBodySuffix)
	if len(edits) > 0 {
		body = strings.TrimRight(body, "\r\n")
	}
	if len(appended) == 0 {
		return body
	}
	body = strings.TrimRight(body, " \t\r\n")
	for _, statement := range appended {
		if body != "" {
			body += "\n"
		}
		body += "  " + statement
	}
	return body
}
