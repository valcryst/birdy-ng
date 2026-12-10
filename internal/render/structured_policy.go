package render

import (
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/valcryst/birdy-ng/internal/configmap"
	"github.com/valcryst/birdy-ng/internal/store"
)

// StructuredPolicy is one Adaptive policy written as options instead of BIRD
// source. RenderStructuredPolicy turns it into one standalone filter per address
// family, which a channel attaches as it is; a Native policy instead renders as a
// function that a peer's own filter calls. RenderStructuredPolicyFunctions writes
// the same rules as bool functions for a chain to call.
//
// It runs the checks a Native policy runs, but every symbol it needs is an
// explicit binding: a structured policy reads BOGONS_V4, rpki4 or BOGON_ASNS only
// when the spec names them, and checks the local ASN only when the spec carries
// it, because an Adaptive config holds what its operator declared and nothing
// else. An empty binding is left out of the filter. A family outside Families is
// not rendered at all; inside it, a family with no rule of its own is left out
// too, except that an accept-only set of one family rejects the other family
// rather than disappearing there.
//
// The direction decides what happens to a route the policy lets through:
//
//   - An import policy only vetoes. Every veto and every community match runs on
//     the attributes the route arrived with; the actions run only after those
//     verdicts are fixed, then the route is accepted.
//   - An export policy only permits. A route must carry one of the role markers,
//     match one of the named communities, fall inside an announced prefix set, or
//     be the default route for the actions to run and the route to be accepted;
//     anything else reaches the closing reject (RFC 8212).
type StructuredPolicy struct {
	// Name is the policy's name, a BIRD symbol of at most store.MaxPolicyNameLen
	// characters. The rendered filters are <Name>_v4 and <Name>_v6; the family suffix
	// is what keeps the two symbols apart, and the direction is no part of a name.
	Name      string
	Direction string
	// Families names the address families the policy renders for: "ipv4", "ipv6"
	// or both. Empty makes both eligible, and a family with no applicable rule
	// still renders no filter. What goes in here is the operator's choice and
	// nothing else: no rule and no filter name decides it.
	Families []string

	// DefaultRoute decides what an import policy does with 0.0.0.0/0 and ::/0:
	// store.DefaultReject drops it, store.DefaultAccept lets it through, and
	// store.DefaultOnly drops everything else. Empty leaves the default route to
	// the other policies in the chain. Import only.
	DefaultRoute string
	// MinLenV4 and MaxLenV4 bound IPv4 prefix lengths; 0/0 leaves IPv4 unchecked.
	// MinLenV6 and MaxLenV6 do the same for IPv6. A policy that accepts only the
	// default route ignores both windows. Import only.
	MinLenV4 int
	MaxLenV4 int
	MinLenV6 int
	MaxLenV6 int

	// AcceptBlackhole honours an RFC 7999 request: a host route tagged with the
	// well-known BLACKHOLE community 65535:666 is turned into a discard instead of
	// being judged by the length window and RPKI, which a host route cannot pass.
	// It needs AcceptOnlySet, because RFC 7999 §3.3 honours a request only for an
	// address inside a prefix the peer may announce. Import only.
	AcceptBlackhole bool

	// AcceptOnlySet is the prefix set an imported route must match. A set of one
	// family makes the other family's filter reject everything: an allow-list that
	// disappears on the other channel would turn "only these prefixes" into
	// "anything". A disabled set also rejects everything; an empty set is an
	// error. Import only.
	AcceptOnlySet *store.PrefixSet
	// OriginASSet names the AS set the origin of an imported route must belong to.
	// Import only. The set must be defined in the config; bird -p proves it is
	// defined, not that it has members.
	OriginASSet string

	// BogonSetV4 and BogonSetV6 name the prefix sets of prefixes to reject, one
	// per family. They must be prefix sets of the family their name suggests: a
	// filter that compares an IPv4 route against an IPv6 set is false on every
	// route instead of an error, so a swapped binding disables the check without
	// saying so.
	BogonSetV4 string
	BogonSetV6 string

	// BogonASSet names the AS set of reserved AS numbers. Any path containing one
	// is rejected. Import only.
	BogonASSet string

	// ROATableV4 and ROATableV6 name the ROA tables roa_check() reads, one per
	// family, for a config that validates route origins.
	ROATableV4 string
	ROATableV6 string
	// ROV is the route-origin validation mode: store.ROVOff (the zero value too),
	// store.ROVLog or store.ROVReject. Import only. A mode other than off needs the
	// ROA table of every family in Families: validating one family and quietly
	// skipping the other is how a config ends up looking protected and is not. A
	// table nothing fills reports every route unknown, which looks like RPKI
	// working and protects nothing.
	ROV string
	// ROVLogTag is the community a log-only policy stamps on an invalid route.
	// Required for store.ROVLog, refused otherwise. A large community is tagged
	// into bgp_large_community, a standard one into bgp_community. A definition
	// with a Name renders as that symbol. The tag is stamped last, after every
	// action on the communities, so a clear cannot strip the verdict; the exact
	// tag a route already carries is deleted right before the stamp, so a copy
	// from the peer or an operator action cannot pass for this policy's verdict.
	ROVLogTag *store.CommunityDef

	// LocalASN is this router's own ASN. RejectOwnASN looks for it in the AS path
	// of an imported route, which is how a route that would loop back is caught.
	// Import only.
	LocalASN     int64
	RejectOwnASN bool
	// MaxASPathLen rejects an imported path longer than this many ASes; 0 leaves
	// it unchecked. Import only.
	MaxASPathLen int
	// SetLocalPref assigns bgp_local_pref to an imported route; 0 leaves it alone.
	// Import only.
	SetLocalPref int64

	// RoleTags are the marker communities that record where a route came from.
	// They are explicit values, never inferred from a peer's role. An import
	// policy stamps them on the routes it accepts; an export policy announces a
	// route that carries one. Nothing stamps a role on export.
	//
	// A received route that already carries the marker keeps it: this filter
	// stamps, it does not sanitise. Put the same community in RemoveCommunities
	// when the policy is the only one on the channel: the deletion runs before the
	// stamp, so the marker on an accepted route is always this router's and never
	// the peer's.
	RoleTags []store.CommunityDef

	// MatchCommunities are the communities a route is matched against: an import
	// policy rejects a route that carries one, an export policy announces one.
	//
	// A definition whose Name is set renders as that symbol; an unnamed one
	// renders as its tuple. The tuple must be the one the name is defined as,
	// because its width selects bgp_community or bgp_large_community.
	MatchCommunities []store.CommunityDef
	// AddCommunities are added to a route this policy lets through.
	AddCommunities []store.CommunityDef
	// RemoveCommunities are deleted from a route before the additions and before
	// the role tags, so one policy can strip a marker and stamp its own in the
	// same pass.
	RemoveCommunities []store.CommunityDef
	// ClearStandardCommunities empties bgp_community before the additions and role
	// tags run; ClearLargeCommunities does the same for bgp_large_community.
	ClearStandardCommunities bool
	ClearLargeCommunities    bool

	// AnnounceEverything makes an export policy permit every route. It wins over
	// every other permit condition, the same way a full table makes a narrower
	// permit redundant. Export only.
	AnnounceEverything bool
	// AnnounceDefault permits the default route of the filter's family. Export
	// only.
	AnnounceDefault bool
	// AnnounceSets names the prefix sets an export policy announces. A set of the
	// other family contributes nothing. A disabled or empty set announces nothing;
	// the filter carries a comment saying so instead of a permit. Export only.
	AnnounceSets []store.PrefixSet
}

