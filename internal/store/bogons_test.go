package store

import (
	"slices"
	"testing"
)

func TestBogonASNsSeededAndReplaceable(t *testing.T) {
	s := openTest(t)

	list, err := s.ListBogonASNs()
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != len(DefaultBogonASNs()) {
		t.Fatalf("defaults not seeded: %d entries", len(list))
	}
	var private int
	for _, b := range list {
		if b.Private {
			private++
		}
	}
	if private != 2 {
		t.Errorf("want 2 private ranges seeded, got %d", private)
	}

	if err := s.ReplaceBogonASNs([]BogonASN{{Low: 7, High: 9, Note: "mine"}}); err != nil {
		t.Fatal(err)
	}
	list, _ = s.ListBogonASNs()
	if len(list) != 1 || list[0].Low != 7 || list[0].Note != "mine" {
		t.Errorf("replace did not stick: %+v", list)
	}
}

// The bogon sets are named by generated filters; deleting one would produce a
// config that references a define which does not exist.
func TestSystemPrefixSetsCannotBeDeleted(t *testing.T) {
	s := openTest(t)
	for _, name := range []string{BogonSetV4, BogonSetV6} {
		ps, err := s.GetPrefixSetByName(name)
		if err != nil {
			t.Fatalf("%s missing: %v", name, err)
		}
		if !ps.System {
			t.Errorf("%s should be a system set", name)
		}
		if err := s.DeletePrefixSet(ps.ID); err == nil {
			t.Errorf("%s must not be deletable", name)
		}
	}
}

func TestSystemPrefixSetsAreNotSelectable(t *testing.T) {
	s := openTest(t)
	if _, err := s.CreatePrefixSet(PrefixSet{
		Name: "MY_AGGREGATES", Family: FamilyV4, Entries: []PrefixEntry{{Prefix: "192.0.2.0/24"}},
	}); err != nil {
		t.Fatal(err)
	}
	sets, err := s.ListSelectablePrefixSets()
	if err != nil {
		t.Fatal(err)
	}
	for _, ps := range sets {
		if ps.System {
			t.Errorf("%s is a system set and must not be offered in a picker", ps.Name)
		}
	}
	// The seeded ANNOUNCE_* sets are selectable too; only the bogons are hidden.
	var names []string
	for _, ps := range sets {
		names = append(names, ps.Name)
	}
	for _, want := range []string{"MY_AGGREGATES", "ANNOUNCE_V4", "ANNOUNCE_V6"} {
		if !slices.Contains(names, want) {
			t.Errorf("%s should be selectable, got %v", want, names)
		}
	}
}

func TestGetBogonSet(t *testing.T) {
	s := openTest(t)
	v4, err := s.GetBogonSet(FamilyV4)
	if err != nil || v4.Name != BogonSetV4 || len(v4.Entries) == 0 {
		t.Errorf("v4 bogon set: %+v %v", v4, err)
	}
	v6, err := s.GetBogonSet(FamilyV6)
	if err != nil || v6.Name != BogonSetV6 || len(v6.Entries) == 0 {
		t.Errorf("v6 bogon set: %+v %v", v6, err)
	}
}
