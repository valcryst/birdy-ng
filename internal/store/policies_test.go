package store

import (
	"database/sql"
	"testing"
)

func importPolicyForFamilies(families string) Policy {
	return Policy{
		Name: "IMPORT_CUST", DefaultRoute: DefaultReject,
		BogonASNs: BogonASNsOff, Families: families,
	}
}

// Mutation: drop the column from the CREATE or from the UPDATE and the reload
// comes back as both, which is what every row predating the column means.
func TestPolicyFamiliesRoundTrip(t *testing.T) {
	s := openTest(t)
	pol := importPolicyForFamilies(FamilyV4)
	if _, err := s.CreatePolicy(pol); err != nil {
		t.Fatal(err)
	}

	created, err := s.GetPolicyByName("IMPORT_CUST")
	if err != nil {
		t.Fatal(err)
	}
	if created.Families != FamilyV4 {
		t.Fatalf("Families after create = %q, want %q", created.Families, FamilyV4)
	}

	created.Families = FamilyV6
	if err := s.UpdatePolicy(created); err != nil {
		t.Fatal(err)
	}
	updated, err := s.GetPolicyByName("IMPORT_CUST")
	if err != nil {
		t.Fatal(err)
	}
	if updated.Families != FamilyV6 {
		t.Fatalf("Families after update = %q, want %q", updated.Families, FamilyV6)
	}
}

// A policy has no direction of its own: the same row can stand in an import and
// an export chain at once, and reopening it returns the same explicit rules.
func TestNeutralPolicyInBothChainsOfPeerAndTemplate(t *testing.T) {
	s := openTest(t)
	pol := Policy{
		Name: "NEUTRAL_TAG", DefaultRoute: DefaultReject, BogonASNs: BogonASNsOff, ROV: ROVOff,
		MatchCommunity: "65000:666", MatchCommunityAction: MatchCommunityReject,
		AnnounceFromCustomer: true,
	}
	if errs := pol.Validate(); len(errs) != 0 {
		t.Fatalf("fixture validate: %v", errs)
	}
	id, err := s.CreatePolicy(pol)
	if err != nil {
		t.Fatal(err)
	}

	peerID, err := s.CreatePeer(validPeer())
	if err != nil {
		t.Fatal(err)
	}
	if err := s.SetPeerPolicies(peerID, []int64{id}, []int64{id}); err != nil {
		t.Fatalf("SetPeerPolicies: %v", err)
	}
	imports, exports, err := s.PeerPolicies(peerID)
	if err != nil {
		t.Fatal(err)
	}
	if len(imports) != 1 || imports[0].ID != id || len(exports) != 1 || exports[0].ID != id {
		t.Fatalf("same policy in both chains: imports=%+v exports=%+v", imports, exports)
	}
	got, err := s.GetPolicyByName("NEUTRAL_TAG")
	if err != nil {
		t.Fatal(err)
	}
	if got.MatchCommunity != "65000:666" || got.MatchCommunityAction != MatchCommunityReject || !got.AnnounceFromCustomer {
		t.Errorf("reopened policy lost its explicit rules: %+v", got)
	}

	tmpl := PeerTemplate{Name: "IX_NEUTRAL", Role: RoleIXPeer, ImportLimitAction: "restart"}
	if errs := tmpl.Validate(); len(errs) != 0 {
		t.Fatalf("template validate: %v", errs)
	}
	tmplID, err := s.CreatePeerTemplate(tmpl, []int64{id}, []int64{id})
	if err != nil {
		t.Fatalf("CreatePeerTemplate: %v", err)
	}
	stored, err := s.GetPeerTemplate(tmplID)
	if err != nil {
		t.Fatal(err)
	}
	if len(stored.ImportPolicies) != 1 || stored.ImportPolicies[0].ID != id ||
		len(stored.ExportPolicies) != 1 || stored.ExportPolicies[0].ID != id {
		t.Fatalf("template chains should hold the same policy twice: %+v", stored)
	}
	if usage, err := s.TemplatePolicyUsage(); err != nil || usage[id] != 1 {
		t.Errorf("a template assigning the policy in both chains counts once: %v %v", usage, err)
	}
}

func TestPolicyMatchCommunityNeedsExplicitAction(t *testing.T) {
	s := openTest(t)
	pol := Policy{Name: "NEEDS_ACTION", BogonASNs: BogonASNsOff, ROV: ROVOff, MatchCommunity: "65000:666"}
	if errs := pol.Validate(); errs["matchCommunityAction"] == "" {
		t.Fatal("a community match without an action must be refused")
	}
	pol.MatchCommunityAction = MatchCommunityAccept
	if _, err := s.CreatePolicy(pol); err != nil {
		t.Fatal(err)
	}
	// An empty match drops a stale action rather than storing a rule without effect.
	empty := Policy{Name: "NO_MATCH", BogonASNs: BogonASNsOff, ROV: ROVOff, MatchCommunityAction: MatchCommunityReject}
	if errs := empty.Validate(); len(errs) != 0 || empty.MatchCommunityAction != "" {
		t.Fatalf("empty match: errs=%v action=%q", errs, empty.MatchCommunityAction)
	}
}

func tableHasColumn(t *testing.T, db *sql.DB, table, column string) bool {
	t.Helper()
	rows, err := db.Query(`PRAGMA table_info(` + table + `)`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	for rows.Next() {
		var (
			cid, notnull, pk int
			name, ctype      string
			dflt             sql.NullString
		)
		if err := rows.Scan(&cid, &name, &ctype, &notnull, &dflt, &pk); err != nil {
			t.Fatal(err)
		}
		if name == column {
			return true
		}
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return false
}

func TestPolicyTableStoresNoDirection(t *testing.T) {
	s := openTest(t)
	if tableHasColumn(t, s.db, "policies", "direction") {
		t.Fatal("policies must not store a direction")
	}
	for _, table := range []string{"peer_policies", "template_policies"} {
		if !tableHasColumn(t, s.db, table, "direction") {
			t.Errorf("%s must store the assignment direction", table)
		}
	}
}
