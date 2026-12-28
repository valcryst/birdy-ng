package web

import (
	"slices"
	"strings"

	"github.com/valcryst/birdy-ng/internal/birdcfg"
	"github.com/valcryst/birdy-ng/internal/configmap"
)

const templateEditPrefix = "template bgp birdy_template_edit {"

type bgpTemplateEdit struct {
	file *birdcfg.File
	root *birdcfg.Node
	base bgpTemplateBuilder

	fields   map[string]*birdcfg.Node
	channels map[string]*birdcfg.Node
	shadowed map[string]bool
}

func readBGPTemplateEdit(body string, catalog bgpTemplateCatalog, path string) *bgpTemplateEdit {
	file, diagnostics := birdcfg.ParseFile("template edit", templateEditPrefix+body+"}")
	if len(diagnostics) != 0 || len(file.Nodes) != 1 || !file.Nodes[0].Braced {
		return nil
	}
	e := &bgpTemplateEdit{
		file: file, root: file.Nodes[0], fields: map[string]*birdcfg.Node{}, channels: map[string]*birdcfg.Node{},
		shadowed: map[string]bool{},
		base:     bgpTemplateBuilder{Mode: builderModeBuilder, Session: map[string]string{}, Channels: emptyBuilderChannels()},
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
	return e
}

func (e *bgpTemplateEdit) readChannel(c *bgpTemplateChannel, node *birdcfg.Node, reader peerChainReader) {
	e.readOptions(node.Body, c.Family, bgpTemplateChannelOptionsFor(c.Family), c.Options)
	for _, limit := range bgpTemplateLimitOptions {
		field := builderChannelInput(c.Family, limit.Input)
		if n := e.uniqueOption(node.Body, field, limit.Statement); n != nil {
			value, action, ok := readTemplateLimit(e.file.Source.Text, n)
			if ok && !birdcfg.SpanHasComment(e.file.Source.Text, n.Span) {
				c.Options[limit.Input], c.Options[limit.Input+"_action"] = value, action
				e.fields[field] = n
			} else {
				e.shadowed[field] = true
			}
		}
	}
	c.Import = e.readDirection(node.Body, c.Family, "import", reader)
	c.Export = e.readDirection(node.Body, c.Family, "export", reader)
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
		case sourceAddressInput:
			// "local IP" sets the same field, in a form the builder does not split.
			if slices.ContainsFunc(nodes, statesLocalAddress) {
				keys = append(keys, "local")
			}
		}
		if node := e.uniqueOption(nodes, field, keys...); node != nil {
			if value, ok := readTemplateOption(e.file.Source.Text, option, node); ok && !birdcfg.SpanHasComment(e.file.Source.Text, node.Span) {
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

func readTemplateOption(src string, option builderOption, node *birdcfg.Node) (string, bool) {
	if templateNodeKey(node) == "local" {
		return "", false
	}
	if option.Kind == builderSwitch || option.Input == "gracefulRestart" || option.Input == "next_hop_self" {
		// A refused switch may still name an enum value such as aware or ibgp.
		if value, ok := configmap.SessionSwitchValue(src, node, strings.Fields(option.Statement)); ok {
			return value, option.problem(value) == ""
		}
	}
	if node.Braced || len(node.Values) > 1 {
		return "", false
	}
	value := ""
	if len(node.Values) == 1 {
		value = node.Values[0].Text
	}
	if option.Kind == builderText {
		if len(node.Values) != 1 || node.Values[0].Kind != birdcfg.TokenString {
			return "", false
		}
		value = strings.Trim(value, `"`)
	}
	switch {
	case option.Kind == builderASCount && value == "":
		value = configmap.LocalASUnlimited
	case option.Input == "multihop" && templateNodeKey(node) == "direct":
		value = "direct"
	case option.Input == "multihop" && value == "":
		value = "64"
	}
	return value, value != "" && option.problem(value) == ""
}

func statesLocalAddress(node *birdcfg.Node) bool {
	return templateNodeKey(node) == "local" && slices.ContainsFunc(node.Values, func(token birdcfg.Token) bool {
		return token.Kind == birdcfg.TokenIPv4 || token.Kind == birdcfg.TokenIPv6
	})
}

func readTemplateLimit(src string, node *birdcfg.Node) (string, string, bool) {
	if node.Braced {
		return "", "", false
	}
	limit := configmap.ChannelLimitValue(src, node)
	if limit.Value.Origin != configmap.OriginLocal {
		return "", "", false
	}
	value := limit.Value.Value
	if value == builderLimitOff {
		return value, "", true
	}
	if builderNumberProblem(value, 0, builderMaxLimit, false) != "" {
		return "", "", false
	}
	if limit.Action.Value != "" {
		return value, limit.Action.Value, true
	}
	return value, configmap.LimitActionDefault, true
}

func (e *bgpTemplateEdit) readDirection(nodes []*birdcfg.Node, family, direction string, reader peerChainReader) bgpTemplateDirection {
	field := builderChannelInput(family, direction)
	keys := []string{direction, direction + " filter"}
	if direction == "export" {
		// A plain export filter cannot express the prefix prefilter.
		keys = append(keys, "export in")
	}
	node := e.uniqueOption(nodes, field, keys...)
	if node == nil {
		return bgpTemplateDirection{}
	}
	e.fields[field] = node
	src := e.file.Source.Text
	key := templateNodeKey(node)
	if key == direction+" filter" && node.Braced || key == direction && node.Expr != nil {
		if chain, ok := reader.codec(family, direction).templateChain(src, node); ok {
			return chain
		}
	}
	if !node.Braced && len(node.Values) == 1 {
		value := node.Values[0].Text
		switch {
		case key == direction && (value == directionModeAll || value == directionModeNone):
			return bgpTemplateDirection{Mode: value}
		case key == direction+" filter":
			return bgpTemplateDirection{Mode: directionModeFilter, Filter: value}
		}
	}
	e.shadowed[field] = true
	return bgpTemplateDirection{}
}

func (e *bgpTemplateEdit) directionHasComments(field string) bool {
	node := e.fields[field]
	return node != nil && birdcfg.SpanHasComment(e.file.Source.Text, node.Span)
}

// Browsers omit disabled controls, so absence does not mean removal.
func (e *bgpTemplateEdit) lockCommentedPolicies(post *bgpTemplateBuilder) builderProblems {
	var problems builderProblems
	for i := range post.Channels {
		old, channel := e.base.Channels[i], &post.Channels[i]
		for _, direction := range []struct {
			name        string
			old, posted *bgpTemplateDirection
		}{{"import", &old.Import, &channel.Import}, {"export", &old.Export, &channel.Export}} {
			if !e.directionHasComments(builderChannelInput(channel.Family, direction.name)) {
				continue
			}
			if !direction.posted.empty() && !sameTemplateDirection(*direction.old, *direction.posted) {
				problems.add("", "Use BIRD block to edit a policy that contains comments.")
			}
			*direction.posted = *direction.old
		}
	}
	return problems
}

func templateNodeKey(node *birdcfg.Node) string {
	var words []string
	for _, token := range node.Head {
		words = append(words, token.Text)
	}
	return strings.Join(words, " ")
}