// PolicyFilter is one standalone BIRD filter rendered from a StructuredPolicy:
// the channel it belongs to, the symbol it declares and its source.
type PolicyFilter struct {
	// Family is the channel the filter fits, "ipv4" or "ipv6".
	Family string
	// Name is the BIRD symbol Source declares, so a caller can bind the filter to
	// a channel without parsing the source.
	Name string
	// Source is the whole filter block. It ends with a blank line, so renderings
	// can be concatenated.
	Source string
}

// PolicyFunction describes the callable variant of one policy family. Body starts
// with the channel marker used by the template picker.
type PolicyFunction struct {
	Family    string
	Name      string
	Signature string
	Body      string
	Source    string
}

// StructuredFunctionSignature lets the template picker call the policy without arguments.
const StructuredFunctionSignature = "() -> bool"

// RenderStructuredPolicy renders spec as one standalone BIRD filter per address
// family in Families that has a rule of its own, IPv4 first.
//
// It declares none of the symbols the filters reference: the bound prefix sets,
// AS sets, ROA tables and named communities must exist in the config the filters
// are written to, and bird -p is what proves they do. A family with no rule of its
// own is left out rather than rendered as a filter that only accepts, which would
// look like a policy while checking nothing; a spec with no rule in either family
// is an error.
func RenderStructuredPolicy(spec StructuredPolicy) ([]PolicyFilter, error) {
	bodies, err := renderStructuredBodies(spec, false)
	if err != nil {
		return nil, err
	}
	filters := make([]PolicyFilter, len(bodies))
	for i, body := range bodies {
		filters[i] = PolicyFilter{
			Family: body.channel, Name: body.name,
			Source: "filter " + body.name + "\n{\n" + body.text + "}\n\n",
		}
	}
	return filters, nil
}

