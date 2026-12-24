package configmap

import (
	"strconv"
	"strings"

	"github.com/valcryst/birdy-ng/internal/birdcfg"
)

const (
	rpkiDefaultTCPPort = 323
	rpkiDefaultSSHPort = 22
)

// EndpointPort is the RTR port BIRD dials for this block. known is false where the
// files do not prove it: a symbol or expression, or a default a parent may replace.
func (s RPKIServer) EndpointPort() (port int, known bool) {
	if s.Port.Origin != 0 {
		stated, err := strconv.ParseUint(s.Port.Value, 10, 16)
		if err != nil {
			return 0, false
		}
		// BIRD treats port 0 like a missing statement.
		if stated != 0 {
			return int(stated), true
		}
	}
	switch {
	case s.inheritsParent:
		return 0, false
	case s.sshTransport:
		return rpkiDefaultSSHPort, true
	}
	return rpkiDefaultTCPPort, true
}

// BIRD accepts repeated port assignments, standalone or inside remote, and the last
// one in source order wins.
func projectRPKIPort(src string, node *birdcfg.Node, server *RPKIServer) {
	tokens := statementTokens(node)
	if len(tokens) < 2 {
		server.Unsupported = append(server.Unsupported, unsupportedOption(src, node, reasonNotModeled))
		return
	}
	server.Port = rpkiPortValue(tokens[1:])
	server.StandalonePort = true
	if len(tokens) != 2 || tokens[1].Kind != birdcfg.TokenNumber {
		server.Unsupported = append(server.Unsupported, unsupportedOption(src, node, reasonNotModeled))
	}
}

func rpkiPortValue(tokens []birdcfg.Token) ModelValue {
	span := tokens[0].Span
	span.End = tokens[len(tokens)-1].Span.End
	return ModelValue{Value: strings.Join(tokenTexts(tokens), " "), Origin: OriginLocal, Span: span}
}
