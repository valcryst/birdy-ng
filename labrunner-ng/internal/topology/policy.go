package topology

import (
	"fmt"
	"maps"
	"net/netip"
	"slices"
	"strings"

	"github.com/valcryst/birdy-ng/labrunner-ng/internal/feed"
)

// policy is how a router treats one kind of eBGP neighbor.
type policy struct {
	// name is part of filters (import_NAME_v4), templates (tpl_NAME_v4) and
	// tables (tab_NAME4). Protocols are upper case, so they never collide.
	name string
	// localRole is the RFC 9234 role of this side.
	localRole string
	pref      int
	// mark is the third field of the community that records the origin.
	mark int
	// everything is announced, otherwise only own and customer routes.
	everything bool
}

var policies = map[string]policy{
	roleCustomer: {name: "customer", localRole: roleProvider, pref: 300, mark: 1, everything: true},
	rolePeer:     {name: "peer", localRole: rolePeer, pref: 200, mark: 2},
	roleProvider: {name: "transit", localRole: roleCustomer, pref: 100, mark: 3},
	roleServer:   {name: "ix", localRole: roleClient, pref: 150, mark: 4},
	roleClient:   {name: "client", localRole: roleServer, everything: true},
}

type bogon struct {
	prefix netip.Prefix
	what   string
}

func bogons(fam int) []bogon {
	if fam == 6 {
		return []bogon{
			{netip.MustParsePrefix("::/8"), "unspecified, loopback, mapped"},
			{netip.MustParsePrefix("100::/64"), "RFC 6666 discard"},
			{netip.MustParsePrefix("2001:2::/48"), "RFC 5180 benchmarking"},
			{netip.MustParsePrefix("2001:db8::/32"), "RFC 3849 documentation"},
			{netip.MustParsePrefix("3fff::/20"), "RFC 9637 documentation"},
			{netip.MustParsePrefix("fc00::/7"), "RFC 4193 unique local"},
			{netip.MustParsePrefix("fe80::/10"), "RFC 4291 link local"},
			{netip.MustParsePrefix("ff00::/8"), "RFC 4291 multicast"},
		}
	}
	return []bogon{
		{netip.MustParsePrefix("0.0.0.0/8"), "RFC 1122 this network"},
		{netip.MustParsePrefix("10.0.0.0/8"), "RFC 1918 private"},
		{netip.MustParsePrefix("100.64.0.0/10"), "RFC 6598 shared"},
		{netip.MustParsePrefix("127.0.0.0/8"), "RFC 1122 loopback"},
		{netip.MustParsePrefix("169.254.0.0/16"), "RFC 3927 link local"},
		{netip.MustParsePrefix("172.16.0.0/12"), "RFC 1918 private"},
		{netip.MustParsePrefix("192.0.2.0/24"), "RFC 5737 documentation"},
		{netip.MustParsePrefix("192.168.0.0/16"), "RFC 1918 private"},
		{netip.MustParsePrefix("198.18.0.0/15"), "RFC 2544 benchmarking"},
		{netip.MustParsePrefix("198.51.100.0/24"), "RFC 5737 documentation"},
		{netip.MustParsePrefix("203.0.113.0/24"), "RFC 5737 documentation"},
		{netip.MustParsePrefix("224.0.0.0/3"), "multicast and reserved"},
	}
}

var bogonASNs = []struct {
	first, last uint32
	what        string
}{
	{0, 0, "RFC 7607"},
	{23456, 23456, "RFC 6793 AS_TRANS"},
	{64496, 64511, "RFC 5398 documentation"},
	{64512, 65534, "RFC 6996 private"},
	{65535, 65535, "RFC 7300"},
	{65536, 65551, "RFC 5398 documentation"},
	{65552, 131071, "reserved"},
	{4200000000, 4294967294, "RFC 6996 private"},
	{4294967295, 4294967295, "RFC 7300"},
}

