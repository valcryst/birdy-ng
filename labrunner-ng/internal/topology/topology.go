// Package topology describes a BGP lab and generates its BIRD 3.3.x
// configuration and Compose file.
package topology

import (
	"errors"
	"fmt"
	"net/netip"
	"regexp"
	"slices"
	"strings"

	"go.yaml.in/yaml/v4"
)

const (
	LinkIBGP    = "ibgp"
	LinkTransit = "transit"
	LinkPeer    = "peer"
	LinkIX      = "ix"
)

// Addresses and ports follow from the position of a router or link. Appending
// keeps existing ones stable, removing or reordering does not.
type Topology struct {
	// Subnet is split into one /24 per link, Subnet6 into one /64 per link.
	Subnet  string   `yaml:"subnet" json:"subnet"`
	Subnet6 string   `yaml:"subnet6" json:"subnet6"`
	UIPort  int      `yaml:"ui_port" json:"ui_port"`
	Routers []Router `yaml:"routers" json:"routers"`
	Links   []Link   `yaml:"links" json:"links"`
}

type Router struct {
	Name     string   `yaml:"name" json:"name"`
	ASN      uint32   `yaml:"asn" json:"asn"`
	Announce []string `yaml:"announce,omitempty,flow" json:"announce,omitempty"`
	// Routes simulate networks behind this router.
	Routes []Route `yaml:"routes,omitempty" json:"routes,omitempty"`
	// ROV rejects RPKI-invalid routes from eBGP neighbors.
	ROV bool `yaml:"rov,omitempty" json:"rov,omitempty"`
	// KeepInvalidV4 only marks invalid IPv4 routes (RFC 8097), as networks do
	// that are still introducing ROV. It needs ROV.
	KeepInvalidV4 bool `yaml:"keep_invalid_v4,omitempty" json:"keep_invalid_v4,omitempty"`
	// Pipes gives each kind of eBGP neighbor its own tables and connects them
	// with pipes, instead of putting everything into the main tables.
	Pipes bool `yaml:"pipes,omitempty" json:"pipes,omitempty"`
	// Writable lets Birdy-ng change the BIRD configuration of this router.
	Writable bool `yaml:"writable,omitempty" json:"writable,omitempty"`
	// Feed is the ASN of a real network whose recorded routes the router
	// announces, usually a full table.
	Feed uint32 `yaml:"feed,omitempty" json:"feed,omitempty"`
	// Extra counts the routes in custom.d, which the topology does not list.
	Extra int `yaml:"-" json:"extra,omitempty"`
}

type Route struct {
	Prefix string   `yaml:"prefix" json:"prefix"`
	ASPath []uint32 `yaml:"as_path,flow" json:"as_path"`
}

type Link struct {
	Name    string   `yaml:"name" json:"name"`
	Type    string   `yaml:"type" json:"type"`
	Members []string `yaml:"members,flow" json:"members"`
	// Providers sell transit to the members (type transit).
	Providers []string `yaml:"providers,omitempty,flow" json:"providers,omitempty"`
	// RouteServers serve the members (type ix). Without one, members peer directly.
	RouteServers []string `yaml:"route_servers,omitempty,flow" json:"route_servers,omitempty"`
	// Multiprotocol carries IPv4 and IPv6 in one session (RFC 4760) instead of
	// one session per family.
	Multiprotocol bool `yaml:"multiprotocol,omitempty" json:"multiprotocol,omitempty"`
}

const (
	maxRouters = 99
	maxLinks   = 250
)

var (
	namePattern   = regexp.MustCompile(`^[a-z][a-z0-9-]{0,30}$`)
	reservedNames = []string{"central", "birdy-ui", "routinator", "mgmt", "collector"}
)

func Parse(data []byte) (*Topology, error) {
	var t Topology
	if err := yaml.Load(data, &t, yaml.WithKnownFields()); err != nil {
		return nil, err
	}
	return &t, t.Validate()
}

func (t *Topology) Marshal() ([]byte, error) { return yaml.Dump(t, yaml.WithIndent(2)) }

