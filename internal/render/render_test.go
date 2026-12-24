package render

import (
	"strings"
	"testing"
	"time"

	"github.com/valcryst/birdy-ng/internal/store"
)

func baseInput() Input {
	return Input{
		RouterID:  "192.0.2.1",
		LocalASN:  65551,
		Version:   "test",
		Generated: time.Date(2026, 7, 10, 12, 0, 0, 0, time.UTC),
	}
}

func bogonSets() []store.PrefixSet {
	return []store.PrefixSet{
		{ID: 1, Name: store.BogonSetV4, Family: store.FamilyV4, System: true, Entries: []store.PrefixEntry{{Prefix: "10.0.0.0/8", Modifier: "+"}}},
		{ID: 2, Name: store.BogonSetV6, Family: store.FamilyV6, System: true, Entries: []store.PrefixEntry{{Prefix: "fc00::/7", Modifier: "+"}}},
	}
}

func sanityPolicy() store.Policy {
	return store.Policy{
		ID: 1, Name: "IMPORT_SANITY",
		DefaultRoute: store.DefaultReject, RejectBogonPrefixes: true,
		MinLenV4: 8, MaxLenV4: 24, MinLenV6: 12, MaxLenV6: 48,
		RejectOwnASN: true, MaxASPathLen: 64, BogonASNs: store.BogonASNsAll,
	}
}

func ebgpPeer() store.Peer {
	return store.Peer{
		ID: 1, Name: "edge_v4", Role: store.RoleUpstream, Enabled: true, EnforceFirstAS: true,
		NeighborIP: "198.51.100.1", RemoteASN: 64497,
		ImportLimit: 1000000, ImportLimitAction: "restart",
	}
}

func seededPolicy(t *testing.T, name string) store.Policy {
	t.Helper()
	for _, seeded := range store.SeededPolicies() {
		if seeded.Name == name {
			return seeded.Policy
		}
	}
	t.Fatalf("seeded policy %s not found", name)
	return store.Policy{}
}

func mustRender(t *testing.T, in Input) string {
	t.Helper()
	out, err := Config(in)
	if err != nil {
		t.Fatalf("Config: %v", err)
	}
	return out
}

// block returns the body of a named "filter x {...}" or "function x() {...}".
func block(t *testing.T, cfg, decl string) string {
	t.Helper()
	start := strings.Index(cfg, decl)
	if start < 0 {
		t.Fatalf("no %q in:\n%s", decl, cfg)
	}
	end := strings.Index(cfg[start:], "\n}\n")
	if end < 0 {
		t.Fatalf("unterminated %q", decl)
	}
	return cfg[start : start+end]
}

// An eBGP peer must never pick up the iBGP-only options.
func TestEBGPHasNoIBGPOptions(t *testing.T) {
	in := baseInput()
	p := ebgpPeer()
	p.NextHopSelf, p.RRClient = true, true // as if a form had smuggled them in
	p.Validate()                           // Validate is where they are normalised away
	in.Peers = []store.Peer{p}

	out, err := Config(in)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(out, "next hop self") || strings.Contains(out, "rr client") {
		t.Errorf("eBGP peer picked up iBGP options:\n%s", out)
	}
}

// Transforms are eBGP-only; an iBGP peer must render none of them.
func TestNoExportTransformsForIBGP(t *testing.T) {
	in := baseInput()
	p := store.Peer{Name: "ibgp_core", Role: store.RoleIBGP, Enabled: true,
		NeighborIP: "192.0.2.9", RemoteASN: in.LocalASN, NextHopSelf: true,
		PrependCount: 3, Drained: true, ImportLimitAction: "restart"}
	p.Validate() // normalises the eBGP-only fields away
	in.Peers = []store.Peer{p}
	out, err := Config(in)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(out, "bgp_path.prepend") || strings.Contains(out, "GRACEFUL_SHUTDOWN") {
		t.Error("iBGP peer should carry no export transforms")
	}
}

