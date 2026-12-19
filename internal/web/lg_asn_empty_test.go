package web

import (
	"net/http"
	"strings"
	"testing"
)

func TestLookingGlassEmptyResultNamesTheQueryMode(t *testing.T) {
	env := newTestEnv(t, false)
	for _, tc := range []struct{ name, query, want string }{
		{"origin", "type=origin&target=64496", "No routes originate from AS64496. Check the ASN. Intermediate AS finds it"},
		{"origin with filters", "type=origin&target=64496&transit=64500&table=master4&family=ipv4", "No routes originate from AS64496 in table master4 behind transit AS64500. Check the ASN, try All families, drop the table and transit filter."},
		{"transit", "type=transit&target=64500", "No route carries AS64500 as an intermediate AS. Check the ASN. Origin AS finds it"},
		{"imported peer", "type=protocol&target=edge_v4", "No matching routes. Check the peer name and whether the session is established, or try &ldquo;show all&rdquo; to include non-best paths."},
		{"exported peer", "type=export&target=edge_v4&family=ipv6", "No matching routes. Try All families, or check the peer name and whether the session is established."},
		{"prefix keeps its advice", "type=for&target=203.0.113.0%2F24", "No matching routes. Check the peer name or prefix, or try &ldquo;show all&rdquo;"},
	} {
		page := env.do(t, http.MethodGet, "/lg?tab=routes&"+tc.query, nil).Body.String()
		if !strings.Contains(page, tc.want) {
			t.Errorf("%s: the page lacks %q", tc.name, tc.want)
		}
	}
}

func TestTraceEmptyResultNamesTheASNQuery(t *testing.T) {
	env := newTestEnv(t, false)
	env.fc.tables = []string{"master4", "vrf_b"}
	for _, tc := range []struct{ name, query, want string }{
		{"asn", "type=origin&target=64496", "No route in the tables BIRD looked at has AS64496 as its origin. Check the ASN."},
		{"asn with transit and table", "type=origin&target=64496&transit=64500&table=vrf_b", "No route in table vrf_b has AS64496 as its origin behind transit AS64500. Try without the transit ASN or with BIRD default tables, or check the ASN."},
		{"prefix keeps its advice", "type=for&target=203.0.113.0%2F24", "No route in the tables BIRD looked at covers this target. Check the prefix"},
	} {
		page := env.do(t, http.MethodGet, "/lg?tab=trace&"+tc.query, nil).Body.String()
		if !strings.Contains(page, tc.want) {
			t.Errorf("%s: the page lacks %q", tc.name, tc.want)
		}
	}
}