// Starter is a small multihomed network: transit, private peer and exchange.
// slot separates the address and port ranges of different labs.
func Starter(slot int) *Topology {
	return &Topology{
		Subnet:  fmt.Sprintf("10.%d.0.0/16", firstSubnet+slot),
		Subnet6: fmt.Sprintf("2001:db8:%d::/48", firstSubnet+slot),
		UIPort:  firstPort + slot*portStep,
		Routers: []Router{
			{Name: "r1", ASN: 64500, Announce: []string{"198.51.100.0/24", "3fff:100::/48"}, ROV: true, Writable: true},
			{Name: "r2", ASN: 64500, ROV: true},
			{Name: "transit1", ASN: 64501, Routes: []Route{
				{Prefix: "203.0.113.0/24", ASPath: []uint32{64508, 64496}},
				{Prefix: "3fff:501::/48", ASPath: []uint32{64508, 64496}},
			}},
			// 192.0.2.0/24 is RPKI-invalid in the testbed and shows ROV at work.
			{Name: "peer1", ASN: 64502, Announce: []string{"198.18.2.0/24", "3fff:502::/48", "192.0.2.0/24"}},
			{Name: "rs1", ASN: 64503},
		},
		Links: []Link{
			{Name: "core", Type: LinkIBGP, Members: []string{"r1", "r2"}},
			{Name: "transit", Type: LinkTransit, Members: []string{"r1"}, Providers: []string{"transit1"}},
			{Name: "ix", Type: LinkIX, Members: []string{"r2", "peer1"}, RouteServers: []string{"rs1"}},
		},
	}
}

const (
	firstSubnet = 210
	firstPort   = 20000
	portStep    = 100
	// Slots is how many labs can get their own default address range.
	Slots = 45
)

func (t *Topology) router(name string) *Router {
	for i := range t.Routers {
		if t.Routers[i].Name == name {
			return &t.Routers[i]
		}
	}
	return nil
}

func (l Link) all() []string { return slices.Concat(l.Members, l.Providers, l.RouteServers) }

func (t *Topology) Validate() error {
	var errs []error
	add := func(format string, args ...any) { errs = append(errs, fmt.Errorf(format, args...)) }

	if p, err := netip.ParsePrefix(t.Subnet); err != nil || !p.Addr().Is4() || p.Bits() != 16 || p != p.Masked() {
		add("subnet: %q is not an IPv4 /16 network", t.Subnet)
	}
	if p, err := netip.ParsePrefix(t.Subnet6); err != nil || !p.Addr().Is6() || p.Bits() != 48 || p != p.Masked() {
		add("subnet6: %q is not an IPv6 /48 network", t.Subnet6)
	}
	if t.UIPort < 1024 || t.UIPort+maxRouters > 65535 {
		add("ui_port: %d is out of range", t.UIPort)
	}
	if len(t.Routers) == 0 || len(t.Routers) > maxRouters {
		add("routers: 1 to %d are supported", maxRouters)
	}
	if len(t.Links) > maxLinks {
		add("links: at most %d are supported", maxLinks)
	}

	seen := map[string]bool{}
	for i, r := range t.Routers {
		where := fmt.Sprintf("routers.%s", r.Name)
		switch {
		case !namePattern.MatchString(r.Name):
			add("routers[%d]: invalid name %q: use lowercase letters, digits and '-', starting with a letter", i, r.Name)
		case slices.Contains(reservedNames, r.Name):
			add("%s: this name is reserved", where)
		case seen[r.Name]:
			add("%s: duplicate name", where)
		}
		seen[r.Name] = true
		if err := validASN(r.ASN); err != nil {
			add("%s: %w", where, err)
		}
		if r.Feed != 0 && validASN(r.Feed) != nil {
			add("%s: feed: %w", where, validASN(r.Feed))
		}
		if r.KeepInvalidV4 && !r.ROV {
			add("%s: keep_invalid_v4 needs rov", where)
		}
		prefixes := map[netip.Prefix]bool{}
		check := func(s string) {
			p, err := netip.ParsePrefix(s)
			switch {
			case err != nil:
				add("%s: invalid prefix %q", where, s)
			case p != p.Masked():
				add("%s: %s has host bits set, did you mean %s?", where, s, p.Masked())
			case prefixes[p]:
				add("%s: %s is listed twice", where, s)
			}
			prefixes[p] = true
		}
		for _, p := range r.Announce {
			check(p)
		}
		for _, route := range r.Routes {
			check(route.Prefix)
			if len(route.ASPath) == 0 {
				add("%s: route %s needs an as_path, use announce for own prefixes", where, route.Prefix)
			}
			for _, asn := range route.ASPath {
				if err := validASN(asn); err != nil {
					add("%s: route %s: %w", where, route.Prefix, err)
				}
			}
		}
	}

	for _, r := range t.Routers {
		if r.Pipes && t.isRouteServer(r.Name) {
			add("routers.%s: a route server cannot use pipes", r.Name)
		}
	}

	clear(seen)
	for i, l := range t.Links {
		where := fmt.Sprintf("links.%s", l.Name)
		switch {
		case !namePattern.MatchString(l.Name):
			add("links[%d]: invalid name %q", i, l.Name)
		case slices.Contains(reservedNames, l.Name):
			add("%s: this name is reserved", where)
		case seen[l.Name]:
			add("%s: duplicate name", where)
		}
		seen[l.Name] = true
		if err := t.validateLink(l); err != nil {
			add("%s: %w", where, err)
		}
	}
	return errors.Join(errs...)
}