// tier1ASNs only lead to a community. Rejecting such paths from peers would
// hide most of the real routes in the mesh lab.
var tier1ASNs = []uint32{174, 701, 1299, 2914, 3257, 3320, 3356, 5511, 6453, 6461, 6762, 6830, 7018}

func (t *Topology) usesPrefix(p netip.Prefix) bool {
	// Not Overlaps: a default route would then empty the whole list.
	inside := func(s string) bool {
		used := netip.MustParsePrefix(s)
		return p.Contains(used.Addr()) && used.Bits() >= p.Bits()
	}
	return slices.ContainsFunc(t.Routers, func(r Router) bool {
		return slices.ContainsFunc(r.Announce, inside) || slices.ContainsFunc(r.Routes, func(route Route) bool { return inside(route.Prefix) })
	})
}

func (t *Topology) usesASN(first, last uint32) bool {
	in := func(asn uint32) bool { return asn >= first && asn <= last }
	return slices.ContainsFunc(t.Routers, func(r Router) bool {
		return in(r.ASN) || slices.ContainsFunc(r.Routes, func(route Route) bool { return slices.ContainsFunc(route.ASPath, in) })
	})
}

// roles returns the kinds of eBGP neighbors of a router.
func (t *Topology) roles(name string) []string {
	set := map[string]bool{}
	for _, l := range t.Links {
		for _, s := range t.sessions(l) {
			if s.local == name && s.role != roleIBGP {
				set[s.role] = true
			}
		}
	}
	return slices.Sorted(maps.Keys(set))
}

func (t *Topology) hasIBGP(name string) bool {
	return slices.ContainsFunc(t.Links, func(l Link) bool {
		return l.Type == LinkIBGP && slices.Contains(l.Members, name)
	})
}

// marks tells whether the router records where its routes come from. A route
// server stays transparent.
func (t *Topology) marks(r *Router) bool { return !t.isRouteServer(r.Name) }

// restricts tells whether some neighbors only get own and customer routes.
func (t *Topology) restricts(r *Router) bool {
	return slices.ContainsFunc(t.roles(r.Name), func(role string) bool { return !policies[role].everything })
}

// shortASN tells whether the ASN fits into standard communities.
func shortASN(r *Router) bool { return r.ASN <= 65535 }

func (w *writer) set(name string, items []string, notes []string) {
	w.p("define %s = [", name)
	for i, item := range items {
		comma := ","
		if i == len(items)-1 {
			comma = ""
		}
		w.p("  %-28s # %s", item+comma, notes[i])
	}
	w.p("];\n")
}

