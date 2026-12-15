package store

import "testing"

func importPolicyForFamilies(families string) Policy {
	return Policy{
		Name: "IMPORT_CUST", Direction: DirImport, DefaultRoute: DefaultReject,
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