// RenderStructuredPolicyFunctions emits predicates for use in a policy chain.
// A false export result lets the next entry decide, unlike a filter's reject.
func RenderStructuredPolicyFunctions(spec StructuredPolicy) ([]PolicyFunction, error) {
	bodies, err := renderStructuredBodies(spec, true)
	if err != nil {
		return nil, err
	}
	functions := make([]PolicyFunction, len(bodies))
	for i, body := range bodies {
		text := configmap.TrimFilterBody(body.text)
		functions[i] = PolicyFunction{
			Family: body.channel, Name: body.name, Signature: StructuredFunctionSignature, Body: text,
			Source: configmap.FunctionBlockText(body.name, StructuredFunctionSignature, text) + "\n\n",
		}
	}
	return functions, nil
}

type structuredBody struct {
	channel string
	name    string
	text    string
}

func renderStructuredBodies(spec StructuredPolicy, callable bool) ([]structuredBody, error) {
	spec = normalizeStructuredPolicy(spec)
	if err := validateStructuredPolicy(spec); err != nil {
		return nil, fmt.Errorf("structured policy %q: %w", spec.Name, err)
	}
	var bodies []structuredBody
	for _, fam := range structuredFamilies(spec) {
		if !structuredPolicyHasRule(spec, fam) {
			continue
		}
		var b strings.Builder
		out := filterDecisionOutput(&b)
		if callable {
			out = callableDecisionOutput(&b)
		}
		writeStructuredBody(out, spec, fam)
		bodies = append(bodies, structuredBody{channel: fam.channel, name: spec.Name + "_" + fam.suffix, text: b.String()})
	}
	if len(bodies) == 0 {
		return nil, fmt.Errorf("structured policy %q: no rule for either address family", spec.Name)
	}
	return bodies, nil
}

func normalizeStructuredPolicy(spec StructuredPolicy) StructuredPolicy {
	spec.Name = strings.TrimSpace(spec.Name)
	spec.Direction = strings.TrimSpace(spec.Direction)
	spec.DefaultRoute = strings.TrimSpace(spec.DefaultRoute)
	spec.OriginASSet = strings.TrimSpace(spec.OriginASSet)
	spec.BogonSetV4 = strings.TrimSpace(spec.BogonSetV4)
	spec.BogonSetV6 = strings.TrimSpace(spec.BogonSetV6)
	spec.BogonASSet = strings.TrimSpace(spec.BogonASSet)
	spec.ROATableV4 = strings.TrimSpace(spec.ROATableV4)
	spec.ROATableV6 = strings.TrimSpace(spec.ROATableV6)
	spec.ROV = strings.TrimSpace(spec.ROV)
	if spec.ROV == "" {
		spec.ROV = store.ROVOff
	}
	if len(spec.Families) > 0 {
		families := make([]string, len(spec.Families))
		for i, family := range spec.Families {
			families[i] = strings.TrimSpace(family)
		}
		spec.Families = families
	}
	return spec
}

// The families the spec renders for, IPv4 first. An empty list renders both, which is
// what a caller without a family choice of its own gets.
func structuredFamilies(spec StructuredPolicy) []family {
	v4, v6 := familyV4, familyV6
	v4.bogonSet, v4.roaTable = spec.BogonSetV4, spec.ROATableV4
	v6.bogonSet, v6.roaTable = spec.BogonSetV6, spec.ROATableV6
	both := []family{v4, v6}
	if len(spec.Families) == 0 {
		return both
	}
	chosen := make([]family, 0, len(both))
	for _, fam := range both {
		if slices.Contains(spec.Families, fam.channel) {
			chosen = append(chosen, fam)
		}
	}
	return chosen
}

// structuredPolicyCoversFamily keeps an export policy's additions, deletions and
// clears from making a rule of their own: they run only after a permit condition
// matched, so alone they leave nothing to announce. Route-origin validation is
// left out too: it reaches a family only where a ROA table names one.
func structuredPolicyCoversFamily(spec StructuredPolicy, fam family) bool {
	if fam.bogonSet != "" || spec.BogonASSet != "" || spec.RejectOwnASN ||
		spec.OriginASSet != "" ||
		spec.MaxASPathLen > 0 || spec.SetLocalPref > 0 ||
		spec.AcceptOnlySet != nil || spec.DefaultRoute != "" ||
		structuredPrefixLengthCondition(spec, fam) != "" {
		return true
	}
	if len(spec.MatchCommunities) > 0 || len(spec.RoleTags) > 0 {
		return true
	}
	if spec.Direction == store.DirImport {
		return len(spec.AddCommunities) > 0 || len(spec.RemoveCommunities) > 0 ||
			spec.ClearStandardCommunities || spec.ClearLargeCommunities
	}
	if spec.AnnounceEverything || spec.AnnounceDefault {
		return true
	}
	for _, ps := range spec.AnnounceSets {
		if familyOf(ps) == fam.suffix {
			return true
		}
	}
	return false
}

