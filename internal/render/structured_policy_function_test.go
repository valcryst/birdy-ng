package render

import (
	"strings"
	"testing"

	"github.com/valcryst/birdy-ng/internal/store"
)

func policyFunction(t *testing.T, functions []PolicyFunction, family string) PolicyFunction {
	t.Helper()
	for _, f := range functions {
		if f.Family == family {
			return f
		}
	}
	t.Fatalf("no %s function in %+v", family, functions)
	return PolicyFunction{}
}

// A blackhole request returns true from its own branch, ahead of the checks it
// cannot pass, and every other verdict is a return: accept or reject inside a
// function would end the caller's whole filter.
func TestStructuredImportFunctionKeepsBlackholeAndModifiers(t *testing.T) {
	allow := &store.PrefixSet{
		Name: "CUSTOMER_V4", Family: store.FamilyV4,
		Entries: []store.PrefixEntry{{Prefix: "185.66.0.0/24", Modifier: "+"}},
	}
	functions, err := RenderStructuredPolicyFunctions(StructuredPolicy{
		Name: "CUST_IN", Direction: store.DirImport, Families: []string{store.FamilyV4},
		AcceptOnlySet: allow, AcceptBlackhole: true,
		MinLenV4: 8, MaxLenV4: 24, ROV: store.ROVReject, ROATableV4: "rpki4",
		DefaultRoute: store.DefaultOnly, MatchCommunities: []store.CommunityDef{{Name: "NO_EXPORT", A: 65535, B: 65281}},
		SetLocalPref: 200, AddCommunities: []store.CommunityDef{{A: 64500, B: 100}},
	})
	if err != nil {
		t.Fatalf("RenderStructuredPolicyFunctions: %v", err)
	}
	want := `function CUST_IN_v4() -> bool {
	# birdy-channel: ipv4 import
	if net != 0.0.0.0/0 then return false;	# only the default route is accepted
	if NO_EXPORT ~ bgp_community then return false;
	if ! (net ~ CUSTOMER_V4) then return false;	# not in CUSTOMER_V4
	if (65535, 666) ~ bgp_community then {
		if net.len != 32 then return false;
		dest = RTD_BLACKHOLE;
		return true;
	}
	if roa_check(rpki4, net, bgp_path.last) = ROA_INVALID then return false;
	bgp_local_pref = 200;
	bgp_community.add((64500, 100));
	return true;
}

`
	if got := policyFunction(t, functions, "ipv4").Source; got != want {
		t.Errorf("import function:\n%s\nwant:\n%s", got, want)
	}
}

// An export function permits by returning true and falls through to false, so a
// chain can OR it with other entries.
func TestStructuredExportFunctionReturnsTheVerdict(t *testing.T) {
	functions, err := RenderStructuredPolicyFunctions(StructuredPolicy{
		Name: "CUST_OUT", Direction: store.DirExport, Families: []string{store.FamilyV6},
		BogonSetV6: "BOGONS_V6", AnnounceDefault: true,
		AnnounceSets:   []store.PrefixSet{{Name: "ANNOUNCE_V6", Family: store.FamilyV6, Entries: []store.PrefixEntry{{Prefix: "2001:db8::/32"}}}},
		AddCommunities: []store.CommunityDef{{Name: "ANNOUNCE_TAG", A: 64500, B: 100}},
	})
	if err != nil {
		t.Fatalf("RenderStructuredPolicyFunctions: %v", err)
	}
	want := `function CUST_OUT_v6() -> bool {
	# birdy-channel: ipv6 export
	if net ~ BOGONS_V6 then return false;
	if (net = ::/0) || (net ~ ANNOUNCE_V6) then {
		bgp_community.add(ANNOUNCE_TAG);
		return true;
	}
	return false;	# not permitted by this policy
}

`
	if got := policyFunction(t, functions, "ipv6").Source; got != want {
		t.Errorf("export function:\n%s\nwant:\n%s", got, want)
	}
}

// The function is the filter with its verdicts turned into returns, nothing more: the
// same spec must render the same lines apart from those.
func TestStructuredFunctionDiffersFromFilterOnlyInVerdicts(t *testing.T) {
	spec := StructuredPolicy{
		Name: "CUSTOMER_IN", Direction: store.DirImport, DefaultRoute: store.DefaultAccept,
		MinLenV4: 8, MaxLenV4: 24, MinLenV6: 12, MaxLenV6: 48,
		BogonSetV4: "BOGONS_V4", BogonSetV6: "BOGONS_V6", BogonASSet: "BOGON_ASNS", OriginASSet: "ORIGIN_ASNS",
		MaxASPathLen: 64, LocalASN: 64500, RejectOwnASN: true, SetLocalPref: 200,
		ROV: store.ROVLog, ROATableV4: "rpki4", ROATableV6: "rpki6",
		ROVLogTag:                &store.CommunityDef{Name: "RPKI_INVALID", Large: true, A: 64500, B: 2, C: 1},
		MatchCommunities:         []store.CommunityDef{{A: 64500, B: 666}},
		RoleTags:                 []store.CommunityDef{{Name: "FROM_CUSTOMER", Large: true, A: 64500, B: 1, C: 3000}},
		ClearStandardCommunities: true,
	}
	filters, err := RenderStructuredPolicy(spec)
	if err != nil {
		t.Fatalf("RenderStructuredPolicy: %v", err)
	}
	functions, err := RenderStructuredPolicyFunctions(spec)
	if err != nil {
		t.Fatalf("RenderStructuredPolicyFunctions: %v", err)
	}
	for _, family := range []string{"ipv4", "ipv6"} {
		filter := policyFilter(t, filters, family)
		function := policyFunction(t, functions, family)
		if strings.Contains(function.Body, "accept;") || strings.Contains(function.Body, "reject") {
			t.Errorf("%s function still ends a filter:\n%s", family, function.Body)
		}
		want := verdictsAsReturns(strings.TrimSuffix(strings.TrimPrefix(filter.Source, "filter "+filter.Name+"\n{\n"), "}\n\n"))
		if function.Body != strings.TrimRight(want, "\n") {
			t.Errorf("%s function body:\n%s\nwant:\n%s", family, function.Body, want)
		}
	}
}

// verdictsAsReturns restates the filter-to-function contract in the test: a message
// is dropped, a reject returns false and an accept returns true.
func verdictsAsReturns(body string) string {
	var lines []string
	for _, line := range strings.Split(body, "\n") {
		if at := strings.Index(line, ` reject "`); at >= 0 {
			line = line[:at] + " return false;"
		}
		line = strings.Replace(line, "then reject;", "then return false;", 1)
		line = strings.Replace(line, "accept;", "return true;", 1)
		lines = append(lines, line)
	}
	return strings.Join(lines, "\n")
}
