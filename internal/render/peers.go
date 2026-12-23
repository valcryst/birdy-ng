package render

import (
	"fmt"
	"slices"
	"strings"

	"github.com/valcryst/birdy-ng/internal/store"
)

// MaskedPassword replaces session secrets when rendering for the screen.
const MaskedPassword = "********"

var roleTag = map[string]struct {
	value int
	name  string
}{
	store.RoleUpstream: {tagUpstream, "FROM_UPSTREAM"},
	store.RoleIXPeer:   {tagIX, "FROM_IX"},
	store.RoleCustomer: {tagCustomer, "FROM_CUSTOMER"},
}

// bgpRoleName maps a peer's relationship role to the RFC 9234 role BIRD sends as
// `local role`. The role is our own position in the relationship: an upstream
// sells us transit, so to them we are a customer; a customer buys transit from
// us, so to them we are a provider; an IX peer is a lateral peer. iBGP has no
// entry: RFC 9234 roles are eBGP only.
var bgpRoleName = map[string]string{
	store.RoleUpstream: "customer",
	store.RoleCustomer: "provider",
	store.RoleIXPeer:   "peer",
}

// usedTemplates is the subset of templates at least one peer names, by name.
func usedTemplates(templates []store.PeerTemplate, peers []store.Peer) []store.PeerTemplate {
	used := map[string]bool{}
	for _, p := range peers {
		if p.TemplateName != "" {
			used[p.TemplateName] = true
		}
	}
	var out []store.PeerTemplate
	for _, t := range templates {
		if used[t.Name] {
			out = append(out, t)
		}
	}
	slices.SortFunc(out, func(a, b store.PeerTemplate) int { return strings.Compare(a.Name, b.Name) })
	return out
}

// writeTemplate renders a peer template as BIRD's own `template bgp`: the
// session options every linked peer shares, stated once. What it cannot carry
// is anything the peers differ in, the neighbor and password, obviously, but
// also the whole channel: its filters embed the peer's own ASN and transforms,
// its address family follows the neighbor, and linked peers can override the
// import and export limits independently. Those stay in each protocol block.
func writeTemplate(b *strings.Builder, in Input, t store.PeerTemplate) {
	fmt.Fprintf(b, "# Peer template %s", t.Name)
	if t.Description != "" {
		fmt.Fprintf(b, ": %s", t.Description)
	}
	b.WriteString("\n# Every protocol declared \"from\" it inherits these session options; each\n" +
		"# keeps its own neighbor, password, filters and channel.\n")
	fmt.Fprintf(b, "template bgp %s {\n", t.Name)
	b.WriteString("\tlocal as LOCAL_ASN;\n")
	writeSessionOptions(b, t)
	writeReflectorOptions(b, in, t)
	b.WriteString("}\n\n")
}

// writeSessionOptions writes the protocol-level options a template governs,
// in the order an unlinked peer's block has always carried them.
func writeSessionOptions(b *strings.Builder, t store.PeerTemplate) {
	if t.BGPRole {
		if role, ok := bgpRoleName[t.Role]; ok {
			// RFC 9234: BIRD tags exported routes with the Only-To-Customer
			// attribute and rejects imports that carry it in a way that would be a
			// route leak, leak prevention negotiated in the protocol itself.
			fmt.Fprintf(b, "\tlocal role %s;\n", role)
		}
	}
	if t.Multihop > 0 {
		fmt.Fprintf(b, "\tmultihop %d;\n", t.Multihop)
	}
	if t.GTSM {
		// GTSM (RFC 5082): send with a maximal TTL and drop received packets whose
		// TTL is lower than expected, so an off-path attacker cannot spoof the
		// session. For a multihop peer the hop count above sets the expected TTL.
		b.WriteString("\tttl security on;\n")
	}
	if t.Passive {
		b.WriteString("\tpassive;\n")
	}
	if t.BFD {
		// Sub-second failure detection: BIRD tears the session down the moment BFD
		// stops hearing the neighbour, rather than waiting out the hold timer.
		// Timers set here apply to this session alone (BIRD 2.0.8+); unset, the
		// bare form keeps BIRD's defaults and the rendering of every older peer.
		if t.BFDInterval > 0 || t.BFDMultiplier > 0 {
			b.WriteString("\tbfd {\n")
			if t.BFDInterval > 0 {
				fmt.Fprintf(b, "\t\tinterval %d ms;\n", t.BFDInterval)
			}
			if t.BFDMultiplier > 0 {
				fmt.Fprintf(b, "\t\tmultiplier %d;\n", t.BFDMultiplier)
			}
			b.WriteString("\t};\n")
		} else {
			b.WriteString("\tbfd;\n")
		}
	}
	// graceful restart "aware" is BIRD's own default, so only the explicit
	// on/off choices are written.
	switch t.GracefulRestart {
	case store.GROn:
		b.WriteString("\tgraceful restart on;\n")
	case store.GROff:
		b.WriteString("\tgraceful restart off;\n")
	}
}

