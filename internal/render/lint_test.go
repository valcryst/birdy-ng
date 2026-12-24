package render

import (
	"database/sql"
	"strings"
	"testing"

	"github.com/valcryst/birdy-ng/internal/store"
)

func hasLintWarning(ws []Warning, severity, peer, substr string) bool {
	for _, w := range ws {
		if w.Severity == severity && w.Peer == peer && strings.Contains(w.Message, substr) {
			return true
		}
	}
	return false
}

// Export diagnostics have to look at the channel family and at iBGP chains too,
// while an import-only permit set is not an announcement.
func TestLintExportChainIsCheckedPerFamilyAndForIBGP(t *testing.T) {
	t.Run("IPv6-only permit on an IPv4 peer", func(t *testing.T) {
		in := baseInput()
		in.PrefixSets = bogonSets()
		permit := store.Policy{
			ID: 1, Name: "PERMIT_V6", Families: store.FamilyV6,
			AnnounceFromCustomer: true, BogonASNs: store.BogonASNsOff, ROV: store.ROVOff,
		}
		p := ebgpPeer()
		p.ImportPolicies = []store.Policy{sanityPolicy()}
		p.ExportPolicies = []store.Policy{permit}
		in.Policies = []store.Policy{sanityPolicy(), permit}
		in.Peers = []store.Peer{p}
		if !hasLintWarning(Lint(in), SeverityDanger, p.Name, "export chain permits a route on its ipv4 channel") {
			t.Errorf("a v6 permit must not satisfy an IPv4 export chain: %+v", Lint(in))
		}
	})

	t.Run("veto-only iBGP export chain", func(t *testing.T) {
		in := baseInput()
		in.PrefixSets = bogonSets()
		veto := store.Policy{
			ID: 1, Name: "VETO_ONLY", BogonASNs: store.BogonASNsOff, ROV: store.ROVOff,
			MatchCommunity: "65000:666", MatchCommunityAction: store.MatchCommunityReject,
		}
		p := ebgpPeer()
		p.Name, p.Role, p.RemoteASN, p.NeighborIP = "core_v4", store.RoleIBGP, in.LocalASN, "192.0.2.9"
		p.ImportPolicies = []store.Policy{sanityPolicy()}
		p.ExportPolicies = []store.Policy{veto}
		in.Policies = []store.Policy{sanityPolicy(), veto}
		in.Peers = []store.Peer{p}
		if !hasLintWarning(Lint(in), SeverityDanger, p.Name, "export chain permits a route on its ipv4 channel") {
			t.Errorf("an iBGP export chain that permits nothing must warn: %+v", Lint(in))
		}
	})

	t.Run("import-only permit set is not an announcement", func(t *testing.T) {
		in := baseInput()
		in.PrefixSets = append(bogonSets(), store.PrefixSet{
			ID: 3, Name: "AGGREGATE", Family: store.FamilyV4,
			Entries: []store.PrefixEntry{{Prefix: "198.51.100.0/24", Modifier: "+"}},
		})
		pol := store.Policy{
			ID: 5, Name: "IMPORT_AGGONLY", SetIDs: []int64{3},
			BogonASNs: store.BogonASNsOff, ROV: store.ROVOff,
		}
		p := ebgpPeer()
		p.ImportPolicies = []store.Policy{pol}
		in.Policies = []store.Policy{pol}
		in.Peers = []store.Peer{p}
		for _, w := range Lint(in) {
			if strings.Contains(w.Message, "more-specifics") || strings.Contains(w.Message, "announces") {
				t.Errorf("an import-only permit set must not be reported as announced: %+v", w)
			}
		}
	})

	t.Run("veto plus permit export chain", func(t *testing.T) {
		in := baseInput()
		in.PrefixSets = bogonSets()
		veto := store.Policy{
			ID: 1, Name: "VETO_ONLY", BogonASNs: store.BogonASNsOff, ROV: store.ROVOff,
			MatchCommunity: "65000:666", MatchCommunityAction: store.MatchCommunityReject,
		}
		permit := store.Policy{
			ID: 2, Name: "PERMIT_CUSTOMERS", BogonASNs: store.BogonASNsOff, ROV: store.ROVOff,
			AnnounceFromCustomer: true,
		}
		p := ebgpPeer()
		p.ImportPolicies = []store.Policy{sanityPolicy()}
		p.ExportPolicies = []store.Policy{veto, permit}
		in.Policies = []store.Policy{sanityPolicy(), veto, permit}
		in.Peers = []store.Peer{p}
		if hasLintWarning(Lint(in), SeverityDanger, p.Name, "export chain permits a route") {
			t.Errorf("a veto plus a permitting policy must satisfy the export chain: %+v", Lint(in))
		}
	})

	t.Run("export-assigned permit set with modifier still warns", func(t *testing.T) {
		in := baseInput()
		in.PrefixSets = append(bogonSets(), store.PrefixSet{
			ID: 3, Name: "AGGREGATE", Family: store.FamilyV4,
			Entries: []store.PrefixEntry{{Prefix: "198.51.100.0/24", Modifier: "+"}},
		})
		pol := store.Policy{
			ID: 5, Name: "EXPORT_AGG", SetIDs: []int64{3},
			BogonASNs: store.BogonASNsOff, ROV: store.ROVOff,
		}
		p := ebgpPeer()
		p.ImportPolicies = []store.Policy{sanityPolicy()}
		p.ExportPolicies = []store.Policy{pol}
		in.Policies = []store.Policy{sanityPolicy(), pol}
		in.Peers = []store.Peer{p}
		if !hasLintWarning(Lint(in), SeverityWarn, "", "more-specifics") {
			t.Errorf("an export-assigned set with a modifier must warn: %+v", Lint(in))
		}
	})
}

