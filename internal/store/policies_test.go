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

// Mutation: accept any non-empty value and a hand-written row or API caller saves a
// scope no renderer understands, which then renders no function at all.
func TestPolicyFamiliesRefuseAnUnknownScope(t *testing.T) {
	pol := importPolicyForFamilies("ipv4,ipv6")
	if got := pol.Validate()["families"]; got != PolicyFamiliesProblem {
		t.Errorf("Validate[families] = %q, want %q", got, PolicyFamiliesProblem)
	}
}

// Mutation: drop the scope check on the length windows and a v4-scoped policy
// carries a v6 bound that no filter ever reads, which looks like a check in force.
func TestPolicyFamiliesRefuseAWindowOfASwitchedOffFamily(t *testing.T) {
	tests := []struct {
		name                               string
		families                           string
		minLen4, maxLen4, minLen6, maxLen6 int
		field                              string
		want                               string
	}{
		{
			name: "IPv6 window on a v4-scoped policy", families: FamilyV4,
			minLen6: 32, maxLen6: 48,
			field: "lenV6", want: "IPv6 is switched off for this policy.",
		},
		{
			name: "IPv4 window on a v6-scoped policy", families: FamilyV6,
			minLen4: 8, maxLen4: 24,
			field: "lenV4", want: "IPv4 is switched off for this policy.",
		},
		{
			name: "both families accept both windows", families: FamiliesBoth,
			minLen4: 8, maxLen4: 24, minLen6: 32, maxLen6: 48,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			pol := importPolicyForFamilies(tt.families)
			pol.MinLenV4, pol.MaxLenV4 = tt.minLen4, tt.maxLen4
			pol.MinLenV6, pol.MaxLenV6 = tt.minLen6, tt.maxLen6

			errs := pol.Validate()
			if tt.want == "" {
				if len(errs) > 0 {
					t.Fatalf("Validate = %v, want no errors", errs)
				}
				return
			}
			if got := errs[tt.field]; got != tt.want {
				t.Errorf("Validate[%q] = %q, want %q", tt.field, got, tt.want)
			}
		})
	}
}