// writeReflectorOptions makes us a route reflector for an iBGP session. Plain
// iBGP never readvertises an iBGP route to another iBGP peer, so a mesh has
// to be full; a reflector is the alternative.
func writeReflectorOptions(b *strings.Builder, in Input, t store.PeerTemplate) {
	if t.IsIBGP() && t.RRClient {
		b.WriteString("\trr client;\n")
		if in.RRClusterID != "" {
			fmt.Fprintf(b, "\trr cluster id %s;\n", in.RRClusterID)
		}
	}
}

// peerFamily is the one channel a session carries, decided by the neighbor
// address: an import or export filter of a peer belongs to that channel alone.
func peerFamily(p store.Peer) family {
	if p.IsV6() {
		return familyV6
	}
	return familyV4
}

// writePeer renders one session: its filters, then its protocol block. With
// inherits set, the peer's template is in the file and the block is declared
// "from" it, so the shared session options are left to the template; an
// unlinked peer states every option itself, exactly as it always has.
func writePeer(b *strings.Builder, in Input, p store.Peer, inherits bool) {
	fam := peerFamily(p)

	hasImport := len(p.ImportPolicies) > 0
	hasExport := len(p.ExportPolicies) > 0

	if !p.IsIBGP() {
		writePeerImportFilter(b, in, p, fam)
		if hasExport {
			writePeerExportFilter(b, in, p, fam)
		}
	} else {
		// An iBGP session without policies carries everything, which is the
		// conventional full-mesh config and stays byte-identical to what birdy
		// rendered before policies were allowed here. With a chain attached, it gets
		// filters, because "carry everything" is wrong the moment one router has an
		// upstream the other should not inherit.
		if hasImport {
			writePeerImportFilter(b, in, p, fam)
		}
		if hasExport {
			writePeerExportFilter(b, in, p, fam)
		}
	}

	if inherits {
		fmt.Fprintf(b, "protocol bgp %s from %s {\n", p.Name, p.TemplateName)
	} else {
		fmt.Fprintf(b, "protocol bgp %s {\n", p.Name)
	}
	if p.TemplateName != "" {
		// The shape of this session is a copy its template keeps current; say so
		// where someone reading the file would otherwise change it in birdy and
		// wonder why the next template save undid the edit.
		fmt.Fprintf(b, "\t# Shape inherited from peer template %s; edit the template to change it.\n", p.TemplateName)
	}
	if !p.Enabled {
		b.WriteString("\tdisabled;\n")
	}
	if p.Description != "" {
		fmt.Fprintf(b, "\tdescription \"%s\";\n", p.Description)
	}
	// The template block says "local as LOCAL_ASN"; a linked peer only repeats
	// the line when it pins a source address, which overrides the inherited one.
	if p.LocalIP != "" {
		fmt.Fprintf(b, "\tlocal %s as LOCAL_ASN;\n", p.LocalIP)
	} else if !inherits {
		b.WriteString("\tlocal as LOCAL_ASN;\n")
	}
	fmt.Fprintf(b, "\tneighbor %s as %d;\n", p.NeighborIP, p.RemoteASN)
	if p.Interface != "" {
		fmt.Fprintf(b, "\tinterface \"%s\";\n", p.Interface)
	}
	if !inherits {
		writeSessionOptions(b, store.TemplateFromPeer(p))
	}
	if p.Password != "" {
		pw := p.Password
		if in.MaskSecrets {
			pw = MaskedPassword
		}
		fmt.Fprintf(b, "\tpassword \"%s\";\n", pw)
		// BIRD warns "Missing authentication option, assuming MD5" if the
		// algorithm is left implicit. Say it, rather than lean on a default
		// that a future BIRD release is free to change.
		b.WriteString("\tauthentication md5;\n")
	}
	if !inherits {
		writeReflectorOptions(b, in, store.TemplateFromPeer(p))
	}

	fmt.Fprintf(b, "\t%s {\n", fam.channel)
	if p.IsIBGP() {
		// Inside our own trust boundary the default is to carry everything: routes
		// crossing an internal session were already filtered at the edge, tags and
		// all. But "everything" includes a default route learned from an upstream,
		// and a router that reaches this one through a tunnel will then try to route
		// the tunnel's own endpoint through the tunnel. Attach a policy chain and
		// this session filters like any other.
		if hasImport {
			fmt.Fprintf(b, "\t\timport filter ibgp_in_%s;\n", p.Name)
		} else {
			b.WriteString("\t\timport all;\n")
		}
		if hasExport {
			fmt.Fprintf(b, "\t\texport filter ibgp_out_%s;\n", p.Name)
		} else if p.IBGPExportDefault == store.IBGPExportNone {
			// The operator chose receive-only for this internal session with no
			// export policy, the same default-deny posture eBGP has under RFC 8212.
			b.WriteString("\t\texport none;\n")
		} else {
			// Full-mesh default: carry everything to our internal peers, byte-for-byte
			// what birdy rendered before this became a choice.
			b.WriteString("\t\texport all;\n")
		}
		if p.NextHopSelf {
			// Without this, a route learned from an eBGP peer is readvertised
			// carrying that peer's address as its next hop. The router at the far
			// end of this session has no route to it, and the traffic is dropped.
			b.WriteString("\t\tnext hop self;\n")
		}
	} else {
		fmt.Fprintf(b, "\t\timport filter ebgp_in_%s;\n", p.Name)
		if hasExport {
			fmt.Fprintf(b, "\t\texport filter ebgp_out_%s;\n", p.Name)
		} else {
			// RFC 8212: no export policy means no announcements.
			b.WriteString("\t\texport none;\n")
		}
	}
	if p.ImportLimit > 0 {
		fmt.Fprintf(b, "\t\timport limit %d action %s;\n", p.ImportLimit, p.ImportLimitAction)
	}
	if p.ExportLimit > 0 {
		fmt.Fprintf(b, "\t\texport limit %d action %s;\n", p.ExportLimit, p.ExportLimitAction)
	}
	b.WriteString("\t};\n}\n\n")
}