// structuredPolicyHasRule decides whether a family gets a filter. ROV counts wherever
// it has a table, and for every family the operator selected explicitly: asking for
// ROV there is a rule of its own, so a missing table is reported instead of the family
// being skipped without a word.
func structuredPolicyHasRule(spec StructuredPolicy, fam family) bool {
	rovApplies := spec.ROV != store.ROVOff &&
		(fam.roaTable != "" || slices.Contains(spec.Families, fam.channel))
	return rovApplies || structuredPolicyCoversFamily(spec, fam)
}

// StructuredROATablesMissing lists the channels this policy renders for but cannot
// validate, because no ROA table is named for them. A family with no rule of its own
// needs no table, which is what lets a policy validate IPv4 only. A family the
// operator selected explicitly needs its table even when ROV is its only rule: the
// filter is what would carry the check.
//
// The builder marks the returned channels' selects; the renderer refuses the spec,
// because a filter that validates against nothing looks protected and is not.
func StructuredROATablesMissing(spec StructuredPolicy) []string {
	spec = normalizeStructuredPolicy(spec)
	if spec.ROV == store.ROVOff {
		return nil
	}
	var missing []string
	for _, fam := range structuredFamilies(spec) {
		if fam.roaTable == "" && structuredPolicyHasRule(spec, fam) {
			missing = append(missing, fam.channel)
		}
	}
	if len(missing) == 0 && spec.ROATableV4 == "" && spec.ROATableV6 == "" {
		// ROV with no table at all checks nothing, whichever families the policy
		// otherwise covers. It can only name the families the policy renders for.
		families := structuredFamilies(spec)
		channels := make([]string, 0, len(families))
		for _, fam := range families {
			channels = append(channels, fam.channel)
		}
		return channels
	}
	return missing
}

func writeStructuredBody(d decisionOutput, spec StructuredPolicy, fam family) {
	fmt.Fprintf(d, "\t%s\n", configmap.FilterChannelComment(fam.channel, spec.Direction))
	if spec.Direction == store.DirImport {
		writeStructuredImportBody(d, spec, fam)
	} else {
		writeStructuredExportBody(d, spec, fam)
	}
}

// writeStructuredImportBody writes a filter that only vetoes and ends in accept,
// the way an import chain lets a route through unless a policy stops it. Every
// veto and every community match is written before the actions: the route is
// judged on the attributes it arrived with, so an action this policy takes cannot
// change its own verdict. The log-only ROV tag is stamped last because it is a
// verdict, not a veto: a clear must not strip it and the copy a route already
// carries must not pass for it, so that copy is deleted right before the stamp.
// roa_check reads only net and bgp_path, which the actions do not change.
func writeStructuredImportBody(d decisionOutput, spec StructuredPolicy, fam family) {
	if spec.AcceptOnlySet != nil && writeStructuredAllowListRejection(d, spec.AcceptOnlySet, fam) {
		return
	}
	writeDefaultRouteCheck(d, fam, spec.DefaultRoute)
	if fam.bogonSet != "" {
		writeBogonPrefixVeto(d, fam.bogonSet)
	}
	writeStructuredCommunityVetoes(d, spec)
	if spec.AcceptOnlySet != nil {
		fmt.Fprintf(d, "\tif ! (net ~ %s) then %s\t# not in %s\n", spec.AcceptOnlySet.Name, d.reject(""), spec.AcceptOnlySet.Name)
	}
	if spec.OriginASSet != "" {
		writeOriginASVeto(d, spec.OriginASSet)
	}
	if spec.MaxASPathLen > 0 {
		writeASPathLenVeto(d, spec.MaxASPathLen)
	}
	if spec.RejectOwnASN {
		writeOwnASNVeto(d, spec.LocalASN)
	}
	if spec.BogonASSet != "" {
		writeReservedASVeto(d, spec.BogonASSet)
	}
	// Every rule a blackhole request must still satisfy has run; the branch sits
	// above the two it cannot satisfy, so a tagged host route never falls back into
	// the ordinary path and never passes for a normal unicast route.
	writeStructuredBlackholeBranch(d, spec, fam)
	if spec.ROV == store.ROVReject {
		writeROARejectVeto(d, fam)
	}
	writePrefixLengthBounds(d, fam, spec.DefaultRoute, structuredMinLen(spec, fam), structuredMaxLen(spec, fam), false)
	if spec.SetLocalPref > 0 {
		writeLocalPref(d.Builder, spec.SetLocalPref)
	}
	writeStructuredCommunityActions(d.Builder, "\t", spec)
	writeStructuredRoleTags(d.Builder, spec.RoleTags)
	if spec.ROV == store.ROVLog {
		// A copy from the peer or an operator action would pass for this policy's
		// verdict.
		attr, expr := structuredCommunityVar(*spec.ROVLogTag), structuredCommunityExpr(*spec.ROVLogTag)
		fmt.Fprintf(d, "\t%s.delete(%s);\n", attr, expr)
		writeROALogTag(d.Builder, fam, attr, expr)
	}
	fmt.Fprintf(d, "\t%s\n", d.accept())
}

