// Package render turns birdy's database model into a complete bird.conf.
//
// The generated config follows common BGP hygiene practice (RFC 8212 default
// deny, the NLNOG BGP filter guide, MANRS). Policies are reusable rule sets
// with no direction of their own; a peer channel's chains are the explicit use:
//
//   - An import chain calls its policies in order and accepts a route no policy
//     rejected; any rejection vetoes it, so the chain composes with AND.
//   - An export chain calls its policies in order; the first accept or explicit
//     rejection ends evaluation, and a route left at the end is rejected. That
//     is RFC 8212 default deny.
//
// Each policy renders as a pair of BIRD functions, one per address family, so
// no filter ever compares an IPv4 prefix against an IPv6 set, and the function
// body is the same whichever chain calls it.
//
// Nothing here escapes or quotes untrusted input. Every value that reaches the
// output has already been checked by store.Peer.Validate, store.Policy.Validate
// or store.PrefixSet.Validate; names are restricted to BIRD symbols and
// addresses are re-serialised from netip, which is safe only because the store
// refuses an IPv6 zone: netip keeps whatever follows "%" verbatim.
package render

import (
	"fmt"
	"net/netip"
	"slices"
	"strings"
	"time"

	"github.com/valcryst/birdy-ng/internal/store"
)

// Input is everything the renderer needs from the model to produce a complete
// bird.conf: the router identity, the peers, the library (sets, policies), RPKI
// and BMP config, and rendering options like secret masking.
type Input struct {
	RouterID   string
	LocalASN   int64
	PrefixSets []store.PrefixSet
	ASSets     []store.ASSet
	Policies   []store.Policy
	Peers      []store.Peer
	// Templates are the peer templates linked peers inherit from. A template
	// that at least one peer in Peers names renders as a BIRD `template bgp`
	// block carrying the session options its peers share, and those peers
	// render `protocol bgp X from TEMPLATE`. A linked peer whose template is
	// missing here renders in full, as an unlinked peer would.
	Templates []store.PeerTemplate
	// Communities are named community definitions from the library; each renders
	// to a BIRD `define`, available as a symbol in the raw block.
	Communities []store.CommunityDef
	RPKIServers []store.RPKIServer
	// BMPStations are RFC 7854 monitoring collectors BIRD streams session state
	// to. Rendered as standalone protocols; they reference nothing else birdy
	// generates.
	BMPStations []store.BMPStation
	// BogonASNs is editable model data, not a constant: IANA keeps handing out
	// ranges. Empty means "use the shipped defaults".
	BogonASNs []store.BogonASN

	// StaticRoutes is reachability no protocol discovers on its own.
	StaticRoutes []store.StaticRoute

	// RRClusterID is emitted beside "rr client". Empty lets BIRD use the router ID.
	RRClusterID string

	// KernelPrefSrcV4 and KernelPrefSrcV6 pin krt_prefsrc on routes birdy
	// installs into the kernel FIB: both Birdy-originated static routes and,
	// when KernelExportBGP is also enabled, selected BGP routes.
	KernelPrefSrcV4   string
	KernelPrefSrcV6   string
	KernelExportBGPV4 bool
	KernelExportBGPV6 bool
	// KernelNetlinkRxBufferMB, when set, raises the netlink receive buffer on both
	// kernel protocols (see store.Settings). 0 renders nothing.
	KernelNetlinkRxBufferMB int
	// RawConfig is appended verbatim at the end of the file. birdy neither
	// parses it nor knows what it does.
	RawConfig string

	// MaskSecrets renders passwords as MaskedPassword. Always set for anything
	// shown in the browser; never set for a config destined for disk.
	MaskSecrets bool

	Version   string
	Generated time.Time
}

type family struct {
	suffix   string // "v4" / "v6"
	channel  string // "ipv4" / "ipv6"
	bogonSet string
	roaTable string // the ROA table roa_check() consults
	anyRoute string // the default route literal
	bits     int
}

var (
	familyV4 = family{"v4", "ipv4", "BOGONS_V4", "rpki4", "0.0.0.0/0", 32}
	familyV6 = family{"v6", "ipv6", "BOGONS_V6", "rpki6", "::/0", 128}
)

// Section is one logical unit of the rendered bird.conf, the globals block, one
// policy's functions, one peer's filters-and-protocol, the raw block, and so on.
// Concatenating every section's Body in order reproduces exactly what Config
// returns; the split exists so the UI can show a per-unit diff of a large config
// instead of one undifferentiated file.
type Section struct {
	// Path is a stable identifier that doubles as a tree path: "globals",
	// "peers/edge1", "policies/IMPORT_SANITY". The part before the first slash
	// groups related sections in the UI.
	Path string
	// Title is the human label for the section.
	Title string
	// Body is the rendered text, already carrying the same trailing blank-line
	// spacing it had when it was one concatenated file.
	Body string
}

// Config renders the whole bird.conf. It is exactly the concatenation of every
// section's body, so anything that hashes or diffs the file sees identical bytes
// whether it goes through Config or Sections.
func Config(in Input) (string, error) {
	secs, err := Sections(in)
	if err != nil {
		return "", err
	}
	var b strings.Builder
	for _, s := range secs {
		b.WriteString(s.Body)
	}
	return b.String(), nil
}