// filterPrefix names a peer's generated filters. iBGP and eBGP filters differ in
// what they are allowed to do to a route, so they differ in name too, reading
// "ibgp_in_core" in a config tells you immediately that no re-tagging happened.
func filterPrefix(p store.Peer) string {
	if p.IsIBGP() {
		return "ibgp"
	}
	return "ebgp"
}

// renderedChain returns the policies a channel calls for fam, in order. The
// renderer skips a policy scoped to the other family.
func renderedChain(chain []store.Policy, fam family) []store.Policy {
	out := make([]store.Policy, 0, len(chain))
	for _, pol := range chain {
		if policyRendersFamily(pol, fam) {
			out = append(out, pol)
		}
	}
	return out
}

func writePeerImportFilter(b *strings.Builder, in Input, p store.Peer, fam family) {
	fmt.Fprintf(b, "filter %s_in_%s\n{\n", filterPrefix(p), p.Name)
	imported := renderedChain(p.ImportPolicies, fam)
	if p.EnforceFirstAS {
		fmt.Fprintf(b, "\t# The peer must be the first AS in the path. Turn this off for an\n"+
			"\t# IXP route server, which does not prepend itself.\n"+
			"\tif bgp_path.first != %d then reject \"first AS is not the peer AS\";\n", p.RemoteASN)
	}
	// Transit for this peer, but not for anyone behind them: the route's origin
	// AS must be the peer itself. Prepending still works, because the origin is
	// the last ASN in the path, not the first.
	if p.OriginPeerOnly {
		fmt.Fprintf(b, "\tif bgp_path.last != %d then reject;\t# not originated by this peer\n", p.RemoteASN)
	}
	if p.IsIBGP() {
		// The opposite of the eBGP rule below, and the reason iBGP gets its own
		// filter: our large communities are how a route says where it came from
		// (FROM_UPSTREAM / FROM_IX / FROM_CUSTOMER). They are stamped once, at the
		// edge that accepted the route, and every export policy downstream reads
		// them. Stripping them on an internal session would silently unmake every
		// "announce what my customers sent me" decision on the far router.
		fmt.Fprintf(b, "\t# Our own large communities are kept: on an internal session they are the\n"+
			"\t# origin tags this route was stamped with at the edge, not something a peer\n"+
			"\t# is trying to forge.\n")
	} else {
		// A peer must never be able to pretend a route came from somewhere else by
		// sending it to us pre-tagged with one of our own large communities.
		fmt.Fprintf(b, "\tbgp_large_community.delete([(%d, *, *)]);\n", in.LocalASN)
	}

	// Tag where the route came from BEFORE the policy calls, ahead of the branch a
	// blackhole request takes below, so every route this filter accepts carries
	// the origin metadata every export policy selects on.
	//
	// Operator-defined ingress tags identify this specific neighbor (for example,
	// an IX route server or downstream) in addition to the broader automatic
	// relationship tag below.
	refs, _ := store.ParseCommunityRefs(p.ImportCommunities)
	comms := in.communityByName()
	for _, ref := range refs {
		attr, expr := communityRefExpr(ref, comms)
		fmt.Fprintf(b, "\t%s.add(%s);\n", attr, expr)
	}
	// Only eBGP stamps an origin tag; an iBGP route already carries the one it was
	// given at the edge, and roleTag has no entry for iBGP.
	if tag, ok := roleTag[p.Role]; ok {
		fmt.Fprintf(b, "\tbgp_large_community.add(%s);\n", tag.name)
	}

	if honoursBlackholes(p.ImportPolicies, fam) {
		// RFC 7999: a host route tagged BLACKHOLE asks us to discard traffic to
		// that address. It is a route like any other here, the import policies
		// compose with AND for it too, so it runs the whole chain, in each
		// policy's blackhole form, and is only discarded if every one of them
		// lets it through. A policy's permit result is ignored here: only the
		// reject rules veto a blackhole request before the discard is installed.
		fmt.Fprintf(b, "\t# A host route tagged BLACKHOLE (RFC 7999) must pass the whole chain too.\n"+
			"\tif (65535, 666) ~ bgp_community && net.len = %d then {\n", fam.bits)
		for _, pol := range imported {
			fmt.Fprintf(b, "\t\t%s;\n", blackholeFunc(pol, fam))
		}
		b.WriteString("\t\tdest = RTD_BLACKHOLE;\n\t} else {\n")
		for _, pol := range imported {
			fmt.Fprintf(b, "\t\t%s;\n", policyFunc(pol, fam))
		}
		b.WriteString("\t}\n")
	} else {
		for _, pol := range imported {
			fmt.Fprintf(b, "\t%s;\n", policyFunc(pol, fam))
		}
	}

	// Draining: deprefer everything this peer sends, so we route around it while
	// its own traffic bleeds off (RFC 8326). This runs AFTER the policy chain on
	// purpose: an import policy that sets local-pref would otherwise overwrite the
	// drain, silently defeating it so traffic never moves off the session.
	if p.Drained {
		b.WriteString("\tbgp_local_pref = 0;\t# draining: deprefer this peer (RFC 8326)\n")
	}
	b.WriteString("\taccept;\n}\n\n")
}