// writeStructuredBlackholeBranch diverts an RFC 7999 request after the checks the
// request must still pass and before the two it cannot: roa_check drops a /32 whose
// covering /24 has a ROA, and the length window rejects every host route. The
// allow-list above is what authorizes the request (RFC 7999 §3.3), so a set that does
// not cover hosts admits none.
func writeStructuredBlackholeBranch(d decisionOutput, spec StructuredPolicy, fam family) {
	if !spec.AcceptBlackhole {
		return
	}
	d.WriteString("\tif (65535, 666) ~ bgp_community then {\n")
	fmt.Fprintf(d, "\t\tif net.len != %d then %s\n", fam.bits, d.reject("blackhole request is not a host route"))
	fmt.Fprintf(d, "\t\tdest = RTD_BLACKHOLE;\n\t\t%s\n\t}\n", d.accept())
}

// writeStructuredAllowListRejection fails closed for the whole family. The route
// must not fall through to the rest of the chain, which would permit exactly what
// the list forbids.
func writeStructuredAllowListRejection(d decisionOutput, ps *store.PrefixSet, fam family) bool {
	switch {
	case ps.Disabled:
		fmt.Fprintf(d, "\t# %s is disabled, so this policy permits nothing here.\n", ps.Name)
		fmt.Fprintf(d, "\t%s\n", d.reject(""))
		return true
	case familyOf(*ps) != fam.suffix:
		fmt.Fprintf(d, "\t# %s is %s, so this policy permits nothing here.\n", ps.Name, ps.Family)
		fmt.Fprintf(d, "\t%s\n", d.reject(""))
		return true
	}
	return false
}

func writeStructuredCommunityVetoes(d decisionOutput, spec StructuredPolicy) {
	for _, c := range spec.MatchCommunities {
		expr := structuredCommunityExpr(c)
		fmt.Fprintf(d, "\tif %s ~ %s then %s\n", expr, structuredCommunityVar(c), d.reject("matched community "+expr))
	}
}

// writeStructuredExportBody writes a filter that only permits. A route is
// accepted only where one of the permit conditions matched, and the actions run
// inside that branch: they must not decide whether the condition holds.
func writeStructuredExportBody(d decisionOutput, spec StructuredPolicy, fam family) {
	if fam.bogonSet != "" {
		writeBogonPrefixVeto(d, fam.bogonSet)
	}
	if spec.AnnounceEverything {
		writeStructuredCommunityActions(d.Builder, "\t", spec)
		fmt.Fprintf(d, "\t%s\n", d.accept())
		return
	}
	permits, notes := structuredExportPermits(spec, fam)
	for _, note := range notes {
		d.WriteString(note)
	}
	if len(permits) == 0 {
		fmt.Fprintf(d, "\t%s\t# this policy names no route to announce\n", d.reject(""))
		return
	}
	fmt.Fprintf(d, "\tif %s then {\n", joinPermitConditions(permits))
	writeStructuredCommunityActions(d.Builder, "\t\t", spec)
	fmt.Fprintf(d, "\t\t%s\n\t}\n", d.accept())
	fmt.Fprintf(d, "\t%s\t# not permitted by this policy\n", d.reject(""))
}

// structuredExportPermits also returns the comments for selected sets that
// announce nothing; they precede the branch so the reader sees why a set is
// missing from it.
func structuredExportPermits(spec StructuredPolicy, fam family) (permits, notes []string) {
	if spec.AnnounceDefault {
		permits = append(permits, "net = "+fam.anyRoute)
	}
	for _, ps := range spec.AnnounceSets {
		if familyOf(ps) != fam.suffix {
			continue
		}
		switch {
		case ps.Disabled:
			notes = append(notes, fmt.Sprintf("\t# %s is disabled, so it is not announced\n", ps.Name))
		case len(ps.Entries) == 0:
			notes = append(notes, fmt.Sprintf("\t# %s is empty, so it permits nothing yet\n", ps.Name))
		default:
			permits = append(permits, "net ~ "+ps.Name)
		}
	}
	for _, c := range spec.RoleTags {
		permits = append(permits, structuredCommunityExpr(c)+" ~ "+structuredCommunityVar(c))
	}
	for _, c := range spec.MatchCommunities {
		permits = append(permits, structuredCommunityExpr(c)+" ~ "+structuredCommunityVar(c))
	}
	return permits, notes
}