func (t *Topology) defines(r *Router) string {
	w := &writer{}
	w.WriteString(header)
	w.p("define OWNAS = %d;\n", r.ASN)
	if r.Feed != 0 {
		m := feed.ASSetMark
		w.p("# Recorded routes with an AS set, neighbors would reject them (RFC 9774).")
		w.p("define LC_AS_SET = (%d, %d, %d);\n", m[0], m[1], m[2])
	}
	for _, fam := range []int{4, 6} {
		if own := t.ownPrefixes(r.ASN, fam); len(own) > 0 {
			w.p("define OWN_NETS%d = [ %s ];", fam, strings.Join(own, ", "))
		}
	}
	w.p("\n# Reserved addresses and ASNs that this lab uses itself are not listed.")
	for _, fam := range []int{4, 6} {
		var items, notes []string
		for _, b := range bogons(fam) {
			if !t.usesPrefix(b.prefix) {
				items, notes = append(items, b.prefix.String()+"+"), append(notes, b.what)
			}
		}
		w.set(fmt.Sprintf("BOGON_NETS%d", fam), items, notes)
	}
	var items, notes []string
	for _, b := range bogonASNs {
		if t.usesASN(b.first, b.last) {
			continue
		}
		item := fmt.Sprint(b.first)
		if b.first != b.last {
			item += ".." + fmt.Sprint(b.last)
		}
		items, notes = append(items, item), append(notes, b.what)
	}
	w.set("BOGON_ASNS", items, notes)

	if !t.marks(r) {
		return w.String()
	}
	if shortASN(r) {
		var list []string
		for _, asn := range tier1ASNs {
			list = append(list, fmt.Sprint(asn))
		}
		w.p("define TIER1_ASNS = [ %s ];\n", strings.Join(list, ", "))
	}
	w.p("# Large communities are internal, neighbors never see them.")
	w.p("# Where a route was learned:")
	w.p("define LC_FROM_CUSTOMER = (OWNAS, 1, 1);\ndefine LC_FROM_PEER     = (OWNAS, 1, 2);")
	w.p("define LC_FROM_TRANSIT  = (OWNAS, 1, 3);\ndefine LC_FROM_IX       = (OWNAS, 1, 4);")
	w.p("# What to do with it, set by customers or on own routes:")
	w.p("define LC_NOT_TO_PEER    = (OWNAS, 2, 2);\ndefine LC_NOT_TO_TRANSIT = (OWNAS, 2, 3);\ndefine LC_NOT_TO_IX      = (OWNAS, 2, 4);")
	w.p("define LC_PREPEND_1X     = (OWNAS, 3, 1);\ndefine LC_PREPEND_2X     = (OWNAS, 3, 2);\ndefine LC_PREPEND_3X     = (OWNAS, 3, 3);")
	w.p("define LC_ORIGIN_MARKS = [ (OWNAS, 1, *) ];\ndefine LC_OWN          = [ (OWNAS, *, *) ];\n")
	if shortASN(r) {
		w.p("# Standard communities inform the neighbors.")
		w.p("define C_FROM_CUSTOMER = (OWNAS, 1001);\ndefine C_FROM_PEER     = (OWNAS, 1002);")
		w.p("define C_FROM_TRANSIT  = (OWNAS, 1003);\ndefine C_FROM_IX       = (OWNAS, 1004);")
		w.p("define C_VIA_TIER1     = (OWNAS, 1100);\ndefine C_OWN           = [ (OWNAS, *) ];")
	}
	w.p("define C_GRACEFUL_SHUTDOWN = (65535, 0); # RFC 8326")
	return w.String()
}

func (t *Topology) functions(r *Router) string {
	w := &writer{}
	w.WriteString(header)
	// Labs without eBGP have nothing to filter.
	if len(t.roles(r.Name)) == 0 {
		return w.String()
	}
	for _, fam := range []int{4, 6} {
		maxLen := map[int]int{4: 24, 6: 48}[fam]
		w.p("function is_unwanted_v%d() -> bool {", fam)
		w.p("  if net.len > %d || net ~ BOGON_NETS%d then return true;", maxLen, fam)
		w.p("  if bgp_path ~ BOGON_ASNS then return true;")
		if len(t.ownPrefixes(r.ASN, fam)) > 0 {
			w.p("  if net ~ OWN_NETS%d then return true;", fam)
		}
		w.p("  return false;\n}\n")
		if r.ROV {
			w.p("# Marks the validation state as in RFC 8097.")
			w.p("function is_rpki_invalid_v%d() -> bool {\n  case roa_check(r%d, net, bgp_path.last) {", fam, fam)
			w.p("    ROA_VALID: bgp_ext_community.add((unknown 0x4300, 0, 0));")
			w.p("    ROA_INVALID: return true;")
			w.p("    else: bgp_ext_community.add((unknown 0x4300, 0, 1));\n  }\n  return false;\n}\n")
		}
	}
	w.p("# BIRD only sends a MED to another AS if the export filter sets it.")
	own := "source = RTS_STATIC"
	if r.Feed != 0 {
		own = "(source = RTS_STATIC || proto = \"FEED\")"
	}
	w.p("function keep_static_med() {\n  if %s && defined(bgp_med) then bgp_med = bgp_med;\n}\n", own)
	if !t.marks(r) {
		return w.String()
	}
	args, info := "lc origin; int pref", ""
	if shortASN(r) {
		args, info = "lc origin; pair hint; int pref", "\n  bgp_community.delete(C_OWN);\n  bgp_community.add(hint);\n  if bgp_path ~ TIER1_ASNS then bgp_community.add(C_VIA_TIER1);"
	}
	w.p("function learned_from(%s) {\n  bgp_large_community.add(origin);%s", args, info)
	w.p("  bgp_local_pref = pref;\n  if C_GRACEFUL_SHUTDOWN ~ bgp_community then bgp_local_pref = 0;\n}\n")
	if t.restricts(r) {
		w.p("# Routes from iBGP without an AS path are those of the other own routers.")
		w.p("function is_own_or_customer() -> bool {\n  if source = RTS_STATIC || LC_FROM_CUSTOMER ~ bgp_large_community then return true;")
		w.p("  return source = RTS_BGP && bgp_path.len = 0;\n}\n")
		w.p("function prepend_on_request() {")
		for n := 1; n <= 3; n++ {
			w.p("  if LC_PREPEND_%dX ~ bgp_large_community then {%s }", n, strings.Repeat(" bgp_path.prepend(OWNAS);", n))
		}
		w.p("}")
	}
	return w.String()
}

