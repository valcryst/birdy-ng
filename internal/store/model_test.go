package store

import (
	"database/sql"
	"testing"
)

func validPeer() Peer {
	return Peer{
		Name: "edge_v4", Role: RoleUpstream, Enabled: true, EnforceFirstAS: true,
		NeighborIP: "198.51.100.1", RemoteASN: 64497, ImportLimitAction: "restart",
	}
}

func TestPeerCRUD(t *testing.T) {
	s := openTest(t)

	id, err := s.CreatePeer(validPeer())
	if err != nil {
		t.Fatalf("CreatePeer: %v", err)
	}
	got, err := s.GetPeerByName("edge_v4")
	if err != nil {
		t.Fatalf("GetPeerByName: %v", err)
	}
	if got.Name != "edge_v4" || got.RemoteASN != 64497 || !got.Enabled {
		t.Errorf("round trip mismatch: %+v", got)
	}

	got.Description = "transit"
	got.TransportEndpoint = "198.51.100.200"
	got.Enabled = false
	if err := s.UpdatePeer(got); err != nil {
		t.Fatalf("UpdatePeer: %v", err)
	}
	again, _ := s.GetPeerByName("edge_v4")
	if again.Description != "transit" || again.Enabled || again.TransportEndpoint != "198.51.100.200" {
		t.Errorf("update did not stick: %+v", again)
	}

	peers, err := s.ListPeers()
	if err != nil || len(peers) != 1 {
		t.Fatalf("ListPeers: %v, %d peers", err, len(peers))
	}

	if err := s.DeletePeer(id); err != nil {
		t.Fatalf("DeletePeer: %v", err)
	}
	if _, err := s.GetPeerByName("edge_v4"); err != ErrNotFound {
		t.Errorf("expected ErrNotFound, got %v", err)
	}
	if err := s.DeletePeer(id); err != ErrNotFound {
		t.Errorf("deleting twice should report ErrNotFound, got %v", err)
	}
}

func TestPeerNameIsUnique(t *testing.T) {
	s := openTest(t)
	if _, err := s.CreatePeer(validPeer()); err != nil {
		t.Fatal(err)
	}
	if _, err := s.CreatePeer(validPeer()); err == nil {
		t.Error("duplicate peer name should violate the unique constraint")
	}
}

func TestStarterPackIsSeeded(t *testing.T) {
	s := openTest(t)
	sets, err := s.ListPrefixSets()
	if err != nil {
		t.Fatal(err)
	}
	byName := map[string]PrefixSet{}
	for _, ps := range sets {
		byName[ps.Name] = ps
	}
	for _, name := range []string{"BOGONS_V4", "BOGONS_V6"} {
		ps, ok := byName[name]
		if !ok {
			t.Fatalf("%s not seeded", name)
		}
		if !ps.Builtin {
			t.Errorf("%s should be tagged builtin", name)
		}
		if len(ps.Entries) == 0 {
			t.Errorf("%s has no entries", name)
		}
		// Every seeded entry must survive its own validator.
		if errs := ps.Validate(); len(errs) != 0 {
			t.Errorf("seeded %s does not validate: %v", name, errs)
		}
	}
	if len(byName["BOGONS_V4"].Entries) != len(bogonsV4) {
		t.Error("v4 bogon entry count mismatch")
	}
}

func TestSeedIsIdempotent(t *testing.T) {
	s := openTest(t)
	before, _ := s.ListPrefixSets()
	// migrate() runs on every Open; reopening must not duplicate the pack.
	if err := migrate(s.db); err != nil {
		t.Fatal(err)
	}
	after, _ := s.ListPrefixSets()
	if len(before) != len(after) {
		t.Errorf("seeding ran twice: %d -> %d sets", len(before), len(after))
	}
}