// joinPermitConditions ORs the conditions, parenthesising each one: `~` already
// binds tighter than `||`, so the parentheses are there for the reader, not for
// BIRD.
func joinPermitConditions(conds []string) string {
	if len(conds) == 1 {
		return conds[0]
	}
	wrapped := make([]string, len(conds))
	for i, cond := range conds {
		wrapped[i] = "(" + cond + ")"
	}
	return strings.Join(wrapped, " || ")
}

// writeStructuredCommunityActions clears before it deletes, so a marker can be
// stripped and restamped in one pass; the additions come last.
func writeStructuredCommunityActions(b *strings.Builder, indent string, spec StructuredPolicy) {
	if spec.ClearStandardCommunities {
		fmt.Fprintf(b, "%sbgp_community.empty;\n", indent)
	}
	if spec.ClearLargeCommunities {
		fmt.Fprintf(b, "%sbgp_large_community.empty;\n", indent)
	}
	for _, c := range spec.RemoveCommunities {
		fmt.Fprintf(b, "%s%s.delete(%s);\n", indent, structuredCommunityVar(c), structuredCommunityExpr(c))
	}
	for _, c := range spec.AddCommunities {
		fmt.Fprintf(b, "%s%s.add(%s);\n", indent, structuredCommunityVar(c), structuredCommunityExpr(c))
	}
}

// writeStructuredRoleTags only stamps on import. On export the tags are what a
// route is selected by, and a route that already carries one must not be
// announced as carrying another role.
func writeStructuredRoleTags(b *strings.Builder, tags []store.CommunityDef) {
	for _, c := range tags {
		fmt.Fprintf(b, "\t%s.add(%s);\n", structuredCommunityVar(c), structuredCommunityExpr(c))
	}
}

// structuredCommunityExpr prefers the symbol of a named definition, so the filter
// reads by name.
func structuredCommunityExpr(c store.CommunityDef) string {
	if c.Name != "" {
		return c.Name
	}
	return c.Value().BIRD()
}

func structuredCommunityVar(c store.CommunityDef) string {
	return communityVar(c.Value())
}

func structuredMinLen(spec StructuredPolicy, fam family) int {
	if fam.suffix == familyV6.suffix {
		return spec.MinLenV6
	}
	return spec.MinLenV4
}

func structuredMaxLen(spec StructuredPolicy, fam family) int {
	if fam.suffix == familyV6.suffix {
		return spec.MaxLenV6
	}
	return spec.MaxLenV4
}

func structuredPrefixLengthCondition(spec StructuredPolicy, fam family) string {
	return prefixLengthCondition(structuredMinLen(spec, fam), structuredMaxLen(spec, fam))
}

func validateStructuredPolicy(spec StructuredPolicy) error {
	if !birdSymbolName.MatchString(spec.Name) {
		return fmt.Errorf("name %q must be a BIRD symbol: letters, digits and underscore, starting with a letter or underscore", spec.Name)
	}
	if len(spec.Name) > store.MaxPolicyNameLen {
		return fmt.Errorf("name %q is %d characters, at most %d leave the derived filter name inside BIRD's 64",
			spec.Name, len(spec.Name), store.MaxPolicyNameLen)
	}
	if spec.Direction != store.DirImport && spec.Direction != store.DirExport {
		return fmt.Errorf("direction %q is neither %q nor %q", spec.Direction, store.DirImport, store.DirExport)
	}
	if err := validateStructuredFamilies(spec); err != nil {
		return err
	}
	if err := validateStructuredSymbols(spec); err != nil {
		return err
	}
	if err := validateStructuredSets(spec); err != nil {
		return err
	}
	if err := validateStructuredCommunities(spec); err != nil {
		return err
	}
	return validateStructuredOptions(spec)
}

// validateStructuredFamilies refuses a family BIRD has no channel for. Ignoring it
// would narrow the scope without a word, which is the failure this field exists to end.
func validateStructuredFamilies(spec StructuredPolicy) error {
	for _, family := range spec.Families {
		if family != familyV4.channel && family != familyV6.channel {
			return fmt.Errorf("unsupported channel family %q, want %q or %q", family, familyV4.channel, familyV6.channel)
		}
	}
	return nil
}