func (t *Topology) filters(r *Router) string {
	w := &writer{}
	w.WriteString(header)
	for _, role := range t.roles(r.Name) {
		p := policies[role]
		for _, fam := range []int{4, 6} {
			w.p("filter import_%s_v%d {", p.name, fam)
			// Only transit providers may send a default route.
			if role != roleProvider {
				w.p("  if net = %s then reject;", map[int]string{4: "0.0.0.0/0", 6: "::/0"}[fam])
			}
			w.p("  if is_unwanted_v%d() then reject;", fam)
			if r.ROV {
				if r.KeepInvalidV4 && fam == 4 {
					w.p("  if is_rpki_invalid_v4() then bgp_ext_community.add((unknown 0x4300, 0, 2)); # only marked, not rejected")
				} else {
					w.p("  if is_rpki_invalid_v%d() then reject;", fam)
				}
			}
			if role != roleClient {
				// Otherwise a neighbor could choose how its routes are passed on.
				own := "LC_OWN"
				if role == roleCustomer {
					own = "LC_ORIGIN_MARKS"
				}
				w.p("  bgp_large_community.delete(%s);", own)
				mark := strings.ToUpper(p.name)
				if shortASN(r) {
					w.p("  learned_from(LC_FROM_%s, C_FROM_%s, %d);", mark, mark, p.pref)
				} else {
					w.p("  learned_from(LC_FROM_%s, %d);", mark, p.pref)
				}
			}
			w.p("  accept;\n}\n")
		}
		w.p("filter export_to_%s {", p.name)
		if r.Feed != 0 {
			w.p("  if LC_AS_SET ~ bgp_large_community then reject;")
		}
		if p.everything {
			w.p("  if source !~ [ RTS_BGP, RTS_STATIC ] then reject;")
		} else {
			w.p("  if !is_own_or_customer() then reject;")
			w.p("  if LC_NOT_TO_%s ~ bgp_large_community then reject;", strings.ToUpper(p.name))
			w.p("  prepend_on_request();")
		}
		w.p("  keep_static_med();")
		if role != roleClient {
			w.p("  bgp_large_community.delete(LC_OWN);")
		}
		w.p("  accept;\n}\n")
	}
	return w.String()
}

func table(p policy, fam int) string { return fmt.Sprintf("tab_%s%d", p.name, fam) }

// pipes connects a table per kind of neighbor with the main tables.
func (t *Topology) pipes(r *Router) string {
	w := &writer{}
	w.WriteString(header)
	for _, role := range t.roles(r.Name) {
		p := policies[role]
		for _, fam := range []int{4, 6} {
			export := "is_own_or_customer()"
			if p.everything {
				export = "source ~ [ RTS_BGP, RTS_STATIC ]"
			}
			w.p("ipv%d table %s;", fam, table(p, fam))
			w.p("protocol pipe pipe_%s%d {", p.name, fam)
			w.p("  description \"%s routes, IPv%d\";", p.name, fam)
			w.p("  table master%d;\n  peer table %s;", fam, table(p, fam))
			w.p("  import all;\n  export where %s;\n}\n", export)
		}
	}
	return w.String()
}

