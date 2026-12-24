package render

import (
	"fmt"
	"slices"
	"strings"

	"github.com/valcryst/birdy-ng/internal/store"
)

// checkRPKI refuses to render a config that validates against a ROA table
// nothing fills. BIRD would parse it happily and quietly treat every route as
// "unknown", which looks exactly like RPKI working and protects nothing.
func checkRPKI(policies []store.Policy, enabled []store.RPKIServer) error {
	if len(enabled) > 0 {
		return nil
	}
	for _, p := range policies {
		if p.ROV != "" && p.ROV != store.ROVOff {
			return fmt.Errorf("render: policy %q performs RPKI validation, but no RTR server is enabled: every route would be \"unknown\" and nothing would be checked", p.Name)
		}
	}
	return nil
}

// writePolicy emits one function per address family the policy renders for.
// Its body is the same whatever chain the policy is assigned to: every rule
// carries its own action, and the channel only decides how the chain combines
// the policies it calls. The bool result is the policy's explicit permit: an
// import chain keeps checking the later policies and accepts at the end, an
// export chain accepts once a policy returns true. Rejections terminate the
// filter as before. A chain that honours blackhole requests also gets a bh_
// form per family, which carries the same checks with the exemptions listed on
// writePolicyBody.
func writePolicy(b *strings.Builder, in Input, pol store.Policy, sets map[int64]store.PrefixSet, asSets map[int64]store.ASSet, blackhole bool) error {
	for _, fam := range []family{familyV4, familyV6} {
		if !policyRendersFamily(pol, fam) {
			continue
		}
		if pol.Description != "" {
			fmt.Fprintf(b, "# %s\n", pol.Description)
		}
		fmt.Fprintf(b, "function %s -> bool\n{\n", policyFunc(pol, fam))
		if err := writePolicyBody(b, in, pol, fam, sets, asSets, false); err != nil {
			return err
		}
		b.WriteString("}\n\n")
	}
	if !blackhole {
		return nil
	}
	fmt.Fprintf(b, "# %s as it applies to an RFC 7999 blackhole request: the same checks,\n"+
		"# without the prefix-length bounds or RPKI, and an allow-list only has to\n"+
		"# cover the host route.\n", pol.Name)
	for _, fam := range []family{familyV4, familyV6} {
		if !policyRendersFamily(pol, fam) {
			continue
		}
		fmt.Fprintf(b, "function %s -> bool\n{\n", blackholeFunc(pol, fam))
		if err := writePolicyBody(b, in, pol, fam, sets, asSets, true); err != nil {
			return err
		}
		b.WriteString("}\n\n")
	}
	return nil
}

// policyRendersFamily reports whether the policy has a function for fam. An empty
// value is a row saved before the column existed, which means both.
func policyRendersFamily(pol store.Policy, fam family) bool {
	return pol.Families == "" || pol.Families == store.FamiliesBoth || pol.Families == fam.channel
}

func policyFunc(pol store.Policy, fam family) string {
	return pol.Name + "_" + fam.suffix + "()"
}

// blackholeFunc names a policy's blackhole form. It is no longer than
// policyFunc's name, so it fits wherever that does.
func blackholeFunc(pol store.Policy, fam family) string {
	return "bh_" + pol.Name + "_" + fam.suffix + "()"
}

// honoursBlackholes reports whether an import chain turns RFC 7999 blackhole
// requests into discards on one channel: some policy that renders there opts in,
// and some policy that renders there is an allow-list. The allow-list is not
// optional. RFC 7999 §3.3 honours a blackhole only for a prefix the peer is
// authorised to announce, and the allow-lists are the only record of that birdy
// has; without one, a peer could null-route any address on the internet. Skipping
// the policies of the other family is what keeps the two channels apart: their
// allow-list never runs here, so their opt-in must not count.
func honoursBlackholes(chain []store.Policy, fam family) bool {
	var optIn, allowList bool
	for _, pol := range chain {
		if !policyRendersFamily(pol, fam) {
			continue
		}
		optIn = optIn || pol.AcceptBlackhole
		allowList = allowList || pol.AcceptOnlySetID.Valid
	}
	return optIn && allowList
}

