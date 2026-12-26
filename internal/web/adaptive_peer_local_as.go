package web

import (
	"cmp"
	"fmt"

	"github.com/valcryst/birdy-ng/internal/configmap"
)

// adaptivePeerLocalASValue fills the read-only local AS field. The updater refuses a
// local AS on an update, so the form only shows the value the block or its template
// states and never writes it.
func adaptivePeerLocalASValue(v *adaptivePeerFormView, peer configmap.BGPSession) {
	if peer.LocalASAmbiguous() {
		v.LocalASNote = "The block states the local AS more than once; birdy does not pick one."
		return
	}
	value := peer.LocalAS
	switch value.Origin {
	case configmap.OriginLocal:
		v.LocalAS = value.Value
	case configmap.OriginIncluded:
		v.LocalAS = value.Value
		v.LocalASNote = adaptiveIncludedNote
	case configmap.OriginInherited:
		v.LocalAS = value.Value
		v.LocalASFollows = true
		v.LocalASNote = "Comes from template " + value.InheritedFrom + "."
	case configmap.OriginUnsupported:
		v.LocalASFollows = value.InheritedFrom != ""
		v.LocalASNote = "birdy cannot read the local AS: " + value.Reason
	default:
		v.LocalASFollows = true
		v.LocalASNote = "The block states no local AS birdy can read."
	}
}

func (v adaptivePeerFormView) LocalASLabel() string {
	return cmp.Or(asLabel(v.LocalAS, v.SessionContext.ASN), "Not set")
}

// asLabel adds the number behind a define, because the name alone does not say which AS
// the session uses.
func asLabel(text string, defines map[string]int64) string {
	if number, known := defines[text]; known {
		return fmt.Sprintf("%s (%d)", text, number)
	}
	return text
}

// followTemplate moves everything the block inherits to the template the form chose, so
// the checks of the same save do not judge it by the old one.
func (v *adaptivePeerFormView) followTemplate() {
	template := v.SessionContext.Templates[v.Template]
	v.followTemplateChannels(template.Channels)
	if v.LocalASFollows {
		v.LocalAS, v.LocalASNote = template.LocalAS, "Neither the block nor its template states a local AS."
		if template.LocalAS != "" {
			v.LocalASNote = "Comes from template " + template.LocalASFrom + "."
		}
		v.chains.reader.localAS = v.LocalAS
	}
	for _, spec := range peerSessionSpecs {
		if input := spec.option.Input; !v.Session.Included[input] {
			v.Session.Base[input] = template.Values[input]
		}
	}
	if !v.multihopIncluded {
		v.MultihopBase = template.Values[multihopField]
	}
}
