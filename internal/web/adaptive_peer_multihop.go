package web

import (
	"net/http"
	"slices"
	"strconv"
	"strings"

	"github.com/valcryst/birdy-ng/internal/configmap"
)

const (
	// multihopField is both the form input and the name configmap clears the option by.
	multihopField        = "multihop"
	multihopRangeProblem = "A multihop value must be a whole number between 1 and 255."
)

// postedMultihop reads the hop count through the choice above it: Default leaves a
// number behind in the hidden field, and that number must not be written.
func postedMultihop(r *http.Request) (typed, problem string) {
	typed = strings.TrimSpace(r.PostFormValue(multihopField))
	if !r.PostForm.Has("multihopMode") {
		return typed, ""
	}
	switch r.PostFormValue("multihopMode") {
	case "":
		return "", ""
	case configmap.DirectSession:
		return configmap.DirectSession, ""
	}
	if typed == "" {
		return "", "Enter the hop count."
	}
	return typed, ""
}

// Blank and the displayed text yield no change on edit: a hex hop count shown as 0x2
// must survive an untouched save.
func adaptiveMultihopDraft(shown, typed string) (*int64, string) {
	typed = strings.TrimSpace(typed)
	if typed != "" && typed == strings.TrimSpace(shown) {
		return nil, ""
	}
	return adaptiveMultihopOverride(shown, typed)
}

// adaptiveMultihopOverride validates before it compares: the typed text must be
// decimal digits in BIRD's range even when it spells the shown value, and a value
// equal to the shown one changes nothing, so an inherited number never becomes a
// local statement.
func adaptiveMultihopOverride(shown, typed string) (*int64, string) {
	typed = strings.TrimSpace(typed)
	if typed == "" {
		return nil, ""
	}
	if typed == configmap.DirectSession {
		if shown == configmap.DirectSession {
			return nil, ""
		}
		return new(int64), ""
	}
	value, err := strconv.ParseInt(typed, 10, 64)
	if err != nil || value < 1 || value > 255 {
		return nil, multihopRangeProblem
	}
	if current, ok := parseHopCount(shown); ok && current == value {
		return nil, ""
	}
	return &value, ""
}

func multihopText(value int64) string {
	if value == 0 {
		return configmap.DirectSession
	}
	return strconv.FormatInt(value, 10)
}

// The model keeps the source text, so a hex hop count is compared by value rather
// than by spelling.
func parseHopCount(text string) (int64, bool) {
	text = strings.TrimSpace(text)
	if value, err := strconv.ParseInt(text, 10, 64); err == nil {
		return value, true
	}
	if len(text) > 2 && text[0] == '0' && (text[1] == 'x' || text[1] == 'X') {
		if value, err := strconv.ParseInt(text[2:], 16, 64); err == nil {
			return value, true
		}
	}
	return 0, false
}

// A shape birdy does not rewrite, like a hop count from a define, keeps the input
// read-only even when the model projects no number; a staged value must not suggest
// otherwise.
func adaptivePeerMultihopValue(v *adaptivePeerFormView, peer configmap.BGPSession, staged configmap.PeerDraft) bool {
	value := peer.Multihop
	if construct, found := adaptiveUnsupportedMultihop(peer.Unsupported, value.Origin == configmap.OriginLocal); found {
		v.MultihopNote = adaptiveMultihopRefusal(construct, value)
		return false
	}
	if value.Origin == configmap.OriginUnsupported {
		v.MultihopNote = "The hop count is unknown: " + value.Reason
		return false
	}
	v.MultihopBase = v.SessionContext.Templates[peer.Template].Values[multihopField]
	switch value.Origin {
	case configmap.OriginLocal:
		v.Multihop = value.Value
	case configmap.OriginIncluded:
		v.MultihopBase = value.Value
		v.multihopIncluded = true
		v.MultihopNote = "An included file sets " + value.Value + "."
	}
	switch {
	case staged.Multihop != nil:
		v.Multihop, v.MultihopNote = multihopText(*staged.Multihop), adaptiveStagedNote
	case slices.Contains(staged.ClearOptions, multihopField):
		v.Multihop, v.MultihopNote = "", adaptiveStagedNote
	}
	return true
}

// adaptiveNewPeerMultihop stages a hop count for a new block only where the template
// leaves its statement unambiguous. Anything else would sit beside a statement birdy
// cannot read, and BIRD folds direct and multihop into one field. An empty field never
// overrides.
func adaptiveNewPeerMultihop(v *adaptivePeerNewView) *int64 {
	if v.Multihop == "" {
		return nil
	}
	// ParseInt takes a sign, but a new block should spell the number plainly.
	if strings.HasPrefix(v.Multihop, "+") {
		v.Errs["multihop"] = multihopRangeProblem
		return nil
	}
	matches := adaptiveNewPeerTemplates(v.templateSessions, v.Template)
	if len(matches) != 1 {
		value, problem := adaptiveMultihopOverride("", v.Multihop)
		if problem != "" {
			v.Errs["multihop"] = problem
		}
		return value
	}
	template := matches[0]
	if template.InheritanceProblem != "" {
		v.Errs["multihop"] = "The template's inheritance is not resolved (" + template.InheritanceProblem +
			"), so birdy cannot tell what a hop count here would override."
		return nil
	}
	// BIRD accepts an include inside the block, and the included file may state direct
	// or multihop after the statements birdy read.
	if slices.ContainsFunc(template.Unsupported, isIncludeConstruct) {
		v.Errs["multihop"] = "The template includes another file, which may state direct or multihop, so birdy cannot tell what a hop count here would override."
		return nil
	}
	if construct, found := adaptiveUnsupportedMultihop(template.Unsupported, false); found {
		v.Errs["multihop"] = adaptiveMultihopRefusal(construct, template.Multihop)
		return nil
	}
	if template.Multihop.Origin == configmap.OriginUnsupported {
		v.Errs["multihop"] = "The template's hop count is unknown: " + template.Multihop.Reason
		return nil
	}
	value, problem := adaptiveMultihopOverride(template.Multihop.Value, v.Multihop)
	if problem != "" {
		v.Errs["multihop"] = problem
	}
	return value
}

// adaptiveNewPeerTemplates are the projected template blocks of the selected name;
// more than one means the writer refuses the draft and no projection is picked here.
func adaptiveNewPeerTemplates(templates []configmap.BGPSession, name string) []configmap.BGPSession {
	var matches []configmap.BGPSession
	for _, template := range templates {
		if template.Name == name {
			matches = append(matches, template)
		}
	}
	return matches
}

func isIncludeConstruct(construct configmap.UnsupportedConstruct) bool {
	return construct.Keyword == "include"
}

func adaptiveMultihopRefusal(construct configmap.UnsupportedConstruct, value configmap.ModelValue) string {
	reason := construct.Reason
	if value.Origin == configmap.OriginUnsupported {
		reason = value.Reason
	}
	return "The multihop statement is one birdy cannot rewrite: " + reason
}

// BIRD folds direct and multihop into one hop count field. A template's statement
// stops mattering once the peer states its own value.
func adaptiveUnsupportedMultihop(constructs []configmap.UnsupportedConstruct, valueIsLocal bool) (configmap.UnsupportedConstruct, bool) {
	for _, construct := range constructs {
		if valueIsLocal && construct.Origin != configmap.OriginLocal {
			continue
		}
		if construct.Keyword == "multihop" || construct.Keyword == "direct" {
			return construct, true
		}
	}
	return configmap.UnsupportedConstruct{}, false
}