func TestPrefixSetCRUD(t *testing.T) {
	s := openTest(t)

	ps := PrefixSet{
		Name: "MY_AGGREGATES", Description: "ours", Family: FamilyV4, Originate: true,
		Entries: []PrefixEntry{{Prefix: "192.0.2.0/24"}, {Prefix: "198.51.100.0/24", Modifier: "+"}},
	}
	id, err := s.CreatePrefixSet(ps)
	if err != nil {
		t.Fatalf("CreatePrefixSet: %v", err)
	}
	got, err := s.GetPrefixSet(id)
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Entries) != 2 || got.Entries[1].Modifier != "+" || !got.Originate {
		t.Errorf("round trip mismatch: %+v", got)
	}
	if got.Builtin {
		t.Error("user-created sets must not be builtin")
	}

	// Entries are replaced wholesale, and order is preserved.
	got.Entries = []PrefixEntry{{Prefix: "203.0.113.0/24"}}
	if err := s.UpdatePrefixSet(got); err != nil {
		t.Fatal(err)
	}
	again, _ := s.GetPrefixSet(id)
	if len(again.Entries) != 1 || again.Entries[0].Prefix != "203.0.113.0/24" {
		t.Errorf("entries not replaced: %+v", again.Entries)
	}

	if err := s.DeletePrefixSet(id); err != nil {
		t.Fatal(err)
	}
	if _, err := s.GetPrefixSet(id); err != ErrNotFound {
		t.Errorf("expected ErrNotFound, got %v", err)
	}
}

// Deleting a set a policy names would quietly turn "announce these prefixes"
// into "announce nothing" on the next render.
func TestDeletePrefixSetInUseIsRefused(t *testing.T) {
	s := openTest(t)
	setID, err := s.CreatePrefixSet(PrefixSet{
		Name: "MY_AGGREGATES", Family: FamilyV4, Entries: []PrefixEntry{{Prefix: "192.0.2.0/24"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	polID, err := s.CreatePolicy(Policy{
		Name: "EXPORT_MINE", SetIDs: []int64{setID},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.DeletePrefixSet(setID); err == nil {
		t.Fatal("deleting a set that a policy announces must be refused")
	}
	if err := s.DeletePolicy(polID); err != nil {
		t.Fatal(err)
	}
	if err := s.DeletePrefixSet(setID); err != nil {
		t.Errorf("delete after last reference removed: %v", err)
	}
}

// An accept-only set is just as load-bearing: dropping it would turn
// "accept only these prefixes" into "accept anything".
func TestDeletePrefixSetUsedAsAcceptOnlyIsRefused(t *testing.T) {
	s := openTest(t)
	setID, err := s.CreatePrefixSet(PrefixSet{
		Name: "CUST_A", Family: FamilyV4, Entries: []PrefixEntry{{Prefix: "192.0.2.0/24"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.CreatePolicy(Policy{
		Name: "IMPORT_CUST_A", DefaultRoute: DefaultReject,
		BogonASNs: BogonASNsOff, AcceptOnlySetID: sql.NullInt64{Int64: setID, Valid: true},
	}); err != nil {
		t.Fatal(err)
	}
	if err := s.DeletePrefixSet(setID); err == nil {
		t.Error("deleting an accept-only set must be refused")
	}
}

func TestPrefixEntriesCascadeOnDelete(t *testing.T) {
	s := openTest(t)
	id, err := s.CreatePrefixSet(PrefixSet{
		Name: "TMP", Family: FamilyV4, Entries: []PrefixEntry{{Prefix: "192.0.2.0/24"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.DeletePrefixSet(id); err != nil {
		t.Fatal(err)
	}
	var n int
	if err := s.db.QueryRow(`SELECT COUNT(*) FROM prefix_set_entries WHERE set_id = ?`, id).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 0 {
		t.Errorf("%d orphaned entries left behind", n)
	}
}

func TestPeerBFDTimersPersist(t *testing.T) {
	s := openTest(t)
	p := validPeer()
	p.BFD, p.BFDInterval, p.BFDMultiplier = true, 300, 10
	if _, err := s.CreatePeer(p); err != nil {
		t.Fatalf("CreatePeer: %v", err)
	}
	got, err := s.GetPeerByName("edge_v4")
	if err != nil {
		t.Fatalf("GetPeerByName: %v", err)
	}
	if !got.BFD || got.BFDInterval != 300 || got.BFDMultiplier != 10 {
		t.Errorf("BFD timers did not round-trip: %+v", got)
	}

	got.BFDInterval, got.BFDMultiplier = 1000, 3
	if err := s.UpdatePeer(got); err != nil {
		t.Fatalf("UpdatePeer: %v", err)
	}
	peers, err := s.ListPeers()
	if err != nil || len(peers) != 1 {
		t.Fatalf("ListPeers: %v, %d peers", err, len(peers))
	}
	if peers[0].BFDInterval != 1000 || peers[0].BFDMultiplier != 3 {
		t.Errorf("BFD timer update did not stick: %+v", peers[0])
	}
}