// A policy has no direction of its own: its function body is the same wherever
// it is assigned, and the channel assignment alone says import or export.
func TestNeutralPolicyBodyIsIndependentOfChainAssignment(t *testing.T) {
	pol := store.Policy{
		ID: 7, Name: "SHARED_RULES",
		DefaultRoute: store.DefaultReject, RejectBogonPrefixes: true,
		BogonASNs: store.BogonASNsAll, RejectOwnASN: true, ROV: store.ROVOff,
		MatchCommunity: "65000:666", MatchCommunityAction: store.MatchCommunityReject,
		AnnounceFromCustomer: true,
	}
	renderBody := func(importChain, exportChain bool) string {
		in := baseInput()
		in.PrefixSets = bogonSets()
		in.Policies = []store.Policy{pol}
		p := ebgpPeer()
		if importChain {
			p.ImportPolicies = []store.Policy{pol}
		}
		if exportChain {
			p.ExportPolicies = []store.Policy{pol}
		}
		in.Peers = []store.Peer{p}
		cfg := mustRender(t, in)
		return block(t, cfg, "function SHARED_RULES_v4")
	}
	importBody := renderBody(true, false)
	exportBody := renderBody(false, true)
	if importBody != exportBody {
		t.Fatalf("the same policy renders differently by chain:\nimport:\n%s\nexport:\n%s", importBody, exportBody)
	}
	for _, want := range []string{
		`if (65000, 666) ~ bgp_community then reject "matched community 65000:666";`,
		`if FROM_CUSTOMER ~ bgp_large_community then return true;`,
		`if bgp_path ~ [65551] then reject "our own ASN in AS path";`,
		`return false;`,
	} {
		if !strings.Contains(importBody, want) {
			t.Errorf("policy rule %q missing:\n%s", want, importBody)
		}
	}
}

// An explicit permit in one import policy must neither skip a later veto nor
// the channel's drain transform: the import chain composes with AND and ends in
// accept only after every policy and the drain ran.
func TestImportChainKeepsLaterVetoesAndDrainAfterPermit(t *testing.T) {
	permit := store.Policy{
		ID: 1, Name: "PERMIT_TAG", BogonASNs: store.BogonASNsOff, ROV: store.ROVOff,
		MatchCommunity: "65000:200", MatchCommunityAction: store.MatchCommunityAccept,
	}
	veto := store.Policy{
		ID: 2, Name: "VETO_TAG", BogonASNs: store.BogonASNsOff, ROV: store.ROVOff,
		MatchCommunity: "65000:666", MatchCommunityAction: store.MatchCommunityReject,
	}
	in := baseInput()
	in.PrefixSets = bogonSets()
	in.Policies = []store.Policy{permit, veto}
	p := ebgpPeer()
	p.Drained = true
	p.ImportPolicies = []store.Policy{permit, veto}
	in.Peers = []store.Peer{p}
	cfg := mustRender(t, in)

	importFilter := block(t, cfg, "filter ebgp_in_edge_v4")
	order := []string{
		"\tPERMIT_TAG_v4();",
		"\tVETO_TAG_v4();",
		"bgp_local_pref = 0;",
		"\taccept;",
	}
	last := -1
	for _, want := range order {
		at := strings.Index(importFilter, want)
		if at < 0 {
			t.Fatalf("import filter missing %q:\n%s", want, importFilter)
		}
		if at <= last {
			t.Fatalf("import filter order wrong for %q:\n%s", want, importFilter)
		}
		last = at
	}
	if strings.Contains(importFilter, "then accept;") {
		t.Errorf("a policy permit must not short-circuit the import chain:\n%s", importFilter)
	}
}

// Default-route accept and only are explicit permits at the end of the policy,
// after every check, so an export chain can use them and an import chain still
// runs later vetoes.
func TestDefaultRoutePermitRunsAfterChecks(t *testing.T) {
	pol := seededPolicy(t, "IMPORT_DEFAULT_ONLY")
	pol.MinLenV4, pol.MaxLenV4, pol.MinLenV6, pol.MaxLenV6 = 8, 24, 12, 48
	in := baseInput()
	in.PrefixSets = bogonSets()
	in.Policies = []store.Policy{pol}
	p := ebgpPeer()
	p.ImportPolicies = []store.Policy{pol}
	p.ExportPolicies = []store.Policy{pol}
	in.Peers = []store.Peer{p}
	cfg := mustRender(t, in)

	for _, tc := range []struct {
		name, fn, reject, permit string
	}{
		{
			name:   "IPv4",
			fn:     "function IMPORT_DEFAULT_ONLY_v4",
			reject: "\tif net != 0.0.0.0/0 then reject;",
			permit: "\tif net = 0.0.0.0/0 then return true;",
		},
		{
			name:   "IPv6",
			fn:     "function IMPORT_DEFAULT_ONLY_v6",
			reject: "\tif net != ::/0 then reject;",
			permit: "\tif net = ::/0 then return true;",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fn := block(t, cfg, tc.fn)
			rejectAt := strings.Index(fn, tc.reject)
			checkAt := strings.Index(fn, "\tif bgp_path ~ [65551] then reject \"our own ASN in AS path\";")
			permitAt := strings.Index(fn, tc.permit)
			if rejectAt < 0 || checkAt < 0 || permitAt < 0 || rejectAt > checkAt || checkAt > permitAt {
				t.Errorf("default-only check must reject first, keep other checks and permit the default after:\n%s", fn)
			}
			if strings.Contains(fn, "net.len") {
				t.Errorf("default-only must not apply the prefix length window:\n%s", fn)
			}
			if !strings.HasSuffix(strings.TrimSpace(fn), "return false;") {
				t.Errorf("a policy without a matching permit returns false at the end:\n%s", fn)
			}
		})
	}
	importFilter := block(t, cfg, "filter ebgp_in_edge_v4")
	if strings.Contains(importFilter, "then accept;") {
		t.Errorf("the default permit must not short-circuit the import chain:\n%s", importFilter)
	}
	exportFilter := block(t, cfg, "filter ebgp_out_edge_v4")
	if !strings.Contains(exportFilter, "\tif IMPORT_DEFAULT_ONLY_v4() then accept;") {
		t.Errorf("the default permit must be able to accept on export:\n%s", exportFilter)
	}
}

