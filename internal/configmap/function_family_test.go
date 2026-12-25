package configmap_test

import (
	"testing"

	"github.com/valcryst/birdy-ng/internal/configmap"
)

func TestFunctionFamiliesFollowTheBodyNotTheName(t *testing.T) {
	const head = `roa4 table origins;
roa6 table other_origins;
define LOCAL = [ 192.0.2.0/24+, 198.51.100.0/24{25,32} ];
define REMOTE = [ 2001:db8::/32+ ];
define SINGLE = 192.0.2.0/24;
define ASNS = [ 64496..64511 ];
function base_v6() -> bool { return net ~ LOCAL; }
`
	for name, tc := range map[string]struct{ body, family string }{
		"prefix set":            {"return net ~ LOCAL;", "ipv4"},
		"other prefix set":      {"return net !~ REMOTE;", "ipv6"},
		"length and paths":      {"if net.len > 24 || net ~ LOCAL then return true; if bgp_path ~ ASNS then return true; return false;", "ipv4"},
		"inline set":            {"return net ~ [ 2001:db8::/32{48,64}, 2001:db8:1::/48+ ];", "ipv6"},
		"single prefix":         {"return net = SINGLE;", "ipv4"},
		"literal prefix":        {"return (net) != 2001:db8::/32;", "ipv6"},
		"case on a ROA check":   {"case roa_check(origins, net, bgp_path.last) { ROA_INVALID: return true; else: return false; }", "ipv4"},
		"ROA check in a branch": {"if source = RTS_BGP then { if roa_check(other_origins) = ROA_VALID then return false; } return true;", "ipv6"},
		"called function":       {"if bgp_path.len > 5 then return true; return base_v6();", "ipv4"},
		"both prefix sets":      {"return net ~ LOCAL || net ~ REMOTE;", ""},
		"called and own set":    {"return base_v6() || net ~ REMOTE;", ""},
		"branches on net.type":  {"if net.type = NET_IP4 then return net ~ LOCAL; return true;", ""},
		"local variable":        {"prefix set mine; mine = LOCAL; return net ~ mine || net ~ LOCAL;", ""},
		"explicit ROA prefix":   {"return roa_check(origins, 192.0.2.0/24, 64496) = ROA_INVALID;", ""},
		"no address check":      {"return bgp_path ~ ASNS;", ""},
	} {
		t.Run(name, func(t *testing.T) {
			parsed, _ := parseConfigFiles(t, birdConf(head+"function plain_v4() -> bool { "+tc.body+" }\n"))
			if got := configmap.FunctionFamilies(parsed)["plain_v4"]; got != tc.family {
				t.Errorf("family = %q, want %q", got, tc.family)
			}
		})
	}
}
