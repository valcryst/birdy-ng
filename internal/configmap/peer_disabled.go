package configmap

import (
	"strconv"
	"strings"

	"github.com/valcryst/birdy-ng/internal/birdcfg"
)

// AdaptiveDisabledPeerNames returns the BGP peer names an adaptive config
// unambiguously disables. A switch with an expression, a duplicate, or an
// unresolved template inheritance is left out, so an uncertain reading never
// hides a session that is actually down.
func AdaptiveDisabledPeerNames(parsed *birdcfg.ParsedConfig) map[string]bool {
	disabled := map[string]bool{}
	for _, peer := range ProjectConfig(parsed).Peers {
		if peerDisabledInEffect(peer) {
			disabled[peer.Name] = true
		}
	}
	return disabled
}

func peerDisabledInEffect(peer BGPSession) bool {
	switch peer.Disabled.Origin {
	case OriginLocal, OriginIncluded:
		return peer.Disabled.Value == "on"
	case OriginInherited:
		return peer.InheritanceProblem == "" && peer.Disabled.Value == "on"
	}
	return false
}

func projectDisabled(src string, node *birdcfg.Node, session *BGPSession) {
	word, ok := booleanSwitchValue(src, node, []string{"disabled"})
	value := ModelValue{Origin: OriginUnsupported, Reason: reasonSwitchForm, Span: node.Span}
	if ok {
		value = ModelValue{Value: word, Origin: OriginLocal, Span: node.Span}
	} else {
		session.Unsupported = append(session.Unsupported, unsupportedOption(src, node, reasonSwitchForm))
	}
	if session.Disabled.Origin != 0 {
		session.Disabled = ModelValue{Origin: OriginUnsupported, Reason: reasonDuplicateOption, Span: node.Span}
		session.Unsupported = append(session.Unsupported, unsupportedOption(src, node, reasonDuplicateOption))
		return
	}
	session.Disabled = value
}

// booleanSwitchValue folds BIRD's boolean spellings and plain numbers into on
// or off; an arbitrary expression stays unknown because evaluating it needs the
// config's symbol table.
func booleanSwitchValue(src string, node *birdcfg.Node, key []string) (string, bool) {
	if value, ok := SessionSwitchValue(src, node, key); ok {
		return value, true
	}
	if isBlock(src, node) {
		return "", false
	}
	tokens := statementTokens(node)
	if len(tokens) != len(key)+1 || tokens[len(key)].Kind != birdcfg.TokenNumber {
		return "", false
	}
	text, base := tokens[len(key)].Text, 10
	if strings.HasPrefix(text, "0x") || strings.HasPrefix(text, "0X") {
		text, base = text[2:], 16
	}
	number, err := strconv.ParseInt(text, base, 64)
	if err != nil {
		return "", false
	}
	if number == 0 {
		return "off", true
	}
	return "on", true
}
