package birdc

// Raw byte captures from a live BIRD 3.3.4 control socket (Debian package
// bird3=3.3.4-cznic.1~bookworm), taken with a raw unix-socket probe below the
// birdc formatting layer so the exact wire framing (code/dash/space, tabs and
// trailing spaces) is preserved verbatim.
//
// They were taken from a router with device, direct and static protocols, an
// RPKI protocol and a BGP peer originating static routes, so "show route ...
// all" carries real attributes (origin IGP/EGP/Incomplete, med, local_pref,
// standard and large communities, AS path).
//
// Addresses, AS numbers and the hostname were rewritten to the documentation
// ranges of RFC 5398 (AS64496, AS64500, AS65551) and RFC 5737 (192.0.2.0/24,
// 198.51.100.0/24, 203.0.113.0/24). Framing, counts and timestamps are
// untouched.
//
// BIRD 3 spells per-route attributes bare ("bgp_origin: IGP") where BIRD 2
// prints "BGP.origin: IGP"; the fixtures keep each dialect's spelling.

const fixtureBird3ShowStatus = "1000-BIRD 3.3.4\n" +
	"1011-Router ID is 192.0.2.1\n" +
	" Hostname is r1.example.net\n" +
	" Current server time is 2026-12-03 01:03:49.341\n" +
	" Last reboot on 2026-12-03 01:03:39.243\n" +
	" Last reconfiguration on 2026-12-03 01:03:39.243\n" +
	"0013 Daemon is up and running\n"

const fixtureBird3ShowRouteProtocolAll = "1007-Table master4:\n" +
	" 203.0.113.0/24       unicast [to_r2 01:03:43.251] (100) [AS64500e]\n" +
	" \tvia 203.0.113.57 on eth0\n" +
	"1012-\tpreference: 100\n" +
	" \tfrom: 203.0.113.57\n" +
	" \tsource: BGP\n" +
	" \tbgp_origin: EGP\n" +
	" \tbgp_path: 64496 64500\n" +
	" \tbgp_next_hop: 203.0.113.57\n" +
	" \tbgp_local_pref: 100\n" +
	" \tbgp_community: (65535,700)\n" +
	" \tbgp_large_community: (64496, 2, 1)\n" +
	"1008-\tInternal route handling values: 0L 9G 0S id 5\n" +
	"1007-203.0.113.56/30       unicast [to_r2 01:03:43.294] (100) [AS64500i]\n" +
	" \tvia 203.0.113.57 on eth0\n" +
	"1012-\tpreference: 100\n" +
	" \tfrom: 203.0.113.57\n" +
	" \tsource: BGP\n" +
	" \tbgp_origin: IGP\n" +
	" \tbgp_path: 64496 64500\n" +
	" \tbgp_next_hop: 203.0.113.57\n" +
	" \tbgp_local_pref: 100\n" +
	"1008-\tInternal route handling values: 0L 9G 0S id 7\n" +
	"1007-198.51.100.0/24      unicast [to_r2 01:03:43.251] * (100) [AS64500i]\n" +
	" \tvia 203.0.113.57 on eth0\n" +
	"1012-\tpreference: 100\n" +
	" \tfrom: 203.0.113.57\n" +
	" \tsource: BGP\n" +
	" \tbgp_origin: IGP\n" +
	" \tbgp_path: 64496 64500\n" +
	" \tbgp_next_hop: 203.0.113.57\n" +
	" \tbgp_med: 50\n" +
	" \tbgp_local_pref: 300\n" +
	" \tbgp_community: (65000,100) (65535,100)\n" +
	" \tbgp_large_community: (64496, 1, 1000)\n" +
	"1008-\tInternal route handling values: 0L 9G 0S id 4\n" +
	"1007-192.0.2.0/24         unicast [to_r2 01:03:43.294] * (100) [AS64500?]\n" +
	" \tvia 203.0.113.57 on eth0\n" +
	"1012-\tpreference: 100\n" +
	" \tfrom: 203.0.113.57\n" +
	" \tsource: BGP\n" +
	" \tbgp_origin: Incomplete\n" +
	" \tbgp_path: 64496 64500\n" +
	" \tbgp_next_hop: 203.0.113.57\n" +
	" \tbgp_local_pref: 100\n" +
	" \tbgp_large_community: (65551, 2, 1)\n" +
	"1008-\tInternal route handling values: 0L 9G 0S id 6\n" +
	"0000 \n"

