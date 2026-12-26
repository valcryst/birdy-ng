package configmap

import (
	"errors"
	"slices"
	"strings"

	"github.com/valcryst/birdy-ng/internal/birdcfg"
)

// InternalBlock is one kernel, device or direct protocol, addressed by its place in
// the source because BIRD names an anonymous one itself.
type InternalBlock struct {
	Protocol string
	Pipe
}

// BlockText shadows Pipe.BlockText, which would write "protocol pipe".
func (b InternalBlock) BlockText() string { return b.blockText(internalBlockKind(b.Protocol)) }

func internalBlockKind(protocol string) BlockKind { return BlockKind("protocol " + protocol) }

// InternalBlocks leaves out templates, which this editor does not change.
func InternalBlocks(parsed *birdcfg.ParsedConfig, protocol string) []InternalBlock {
	var out []InternalBlock
	for _, block := range protocolBlocksOf(parsed, internalBlockKind(protocol)) {
		out = append(out, InternalBlock{Protocol: protocol, Pipe: block})
	}
	return out
}

func ParseInternalBlock(protocol, text string) (InternalBlock, error) {
	kind := internalBlockKind(protocol)
	if _, err := ReadDeclaredBlock(kind, text); err != nil {
		return InternalBlock{}, err
	}
	block, _ := parseProtocolBlock(kind, text)
	return InternalBlock{Protocol: protocol, Pipe: block}, nil
}

func (u *draftBuilder) applyInternal(drafts []InternalDraft) {
	for _, draft := range drafts {
		switch kind := internalBlockKind(draft.Protocol); kind {
		case KernelBlock, DeviceBlock, DirectBlock:
			u.applyProtocolBlock(kind, draft.PipeDraft)
		default:
			u.block(draft.Protocol, "", reasonInternalProtocol, birdcfg.Span{})
		}
	}
}

const reasonInternalProtocol = "the draft names a protocol other than kernel, device or direct"

type InternalInterface struct {
	Pattern string
	// Preferred is a device option; direct has none.
	Preferred []string
}

type InternalChannel struct {
	Family string
	// Body is empty for a bare "ipv4;".
	Body string
}

// InternalFields splits a protocol body into what a form can edit. Other holds the
// statements it leaves alone.
type InternalFields struct {
	Options    []PipeOption
	Channels   []InternalChannel
	Interfaces []InternalInterface
	// InterfacesWritten is set instead of Interfaces when the form cannot show every
	// interface statement; rewriting only some would change their order.
	InterfacesWritten string
	Other             []string
}

// Option returns the zero option for a key the protocol does not take.
func (f InternalFields) Option(key string) PipeOption {
	at := slices.IndexFunc(f.Options, func(o PipeOption) bool { return o.Key == key })
	if at < 0 {
		return PipeOption{}
	}
	return f.Options[at]
}

func (f InternalFields) Channel(family string) (InternalChannel, bool) {
	at := slices.IndexFunc(f.Channels, func(c InternalChannel) bool { return c.Family == family })
	if at < 0 {
		return InternalChannel{}, false
	}
	return f.Channels[at], true
}

// InternalEdit names what changes. An empty option text or a nil channel removes the
// statement; nil Interfaces keep theirs.
type InternalEdit struct {
	Options    map[string]string
	Channels   map[string]*InternalChannel
	Interfaces []string
	// SetInterfaces tells an emptied list from an untouched one.
	SetInterfaces bool
}

var internalOptionKeys = map[string][]string{
	"kernel": {
		"kernel table", "metric", "scan time", "learn", "persist", "merge paths",
		"graceful restart", "netlink rx buffer", "disabled", "description",
	},
	"device": {"scan time", "disabled", "description"},
	"direct": {"check link", "disabled", "description"},
}

type internalBodyView struct {
	prefix     string
	src        string
	options    []pipeSlot
	channels   []pipeSlot
	interfaces []*birdcfg.Node
	other      []*birdcfg.Node
}

