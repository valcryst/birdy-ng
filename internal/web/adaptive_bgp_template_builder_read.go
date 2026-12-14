package web

import (
	"slices"
	"strconv"
	"strings"

	"github.com/valcryst/birdy-ng/internal/birdcfg"
	"github.com/valcryst/birdy-ng/internal/configmap"
)

const templateEditPrefix = "template bgp birdy_template_edit {"

type bgpTemplateEdit struct {
	file *birdcfg.File
	root *birdcfg.Node
	base bgpTemplateBuilder

	fields     map[string]*birdcfg.Node
	channels   map[string]*birdcfg.Node
	statements map[string][]templateStatement
	shadowed   map[string]bool
}

type templateStatement struct {
	Input string
	Label string
	Node  *birdcfg.Node
}

func readBGPTemplateEdit(body string, catalog bgpTemplateCatalog, path string) *bgpTemplateEdit {
	file, diagnostics := birdcfg.ParseFile("template edit", templateEditPrefix+body+"}")
	if len(diagnostics) != 0 || len(file.Nodes) != 1 || !file.Nodes[0].Braced {
		return nil
	}
	e := &bgpTemplateEdit{
		file: file, root: file.Nodes[0], fields: map[string]*birdcfg.Node{}, channels: map[string]*birdcfg.Node{},
		statements: map[string][]templateStatement{}, shadowed: map[string]bool{},
		base: bgpTemplateBuilder{Mode: builderModeBuilder, Session: map[string]string{}, Statements: map[string]string{}, Channels: emptyBuilderChannels()},
	}
	e.readOptions(e.root.Body, "", bgpTemplateSessionOptions, e.base.Session)
	reader := peerChainReader{catalog: catalog, localAS: e.base.Session["localAS"], file: path}
	families := birdcfg.BGPChannelNames()
	for _, node := range e.root.Body {
		if key := templateNodeKey(node); slices.Contains(families, key) && len(node.Values) == 0 {
			e.channels[key] = node
		}
	}
	for i := range e.base.Channels {
		channel := &e.base.Channels[i]
		if node := e.channels[channel.Family]; node != nil {
			channel.Declared, channel.Ticked = true, true
			e.readChannel(channel, node, reader)
		}
	}
	e.readStatements(e.root.Body, "")
	return e
}

func (e *bgpTemplateEdit) readChannel(c *bgpTemplateChannel, node *birdcfg.Node, reader peerChainReader) {
	e.readOptions(node.Body, c.Family, bgpTemplateChannelOptions, c.Options)
	for _, limit := range bgpTemplateLimitOptions {
		field := builderChannelInput(c.Family, limit.Input)
		if n := e.uniqueOption(node.Body, field, limit.Statement); n != nil {
			value, action, ok := readTemplateLimit(n)
			if ok && templateStatementComments(e.file.Source.Text, n, "") {
				c.Options[limit.Input], c.Options[limit.Input+"_action"] = value, action
				e.fields[field] = n
			} else {
				e.shadowed[field] = true
			}
		}
	}
	c.Import = e.readDirection(node.Body, c.Family, "import", reader)
	c.Export = e.readDirection(node.Body, c.Family, "export", reader)
	e.readStatements(node.Body, c.Family)
}

func (e *bgpTemplateEdit) readOptions(nodes []*birdcfg.Node, family string, options []builderOption, values map[string]string) {
	for _, option := range options {
		field := option.Input
		if family != "" {
			field = builderChannelInput(family, field)
		}
		keys := []string{option.Statement}
		switch option.Input {
		case "localAS":
			keys = append(keys, "local")
		case "multihop":
			keys = append(keys, "direct")
		}
		if node := e.uniqueOption(nodes, field, keys...); node != nil {
			if value, ok := readTemplateOption(option, node); ok && templateStatementComments(e.file.Source.Text, node, "") {
				values[option.Input], e.fields[field] = value, node
			} else {
				e.shadowed[field] = true
			}
		}
	}
}

func (e *bgpTemplateEdit) uniqueOption(nodes []*birdcfg.Node, field string, keys ...string) *birdcfg.Node {
	var result *birdcfg.Node
	for _, node := range nodes {
		if !slices.Contains(keys, templateNodeKey(node)) {
			continue
		}
		if result != nil {
			e.shadowed[field] = true
			return nil
		}
		result = node
	}
	return result
}

func readTemplateOption(option builderOption, node *birdcfg.Node) (string, bool) {
	if node.Braced || len(node.Values) > 1 || templateNodeKey(node) == "local" {
		return "", false
	}
	value := ""
	if len(node.Values) == 1 {
		value = node.Values[0].Text
	}
	switch {
	case option.Input == "multihop" && templateNodeKey(node) == "direct":
		value = "direct"
	case option.Input == "multihop" && value == "":
		value = "64"
	case option.Kind == builderSwitch || option.Input == "gracefulRestart" || option.Input == "next_hop_self":
		switch value {
		case "", "yes", "true":
			value = "on"
		case "no", "false":
			value = "off"
		}
	}
	return value, value != "" && option.problem(value) == ""
}