func writePeerExportFilter(b *strings.Builder, in Input, p store.Peer, fam family) {
	fmt.Fprintf(b, "filter %s_out_%s\n{\n", filterPrefix(p), p.Name)
	exported := renderedChain(p.ExportPolicies, fam)

	// Drain and operator community tags run before the policy calls so policy
	// conditions see the route as it will be announced. The explicit AS prepend
	// waits until a policy permits the route: a neutral policy may check the path
	// for our own ASN, its length or bogon ASNs, and must judge the received path.

	// Draining: signal RFC 8326 graceful shutdown so a peer that honours it
	// deprefers what we announce and shifts its traffic off this session.
	if p.Drained {
		b.WriteString("\tbgp_community.add((65535, 0));\t# GRACEFUL_SHUTDOWN (RFC 8326): draining\n")
	}
	// Operator-defined communities, e.g. an upstream's "do not export" signal.
	// Each is a literal value or a reference to a named community in the library.
	refs, _ := store.ParseCommunityRefs(p.ExportCommunities)
	comms := in.communityByName()
	for _, ref := range refs {
		attr, expr := communityRefExpr(ref, comms)
		fmt.Fprintf(b, "\t%s.add(%s);\n", attr, expr)
	}

	if p.PrependCount > 0 && len(exported) > 0 {
		conditions := make([]string, len(exported))
		for i, pol := range exported {
			conditions[i] = policyFunc(pol, fam)
		}
		fmt.Fprintf(b, "\tif %s then {\n", joinPermitConditions(conditions))
		// Prepend our own AS to make the path we advertise less preferred,
		// steering inbound traffic toward our other peers.
		for range p.PrependCount {
			b.WriteString("\t\tbgp_path.prepend(LOCAL_ASN);\n")
		}
		b.WriteString("\t\taccept;\n\t}\n")
	} else {
		for _, pol := range exported {
			fmt.Fprintf(b, "\tif %s then accept;\n", policyFunc(pol, fam))
		}
	}
	// A bare reject: BIRD logs a reject's message for every route it drops, and
	// this line drops nearly the whole table on every export to an upstream or
	// iBGP peer. `show route noexport` still lists what was withheld.
	b.WriteString("\treject;\t# not permitted by any export policy\n}\n\n")
}