// blackholeForms names the policies that need a blackhole form: a policy an
// import chain that honours blackholes calls on its own channel. The form is
// written only where a channel calls it, so a router that honours no blackhole
// renders exactly as it did before blackhole requests went through the whole
// chain, and a policy scoped to a family no session of this router carries gets
// no function at all.
func blackholeForms(peers []store.Peer) map[string]bool {
	out := map[string]bool{}
	for _, p := range peers {
		fam := peerFamily(p)
		if !honoursBlackholes(p.ImportPolicies, fam) {
			continue
		}
		for _, pol := range p.ImportPolicies {
			if policyRendersFamily(pol, fam) {
				out[pol.Name] = true
			}
		}
	}
	return out
}

type acceptOnlySetKind int

const (
	acceptOnlySetNone acceptOnlySetKind = iota
	acceptOnlySetUsable
	acceptOnlySetMissing
	acceptOnlySetDisabled
	acceptOnlySetEmpty
	acceptOnlySetOtherFamily
)

// classifyAcceptOnlySet reports how pol's accept-only set applies to fam. The
// renderer rejects unconditionally for disabled and other-family sets; missing
// and empty sets are render errors, not a filter decision.
func classifyAcceptOnlySet(pol store.Policy, sets map[int64]store.PrefixSet, fam family) (store.PrefixSet, acceptOnlySetKind) {
	if !pol.AcceptOnlySetID.Valid {
		return store.PrefixSet{}, acceptOnlySetNone
	}
	ps, ok := sets[pol.AcceptOnlySetID.Int64]
	if !ok {
		return store.PrefixSet{}, acceptOnlySetMissing
	}
	switch {
	case ps.Disabled:
		return ps, acceptOnlySetDisabled
	case len(ps.Entries) == 0:
		return ps, acceptOnlySetEmpty
	case familyOf(ps) != fam.suffix:
		return ps, acceptOnlySetOtherFamily
	}
	return ps, acceptOnlySetUsable
}