// validateStructuredSymbols refuses a name that is not a BIRD symbol: it would be
// written into the filter as syntax of its own.
func validateStructuredSymbols(spec StructuredPolicy) error {
	bindings := []struct{ field, name string }{
		{"BogonSetV4", spec.BogonSetV4},
		{"BogonSetV6", spec.BogonSetV6},
		{"BogonASSet", spec.BogonASSet},
		{"OriginASSet", spec.OriginASSet},
		{"ROATableV4", spec.ROATableV4},
		{"ROATableV6", spec.ROATableV6},
	}
	for _, binding := range bindings {
		if binding.name != "" && !birdSymbolName.MatchString(binding.name) {
			return fmt.Errorf("%s %q is not a BIRD symbol", binding.field, binding.name)
		}
	}
	return nil
}

func validateStructuredSets(spec StructuredPolicy) error {
	if spec.AcceptOnlySet != nil {
		if err := validateStructuredSet("AcceptOnlySet", *spec.AcceptOnlySet); err != nil {
			return err
		}
		if !spec.AcceptOnlySet.Disabled && len(spec.AcceptOnlySet.Entries) == 0 {
			return fmt.Errorf("accept-only prefix set %q is empty", spec.AcceptOnlySet.Name)
		}
	}
	for i, ps := range spec.AnnounceSets {
		if err := validateStructuredSet(fmt.Sprintf("AnnounceSets[%d]", i), ps); err != nil {
			return err
		}
	}
	return nil
}

func validateStructuredSet(field string, ps store.PrefixSet) error {
	if !birdSymbolName.MatchString(ps.Name) {
		return fmt.Errorf("%s name %q is not a BIRD symbol", field, ps.Name)
	}
	if ps.Family != store.FamilyV4 && ps.Family != store.FamilyV6 {
		return fmt.Errorf("%s family %q is neither %q nor %q", field, ps.Family, store.FamilyV4, store.FamilyV6)
	}
	return nil
}

func validateStructuredCommunities(spec StructuredPolicy) error {
	lists := []struct {
		field string
		items []store.CommunityDef
	}{
		{"MatchCommunities", spec.MatchCommunities},
		{"AddCommunities", spec.AddCommunities},
		{"RemoveCommunities", spec.RemoveCommunities},
		{"RoleTags", spec.RoleTags},
	}
	for _, list := range lists {
		for i, c := range list.items {
			if err := validateStructuredCommunity(fmt.Sprintf("%s[%d]", list.field, i), c); err != nil {
				return err
			}
		}
	}
	if spec.ROVLogTag != nil {
		return validateStructuredCommunity("ROVLogTag", *spec.ROVLogTag)
	}
	return nil
}

func validateStructuredCommunity(field string, c store.CommunityDef) error {
	if c.Name != "" && !birdSymbolName.MatchString(c.Name) {
		return fmt.Errorf("%s name %q is not a BIRD symbol", field, c.Name)
	}
	return validateCommunityLiteral(field, c.Value())
}

// A standard community is two 16-bit parts, a large one three 32-bit parts, and
// store leaves the unused third part at zero for a standard one.
func validateCommunityLiteral(field string, c store.Community) error {
	maxPart := int64(65535)
	parts := []int64{c.A, c.B}
	width := "standard"
	if c.Large {
		maxPart, parts, width = 4294967295, append(parts, c.C), "large"
	} else if c.C != 0 {
		return fmt.Errorf("%s: (%d, %d, %d) must be marked Large: a standard community has two parts", field, c.A, c.B, c.C)
	}
	for _, part := range parts {
		if part < 0 || part > maxPart {
			return fmt.Errorf("%s: %s is not a %s community: each part is 0..%d", field, c.BIRD(), width, maxPart)
		}
	}
	return nil
}

func validateStructuredOptions(spec StructuredPolicy) error {
	if err := validateStructuredDefaultRoute(spec.DefaultRoute); err != nil {
		return err
	}
	if err := validateStructuredPrefixBounds(spec); err != nil {
		return err
	}
	if spec.MaxASPathLen < 0 || spec.MaxASPathLen > 255 {
		return fmt.Errorf("MaxASPathLen %d is not 0..255", spec.MaxASPathLen)
	}
	if spec.SetLocalPref < 0 || spec.SetLocalPref > 4294967295 {
		return fmt.Errorf("SetLocalPref %d is not 0..4294967295", spec.SetLocalPref)
	}
	if spec.RejectOwnASN && (spec.LocalASN < 1 || spec.LocalASN > 4294967295) {
		return fmt.Errorf("RejectOwnASN needs a LocalASN in 1..4294967295, got %d", spec.LocalASN)
	}
	if err := validateStructuredROV(spec); err != nil {
		return err
	}
	return validateStructuredDirection(spec)
}

func validateStructuredDefaultRoute(mode string) error {
	switch mode {
	case "", store.DefaultReject, store.DefaultAccept, store.DefaultOnly:
		return nil
	}
	return fmt.Errorf("DefaultRoute %q is not empty, %q, %q or %q", mode, store.DefaultReject, store.DefaultAccept, store.DefaultOnly)
}

