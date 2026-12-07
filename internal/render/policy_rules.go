package render

import (
	"fmt"
	"strings"

	"github.com/valcryst/birdy-ng/internal/store"
)

// The single-rule lines a policy body is built from. Both renderers use them: a
// Native policy names the symbols birdy generates (BOGONS_V4, rpki4, BOGON_ASNS),
// a structured one names the symbols the operator's own config declares. The rule
// text lives here once, so the two cannot drift apart in wording or semantics.

func writeBogonPrefixVeto(d decisionOutput, set string) {
	fmt.Fprintf(d, "\tif net ~ %s then %s\n", set, d.reject("bogon prefix"))
}

func writeROARejectVeto(d decisionOutput, fam family) {
	fmt.Fprintf(d, "\tif roa_check(%s, net, bgp_path.last) = ROA_INVALID then %s\n", fam.roaTable, d.reject("RPKI invalid"))
}

// writeROALogTag writes the log-only form of route-origin validation: an invalid
// route keeps flowing, carrying a community its operator can count before
// deciding to drop it. It stamps without removing the copy a route already
// carries, so a caller that must not accept a peer's copy deletes it first.
func writeROALogTag(b *strings.Builder, fam family, attr, expr string) {
	b.WriteString("\t# log only: invalid routes are tagged, not dropped\n")
	fmt.Fprintf(b, "\tif roa_check(%s, net, bgp_path.last) = ROA_INVALID then %s.add(%s);\n", fam.roaTable, attr, expr)
}

func writeOwnASNVeto(d decisionOutput, localASN int64) {
	fmt.Fprintf(d, "\tif bgp_path ~ [%d] then %s\n", localASN, d.reject("our own ASN in AS path"))
}

// writeDefaultRouteCheck writes the import rule for the default route. An empty
// mode leaves the route to the other policies in the chain.
func writeDefaultRouteCheck(d decisionOutput, fam family, mode string) {
	switch mode {
	case store.DefaultReject:
		fmt.Fprintf(d, "\tif net = %s then %s\n", fam.anyRoute, d.reject("default route not accepted"))
	case store.DefaultOnly:
		fmt.Fprintf(d, "\tif net != %s then %s\t# only the default route is accepted\n", fam.anyRoute, d.reject(""))
	case store.DefaultAccept:
		fmt.Fprintf(d, "\t# the default route is accepted like any other prefix\n")
	}
}

// writePrefixLengthBounds writes the import rule for a prefix-length window. The
// default route is shorter than any minimum, so a policy that accepts it must
// not then reject it on length; a policy that accepts only the default ignores
// the window entirely. A blackhole request is exempt.
func writePrefixLengthBounds(d decisionOutput, fam family, mode string, minLen, maxLen int, blackhole bool) {
	if mode == store.DefaultOnly || (minLen <= 0 && maxLen <= 0) {
		return
	}
	if blackhole {
		d.WriteString("\t# a blackhole request is exempt from the prefix-length bounds\n")
		return
	}
	cond := prefixLengthCondition(minLen, maxLen)
	if mode == store.DefaultAccept {
		fmt.Fprintf(d, "\tif net != %s && (%s) then %s\n", fam.anyRoute, cond, d.reject("prefix length out of bounds"))
		return
	}
	fmt.Fprintf(d, "\tif %s then %s\n", cond, d.reject("prefix length out of bounds"))
}

func prefixLengthCondition(minLen, maxLen int) string {
	var conds []string
	if minLen > 0 {
		conds = append(conds, fmt.Sprintf("net.len < %d", minLen))
	}
	if maxLen > 0 {
		conds = append(conds, fmt.Sprintf("net.len > %d", maxLen))
	}
	return strings.Join(conds, " || ")
}

// writeOriginASVeto keeps a route only when its origin belongs to the expanded
// IRR AS-SET.
func writeOriginASVeto(d decisionOutput, set string) {
	fmt.Fprintf(d, "\tif ! (bgp_path.last ~ %s) then %s\t# origin AS not in %s\n", set, d.reject(""), set)
}

func writeASPathLenVeto(d decisionOutput, maxLen int) {
	fmt.Fprintf(d, "\tif bgp_path.len > %d then %s\n", maxLen, d.reject("AS path too long"))
}

func writeLocalPref(b *strings.Builder, pref int64) {
	fmt.Fprintf(b, "\tbgp_local_pref = %d;\n", pref)
}

// writeReservedASVeto rejects a path any of whose AS numbers is a member of set,
// which is how a reserved or bogon AS range is kept out of the table.
func writeReservedASVeto(d decisionOutput, set string) {
	fmt.Fprintf(d, "\tif bgp_path ~ %s then %s\n", set, d.reject("bogon ASN in AS path"))
}