// writePolicyBody renders every explicit rule the policy carries, in the same
// order wherever the policy is assigned. Rejections terminate the filter and
// run before actions and permit rules so a route is judged on what it arrived
// with; actions run before a permit returns true so a permitted route keeps
// them. Falling off the end returns false: the policy permits nothing, and the
// channel supplies the chain's closing verdict.
//
// With blackhole set it writes the RFC 7999 variant for a host route tagged
// BLACKHOLE: the prefix-length bounds do not apply, an allow-list is read as
// "inside one of these prefixes" rather than "matches one of these patterns",
// and RPKI is not consulted, a ROA for a /24 makes every /32 inside it invalid
// on length (RFC 9319 discourages the maxLength that would cover it), so ROV
// would refuse the very requests RTBH exists for. Permit rules are left out:
// the blackhole branch installs the discard only after every chain policy lets
// the request through, so a permit here could cut that branch short.
func writePolicyBody(b *strings.Builder, in Input, pol store.Policy, fam family, sets map[int64]store.PrefixSet, asSets map[int64]store.ASSet, blackhole bool) error {
	out := filterDecisionOutput(b)
	// An accept-only set names the entire universe this policy permits. If it
	// belongs to the other address family, then for this family the policy
	// permits nothing, rejecting is the only safe reading. Silently emitting
	// no rule would turn "accept only my customer's prefixes" into "accept
	// anything" on the other channel.
	ps, acceptOnlyKind := classifyAcceptOnlySet(pol, sets, fam)
	switch acceptOnlyKind {
	case acceptOnlySetMissing:
		return fmt.Errorf("accept-only prefix set %d not found", pol.AcceptOnlySetID.Int64)
	case acceptOnlySetDisabled:
		// The allow-list this policy is built on is switched off. Fail closed,
		// permit nothing, rather than dropping the check, which would turn
		// "accept only these prefixes" into "accept anything" and leak the table.
		fmt.Fprintf(b, "\t# %s is disabled, so this policy permits nothing here.\n", ps.Name)
		b.WriteString("\treject;\n")
		return nil
	case acceptOnlySetEmpty:
		return fmt.Errorf("accept-only prefix set %q is empty", ps.Name)
	case acceptOnlySetOtherFamily:
		fmt.Fprintf(b, "\t# %s is %s, so this policy permits nothing here.\n", ps.Name, ps.Family)
		b.WriteString("\treject;\n")
		return nil
	}

	// Rejects that drop everything not explicitly allowed stay bare, with the
	// reason as a comment: BIRD logs a reject's message once per route, and a
	// catch-all can match most of a full table on every session start and
	// every UPDATE. Only vetoes, one specific thing wrong with a route, say
	// why in the log.
	writeDefaultRouteCheck(out, fam, pol.DefaultRoute)

	minLen, maxLen := pol.MinLenV4, pol.MaxLenV4
	if fam.suffix == "v6" {
		minLen, maxLen = pol.MinLenV6, pol.MaxLenV6
	}
	writePrefixLengthBounds(out, fam, pol.DefaultRoute, minLen, maxLen, blackhole)

	if pol.RejectBogonPrefixes {
		writeBogonPrefixVeto(out, fam.bogonSet)
	}
	matchRef, matchSet, _ := store.ParseMatchCommunityRef(pol.MatchCommunity)
	if matchSet && pol.MatchCommunityAction != store.MatchCommunityReject && pol.MatchCommunityAction != store.MatchCommunityAccept {
		return fmt.Errorf("matched community %q has no action", pol.MatchCommunity)
	}
	// A community match rejects or accepts because the policy says so, not
	// because of the chain it happens to stand in.
	if matchSet && pol.MatchCommunityAction == store.MatchCommunityReject {
		attr, expr := communityRefExpr(matchRef, in.communityByName())
		fmt.Fprintf(b, "\tif %s ~ %s then reject \"matched community %s\";\n", expr, attr, pol.MatchCommunity)
	}
	if acceptOnlyKind == acceptOnlySetUsable {
		if blackhole {
			// RFC 7999 §3.3: a blackhole is honoured only for an address inside a
			// prefix the peer may announce. Coverage is tested against the set's
			// base prefixes as supernets, whatever pattern each matches ordinary
			// routes with: "203.0.113.0/24" admits the /24, not its host routes.
			// Reachable only with a usable, this-family set: the checks at the top
			// return before here otherwise.
			var covers []string
			for _, e := range ps.Entries {
				if c := e.Prefix + "+"; !slices.Contains(covers, c) {
					covers = append(covers, c)
				}
			}
			fmt.Fprintf(b, "\tif ! (net ~ [ %s ]) then reject;\t# not inside %s\n", strings.Join(covers, ", "), ps.Name)
		} else {
			fmt.Fprintf(b, "\tif ! (net ~ %s) then reject;\t# not in %s\n", ps.Name, ps.Name)
		}
	}
	// bgp_path.last is the AS that originated the route. Restricting it to the
	// members of an expanded IRR AS-SET is how a transit provider says "announce
	// your own prefixes and your downstreams', and nobody else's".
	if pol.OriginASSetID.Valid {
		as, ok := asSets[pol.OriginASSetID.Int64]
		if !ok {
			return fmt.Errorf("origin AS set %d not found", pol.OriginASSetID.Int64)
		}
		if len(as.Entries) == 0 {
			return fmt.Errorf("origin AS set %q is empty", as.Name)
		}
		writeOriginASVeto(out, as.Name)
	}
	// RPKI route-origin validation. roa_check compares the route's origin AS
	// against the ROAs its prefix holder published. Invalid means the origin is
	// contradicted, not merely absent, "unknown" is the majority of the table
	// and must never be dropped.
	switch {
	case blackhole && pol.ROV != store.ROVOff && pol.ROV != "":
		b.WriteString("\t# RPKI is not consulted: a ROA rarely covers a host route\n")
	case pol.ROV == store.ROVReject:
		writeROARejectVeto(out, fam)
	case pol.ROV == store.ROVLog:
		writeROALogTag(b, fam, "bgp_large_community", "RPKI_INVALID")
	}
	if pol.MaxASPathLen > 0 {
		writeASPathLenVeto(out, pol.MaxASPathLen)
	}
	if pol.RejectOwnASN {
		writeOwnASNVeto(out, in.LocalASN)
	}
	switch pol.BogonASNs {
	case store.BogonASNsAll:
		writeReservedASVeto(out, "BOGON_ASNS")
	case store.BogonASNsExceptPrivate:
		writeReservedASVeto(out, "BOGON_ASNS_EXCEPT_PRIVATE")
	}
	if pol.SetLocalPref > 0 {
		writeLocalPref(b, pol.SetLocalPref)
	}

	if blackhole {
		b.WriteString("\treturn false;\n")
		return nil
	}
	if pol.AnnounceEverything {
		b.WriteString("\treturn true;\n")
		return nil
	}
	if pol.AnnounceDefault || pol.DefaultRoute == store.DefaultAccept || pol.DefaultRoute == store.DefaultOnly {
		fmt.Fprintf(b, "\tif net = %s then return true;\n", fam.anyRoute)
	}
	for _, id := range pol.SetIDs {
		ps, ok := sets[id]
		if !ok {
			return fmt.Errorf("prefix set %d not found", id)
		}
		if familyOf(ps) != fam.suffix {
			continue // a v6 set says nothing about the v4 filter
		}
		// A disabled set is dropped from what this policy announces, the same as
		// if it were unlisted. Announcing less is fail-safe, so no error: the set's
		// own define is withheld too, so emitting the reference would break the parse.
		if ps.Disabled {
			fmt.Fprintf(b, "\t# %s is disabled, so it is not announced\n", ps.Name)
			continue
		}
		// An empty set is not an error here: birdy ships ANNOUNCE_V4/V6 empty so
		// a fresh install has somewhere to put its aggregates. It simply permits
		// nothing until it is filled, and Lint says so.
		if len(ps.Entries) == 0 {
			fmt.Fprintf(b, "\t# %s is empty, so it permits nothing yet\n", ps.Name)
			continue
		}
		fmt.Fprintf(b, "\tif net ~ %s then return true;\n", ps.Name)
	}
	if pol.AnnounceFromUpstream {
		b.WriteString("\tif FROM_UPSTREAM ~ bgp_large_community then return true;\n")
	}
	if pol.AnnounceFromIX {
		b.WriteString("\tif FROM_IX ~ bgp_large_community then return true;\n")
	}
	if pol.AnnounceFromCustomer {
		b.WriteString("\tif FROM_CUSTOMER ~ bgp_large_community then return true;\n")
	}
	if matchSet && pol.MatchCommunityAction == store.MatchCommunityAccept {
		attr, expr := communityRefExpr(matchRef, in.communityByName())
		fmt.Fprintf(b, "\tif %s ~ %s then return true;\n", expr, attr)
	}
	b.WriteString("\treturn false;\n")
	return nil
}

