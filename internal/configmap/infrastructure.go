package configmap

import (
	"slices"
	"strings"

	"github.com/valcryst/birdy-ng/internal/birdcfg"
)

// InfrastructureSetting is one option of an infrastructure protocol or channel
// with the statement BIRD takes it from.
type InfrastructureSetting struct {
	Key string
	ModelValue
}

// InfrastructureChannel binds its default table when the channel is created, so
// a child keeps its template's table even if more tables are declared in between.
type InfrastructureChannel struct {
	Family       string
	Span         birdcfg.Span
	DefaultTable string
	Settings     []InfrastructureSetting
}

// InfrastructureProtocol is the read-only projection of one infrastructure
// protocol or template, merged with what it inherits. No writer may take it as input.
type InfrastructureProtocol struct {
	Kind       string
	Name       string // empty when BIRD generates the name
	IsTemplate bool
	Parent     string
	Span       birdcfg.Span

	Settings []InfrastructureSetting
	// Interfaces keeps one entry per interface statement, in the order BIRD adds them.
	Interfaces  []ModelValue
	Channels    []InfrastructureChannel
	Unsupported []UnsupportedConstruct

	// Problem is set when the values may not be the ones BIRD uses, so an
	// absent one must not be shown as BIRD's default.
	Problem string

	// MainChannel is set for kernel protocols only. BIRD runs such a protocol on
	// the family of its last channel statement, not on every declared channel.
	MainChannel string
}

// Setting returns the zero ModelValue when no statement sets key.
func (p InfrastructureProtocol) Setting(key string) ModelValue {
	return settingValue(p.Settings, key)
}

// Setting returns the zero ModelValue when no statement sets key.
func (c InfrastructureChannel) Setting(key string) ModelValue {
	return settingValue(c.Settings, key)
}

func settingValue(settings []InfrastructureSetting, key string) ModelValue {
	for _, setting := range settings {
		if setting.Key == key {
			return setting.ModelValue
		}
	}
	return ModelValue{}
}

// BIRD keeps the last statement of a scalar option.
func putSetting(settings *[]InfrastructureSetting, key string, value ModelValue) {
	for at := range *settings {
		if (*settings)[at].Key == key {
			(*settings)[at].ModelValue = value
			return
		}
	}
	*settings = append(*settings, InfrastructureSetting{Key: key, ModelValue: value})
}

type splicedStatement struct {
	src  string
	node *birdcfg.Node
}

func sourcedStatements(files []*birdcfg.File, nodes []*birdcfg.Node) []splicedStatement {
	var out []splicedStatement
	for _, node := range birdcfg.SplicedStatements(nodes) {
		out = append(out, splicedStatement{src: configFileAt(files, node.Span.File).Source.Text, node: node})
	}
	return out
}

// DirectProtocols projects every "protocol direct" and "template direct" of a
// parsed config in BIRD's read order.
func DirectProtocols(parsed *birdcfg.ParsedConfig) []InfrastructureProtocol {
	return resolveInfrastructure(parsed, "direct", applyDirectBody)
}

// infrastructureBody applies a declaration's own statements on top of what it
// inherited. tables holds the declarations a new channel can bind by default.
type infrastructureBody func(files []*birdcfg.File, statement splicedStatement, protocol *InfrastructureProtocol, tables []TableDeclaration)

func resolveInfrastructure(parsed *birdcfg.ParsedConfig, kind string, applyBody infrastructureBody) []InfrastructureProtocol {
	if parsed == nil || len(parsed.Files) == 0 {
		return nil
	}
	var out []InfrastructureProtocol
	// BIRD accepts only an earlier protocol or template as the parent.
	declared := make(map[string]InfrastructureProtocol)
	for _, statement := range sourcedStatements(parsed.Files, parsed.Files[0].Nodes) {
		words := statementWords(statement.node)
		if !declaresProtocol(words, kind) {
			continue
		}
		protocol := inheritedInfrastructure(statement, declared)
		visible := TableDeclarationsBefore(parsed, statement.node.Span)
		applyBody(parsed.Files, statement, &protocol, visible)
		if protocol.Name != "" {
			if _, taken := declared[protocol.Name]; taken {
				protocol.Problem = "The name " + protocol.Name + " is declared more than once; BIRD rejects this."
			}
			declared[protocol.Name] = protocol
		}
		out = append(out, protocol)
	}
	return out
}

func declaresProtocol(words []string, kind string) bool {
	return len(words) >= 2 && (words[0] == "protocol" || words[0] == "template") && words[1] == kind
}