func validASN(asn uint32) error {
	// AS_TRANS only exists as a placeholder for 4-byte ASNs.
	if asn == 0 || asn == 23456 || asn == 65535 || asn == 4294967295 {
		return fmt.Errorf("AS%d is not usable", asn)
	}
	return nil
}

func (t *Topology) validateLink(l Link) error {
	all := l.all()
	for i, name := range all {
		if t.router(name) == nil {
			return fmt.Errorf("unknown router %q", name)
		}
		if slices.Contains(all[:i], name) {
			return fmt.Errorf("router %q is listed twice", name)
		}
	}
	if len(all) < 2 || len(l.Members) == 0 {
		return errors.New("at least two routers are needed")
	}
	if len(l.Providers) > 0 && l.Type != LinkTransit {
		return errors.New("providers belong to type transit")
	}
	if len(l.RouteServers) > 0 && l.Type != LinkIX {
		return errors.New("route_servers belong to type ix")
	}
	switch l.Type {
	case LinkIBGP:
		for _, name := range l.Members {
			if t.router(name).ASN != t.router(l.Members[0]).ASN {
				return errors.New("ibgp needs the same ASN on all members")
			}
		}
		return nil
	case LinkTransit:
		if len(l.Providers) == 0 {
			return errors.New("transit needs providers")
		}
	case LinkPeer, LinkIX:
	default:
		return fmt.Errorf("unknown type %q: use ibgp, transit, peer or ix", l.Type)
	}
	if len(t.sessions(l)) == 0 {
		return errors.New("no session possible, the routers share the same ASN")
	}
	for _, upstream := range slices.Concat(l.Providers, l.RouteServers) {
		for _, m := range l.Members {
			if t.router(upstream).ASN == t.router(m).ASN {
				return fmt.Errorf("%s and %s share AS%d", upstream, m, t.router(m).ASN)
			}
		}
	}
	return nil
}

// The RPKI testbed holds ROAs for these documentation prefixes. Everything
// inside is invalid unless origin and length match.
var testbedROAs = []struct {
	prefix netip.Prefix
	origin uint32
}{
	{netip.MustParsePrefix("192.0.2.0/24"), 65534},
	{netip.MustParsePrefix("2001:db8::/32"), 222},
}

func (t *Topology) invalidInTestbed() []string {
	var out []string
	for _, r := range t.Routers {
		check := func(s string, origin uint32) {
			p := netip.MustParsePrefix(s)
			for _, roa := range testbedROAs {
				if t.rejectsInvalid(p) && roa.prefix.Contains(p.Addr()) && p.Bits() >= roa.prefix.Bits() && (p != roa.prefix || origin != roa.origin) {
					out = append(out, fmt.Sprintf("%s from %s is RPKI-invalid in the testbed, routers with rov reject it", s, r.Name))
				}
			}
		}
		for _, p := range r.Announce {
			check(p, r.ASN)
		}
		for _, route := range r.Routes {
			check(route.Prefix, route.ASPath[len(route.ASPath)-1])
		}
	}
	return out
}