func TestSeededExportDefaultRouteAlternatives(t *testing.T) {
	presets := []store.Policy{
		seededPolicy(t, "EXPORT_FULL_TABLE"),
		seededPolicy(t, "EXPORT_DEFAULT_ONLY"),
	}
	in := baseInput()
	in.PrefixSets = bogonSets()
	in.Policies = presets
	p := ebgpPeer()
	p.ExportPolicies = presets
	in.Peers = []store.Peer{p}
	cfg := mustRender(t, in)

	for _, tc := range []struct{ fn, want string }{
		{
			"function EXPORT_FULL_TABLE_v4",
			"function EXPORT_FULL_TABLE_v4() -> bool\n{\n\tif net = 0.0.0.0/0 then reject \"default route not accepted\";\n\tif net ~ BOGONS_V4 then reject \"bogon prefix\";\n\treturn true;",
		},
		{
			"function EXPORT_FULL_TABLE_v6",
			"function EXPORT_FULL_TABLE_v6() -> bool\n{\n\tif net = ::/0 then reject \"default route not accepted\";\n\tif net ~ BOGONS_V6 then reject \"bogon prefix\";\n\treturn true;",
		},
		{
			"function EXPORT_DEFAULT_ONLY_v4",
			"function EXPORT_DEFAULT_ONLY_v4() -> bool\n{\n\tif net ~ BOGONS_V4 then reject \"bogon prefix\";\n\tif net = 0.0.0.0/0 then return true;\n\treturn false;",
		},
		{
			"function EXPORT_DEFAULT_ONLY_v6",
			"function EXPORT_DEFAULT_ONLY_v6() -> bool\n{\n\tif net ~ BOGONS_V6 then reject \"bogon prefix\";\n\tif net = ::/0 then return true;\n\treturn false;",
		},
	} {
		t.Run(tc.fn, func(t *testing.T) {
			if got := block(t, cfg, tc.fn); got != tc.want {
				t.Errorf("%s =\n%s\nwant:\n%s", tc.fn, got, tc.want)
			}
		})
	}
}

const (
	exportFilterEmpty = "filter ebgp_out_edge_v4\n{\n" +
		"\treject;\t# not permitted by any export policy"
	exportFilterOnePrepend = "filter ebgp_out_edge_v4\n{\n" +
		"\tif FIRST_POLICY_v4() then {\n" +
		"\t\tbgp_path.prepend(LOCAL_ASN);\n" +
		"\t\tbgp_path.prepend(LOCAL_ASN);\n" +
		"\t\taccept;\n" +
		"\t}\n" +
		"\treject;\t# not permitted by any export policy"
	exportFilterMultiplePrepend = "filter ebgp_out_edge_v4\n{\n" +
		"\tbgp_community.add((65535, 0));\t# GRACEFUL_SHUTDOWN (RFC 8326): draining\n" +
		"\tbgp_community.add((65000, 666));\n" +
		"\tbgp_large_community.add((65551, 1, 2));\n" +
		"\tif (FIRST_POLICY_v4()) || (SECOND_POLICY_v4()) then {\n" +
		"\t\tbgp_path.prepend(LOCAL_ASN);\n" +
		"\t\tbgp_path.prepend(LOCAL_ASN);\n" +
		"\t\taccept;\n" +
		"\t}\n" +
		"\treject;\t# not permitted by any export policy"
	exportFilterMultipleDirect = "filter ebgp_out_edge_v4\n{\n" +
		"\tif FIRST_POLICY_v4() then accept;\n" +
		"\tif SECOND_POLICY_v4() then accept;\n" +
		"\treject;\t# not permitted by any export policy"
)

