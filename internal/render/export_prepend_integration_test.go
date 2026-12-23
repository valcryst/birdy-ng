//go:build integration

package render

import (
	"strings"
	"testing"

	"github.com/valcryst/birdy-ng/internal/store"
)

func exportPrependBirdConfig(t *testing.T, cfg string) string {
	t.Helper()
	return "router id 192.0.2.1;\n" +
		"define LOCAL_ASN = 65551;\n" +
		"define BOGON_ASNS = [ 65551 ];\n" +
		"protocol device {}\n" +
		"ipv4 table t4;\n" +
		"ipv4 table seed4;\n" +
		"protocol static src4 {\n" +
		"\tipv4;\n" +
		"\troute 198.51.100.0/24 blackhole;\n" +
		"\troute 198.51.101.0/24 blackhole;\n" +
		"\troute 198.51.102.0/24 blackhole;\n" +
		"}\n\n" +
		"filter seed_path {\n" +
		"\tbgp_path.prepend(15169);\n" +
		"\tif net = 198.51.100.0/24 then bgp_community.add((65000, 666));\n" +
		"\tif net = 198.51.101.0/24 then {\n" +
		"\t\tbgp_community.add((65000, 200));\n" +
		"\t\tbgp_community.add((65000, 999));\n" +
		"\t}\n" +
		"\taccept;\n" +
		"}\n\n" +
		"protocol pipe seed_pipe {\n" +
		"\ttable seed4;\n" +
		"\tpeer table master4;\n" +
		"\timport filter seed_path;\n" +
		"\texport none;\n" +
		"}\n\n" +
		block(t, cfg, "function VETO_TAGGED_v4") + "\n}\n\n" +
		block(t, cfg, "function CHECK_AND_PERMIT_v4") + "\n}\n\n" +
		block(t, cfg, "function VETO_AFTER_PERMIT_v4") + "\n}\n\n" +
		block(t, cfg, "filter ebgp_out_edge_v4") + "\n}\n\n" +
		"protocol pipe export_pipe {\n" +
		"\ttable seed4;\n" +
		"\tpeer table t4;\n" +
		"\timport none;\n" +
		"\texport filter ebgp_out_edge_v4;\n" +
		"}\n"
}

func TestIntegrationExportPrependRunsAfterPolicyChecks(t *testing.T) {
	veto := store.Policy{
		ID: 1, Name: "VETO_TAGGED",
		MatchCommunity: "65000:666", MatchCommunityAction: store.MatchCommunityReject,
	}
	permit := store.Policy{
		ID: 2, Name: "CHECK_AND_PERMIT",
		RejectOwnASN: true, MaxASPathLen: 1, BogonASNs: store.BogonASNsAll,
		MatchCommunity: "65000:200", MatchCommunityAction: store.MatchCommunityAccept,
	}
	afterVeto := store.Policy{
		ID: 3, Name: "VETO_AFTER_PERMIT",
		MatchCommunity: "65000:999", MatchCommunityAction: store.MatchCommunityReject,
	}
	in := baseInput()
	in.Policies = []store.Policy{veto, permit, afterVeto}
	p := ebgpPeer()
	p.PrependCount, p.Drained, p.ExportCommunities = 2, true, "65000:777"
	p.ExportPolicies = []store.Policy{veto, permit, afterVeto}
	in.Peers = []store.Peer{p}
	cfg := mustRender(t, in)

	out := runFilterTable(t, exportPrependBirdConfig(t, cfg))
	if !strings.Contains(out, "198.51.101.0/24") {
		t.Fatalf("the permitted route must be exported after its checks pass:\n%s", out)
	}
	if strings.Contains(out, "198.51.100.0/24") {
		t.Fatalf("a terminal veto before the permit must reject the route:\n%s", out)
	}
	if strings.Contains(out, "198.51.102.0/24") {
		t.Fatalf("a route no policy permits must be rejected:\n%s", out)
	}
	if !strings.Contains(out, "bgp_path: 65551 65551 15169") {
		t.Fatalf("the explicit prepends must run once after the policy permit:\n%s", out)
	}
	for _, community := range []string{"(65000,200)", "(65000,777)", "(65000,999)", "(65535,0)"} {
		if !strings.Contains(out, community) {
			t.Fatalf("drain and export community %s must remain on the permitted route:\n%s", community, out)
		}
	}
}
