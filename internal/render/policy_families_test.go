package render

import (
	"database/sql"
	"strings"
	"testing"

	"github.com/valcryst/birdy-ng/internal/store"
)

// Mutation: skip the family filter in writePolicy or in writePeerImportFilter or
// writePeerExportFilter and a channel calls a policy that renders no function for it.
func TestPolicyFamiliesRenderOnlyTheChosenChannel(t *testing.T) {
	in := baseInput()
	in.PrefixSets = bogonSets()
	pol := sanityPolicy()
	pol.Families = store.FamilyV4
	exp := store.Policy{ID: 2, Name: "EXPORT_ALL", Direction: store.DirExport,
		AnnounceEverything: true, Families: store.FamilyV4}
	in.Policies = []store.Policy{pol, exp}

	v4 := ebgpPeer()
	v4.ImportPolicies = []store.Policy{pol}
	v4.ExportPolicies = []store.Policy{exp}
	v6 := ebgpPeer()
	v6.ID, v6.Name, v6.NeighborIP = 2, "edge_v6", "2001:db8::1"
	v6.ImportPolicies = []store.Policy{pol}
	v6.ExportPolicies = []store.Policy{exp}
	in.Peers = []store.Peer{v4, v6}

	cfg := mustRender(t, in)
	for _, decl := range []string{"function IMPORT_SANITY_v4()\n", "function EXPORT_ALL_v4()\n"} {
		if !strings.Contains(cfg, decl) {
			t.Errorf("the IPv4 function of a v4-scoped policy is missing: %q", decl)
		}
	}
	if strings.Contains(cfg, "IMPORT_SANITY_v6") || strings.Contains(cfg, "EXPORT_ALL_v6") {
		t.Errorf("a v4-scoped policy renders no IPv6 function:\n%s", cfg)
	}
	if got := block(t, cfg, "filter ebgp_in_edge_v4"); !strings.Contains(got, "\tIMPORT_SANITY_v4();\n") {
		t.Errorf("the IPv4 import filter calls its own function:\n%s", got)
	}
	if got := block(t, cfg, "filter ebgp_out_edge_v4"); !strings.Contains(got, "\tEXPORT_ALL_v4();\n") {
		t.Errorf("the IPv4 export filter calls its own function:\n%s", got)
	}
	for _, filter := range []string{"filter ebgp_in_edge_v6", "filter ebgp_out_edge_v6"} {
		if got := block(t, cfg, filter); strings.Contains(got, "_v4()") {
			t.Errorf("the IPv6 channel must not call an IPv4-only policy:\n%s", got)
		}
	}
}

// RFC 7999 authorises a blackhole only inside the peer's allow-lists, and an
// IPv4-scoped one never runs on the IPv6 channel. Counting its opt-in there would
// discard traffic for an address no allow-list covers, and calling its form there
// would call a function that was never written.
//
// Mutation: drop the family filter from honoursBlackholes and the IPv6 filter grows
// a BLACKHOLE branch whose calls have no IPv6 function behind them; drop it from the
// loops that write the calls and a mixed chain calls a function of the other family.
func TestBlackholeIgnoresAPolicyOfTheOtherFamily(t *testing.T) {
	in := baseInput()
	in.PrefixSets = append(bogonSets(), store.PrefixSet{
		ID: 30, Name: "CUST_PFX_V4", Family: store.FamilyV4,
		Entries: []store.PrefixEntry{{Prefix: "203.0.113.0/24"}},
	})
	optIn := store.Policy{ID: 1, Name: "CUST_IN", Direction: store.DirImport,
		DefaultRoute: store.DefaultReject, MinLenV4: 8, MaxLenV4: 24,
		RejectBogonPrefixes: true, BogonASNs: store.BogonASNsAll,
		AcceptBlackhole: true, Families: store.FamilyV4}
	allowList := store.Policy{ID: 2, Name: "CUST_PFX", Direction: store.DirImport,
		DefaultRoute: store.DefaultReject, Families: store.FamilyV4,
		AcceptOnlySetID: sql.NullInt64{Int64: 30, Valid: true}}
	// A policy of the other family rides in the same chain.
	hygieneV6 := store.Policy{ID: 3, Name: "V6_HYGIENE", Direction: store.DirImport,
		DefaultRoute: store.DefaultReject, BogonASNs: store.BogonASNsOff, Families: store.FamilyV6}
	in.Policies = []store.Policy{optIn, allowList, hygieneV6}

	customer := ebgpPeer()
	customer.Role = store.RoleCustomer
	customer.ImportPolicies = in.Policies

	v6 := customer
	v6.ID, v6.Name, v6.NeighborIP = 2, "edge_v6", "2001:db8::1"
	in.Peers = []store.Peer{v6}
	cfg := mustRender(t, in)
	if got := block(t, cfg, "filter ebgp_in_edge_v6"); strings.Contains(got, "65535, 666") || strings.Contains(got, "RTD_BLACKHOLE") {
		t.Errorf("the IPv6 channel honours no blackhole whose allow-list never runs there:\n%s", got)
	}
	if strings.Contains(cfg, "bh_") {
		t.Errorf("no channel calls a blackhole form, so none may be rendered:\n%s", cfg)
	}

	// The same chain on the channel its allow-list is scoped to still honours them,
	// so this fails for the family filter and not for a chain that cannot blackhole.
	v4 := customer
	v4.ID, v4.Name, v4.NeighborIP = 1, "edge_v4", "198.51.100.1"
	in.Peers = []store.Peer{v4}
	cfg = mustRender(t, in)
	filter := block(t, cfg, "filter ebgp_in_edge_v4")
	want := "\tif (65535, 666) ~ bgp_community && net.len = 32 then {\n" +
		"\t\tbh_CUST_IN_v4();\n" +
		"\t\tbh_CUST_PFX_v4();\n" +
		"\t\tdest = RTD_BLACKHOLE;\n"
	if !strings.Contains(filter, want) {
		t.Errorf("the IPv4 channel honours the blackhole form of every policy it calls, want:\n%s\ngot:\n%s", want, filter)
	}
	if strings.Contains(filter, "V6_HYGIENE") {
		t.Errorf("an IPv6-only policy is no part of this channel:\n%s", filter)
	}
	if strings.Contains(cfg, "bh_V6_HYGIENE") {
		t.Errorf("no channel calls an IPv6-only blackhole form:\n%s", cfg)
	}
}