func readInternalBody(protocol, body string) (internalBodyView, error) {
	prefix := string(internalBlockKind(protocol)) + " fields {\n"
	view := internalBodyView{prefix: prefix, src: prefix + body + pipeBodySuffix}
	file, diagnostics := birdcfg.ParseFile("internal fields", view.src)
	if len(diagnostics) != 0 || len(file.Nodes) != 1 {
		return internalBodyView{}, errors.New("the body does not parse as statements")
	}
	for _, key := range internalOptionKeys[protocol] {
		view.options = append(view.options, pipeSlot{name: key})
	}
	for _, node := range file.Nodes[0].Body {
		if err := view.collect(protocol, node); err != nil {
			return internalBodyView{}, err
		}
	}
	return view, nil
}

func (v *internalBodyView) collect(protocol string, node *birdcfg.Node) error {
	words := statementWords(node)
	if family := strings.Join(words, " "); protocol != "device" && (family == "ipv4" || family == "ipv6") {
		if slices.ContainsFunc(v.channels, func(c pipeSlot) bool { return c.name == family }) {
			return errors.New("the " + family + " channel is declared twice")
		}
		v.channels = append(v.channels, pipeSlot{name: family, nodes: []*birdcfg.Node{node}})
		return nil
	}
	if protocol != "kernel" && len(words) > 0 && words[0] == "interface" {
		v.interfaces = append(v.interfaces, node)
		return nil
	}
	at := slices.IndexFunc(v.options, func(o pipeSlot) bool { return wordsStartWith(words, strings.Fields(o.name)) })
	if at < 0 {
		v.other = append(v.other, node)
		return nil
	}
	v.options[at].nodes = append(v.options[at].nodes, node)
	return nil
}

func (v *internalBodyView) text(node *birdcfg.Node) string {
	return strings.TrimSuffix(v.src[node.Span.Start.Offset:node.Span.End.Offset], ";")
}

func (v *internalBodyView) option(slot pipeSlot) PipeOption {
	option := PipeOption{Key: slot.name}
	if len(slot.nodes) == 0 {
		return option
	}
	node := slot.nodes[0]
	if len(slot.nodes) > 1 || node.Braced || birdcfg.SpanHasComment(v.src, node.Span) {
		var written []string
		for _, node := range slot.nodes {
			written = append(written, v.text(node))
		}
		option.Written = strings.Join(written, ";\n")
		return option
	}
	// BIRD reads a switch without a value as on.
	option.Value = "on"
	if tokens := statementTokens(node); len(tokens) > len(strings.Fields(slot.name)) {
		option.Value = sourceText(v.src, tokens[len(strings.Fields(slot.name)):])
	}
	return option
}

func (v *internalBodyView) channelParts(node *birdcfg.Node) (head, body, tail string) {
	open, closeAt, ok := blockBodyOffsets(v.src, node)
	if !ok {
		return "", "", ""
	}
	return v.src[node.Span.Start.Offset : open+1], v.src[open+1 : closeAt], v.src[closeAt:node.Span.End.Offset]
}

func (v *internalBodyView) interfaceValues() ([]InternalInterface, bool) {
	var out []InternalInterface
	for _, node := range v.interfaces {
		tokens := statementTokens(node)
		if len(tokens) < 2 || birdcfg.SpanHasComment(v.src, node.Span) {
			return nil, false
		}
		value := InternalInterface{Pattern: sourceText(v.src, tokens[1:])}
		for _, child := range node.Body {
			words := statementWords(child)
			if len(words) != 2 || words[0] != "preferred" || child.Braced {
				return nil, false
			}
			value.Preferred = append(value.Preferred, words[1])
		}
		out = append(out, value)
	}
	return out, true
}