func TestLintExportChainOrderAroundAcceptOnlyVeto(t *testing.T) {
	disabled := store.PrefixSet{ID: 3, Name: "CLOSED_V4", Family: store.FamilyV4, Disabled: true, Entries: []store.PrefixEntry{{Prefix: "198.51.100.0/24"}}}
	permit := store.Policy{ID: 11, Name: "PERMIT_CUSTOMERS", BogonASNs: store.BogonASNsOff, ROV: store.ROVOff, AnnounceFromCustomer: true}
	acceptOnly := func(id int64, name string, setID int64, alsoPermits bool) store.Policy {
		return store.Policy{ID: id, Name: name, AcceptOnlySetID: sql.NullInt64{Int64: setID, Valid: true}, AnnounceFromCustomer: alsoPermits, BogonASNs: store.BogonASNsOff, ROV: store.ROVOff}
	}
	tests := []struct {
		name     string
		prefixes []store.PrefixSet
		chain    []store.Policy
		wantText string
		wantWarn bool
	}{
		{
			name:     "disabled set vetoes its own permit and a later permit",
			prefixes: []store.PrefixSet{disabled},
			chain:    []store.Policy{acceptOnly(10, "CLOSED", disabled.ID, true), permit},
			wantText: "Export policy CLOSED rejects every route unconditionally on its ipv4 channel, so this session announces nothing. Fix that policy's accept-only prefix set or remove it from this chain.", wantWarn: true,
		},
		{
			name:     "other-family set vetoes before a later permit",
			prefixes: []store.PrefixSet{{ID: 5, Name: "CUSTOMER_V6", Family: store.FamilyV6, Entries: []store.PrefixEntry{{Prefix: "2001:db8::/32"}}}},
			chain:    []store.Policy{acceptOnly(10, "V6_ONLY_GATE", 5, false), permit},
			wantText: "Export policy V6_ONLY_GATE rejects every route unconditionally on its ipv4 channel, so this session announces nothing. Fix that policy's accept-only prefix set or remove it from this chain.", wantWarn: true,
		},
		{
			name:     "usable same-family set falls through to a permit before a later veto",
			prefixes: []store.PrefixSet{{ID: 4, Name: "CUSTOMER_V4", Family: store.FamilyV4, Entries: []store.PrefixEntry{{Prefix: "198.51.100.0/24"}}}, disabled},
			chain:    []store.Policy{acceptOnly(10, "ALLOW_LIST", 4, false), permit, acceptOnly(12, "LATER_VETO", disabled.ID, false)},
			wantText: "on its ipv4 channel", wantWarn: false,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			in := baseInput()
			in.PrefixSets = append(bogonSets(), tt.prefixes...)
			p := ebgpPeer()
			p.ImportPolicies = []store.Policy{sanityPolicy()}
			p.ExportPolicies = tt.chain
			in.Policies = append([]store.Policy{sanityPolicy()}, tt.chain...)
			in.Peers = []store.Peer{p}
			ws := Lint(in)
			if got := hasLintWarning(ws, SeverityDanger, p.Name, tt.wantText); got != tt.wantWarn || hasLintWarning(ws, SeverityDanger, p.Name, "Attach a permit rule") {
				t.Errorf("warning = %v, want %v: %+v", got, tt.wantWarn, ws)
			}
		})
	}
}