// communityVar is the BIRD attribute a community of this width lives in.
func communityVar(c store.Community) string {
	if c.Large {
		return "bgp_large_community"
	}
	return "bgp_community"
}

// communityByName indexes the library's communities for name resolution.
func (in Input) communityByName() map[string]store.CommunityDef {
	m := make(map[string]store.CommunityDef, len(in.Communities))
	for _, cd := range in.Communities {
		m[cd.Name] = cd
	}
	return m
}

// communityRefExpr resolves one community reference to the BIRD attribute it
// lives in and the expression to use, a named reference renders as the define
// symbol (so the config reads by name), a literal as the tuple. A name that
// resolves to nothing defaults to the standard attribute; the apply pre-flight
// (bird -p) catches a symbol that is not defined, and referenced communities
// cannot be deleted.
func communityRefExpr(ref store.CommunityRef, comms map[string]store.CommunityDef) (attr, expr string) {
	if ref.Name != "" {
		attr = "bgp_community"
		if def, ok := comms[ref.Name]; ok && def.Large {
			attr = "bgp_large_community"
		}
		return attr, ref.Name
	}
	return communityVar(ref.Value), ref.Value.BIRD()
}

func familyOf(ps store.PrefixSet) string {
	if ps.Family == store.FamilyV6 {
		return "v6"
	}
	return "v4"
}

// IsPrivateASN reports whether asn falls in one of the ranges the operator has
// marked private. Used to warn when a peer's own ASN would be rejected by its
// own import policy.
func IsPrivateASN(list []store.BogonASN, asn int64) bool {
	if len(list) == 0 {
		list = store.DefaultBogonASNs()
	}
	for _, r := range list {
		if r.Private && asn >= r.Low && asn <= r.High {
			return true
		}
	}
	return false
}

// checkBogonSets refuses to emit a filter that names a bogon set which is
// missing or empty. Generated filters reference BOGONS_V4/BOGONS_V6 by symbol,
// so an absent define is a config bird cannot parse, better to say so here.
func checkBogonSets(sets []store.PrefixSet, policies []store.Policy) error {
	needed := false
	for _, p := range policies {
		if p.RejectBogonPrefixes {
			needed = true
		}
	}
	if !needed {
		return nil
	}
	for _, name := range []string{store.BogonSetV4, store.BogonSetV6} {
		found := false
		for _, ps := range sets {
			if ps.Name != name {
				continue
			}
			found = true
			if len(ps.Entries) == 0 {
				return fmt.Errorf("render: %s is empty, but a policy rejects bogon prefixes; edit it under Settings", name)
			}
		}
		if !found {
			return fmt.Errorf("render: %s is missing, but a policy rejects bogon prefixes", name)
		}
	}
	return nil
}