func ParseInternalFields(protocol, body string) (InternalFields, error) {
	view, err := readInternalBody(protocol, body)
	if err != nil {
		return InternalFields{}, err
	}
	var fields InternalFields
	for _, slot := range view.options {
		fields.Options = append(fields.Options, view.option(slot))
	}
	for _, slot := range view.channels {
		_, body, _ := view.channelParts(slot.nodes[0])
		fields.Channels = append(fields.Channels, InternalChannel{Family: slot.name, Body: body})
	}
	var readable bool
	if fields.Interfaces, readable = view.interfaceValues(); !readable {
		var written []string
		for _, node := range view.interfaces {
			written = append(written, view.text(node)+";")
		}
		fields.InterfacesWritten = strings.Join(written, "\n")
	}
	for _, node := range view.other {
		fields.Other = append(fields.Other, view.text(node))
	}
	return fields, nil
}

// ApplyInternalFields changes only the named statements, so comments and everything
// the form does not know stay where they are.
func ApplyInternalFields(protocol, body string, edit InternalEdit) (string, error) {
	view, err := readInternalBody(protocol, body)
	if err != nil {
		return "", err
	}
	var edits []pipeEdit
	var appended []string
	replace := func(node *birdcfg.Node, text string) {
		switch {
		case node == nil && text != "":
			appended = append(appended, text)
		case node == nil:
		case text == "":
			edits = append(edits, removePipeStatement(view.src, view.prefix, node))
		default:
			edits = append(edits, pipeEdit{node.Span.Start.Offset, node.Span.End.Offset, text})
		}
	}
	for _, slot := range view.options {
		text, changed := edit.Options[slot.name]
		if !changed {
			continue
		}
		if view.option(slot).Written != "" {
			return "", errors.New(slot.name + " can only be edited in the BIRD block")
		}
		replace(slot.first(), text)
	}
	for at := range max(len(view.interfaces), len(edit.Interfaces)) {
		if !edit.SetInterfaces {
			break
		}
		var node *birdcfg.Node
		var text string
		if at < len(view.interfaces) {
			node = view.interfaces[at]
		}
		if at < len(edit.Interfaces) {
			text = edit.Interfaces[at]
		}
		if node != nil && view.text(node)+";" == text {
			continue
		}
		replace(node, text)
	}
	for _, family := range []string{"ipv4", "ipv6"} {
		channel, changed := edit.Channels[family]
		if !changed {
			continue
		}
		var node *birdcfg.Node
		if at := slices.IndexFunc(view.channels, func(c pipeSlot) bool { return c.name == family }); at >= 0 {
			node = view.channels[at].nodes[0]
		}
		if channel == nil {
			replace(node, "")
			continue
		}
		replace(node, view.channelText(node, *channel))
	}
	return finishPipeBody(view.src, view.prefix, edits, appended, "  "), nil
}

func (s pipeSlot) first() *birdcfg.Node {
	if len(s.nodes) == 0 {
		return nil
	}
	return s.nodes[0]
}

func (v *internalBodyView) channelText(node *birdcfg.Node, channel InternalChannel) string {
	head, tail := channel.Family+" {", "};"
	if node != nil && node.Braced {
		head, _, tail = v.channelParts(node)
	}
	if strings.TrimSpace(channel.Body) == "" {
		return channel.Family + ";"
	}
	return head + channel.Body + tail
}

// ApplyChannelFields edits the body of one channel, which takes the table and
// policies of a pipe without its peer. It keeps the space around the statements, so
// the closing brace stays where it was.
func ApplyChannelFields(body string, fields PipeFields, replacements map[string]string) (string, error) {
	core := strings.TrimRight(body, " \t\r\n")
	tail := body[len(core):]
	next, err := applyPipeFields(core, fields, replacements, "    ")
	if err != nil || next == core {
		return body, err
	}
	if strings.TrimSpace(next) == "" {
		return "", nil
	}
	if strings.TrimSpace(core) == "" {
		next = "\n" + strings.TrimLeft(next, "\r\n")
	}
	if strings.Contains(next, "\n") && !strings.Contains(tail, "\n") {
		tail = "\n  "
	}
	return next + tail, nil
}
