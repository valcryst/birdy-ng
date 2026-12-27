package web

import (
	"cmp"
	"fmt"
	"net/http"
	"slices"
	"strings"

	"github.com/valcryst/birdy-ng/internal/configmap"
)

const localASField = "local as"

// adaptivePeerLocalASValue reports whether the form can write the AS: an included file
// or a repeated statement would keep the old one in force.
func adaptivePeerLocalASValue(v *adaptivePeerFormView, peer configmap.BGPSession, staged configmap.PeerDraft) bool {
	value := peer.LocalAS
	inherited := value.InheritedFrom != ""
	if !peer.LocalASAmbiguous() {
		v.LocalAS = value.Value
	}
	switch {
	case inherited || value.Origin == 0:
	case peer.LocalASAmbiguous():
		v.LocalASNote = "The block states the local AS more than once; birdy does not pick one."
		return false
	case value.Origin == configmap.OriginIncluded:
		v.LocalASField, v.LocalASNote = value.Value, adaptiveIncludedNote
		return false
	case value.Origin == configmap.OriginUnsupported:
		v.LocalASNote = "The local statement is one birdy cannot rewrite."
		return false
	default:
		v.LocalASField = value.Value
	}
	switch {
	case staged.LocalASText != nil:
		v.setLocalAS(*staged.LocalASText)
	case slices.Contains(staged.ClearOptions, localASField):
		v.setLocalAS("")
	}
	v.LocalASNote = v.localASNote()
	return true
}

// setLocalAS keeps the AS in force in step with the field, because the iBGP and eBGP
// checks and an empty prepend of the same save read it.
func (v *adaptivePeerFormView) setLocalAS(value string) {
	v.LocalASField = value
	v.LocalAS = cmp.Or(value, v.SessionContext.Templates[v.Template].LocalAS)
	v.chains.reader.localAS = v.LocalAS
	v.LocalASNote = v.localASNote()
}

func (v adaptivePeerFormView) localASNote() string {
	note := "AS number of this router for the session. Required unless a template sets one."
	if template := v.SessionContext.Templates[v.Template]; template.LocalAS != "" {
		note = "Leave it empty to use " + v.InheritedLocalAS() + " from template " + template.LocalASFrom + "."
	}
	if number, known := v.SessionContext.ASN[v.LocalASField]; known {
		note = fmt.Sprintf("%s is %d. %s", v.LocalASField, number, note)
	}
	return note
}

func (v adaptivePeerFormView) InheritedLocalAS() string {
	return asLabel(v.SessionContext.Templates[v.Template].LocalAS, v.SessionContext.ASN)
}

func localASProblem(value, template string) string {
	switch {
	case value != "":
		return builderASProblem(value)
	case template == "":
		return "A peer without a template needs a local AS."
	}
	return ""
}

func adaptivePeerLocalASChange(r *http.Request, v *adaptivePeerFormView, change *configmap.PeerDraft) bool {
	if !v.LocalASEditable || !r.PostForm.Has("localAS") {
		return true
	}
	shown, typed := v.LocalASField, strings.TrimSpace(r.PostFormValue("localAS"))
	v.setLocalAS(typed)
	if problem := localASProblem(typed, v.Template); problem != "" {
		v.Errs["localAS"] = problem
		return false
	}
	switch {
	case typed == shown:
	case typed == "":
		change.ClearOptions = append(change.ClearOptions, localASField)
	default:
		change.LocalASText = &typed
	}
	return true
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
	if v.LocalASEditable {
		v.setLocalAS(v.LocalASField)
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
