package configmap

import "github.com/valcryst/birdy-ng/internal/birdcfg"

func projectRSClient(src string, node *birdcfg.Node, session *BGPSession) {
	if !wordsStartWith(statementWords(node), []string{"rs", "client"}) {
		session.Unsupported = append(session.Unsupported, unsupportedOption(src, node, reasonNotModeled))
		return
	}
	projectSessionSwitch(src, node, []string{"rs", "client"}, &session.RSClient, session)
}

// EffectiveRSClient returns the route server client switch in effect. The session's
// own scope, includes too, overrides any template, so only that stays certain
// when the template chain is unresolved.
func (s BGPSession) EffectiveRSClient() ModelValue {
	if s.InheritanceProblem != "" && s.RSClient.Origin != OriginLocal && s.RSClient.Origin != OriginIncluded {
		return ModelValue{Origin: OriginUnsupported, Reason: s.InheritanceProblem, Span: s.Span}
	}
	return s.RSClient
}