func (t *Topology) rejectsInvalid(p netip.Prefix) bool {
	return slices.ContainsFunc(t.Routers, func(r Router) bool {
		return r.ROV && !(r.KeepInvalidV4 && p.Addr().Is4())
	})
}

// Prefixes is how many routes the router brings into the lab.
func (r Router) Prefixes() int { return len(r.Announce) + len(r.Routes) + r.Extra }

// Feeds returns the routers that replay recorded routes, with the ASN to take
// them from.
func (t *Topology) Feeds() map[string]uint32 {
	out := map[string]uint32{}
	for _, r := range t.Routers {
		if r.Feed != 0 {
			out[r.Name] = r.Feed
		}
	}
	return out
}

// Warnings points out valid topologies that probably do not do what is wanted.
func (t *Topology) Warnings() []string {
	var out []string
	linked := map[string]bool{}
	mesh := map[[2]string]bool{}
	for _, l := range t.Links {
		for _, a := range l.all() {
			linked[a] = true
			for _, b := range l.all() {
				if l.Type == LinkIBGP {
					mesh[[2]string{a, b}] = true
				}
			}
		}
	}
	for i, a := range t.Routers {
		if !linked[a.Name] {
			out = append(out, a.Name+" is not connected to any link")
		}
		for _, b := range t.Routers[i+1:] {
			if a.ASN == b.ASN && !mesh[[2]string{a.Name, b.Name}] {
				out = append(out, fmt.Sprintf("%s and %s share AS%d but have no ibgp link, they will not exchange routes", a.Name, b.Name, a.ASN))
			}
		}
	}
	if t.usesRPKI() {
		out = append(out, t.invalidInTestbed()...)
	}
	return out
}

// Roles name the neighbor from the view of the local router.
const (
	roleIBGP     = "ibgp"
	roleProvider = "provider"
	roleCustomer = "customer"
	rolePeer     = "peer"
	roleServer   = "rs_server"
	roleClient   = "rs_client"
)

type session struct {
	local, remote string
	role          string // of the remote side
}

// sessions lists both directions of every BGP session on a link.
func (t *Topology) sessions(l Link) []session {
	var out []session
	pair := func(a, b, roleOfA, roleOfB string) {
		out = append(out, session{a, b, roleOfB}, session{b, a, roleOfA})
	}
	if len(l.Providers)+len(l.RouteServers) == 0 {
		role := rolePeer
		if l.Type == LinkIBGP {
			role = roleIBGP
		}
		for i, a := range l.Members {
			for _, b := range l.Members[i+1:] {
				if (t.router(a).ASN == t.router(b).ASN) == (role == roleIBGP) {
					pair(a, b, role, role)
				}
			}
		}
		return out
	}
	for _, m := range l.Members {
		for _, p := range l.Providers {
			pair(m, p, roleCustomer, roleProvider)
		}
		for _, rs := range l.RouteServers {
			pair(m, rs, roleClient, roleServer)
		}
	}
	return out
}

// protocols returns how sessions are named in BIRD, without the address family.
func (t *Topology) protocols() func(s session, l Link) string {
	links := map[[2]string]int{}
	for _, l := range t.Links {
		for _, s := range t.sessions(l) {
			links[[2]string{s.local, s.remote}]++
		}
	}
	return func(s session, l Link) string {
		if links[[2]string{s.local, s.remote}] > 1 {
			return protoName(s.remote) + "_" + protoName(l.Name)
		}
		return protoName(s.remote)
	}
}

// Established is the BGP state of a session that exchanges routes.
const Established = "Established"

// Session is one pair of neighbors with its BGP state per address family. A
// state is empty if it is unknown.
type Session struct {
	Link string `json:"link"`
	A    string `json:"a"`
	B    string `json:"b"`
	V4   string `json:"v4"`
	V6   string `json:"v6"`
}