// A community list that does not fit one CLI line is what BIRD wraps: the first
// line carries the attribute name and every further line is a bare "\t\t"
// continuation (nest/rt-attr.c ea_show_int_set / ea_show_lc_set). Captured from
// a throwaway BIRD 3.3.4 with four static routes: 192.0.2.0/24 carries 45
// standard and 30 large communities, so both of its lists wrap, while
// 198.18.0.0/15 carries none and the remaining two carry one-line lists. The
// route without communities sits right behind the wrapped one: it is what shows
// whether a continuation line is credited to the route whose attribute it
// continues, or to the next one.
const fixtureBird3ShowRouteProtocolAllWrapped = "1007-Table master4:\n" +
	" 192.0.2.0/24         blackhole [static4 01:22:53.086] * (200)\n" +
	"1012-\tpreference: 200\n" +
	" \tsource: static\n" +
	" \tbgp_community: (65000,1) (65000,2) (65000,3) (65000,4) (65000,5) (65000,6) (65000,7) (65000,8) (65000,9) (65000,10) (65000,11) (65000,12) (65000,13) (65000,14) (65000,15) (65000,16) (65000,17) (65000,18) (65000,19) (65000,20) (65000,21) (65000,22) (65000,23) (65000,24) (65000,25) (65000,26) (65000,27) (65000,28) (65000,29) (65000,30) (65000,31) (65000,32) (65000,33) (65000,34) (65000,35) (65000,36) (65000,37) (65000,38) (65000,39) (65000,40) (65000,41) (65000,42) (65000,43)\n" +
	" \t\t(65000,44) (65000,45)\n" +
	" \tbgp_large_community: (64496, 1, 1) (64496, 1, 2) (64496, 1, 3) (64496, 1, 4) (64496, 1, 5) (64496, 1, 6) (64496, 1, 7) (64496, 1, 8) (64496, 1, 9) (64496, 2, 10) (64496, 2, 11) (64496, 2, 12) (64496, 2, 13) (64496, 2, 14) (64496, 2, 15) (64496, 2, 16) (64496, 2, 17) (64496, 2, 18) (64496, 2, 19) (64496, 3, 20) (64496, 3, 21) (64496, 3, 22) (64496, 3, 23) (64496, 3, 24) (64496, 3, 25) (64496, 3, 26) (64496, 3, 27) (64496, 3, 28) (64496, 3, 29)\n" +
	" \t\t(64496, 4, 30)\n" +
	"1008-\tInternal route handling values: 0L 1G 0S id 1\n" +
	"1007-198.18.0.0/15        blackhole [static4 01:22:53.086] * (200)\n" +
	"1012-\tpreference: 200\n" +
	" \tsource: static\n" +
	"1008-\tInternal route handling values: 0L 1G 0S id 2\n" +
	"1007-198.51.100.0/24      blackhole [static4 01:22:53.086] * (200)\n" +
	"1012-\tpreference: 200\n" +
	" \tsource: static\n" +
	" \tbgp_community: (65535,666)\n" +
	" \tbgp_large_community: (64496, 2, 1)\n" +
	"1008-\tInternal route handling values: 0L 1G 0S id 3\n" +
	"1007-203.0.113.0/24       blackhole [static4 01:22:53.086] * (200)\n" +
	"1012-\tpreference: 200\n" +
	" \tsource: static\n" +
	" \tbgp_community: (65535,700)\n" +
	" \tbgp_large_community: (65551, 2, 1)\n" +
	"1008-\tInternal route handling values: 0L 1G 0S id 4\n" +
	"0000 \n"

// fixtureBird3ShowRouteForAll is "show route for 203.0.113.0/24 all" from the
// same capture, the reply shape the unpaginated RoutesFor query asks for.
const fixtureBird3ShowRouteForAll = "1007-Table master4:\n" +
	" 203.0.113.0/24       blackhole [static4 01:22:53.086] * (200)\n" +
	"1012-\tpreference: 200\n" +
	" \tsource: static\n" +
	" \tbgp_community: (65535,700)\n" +
	" \tbgp_large_community: (65551, 2, 1)\n" +
	"1008-\tInternal route handling values: 0L 1G 0S id 4\n" +
	"0000 \n"