func readTemplateLimit(node *birdcfg.Node) (string, string, bool) {
	if node.Braced || len(node.Values) == 0 {
		return "", "", false
	}
	value := node.Values[0].Text
	if len(node.Values) == 1 && value == builderLimitOff {
		return value, "", true
	}
	if builderNumberProblem(value, 0, builderMaxLimit, false) != "" {
		return "", "", false
	}
	if len(node.Values) == 1 {
		return value, "disable", true
	}
	if len(node.Values) == 3 && node.Values[1].Text == "action" && slices.Contains(builderLimitActions, node.Values[2].Text) {
		return value, node.Values[2].Text, true
	}
	return "", "", false
}

func (e *bgpTemplateEdit) readDirection(nodes []*birdcfg.Node, family, direction string, reader peerChainReader) bgpTemplateDirection {
	field := builderChannelInput(family, direction)
	keys := []string{direction, direction + " filter"}
	if direction == "export" {
		keys = append(keys, "export in")
	}
	node := e.uniqueOption(nodes, field, keys...)
	if node == nil {
		return bgpTemplateDirection{}
	}
	e.fields[field] = node
	src := e.file.Source.Text
	key := templateNodeKey(node)
	if key == direction+" filter" && templateStatementComments(src, node, configmap.InlineChainComment(family, direction)) {
		if body, ok := configmap.InlineChainBody(src, node); ok {
			if chain, ok := reader.chainSpec(body, family, direction); ok {
				return chain
			}
		}
	}
	if !node.Braced && len(node.Values) == 1 && templateStatementComments(src, node, "") {
		value := node.Values[0].Text
		switch {
		case key == direction && (value == directionModeAll || value == directionModeNone):
			return bgpTemplateDirection{Mode: value}
		case key == direction+" filter":
			return bgpTemplateDirection{Mode: directionModeFilter, Filter: value}
		}
	}
	return bgpTemplateDirection{Mode: directionModeSource, Source: templateNodeText(src, node)}
}

func (e *bgpTemplateEdit) readStatements(nodes []*birdcfg.Node, family string) {
	claimed := make(map[*birdcfg.Node]bool, len(e.fields)+len(e.channels))
	for _, node := range e.fields {
		claimed[node] = true
	}
	for _, node := range e.channels {
		claimed[node] = true
	}
	for _, node := range nodes {
		if claimed[node] {
			continue
		}
		input := templateStatementInput(family, node)
		e.statements[family] = append(e.statements[family], templateStatement{Input: input, Label: templateNodeKey(node), Node: node})
		e.base.Statements[input] = templateNodeText(e.file.Source.Text, node)
	}
}

func templateStatementInput(family string, node *birdcfg.Node) string {
	return "statement_" + builderChannelInput(family, strconv.Itoa(node.Span.Start.Offset))
}

func templateNodeKey(node *birdcfg.Node) string {
	var words []string
	for _, token := range node.Head {
		words = append(words, token.Text)
	}
	return strings.Join(words, " ")
}

func templateNodeDirection(node *birdcfg.Node) string {
	switch templateNodeKey(node) {
	case "import", "import filter":
		return "import"
	case "export", "export filter", "export in":
		return "export"
	}
	return ""
}

func templateNodeText(src string, node *birdcfg.Node) string {
	return src[node.Span.Start.Offset:node.Span.End.Offset]
}

func templateStatementComments(src string, node *birdcfg.Node, allowed string) bool {
	tokens, _ := birdcfg.LexConfigText("template statement", templateNodeText(src, node))
	for _, token := range tokens {
		for _, trivia := range token.Leading {
			if trivia.Kind != birdcfg.TriviaWhitespace && strings.TrimSpace(trivia.Text) != allowed {
				return false
			}
		}
	}
	return true
}

func templateBuilderStatements(text, family string) (*birdcfg.File, []*birdcfg.Node, bool) {
	const end = "\n}"
	text = "\n" + text + "\n"
	if family != "" {
		text = "\n" + family + " {" + text + "};"
	}
	file, diagnostics := birdcfg.ParseFile("template statements", templateEditPrefix+text+end)
	if len(diagnostics) != 0 || len(file.Nodes) != 1 || !file.Nodes[0].Braced || file.Nodes[0].Span.End.Offset != len(file.Source.Text) {
		return nil, nil, false
	}
	nodes := file.Nodes[0].Body
	if family != "" {
		if len(nodes) != 1 || templateNodeKey(nodes[0]) != family || !nodes[0].Braced ||
			nodes[0].Span.End.Offset != len(file.Source.Text)-len(end) {
			return nil, nil, false
		}
		nodes = nodes[0].Body
	}
	return file, nodes, true
}