// Down tells whether a family is known not to work.
func (s Session) Down() bool {
	return s.V4 != "" && s.V4 != Established || s.V6 != "" && s.V6 != Established
}

func (s Session) Up() bool { return s.V4 == Established || s.V6 == Established }

// Sessions takes the states of the BGP protocols by router. Without those of
// both routers nothing is said about a session: one that is stopped is not a
// problem of BGP.
func (t *Topology) Sessions(states map[string]map[string]string) []Session {
	var out []Session
	protocol := t.protocols()
	for _, l := range t.Links {
		// Both directions follow each other.
		for pair := range slices.Chunk(t.sessions(l), 2) {
			a, b := pair[0], pair[1]
			state := func(family string) string {
				if states[a.local] == nil || states[b.local] == nil {
					return ""
				}
				x, y := states[a.local][protocol(a, l)+family], states[b.local][protocol(b, l)+family]
				// The routers are not asked at the same moment, and a protocol may have
				// been renamed on one of them.
				if x == "" || y == Established {
					return y
				}
				return x
			}
			v4, v6 := state("_V4"), state("_V6")
			if l.Multiprotocol {
				v4 = state("_MP")
				v6 = v4
			}
			out = append(out, Session{l.Name, a.local, b.local, v4, v6})
		}
	}
	return out
}

// Neighbor is one BGP session as seen from a router.
type Neighbor struct {
	Link   string `json:"link"`
	Router string `json:"router"`
	ASN    uint32 `json:"asn"`
	// Role is what the neighbor is to the router.
	Role string `json:"role"`
}

// Neighbors needs a valid topology.
func (t *Topology) Neighbors(router string) []Neighbor {
	var out []Neighbor
	for _, l := range t.Links {
		for _, s := range t.sessions(l) {
			if s.local == router {
				out = append(out, Neighbor{Link: l.Name, Router: s.remote, ASN: t.router(s.remote).ASN, Role: s.role})
			}
		}
	}
	return out
}

// Port is the host port of a router's web interface.
func (t *Topology) Port(router string) int { return t.UIPort + t.hostOf(router) }

func (t *Topology) Clone() *Topology {
	c := *t
	c.Routers, c.Links = slices.Clone(t.Routers), slices.Clone(t.Links)
	for i := range c.Routers {
		r := &c.Routers[i]
		r.Announce, r.Routes = slices.Clone(r.Announce), slices.Clone(r.Routes)
		for j := range r.Routes {
			r.Routes[j].ASPath = slices.Clone(r.Routes[j].ASPath)
		}
	}
	for i := range c.Links {
		l := &c.Links[i]
		l.Members, l.Providers, l.RouteServers = slices.Clone(l.Members), slices.Clone(l.Providers), slices.Clone(l.RouteServers)
	}
	return &c
}

func (t *Topology) isRouteServer(name string) bool {
	return slices.ContainsFunc(t.Links, func(l Link) bool { return slices.Contains(l.RouteServers, name) })
}

func (t *Topology) usesRPKI() bool {
	return slices.ContainsFunc(t.Routers, func(r Router) bool { return r.ROV })
}

// Host numbers above every possible router index.
const (
	hostRoutinator = 250
	hostUI         = 251
	hostGateway    = 254
)

func (t *Topology) hostOf(name string) int {
	return slices.IndexFunc(t.Routers, func(r Router) bool { return r.Name == name }) + 1
}

// Network 0 is the management network, link i uses network i+1.
func (t *Topology) addr4(network, host int) string {
	a := netip.MustParsePrefix(t.Subnet).Addr().As4()
	a[2], a[3] = byte(network), byte(host)
	return netip.AddrFrom4(a).String()
}

// Host numbers are written so that they read the same as in IPv4: .11 is ::11.
func (t *Topology) addr6(network, host int) string {
	a := netip.MustParsePrefix(t.Subnet6).Addr().As16()
	a[7] = byte(network)
	decimal := host/100<<8 | host/10%10<<4 | host%10
	a[14], a[15] = byte(decimal>>8), byte(decimal)
	return netip.AddrFrom16(a).String()
}

func protoName(s string) string { return strings.ToUpper(strings.ReplaceAll(s, "-", "_")) }