// BIRD has no predefined SADR or MPLS table; the first declared one is the default.
func firstDeclaredTable(declarations []TableDeclaration, family string) string {
	at := slices.IndexFunc(declarations, func(t TableDeclaration) bool { return t.Family == family })
	if at < 0 {
		return ""
	}
	return declarations[at].Name
}

// inheritedInfrastructure is the declaration before its own body is applied.
func inheritedInfrastructure(statement splicedStatement, declared map[string]InfrastructureProtocol) InfrastructureProtocol {
	words := statementWords(statement.node)
	name, parent, readable := infrastructureHead(words[2:])
	protocol := InfrastructureProtocol{Kind: words[1], IsTemplate: words[0] == "template"}
	switch {
	case !readable:
		protocol.Problem = "This declaration head is not read, so inherited values are unknown."
	case parent != "":
		base, found := declared[parent]
		if !found {
			// BIRD also accepts generated names such as direct1, which are not resolved here.
			protocol.Problem = "Birdy cannot resolve the parent " + parent + ", so inherited values are unknown."
			break
		}
		protocol = inheritInfrastructure(base, parent)
		protocol.IsTemplate = words[0] == "template"
	}
	protocol.Name, protocol.Parent, protocol.Span = name, parent, statement.node.Span
	return protocol
}

func missingTableProblem(channels []InfrastructureChannel) string {
	for _, channel := range channels {
		needsDeclaration := channel.Family == "ipv6 sadr" || channel.Family == "mpls"
		if needsDeclaration && channel.Setting("table").Origin == 0 && channel.DefaultTable == "" {
			return "The " + channel.Family + " channel names no table and none is declared before it; BIRD rejects this."
		}
	}
	return ""
}

// BIRD needs a table for every channel and accepts only one kind of IPv6 channel.
func sadrChannelProblem(channels []InfrastructureChannel) string {
	if problem := missingTableProblem(channels); problem != "" {
		return problem
	}
	if infrastructureChannelAt(channels, "ipv6 sadr") >= 0 && infrastructureChannelAt(channels, "ipv6") >= 0 {
		return "Both ipv6 and ipv6 sadr channels are declared; BIRD rejects this."
	}
	return ""
}

func infrastructureChannelAt(channels []InfrastructureChannel, family string) int {
	return slices.IndexFunc(channels, func(c InfrastructureChannel) bool { return c.Family == family })
}

func infrastructureHead(rest []string) (name, parent string, readable bool) {
	switch {
	case len(rest) == 0:
		return "", "", true
	case len(rest) == 1 && rest[0] != "from":
		return rest[0], "", true
	case len(rest) == 2 && rest[0] == "from":
		return "", rest[1], true
	case len(rest) == 3 && rest[1] == "from":
		return rest[0], rest[2], true
	}
	return "", "", false
}

// inheritInfrastructure copies what BIRD copies, restamped as inherited. The
// slices are cloned because the child appends and overrides.
func inheritInfrastructure(base InfrastructureProtocol, parent string) InfrastructureProtocol {
	inherit := func(value ModelValue) ModelValue {
		return inheritValue(ModelValue{}, value, parent)
	}
	out := InfrastructureProtocol{
		Kind:        base.Kind,
		Settings:    slices.Clone(base.Settings),
		Interfaces:  slices.Clone(base.Interfaces),
		Channels:    slices.Clone(base.Channels),
		Unsupported: inheritedConstructs(base.Unsupported, parent),
		MainChannel: base.MainChannel,
	}
	for at := range out.Settings {
		out.Settings[at].ModelValue = inherit(out.Settings[at].ModelValue)
	}
	for at := range out.Interfaces {
		out.Interfaces[at] = inherit(out.Interfaces[at])
	}
	for at := range out.Channels {
		out.Channels[at].Settings = slices.Clone(out.Channels[at].Settings)
		for i := range out.Channels[at].Settings {
			out.Channels[at].Settings[i].ModelValue = inherit(out.Channels[at].Settings[i].ModelValue)
		}
	}
	if base.Problem != "" {
		out.Problem = "Inherits from " + parent + ", whose own values are incomplete."
	}
	return out
}

