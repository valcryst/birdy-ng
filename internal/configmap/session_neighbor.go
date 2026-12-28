package configmap

import (
	"slices"

	"github.com/valcryst/birdy-ng/internal/birdcfg"
)

// neighborParts are the tokens of one neighbor statement. BIRD takes the options after
// the address in any order and lets a block spread them over several statements.
type neighborParts struct {
	address *birdcfg.Token
	// scope is the interface of "address%interface".
	scope *birdcfg.Token
	// as stays nil when statesAS is set for an AS that is no single number or symbol.
	as       *birdcfg.Token
	statesAS bool
	onlink   bool
	port     bool
	peerType bool
	unread   bool
	span     birdcfg.Span
}

func readNeighbor(node *birdcfg.Node) neighborParts {
	tokens := statementTokens(node)
	parts := neighborParts{span: node.Span}
	at := 1
	if len(tokens) > 1 && (tokens[1].Kind == birdcfg.TokenIPv4 || tokens[1].Kind == birdcfg.TokenIPv6) {
		parts.address, at = &tokens[1], 2
		if len(tokens) > 3 && tokens[2].Text == "%" {
			parts.scope, at = &tokens[3], 4
		}
	}
	for ; at < len(tokens); at++ {
		switch tokens[at].Text {
		case "onlink":
			parts.onlink = true
			continue
		case "internal", "external":
			parts.peerType = true
			continue
		case "port", "as":
			if value := neighborValue(tokens, at+1); value != nil {
				if tokens[at].Text == "port" {
					parts.port = true
				} else {
					parts.as, parts.statesAS = value, true
				}
				at++
				continue
			}
		}
		parts.unread = true
		if slices.Contains(tokenTexts(tokens[at:]), "as") {
			parts.as, parts.statesAS = nil, true
		}
		return parts
	}
	return parts
}

// neighborValue is the value of an option, unless it goes on as an expression.
func neighborValue(tokens []birdcfg.Token, at int) *birdcfg.Token {
	if at >= len(tokens) || tokens[at].Kind != birdcfg.TokenNumber && tokens[at].Kind != birdcfg.TokenIdentifier {
		return nil
	}
	if at+1 < len(tokens) && !slices.Contains([]string{"port", "as", "internal", "external", "onlink"}, tokens[at+1].Text) {
		return nil
	}
	return &tokens[at]
}

func projectNeighbor(src string, node *birdcfg.Node, session *BGPSession) {
	parts := readNeighbor(node)
	duplicate := unsupportedOption(src, node, reasonDuplicateOption)
	switch {
	case parts.address != nil:
		takeEffectiveValue(&session.Neighbor, localValue(*parts.address), &session.Unsupported, duplicate)
	case parts.unread:
		// An unread neighbor form still overrides the template in BIRD.
		takeUnreadValue(src, node, &session.Neighbor, reasonNotModeled, session)
	}
	if parts.scope != nil {
		projectInterfaceScope(src, node, *parts.scope, session)
	}
	switch {
	case parts.as != nil:
		takeEffectiveValue(&session.RemoteAS, localValue(*parts.as), &session.Unsupported, duplicate)
	case parts.statesAS:
		takeUnreadValue(src, node, &session.RemoteAS, reasonRemoteAS, session)
	}
	if parts.onlink {
		value := ModelValue{Value: "on", Origin: OriginUnsupported, Reason: reasonNeighborOnlink, Span: node.Span}
		takeEffectiveValue(&session.Onlink, value, &session.Unsupported, duplicate)
	}
	switch {
	case parts.unread && parts.address == nil:
		session.Unsupported = append(session.Unsupported, unsupportedOption(src, node, reasonNotModeled))
	case parts.unread, parts.port, parts.peerType:
		session.Unsupported = append(session.Unsupported, unsupportedOption(src, node, reasonNeighborExtra))
	}
}

func localValue(token birdcfg.Token) ModelValue {
	return ModelValue{Value: token.Text, Origin: OriginLocal, Span: token.Span}
}

// projectInterfaceScope reads "address%interface", which sets the field the interface
// option sets.
func projectInterfaceScope(src string, node *birdcfg.Node, scope birdcfg.Token, session *BGPSession) {
	value := ModelValue{Value: scope.Text, Origin: OriginUnsupported, Reason: reasonInterfaceScope, Span: scope.Span}
	takeEffectiveValue(&session.Interface, value, &session.Unsupported, unsupportedOption(src, node, reasonDuplicateOption))
}
