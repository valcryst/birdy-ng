package web

import (
	"net/netip"
	"slices"
	"strings"

	"github.com/valcryst/birdy-ng/internal/birdc"
)

const chainBlackholeLine = "dest = RTD_BLACKHOLE;"

var (
	chainOrigins = []string{"ORIGIN_IGP", "ORIGIN_EGP", "ORIGIN_INCOMPLETE"}
	// bgp_otc is left out on purpose: without it a leaked route is no longer recognized (RFC 9234).
	chainUnsetAttributes = []string{"bgp_med", "bgp_local_pref", "bgp_atomic_aggr", "igp_metric"}
)

// chainAttributeForms are the actions whose line is their operand between two fixed parts.
var chainAttributeForms = []struct {
	kind       chainActionKind
	head, tail string
}{
	{chainActionNextHop, "bgp_next_hop = ", ";"},
	{chainActionOrigin, "bgp_origin = ", ";"},
	{chainActionUnset, "unset(", ");"},
	{chainActionPathDelete, "bgp_path.delete(", ");"},
}

func attributeActionLine(action chainAction) (string, string) {
	if action.Kind == chainActionBlackhole {
		return chainBlackholeLine, ""
	}
	text := strings.TrimSpace(action.Text)
	if problem := attributeOperandProblem(action.Kind, text); problem != "" {
		return "", problem
	}
	for _, form := range chainAttributeForms {
		if form.kind == action.Kind {
			return form.head + text + form.tail, ""
		}
	}
	return "", "choose one of the offered actions."
}

func attributeOperandProblem(kind chainActionKind, text string) string {
	switch kind {
	case chainActionNextHop:
		// An IPv4 route may have an IPv6 next hop (RFC 8950), so the family is not checked.
		if _, err := netip.ParseAddr(text); err != nil && !birdc.SymbolName(text) {
			return "enter an IP address or a define."
		}
	case chainActionOrigin:
		if !slices.Contains(chainOrigins, text) {
			return "choose one of the offered origins."
		}
	case chainActionUnset:
		if !slices.Contains(chainUnsetAttributes, text) {
			return "choose one of the offered attributes."
		}
	case chainActionPathDelete:
		set := strings.HasPrefix(text, "[") && strings.HasSuffix(text, "]")
		if set && builderExpressionProblem(text) == "" {
			return ""
		}
		if builderASProblem(text) != "" {
			return "enter an AS, a define or a set like [64512..65534]."
		}
	}
	return ""
}

func readAttributeAction(line string) (chainAction, bool) {
	if line == chainBlackholeLine {
		return chainAction{Kind: chainActionBlackhole}, true
	}
	for _, form := range chainAttributeForms {
		text, starts := strings.CutPrefix(line, form.head)
		text, ends := strings.CutSuffix(text, form.tail)
		if starts && ends && attributeOperandProblem(form.kind, text) == "" {
			return chainAction{Kind: form.kind, Text: text}, true
		}
	}
	return chainAction{}, false
}