// Sections renders the config as an ordered list of named units. Each writer is
// captured into its own buffer; because the writers only ever append (none reads
// the builder), the concatenation is byte-for-byte what a single shared builder
// produced. Sections with no output are dropped, an empty body contributes
// nothing to the file and would only be noise in the tree.
func Sections(in Input) ([]Section, error) {
	if err := validate(in); err != nil {
		return nil, err
	}

	sets := slices.Clone(in.PrefixSets)
	slices.SortFunc(sets, func(a, b store.PrefixSet) int { return strings.Compare(a.Name, b.Name) })
	policies := slices.Clone(in.Policies)
	slices.SortFunc(policies, func(a, b store.Policy) int { return strings.Compare(a.Name, b.Name) })
	peers := slices.Clone(in.Peers)
	slices.SortFunc(peers, func(a, b store.Peer) int { return strings.Compare(a.Name, b.Name) })

	setsByID := map[int64]store.PrefixSet{}
	for _, ps := range sets {
		setsByID[ps.ID] = ps
	}
	asSets := slices.Clone(in.ASSets)
	slices.SortFunc(asSets, func(a, b store.ASSet) int { return strings.Compare(a.Name, b.Name) })
	asSetsByID := map[int64]store.ASSet{}
	for _, as := range asSets {
		asSetsByID[as.ID] = as
	}

	bogons := in.BogonASNs
	if len(bogons) == 0 {
		bogons = store.DefaultBogonASNs()
	}
	if err := checkBogonSets(sets, policies); err != nil {
		return nil, err
	}
	var rtr []store.RPKIServer
	for _, srv := range in.RPKIServers {
		if srv.Enabled {
			rtr = append(rtr, srv)
		}
	}
	slices.SortFunc(rtr, func(a, b store.RPKIServer) int { return strings.Compare(a.Name, b.Name) })
	if err := checkRPKI(policies, rtr); err != nil {
		return nil, err
	}
	statics := slices.Clone(in.StaticRoutes)
	slices.SortFunc(statics, func(a, b store.StaticRoute) int { return strings.Compare(a.Prefix, b.Prefix) })
	bmpStations := slices.Clone(in.BMPStations)
	slices.SortFunc(bmpStations, func(a, b store.BMPStation) int { return strings.Compare(a.Name, b.Name) })

	var secs []Section
	var ferr error
	add := func(path, title string, fn func(*strings.Builder) error) {
		if ferr != nil {
			return
		}
		var b strings.Builder
		if err := fn(&b); err != nil {
			ferr = err
			return
		}
		if b.Len() == 0 {
			return
		}
		secs = append(secs, Section{Path: path, Title: title, Body: b.String()})
	}

	add("header", "Header", func(b *strings.Builder) error { writeHeader(b, in); return nil })
	add("globals", "Router identity & logging", func(b *strings.Builder) error { writeGlobals(b, in); return nil })
	add("communities", "Communities", func(b *strings.Builder) error { writeCommunities(b, in); return nil })
	add("sets/prefixes", "Prefix sets", func(b *strings.Builder) error { writeSets(b, sets); return nil })
	add("sets/as", "AS sets", func(b *strings.Builder) error { writeASSets(b, asSets); return nil })
	add("bogons/asns", "Bogon AS numbers", func(b *strings.Builder) error { writeBogonASNs(b, bogons); return nil })
	add("rpki/tables", "RPKI ROA tables", func(b *strings.Builder) error { writeRPKITables(b, rtr); return nil })
	add("protocols/base", "Device, direct & kernel", func(b *strings.Builder) error { writeBaseProtocols(b, in); return nil })
	add("protocols/bfd", "BFD", func(b *strings.Builder) error { writeBFDProtocol(b, peers); return nil })
	add("protocols/bmp", "BMP monitoring stations", func(b *strings.Builder) error { writeBMP(b, bmpStations); return nil })
	add("rpki/servers", "RPKI RTR servers", func(b *strings.Builder) error { writeRPKIProtocols(b, rtr); return nil })
	add("sets/originators", "Originated prefixes", func(b *strings.Builder) error { writeOriginators(b, sets); return nil })
	add("static", "Static routes", func(b *strings.Builder) error { writeStaticRoutes(b, statics); return nil })
	blackhole := blackholeForms(peers)
	for _, pol := range policies {
		add("policies/"+pol.Name, "Policy "+pol.Name, func(b *strings.Builder) error {
			if err := writePolicy(b, in, pol, setsByID, asSetsByID, blackhole[pol.Name]); err != nil {
				return fmt.Errorf("policy %q: %w", pol.Name, err)
			}
			return nil
		})
	}
	// A template block must precede the protocols that say "from" it, and only
	// templates some peer actually uses are written: a template nobody links to
	// yet changes nothing on the router, so it should change nothing in the
	// file either.
	templates := usedTemplates(in.Templates, peers)
	for _, t := range templates {
		add("templates/"+t.Name, "Peer template "+t.Name, func(b *strings.Builder) error { writeTemplate(b, in, t); return nil })
	}
	templatesByName := make(map[string]store.PeerTemplate, len(templates))
	for _, t := range templates {
		templatesByName[t.Name] = t
	}
	for _, p := range peers {
		add("peers/"+p.Name, "Peer "+p.Name, func(b *strings.Builder) error {
			_, inherits := templatesByName[p.TemplateName]
			writePeer(b, in, p, inherits)
			return nil
		})
	}
	add("raw", "Raw configuration", func(b *strings.Builder) error { writeRawConfig(b, in); return nil })

	if ferr != nil {
		return nil, ferr
	}
	if err := checkSymbols(secs); err != nil {
		return nil, err
	}
	return secs, nil
}

func validate(in Input) error {
	id, err := netip.ParseAddr(strings.TrimSpace(in.RouterID))
	if err != nil || !id.Is4() {
		return fmt.Errorf("render: router id must be an IPv4 address, got %q", in.RouterID)
	}
	if in.LocalASN < 1 || in.LocalASN > 4294967295 {
		return fmt.Errorf("render: local ASN %d out of range", in.LocalASN)
	}
	return nil
}