func applyDirectBody(files []*birdcfg.File, statement splicedStatement, protocol *InfrastructureProtocol, tables []TableDeclaration) {
	ownChannels := make(map[string]bool)
	for _, child := range sourcedStatements(files, statement.node.Body) {
		words := statementWords(child.node)
		if len(words) == 0 {
			continue
		}
		switch {
		case words[0] == "ipv4" || words[0] == "ipv6":
			applyDirectChannel(files, child, protocol, ownChannels, tables)
		case words[0] == "interface" && len(words) > 1 && !child.node.Braced:
			value := argumentValue(child.src, statementTokens(child.node), 1)
			protocol.Interfaces = append(protocol.Interfaces, sourcedValue(value, protocol.Span))
		default:
			applyDirectOption(child, words, protocol)
		}
	}
	if protocol.Problem == "" {
		protocol.Problem = sadrChannelProblem(protocol.Channels)
	}
}

func applyDirectOption(child splicedStatement, words []string, protocol *InfrastructureProtocol) {
	key, from := words[0], 1
	switch {
	case key == "check" && len(words) > 1 && words[1] == "link":
		key, from = "check link", 2
	case key == "disabled":
	case (key == "description" || key == "vrf") && len(words) > 1:
	default:
		protocol.Unsupported = append(protocol.Unsupported, unsupportedInfrastructure(child, protocol.Span))
		return
	}
	value := argumentValue(child.src, statementTokens(child.node), from)
	putSetting(&protocol.Settings, key, sourcedValue(value, protocol.Span))
}

// sourcedValue marks a value written outside the declaration's file as included.
func sourcedValue(value ModelValue, declaration birdcfg.Span) ModelValue {
	if value.Origin == OriginLocal && value.Span.File != declaration.File {
		value.Origin = OriginIncluded
	}
	return value
}

func unsupportedInfrastructure(child splicedStatement, declaration birdcfg.Span) UnsupportedConstruct {
	construct := unsupportedOption(child.src, child.node, reasonNotModeled)
	if construct.Span.File != declaration.File {
		construct.Origin = OriginIncluded
	}
	return construct
}

func applyDirectChannel(files []*birdcfg.File, child splicedStatement, protocol *InfrastructureProtocol, own map[string]bool, tables []TableDeclaration) {
	family := strings.Join(statementWords(child.node), " ")
	if family != "ipv4" && family != "ipv6" && family != "ipv6 sadr" {
		protocol.Unsupported = append(protocol.Unsupported, unsupportedInfrastructure(child, protocol.Span))
		return
	}
	channel := openInfrastructureChannel(child, family, protocol, own, tables)
	for _, option := range sourcedStatements(files, child.node.Body) {
		if !applyChannelSetting(option, channel, protocol.Span) {
			protocol.Unsupported = append(protocol.Unsupported, unsupportedInfrastructure(option, protocol.Span))
		}
	}
}

func openInfrastructureChannel(child splicedStatement, family string, protocol *InfrastructureProtocol, own map[string]bool, tables []TableDeclaration) *InfrastructureChannel {
	// Redefining an inherited channel overrides its options; twice in one block is an error.
	if own[family] {
		protocol.Problem = "The " + family + " channel is declared twice; BIRD rejects this."
	}
	own[family] = true
	at := infrastructureChannelAt(protocol.Channels, family)
	if at < 0 {
		at = len(protocol.Channels)
		created := InfrastructureChannel{Family: family, DefaultTable: firstDeclaredTable(tables, family)}
		protocol.Channels = append(protocol.Channels, created)
	}
	channel := &protocol.Channels[at]
	channel.Span = child.node.Span
	return channel
}

// applyChannelSetting reports false for a statement it does not carry. A policy
// form it cannot read makes that direction unknown instead of keeping an older value.
func applyChannelSetting(option splicedStatement, channel *InfrastructureChannel, declaration birdcfg.Span) bool {
	tokens := statementTokens(option.node)
	words := tokenTexts(tokens)
	if len(words) < 2 {
		return false
	}
	value := argumentValue(option.src, tokens, 1)
	switch words[0] {
	case "table":
		if len(words) != 2 {
			return false
		}
	case "preference":
	case "import", "export":
		statement := classifyDirectionStatement(option.src, option.node)
		switch {
		case statement.form == formNotPolicy:
			return false
		case statement.subprefix:
			// BIRD keeps the prefix when a later export replaces the filter.
			value = ModelValue{Origin: OriginUnsupported, Reason: reasonPolicyForm, Span: option.node.Span}
			putSetting(&channel.Settings, "export prefilter", sourcedValue(value, declaration))
		case statement.form == formUnmodeled:
			value = ModelValue{Origin: OriginUnsupported, Reason: reasonPolicyForm, Span: option.node.Span}
		case option.node.Braced:
			value.Value = "inline filter"
		}
	default:
		return false
	}
	putSetting(&channel.Settings, words[0], sourcedValue(value, declaration))
	return true
}