func TestExportFilterPermitShapes(t *testing.T) {
	v6Only := store.Policy{ID: 11, Name: "V6_ONLY", Families: store.FamilyV6}
	first := store.Policy{ID: 12, Name: "FIRST_POLICY", BogonASNs: store.BogonASNsOff, ROV: store.ROVOff}
	second := store.Policy{ID: 13, Name: "SECOND_POLICY", BogonASNs: store.BogonASNsOff, ROV: store.ROVOff}
	tests := []struct {
		name     string
		policies []store.Policy
		prepend  int
		drained  bool
		export   string
		want     string
	}{
		{name: "empty rendered chain rejects without prepend", policies: []store.Policy{v6Only}, prepend: 2, want: exportFilterEmpty},
		{name: "one policy prepends once inside its permit branch", policies: []store.Policy{first}, prepend: 2, want: exportFilterOnePrepend},
		{name: "multiple policies OR their permits and prepend once", policies: []store.Policy{first, second}, prepend: 2, drained: true, export: "65000:666\n65551:1:2", want: exportFilterMultiplePrepend},
		{name: "multiple policies without prepend keep direct accepts", policies: []store.Policy{first, second}, want: exportFilterMultipleDirect},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			in := baseInput()
			in.Policies = tt.policies
			p := ebgpPeer()
			p.PrependCount, p.Drained, p.ExportCommunities = tt.prepend, tt.drained, tt.export
			p.ExportPolicies = tt.policies
			in.Peers = []store.Peer{p}
			cfg := mustRender(t, in)
			if got := block(t, cfg, "filter ebgp_out_edge_v4"); got != tt.want {
				t.Errorf("export filter =\n%s\nwant:\n%s", got, tt.want)
			}
		})
	}
}

// The same policy may stand in both chains of one peer; both channel blocks
// carry their assignment and call the one function, and each chain keeps its
// own closing verdict.
func TestNeutralPolicyCalledFromBothChains(t *testing.T) {
	pol := store.Policy{
		ID: 7, Name: "SHARED_RULES", BogonASNs: store.BogonASNsOff, ROV: store.ROVOff,
		MatchCommunity: "65000:200", MatchCommunityAction: store.MatchCommunityAccept,
	}
	in := baseInput()
	in.PrefixSets = bogonSets()
	in.Policies = []store.Policy{pol}
	p := ebgpPeer()
	p.ImportPolicies = []store.Policy{pol}
	p.ExportPolicies = []store.Policy{pol}
	in.Peers = []store.Peer{p}
	cfg := mustRender(t, in)

	if got := strings.Count(cfg, "function SHARED_RULES_v4"); got != 1 {
		t.Fatalf("one reusable function, got %d declarations", got)
	}
	channel := cfg[strings.Index(cfg, "protocol bgp edge_v4"):]
	for _, want := range []string{"import filter ebgp_in_edge_v4;", "export filter ebgp_out_edge_v4;"} {
		if !strings.Contains(channel, want) {
			t.Errorf("channel block missing explicit %q:\n%s", want, channel)
		}
	}
	importFilter := block(t, cfg, "filter ebgp_in_edge_v4")
	exportFilter := block(t, cfg, "filter ebgp_out_edge_v4")
	if !strings.Contains(importFilter, "\tSHARED_RULES_v4();") || !strings.Contains(exportFilter, "\tif SHARED_RULES_v4() then accept;") {
		t.Errorf("both channel filters must call the policy:\nimport:\n%s\nexport:\n%s", importFilter, exportFilter)
	}
	if !strings.HasSuffix(strings.TrimSpace(importFilter), "\n\tSHARED_RULES_v4();\n\taccept;") {
		t.Errorf("import chain must call the policy and end in accept:\n%s", importFilter)
	}
	if !strings.Contains(exportFilter, "\n\tif SHARED_RULES_v4() then accept;\n\treject;") {
		t.Errorf("export chain must accept on the policy's permit and end in reject:\n%s", exportFilter)
	}
	if strings.Contains(importFilter, "then accept;") {
		t.Errorf("an import chain must not accept on one policy's permit:\n%s", importFilter)
	}
	fn := block(t, cfg, "function SHARED_RULES_v4")
	if !strings.Contains(fn, "then return true;") || strings.Contains(fn, `reject "matched community`) {
		t.Errorf("the explicit accept action must not be reinterpreted:\n%s", fn)
	}
}
