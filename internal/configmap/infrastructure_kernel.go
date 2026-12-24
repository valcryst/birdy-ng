package configmap

import (
	"slices"
	"strings"

	"github.com/valcryst/birdy-ng/internal/birdcfg"
)

var kernelOptionKeys = [][]string{
	{"kernel", "table"}, {"scan", "time"}, {"graceful", "restart"}, {"merge", "paths"},
	{"netlink", "rx", "buffer"}, {"router", "id"}, {"restart", "time"}, {"thread", "group"},
	{"persist"}, {"learn"}, {"metric"}, {"disabled"}, {"description"}, {"vrf"},
	{"hostname"}, {"debug"}, {"mrtdump"},
}

// Channel options applyChannelSetting does not carry.
var kernelChannelKeys = [][]string{
	{"import", "keep", "filtered"}, {"import", "limit"}, {"export", "limit"},
	{"receive", "limit"}, {"rpki", "reload"}, {"debug"},
}

var mplsKernelChannelKeys = [][]string{{"domain"}, {"label", "range"}, {"label", "policy"}}

var kernelChannelFamilies = []string{"ipv4", "ipv6", "ipv6 sadr", "mpls"}

// KernelProtocols projects every "protocol kernel" and "template kernel" of a
// parsed config in BIRD's read order.
func KernelProtocols(parsed *birdcfg.ParsedConfig) []InfrastructureProtocol {
	return resolveInfrastructure(parsed, "kernel", applyKernelBody)
}

func applyKernelBody(files []*birdcfg.File, statement splicedStatement, protocol *InfrastructureProtocol, tables []TableDeclaration) {
	ownChannels := make(map[string]bool)
	for _, child := range sourcedStatements(files, statement.node.Body) {
		words := statementWords(child.node)
		switch {
		case len(words) == 0:
		case slices.Contains(kernelChannelFamilies, strings.Join(words, " ")):
			applyKernelChannel(files, child, protocol, ownChannels, tables)
		case !putKernelSetting(&protocol.Settings, kernelOptionKeys, child, protocol.Span):
			protocol.Unsupported = append(protocol.Unsupported, unsupportedInfrastructure(child, protocol.Span))
		}
	}
	if protocol.Problem == "" {
		protocol.Problem = kernelChannelProblem(*protocol)
	}
}

func putKernelSetting(settings *[]InfrastructureSetting, keys [][]string, statement splicedStatement, declaration birdcfg.Span) bool {
	tokens := statementTokens(statement.node)
	words := tokenTexts(tokens)
	at := slices.IndexFunc(keys, func(key []string) bool { return wordsStartWith(words, key) })
	if at < 0 {
		return false
	}
	value := argumentValue(statement.src, tokens, len(keys[at]))
	if statement.node.Braced {
		value = blockArgumentValue(statement, tokens, len(keys[at]))
	}
	putSetting(settings, strings.Join(keys[at], " "), sourcedValue(value, declaration))
	return true
}

// A block's tokens stop before its opening brace, so "debug { states }" has none
// after the key. The value is cut from behind the last key token instead.
func blockArgumentValue(statement splicedStatement, tokens []birdcfg.Token, from int) ModelValue {
	span := birdcfg.Span{File: statement.node.Span.File, Start: tokens[from-1].Span.End, End: statement.node.Span.End}
	value := strings.Trim(statement.src[span.Start.Offset:span.End.Offset], "; \t\r\n")
	return ModelValue{Value: value, Origin: OriginLocal, Span: span}
}

func applyKernelChannel(files []*birdcfg.File, child splicedStatement, protocol *InfrastructureProtocol, own map[string]bool, tables []TableDeclaration) {
	family := strings.Join(statementWords(child.node), " ")
	selectKernelChannel(protocol, family)
	channel := openInfrastructureChannel(child, family, protocol, own, tables)
	keys := kernelChannelKeys
	if family == "mpls" {
		keys = slices.Concat(keys, mplsKernelChannelKeys)
	}
	for _, option := range sourcedStatements(files, child.node.Body) {
		switch {
		case putKernelSetting(&channel.Settings, keys, option, protocol.Span):
		case applyChannelSetting(option, channel, protocol.Span):
			showKernelFilterSource(option, channel, protocol.Span)
		default:
			protocol.Unsupported = append(protocol.Unsupported, unsupportedInfrastructure(option, protocol.Span))
		}
	}
}

// An export filter is where krt_* attributes are set, so its body is shown
// rather than named.
func showKernelFilterSource(option splicedStatement, channel *InfrastructureChannel, declaration birdcfg.Span) {
	statement := classifyDirectionStatement(option.src, option.node)
	if !option.node.Braced || statement.form != formInline {
		return
	}
	value := blockArgumentValue(option, statementTokens(option.node), 1)
	putSetting(&channel.Settings, statement.direction, sourcedValue(value, declaration))
}

// BIRD refuses to create a second channel of another type, except MPLS. An
// inherited channel may be redeclared, which makes it the main one again.
func selectKernelChannel(protocol *InfrastructureProtocol, family string) {
	created := infrastructureChannelAt(protocol.Channels, family) < 0
	if created && family != "mpls" && protocol.MainChannel != "" {
		protocol.Problem = "The " + family + " channel follows the " + protocol.MainChannel + " channel; BIRD rejects this."
	}
	protocol.MainChannel = family
}

// A template may leave the channel to its children; a protocol may not.
func kernelChannelProblem(protocol InfrastructureProtocol) string {
	if len(protocol.Channels) == 0 && !protocol.IsTemplate {
		return "No channel is declared; BIRD rejects this."
	}
	return missingTableProblem(protocol.Channels)
}