// variants tells which kinds of sessions the router has with neighbors of a role.
func (t *Topology) variants(name, role string) (single, multi bool) {
	for _, l := range t.Links {
		for _, s := range t.sessions(l) {
			if s.local == name && s.role == role {
				single, multi = single || !l.Multiprotocol, multi || l.Multiprotocol
			}
		}
	}
	return single, multi
}

func (t *Topology) templates(r *Router) string {
	w := &writer{}
	w.WriteString(header)
	base := "  local as OWNAS;\n"
	if r.Feed != 0 {
		// The recorded routes keep communities like no-export. They were meant for
		// the neighbor, not for this router.
		base += "  interpret communities off;\n"
	}
	w.p("template bgp tpl_base {\n%s}\n", base)
	perFamily := func(role, name, parent string, channel func(fam int) string) {
		single, multi := t.variants(r.Name, role)
		if single {
			for _, fam := range []int{4, 6} {
				w.p("template bgp tpl_%s_v%d from %s {\n%s}\n", name, fam, parent, channel(fam))
			}
		}
		if multi {
			w.p("template bgp tpl_%s_mp from %s {\n%s%s}\n", name, parent, channel(4), channel(6))
		}
	}
	if t.hasIBGP(r.Name) {
		perFamily(roleIBGP, "ibgp", "tpl_base", func(fam int) string {
			return fmt.Sprintf("  ipv%d {\n    import table on;\n    import all;\n    export where source ~ [ RTS_BGP, RTS_STATIC ];\n    next hop self;\n  };\n", fam)
		})
	}
	for _, role := range t.roles(r.Name) {
		p := policies[role]
		w.p("template bgp tpl_%s from tpl_base {\n  local role %s;", p.name, p.localRole)
		if role == roleClient {
			w.p("  rs client;")
		}
		w.p("}\n")
		perFamily(role, p.name, "tpl_"+p.name, func(fam int) string {
			own := ""
			if r.Pipes {
				own = fmt.Sprintf("    table %s;\n", table(p, fam))
			}
			if role == roleClient && r.Feed != 0 {
				// A route server would pass on the recorded next hop, which does not
				// exist here.
				own += "    next hop self;\n"
			}
			return fmt.Sprintf("  ipv%d {\n%s    import table on;\n    import filter import_%s_v%d;\n    export filter export_to_%s;\n  };\n", fam, own, p.name, fam, p.name)
		})
	}
	return w.String()
}

func (t *Topology) bgp(r *Router) string {
	w := &writer{}
	w.WriteString(header)
	protocol := t.protocols()
	for i, l := range t.Links {
		for _, s := range t.sessions(l) {
			if s.local != r.Name {
				continue
			}
			kind := "ibgp"
			if s.role != roleIBGP {
				kind = policies[s.role].name
			}
			session := func(variant string, addr func(network, host int) string) {
				w.p("protocol bgp %s_%s from tpl_%s_%s {", protocol(s, l), strings.ToUpper(variant), kind, variant)
				w.p("  description \"%s %s via %s\";", kind, s.remote, l.Name)
				w.p("  local %s;", addr(i+1, t.hostOf(r.Name)))
				w.p("  neighbor %s as %d;\n}\n", addr(i+1, t.hostOf(s.remote)), t.router(s.remote).ASN)
			}
			if l.Multiprotocol {
				session("mp", t.addr4)
			} else {
				session("v4", t.addr4)
				session("v6", t.addr6)
			}
		}
	}
	if t.collected(r) {
		w.WriteString(t.collector(r))
	}
	return w.String()
}