func validateStructuredPrefixBounds(spec StructuredPolicy) error {
	if err := validateStructuredLenBounds("MinLenV4", "MaxLenV4", spec.MinLenV4, spec.MaxLenV4, familyV4.bits); err != nil {
		return err
	}
	return validateStructuredLenBounds("MinLenV6", "MaxLenV6", spec.MinLenV6, spec.MaxLenV6, familyV6.bits)
}

func validateStructuredLenBounds(minField, maxField string, minLen, maxLen, bits int) error {
	if minLen == 0 && maxLen == 0 {
		return nil
	}
	switch {
	case minLen < 0 || maxLen < 0 || minLen > bits || maxLen > bits:
		return fmt.Errorf("%s/%s: prefix lengths must be between 0 and %d", minField, maxField, bits)
	case maxLen != 0 && minLen > maxLen:
		return fmt.Errorf("%s/%s: the shortest prefix length must not exceed the longest", minField, maxField)
	}
	return nil
}

func validateStructuredROV(spec StructuredPolicy) error {
	switch spec.ROV {
	case store.ROVOff, store.ROVLog, store.ROVReject:
	default:
		return fmt.Errorf("ROV %q is not %q, %q or %q", spec.ROV, store.ROVOff, store.ROVLog, store.ROVReject)
	}
	if spec.ROVLogTag != nil && spec.ROV != store.ROVLog {
		return errors.New("ROVLogTag is only read with log-only ROV")
	}
	if spec.ROV == store.ROVLog && spec.ROVLogTag == nil {
		return errors.New("log-only ROV needs the community to tag an invalid route in ROVLogTag")
	}
	if spec.ROV != store.ROVOff {
		if missing := StructuredROATablesMissing(spec); len(missing) > 0 {
			return fmt.Errorf("ROV %q needs the ROA table of %s (ROATableV4, ROATableV6)",
				spec.ROV, strings.Join(missing, " and "))
		}
	}
	return nil
}

func validateStructuredDirection(spec StructuredPolicy) error {
	if spec.Direction == store.DirExport {
		return validateStructuredExportOptions(spec)
	}
	return validateStructuredImportOptions(spec)
}

// An export filter announces routes out of a table that is already filtered, so
// an import field would look enforced while never being written: a promise the
// config does not keep.
func validateStructuredExportOptions(spec StructuredPolicy) error {
	switch {
	case spec.DefaultRoute != "":
		return errors.New("DefaultRoute is an import setting and has no place in an export policy")
	case spec.MinLenV4 != 0 || spec.MaxLenV4 != 0 || spec.MinLenV6 != 0 || spec.MaxLenV6 != 0:
		return errors.New("MinLenV4, MaxLenV4, MinLenV6 and MaxLenV6 are import settings and have no place in an export policy")
	case spec.AcceptOnlySet != nil:
		return errors.New("AcceptOnlySet is an import setting and has no place in an export policy")
	case spec.OriginASSet != "":
		return errors.New("OriginASSet is an import setting and has no place in an export policy")
	case spec.MaxASPathLen != 0:
		return errors.New("MaxASPathLen is an import setting and has no place in an export policy")
	case spec.SetLocalPref != 0:
		return errors.New("SetLocalPref is an import setting and has no place in an export policy")
	case spec.ROV != store.ROVOff:
		return errors.New("ROV is an import check and has no place in an export policy")
	case spec.AcceptBlackhole:
		return errors.New("AcceptBlackhole is an import check and has no place in an export policy")
	case spec.BogonASSet != "":
		return errors.New("BogonASSet is an import check and has no place in an export policy")
	case spec.RejectOwnASN:
		return errors.New("RejectOwnASN is an import check and has no place in an export policy")
	case spec.LocalASN != 0:
		return errors.New("LocalASN is an import check and has no place in an export policy")
	}
	return nil
}

// An import policy would never read an announce field, so accepting one would
// silently do nothing.
func validateStructuredImportOptions(spec StructuredPolicy) error {
	switch {
	case spec.AcceptBlackhole && spec.AcceptOnlySet == nil:
		return errors.New("AcceptBlackhole needs an accept-only prefix set: RFC 7999 honours a request only for an address the peer may announce")
	case spec.AnnounceEverything:
		return errors.New("AnnounceEverything is an export setting and has no place in an import policy")
	case spec.AnnounceDefault:
		return errors.New("AnnounceDefault is an export setting and has no place in an import policy")
	case len(spec.AnnounceSets) > 0:
		return errors.New("AnnounceSets is an export setting and has no place in an import policy")
	}
	return nil
}
