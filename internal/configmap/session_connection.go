package configmap

import (
	"slices"

	"github.com/valcryst/birdy-ng/internal/birdcfg"
)

const (
	allowLocalASField = "allow local as"

	// LocalASUnlimited is the value of "allow local as" without a number, which turns
	// BIRD's loop check off.
	LocalASUnlimited = "unlimited"
)

func projectOnlink(src string, node *birdcfg.Node, session *BGPSession) {
	projectSessionSwitch(src, node, []string{"onlink"}, &session.Onlink, session)
}

func projectCheckLink(src string, node *birdcfg.Node, session *BGPSession) {
	projectSessionSwitch(src, node, []string{"check", "link"}, &session.CheckLink, session)
}

func projectStrictBind(src string, node *birdcfg.Node, session *BGPSession) {
	projectSessionSwitch(src, node, []string{"strict", "bind"}, &session.StrictBind, session)
}

func projectFreeBind(src string, node *birdcfg.Node, session *BGPSession) {
	projectSessionSwitch(src, node, []string{"free", "bind"}, &session.FreeBind, session)
}

func projectConnectRetryTime(src string, node *birdcfg.Node, session *BGPSession) {
	key := []string{"connect", "retry", "time"}
	if !wordsStartWith(statementWords(node), key) {
		session.Unsupported = append(session.Unsupported, unsupportedOption(src, node, reasonNotModeled))
		return
	}
	projectSessionTime(src, node, key, &session.ConnectRetryTime, session)
}

func projectRouteReflector(src string, node *birdcfg.Node, session *BGPSession) {
	words := statementWords(node)
	switch {
	case wordsStartWith(words, []string{"rr", "client"}):
		projectSessionSwitch(src, node, []string{"rr", "client"}, &session.RRClient, session)
	case wordsStartWith(words, []string{"rr", "cluster", "id"}):
		tokens := statementTokens(node)
		readable := len(tokens) == 4 && slices.Contains([]birdcfg.TokenKind{birdcfg.TokenNumber, birdcfg.TokenIPv4, birdcfg.TokenIdentifier}, tokens[3].Kind)
		projectSessionToken(src, node, readable, &session.RRClusterID, session)
	default:
		session.Unsupported = append(session.Unsupported, unsupportedOption(src, node, reasonNotModeled))
	}
}

func projectAllowLocalAS(src string, node *birdcfg.Node, session *BGPSession) {
	tokens := statementTokens(node)
	switch {
	case !wordsStartWith(tokenTexts(tokens), []string{"allow", "local", "as"}):
		session.Unsupported = append(session.Unsupported, unsupportedOption(src, node, reasonNotModeled))
	case len(tokens) == 3:
		value := ModelValue{Value: LocalASUnlimited, Origin: OriginLocal, Span: node.Span}
		takeEffectiveValue(&session.AllowLocalAS, value, &session.Unsupported, unsupportedOption(src, node, reasonDuplicateOption))
	default:
		projectSessionToken(src, node, len(tokens) == 4 && tokens[3].Kind == birdcfg.TokenNumber, &session.AllowLocalAS, session)
	}
}

// projectSessionToken takes the last token of a statement birdy can write back.
func projectSessionToken(src string, node *birdcfg.Node, readable bool, target *ModelValue, session *BGPSession) {
	if !readable {
		session.Unsupported = append(session.Unsupported, unsupportedOption(src, node, reasonOptionShape))
		takeUnreadValue(src, node, target, reasonOptionShape, session)
		return
	}
	tokens := statementTokens(node)
	takeEffectiveValue(target, localValue(tokens[len(tokens)-1]), &session.Unsupported, unsupportedOption(src, node, reasonDuplicateOption))
}
