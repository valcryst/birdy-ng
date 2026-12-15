//go:build integration

package render

import (
	"context"
	"database/sql"
	"testing"

	"github.com/valcryst/birdy-ng/internal/store"
)

// customerChain is the shape RFC 7999 blackholing is meant for: CUST_IN opts
// in and carries the hygiene checks, CUST_PFX is the customer's allow-list.
func customerChain() (Input, store.Peer) {
	in := baseInput()
	in.PrefixSets = append(bogonSets(), store.PrefixSet{
		ID: 30, Name: "CUST_PFX", Family: store.FamilyV4,
		Entries: []store.PrefixEntry{{Prefix: "203.0.113.0/24"}, {Prefix: "198.51.100.0/24", Modifier: "{24,24}"}},
	})
	custIn := store.Policy{ID: 1, Name: "CUST_IN", Direction: store.DirImport,
		DefaultRoute: store.DefaultReject, MinLenV4: 8, MaxLenV4: 24, MinLenV6: 12, MaxLenV6: 48,
		RejectBogonPrefixes: true, RejectOwnASN: true, BogonASNs: store.BogonASNsAll, AcceptBlackhole: true}
	custPfx := store.Policy{ID: 2, Name: "CUST_PFX", Direction: store.DirImport,
		DefaultRoute: store.DefaultReject, AcceptOnlySetID: sql.NullInt64{Int64: 30, Valid: true}}
	in.Policies = []store.Policy{custIn, custPfx}
	p := ebgpPeer()
	p.Role = store.RoleCustomer
	p.ImportPolicies = []store.Policy{custIn, custPfx}
	in.Peers = []store.Peer{p}
	return in, p
}

// The blackhole branch is the one place the generated import filter nests an
// if/else and the one place a policy has a second form: both must load in BIRD,
// for an IPv4 and an IPv6 session.
func TestIntegrationBlackholeChainParsesInBird(t *testing.T) {
	in, p := customerChain()
	v6 := p
	v6.ID, v6.Name, v6.NeighborIP = 2, "edge_v6", "2001:db8::1"
	in.Peers = append(in.Peers, v6)
	cfg := mustRender(t, in)

	res := Check(context.Background(), "bird", cfg)
	if res.Skipped != "" {
		t.Skipf("bird not available: %s", res.Skipped)
	}
	if !res.OK {
		t.Fatalf("bird -p rejected the blackhole chain:\n%s\n\n--- config ---\n%s", res.Output, cfg)
	}
}
