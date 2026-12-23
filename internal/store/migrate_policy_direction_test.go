package store_test

import (
	"database/sql"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	birdconf "github.com/valcryst/birdy-ng/internal/render"
	"github.com/valcryst/birdy-ng/internal/renderinput"
	"github.com/valcryst/birdy-ng/internal/store"
)

// A v44 database carried a direction on every policy and ignored the other
// half's columns. Migration has to make the ignored values explicit no-ops and
// turn the derived MatchCommunity action and chain side into stored data,
// without reordering either chain.
func TestMigrateV44PolicyDirectionToExplicitAssignments(t *testing.T) {
	path := filepath.Join(t.TempDir(), "v44.db")
	st, err := store.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := st.SaveSettings(store.Settings{
		RouterID: "192.0.2.1", LocalASN: sql.NullInt64{Int64: 65551, Valid: true},
		BirdSocketPath: "/run/bird/bird.ctl", ListenAddr: "127.0.0.1:8080",
	}); err != nil {
		t.Fatal(err)
	}
	announceSetID, err := st.CreatePrefixSet(store.PrefixSet{
		Name: "LEGACY_ANNOUNCE", Family: store.FamilyV4,
		Entries: []store.PrefixEntry{{Prefix: "198.51.100.0/24"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	// The import chain's positions deliberately contradict its alphabetical
	// order, and its first policy is an old default-route guard that must not
	// become an early accept hiding the later veto.
	importOnly := store.Policy{
		Name: "IMPORT_ONLY", DefaultRoute: store.DefaultOnly,
		BogonASNs: store.BogonASNsOff, ROV: store.ROVOff,
	}
	importLater := store.Policy{
		Name: "IMPORT_LATER", DefaultRoute: store.DefaultReject,
		BogonASNs: store.BogonASNsOff, ROV: store.ROVOff,
		MatchCommunity: "65000:666", MatchCommunityAction: store.MatchCommunityReject,
	}
	// The export chain also runs against alphabetical order.
	exportFirst := store.Policy{
		Name: "Z_EXPORT_FIRST", AnnounceFromCustomer: true,
		RejectBogonPrefixes: false, BogonASNs: store.BogonASNsOff, ROV: store.ROVOff,
		MatchCommunity: "65000:100", MatchCommunityAction: store.MatchCommunityAccept,
	}
	exportSecond := store.Policy{
		Name: "A_EXPORT_SECOND", AnnounceDefault: true,
		BogonASNs: store.BogonASNsOff, ROV: store.ROVOff,
		MatchCommunity: "65000:200", MatchCommunityAction: store.MatchCommunityAccept,
	}
	ids := map[string]int64{}
	for _, pol := range []store.Policy{importOnly, importLater, exportFirst, exportSecond} {
		id, err := st.CreatePolicy(pol)
		if err != nil {
			t.Fatal(err)
		}
		ids[pol.Name] = id
	}
	peerID, err := st.CreatePeer(store.Peer{
		Name: "edge_v4", Role: store.RoleUpstream, Enabled: true, EnforceFirstAS: true,
		NeighborIP: "198.51.100.1", RemoteASN: 64497, ImportLimitAction: "restart",
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := st.SetPeerPolicies(peerID,
		[]int64{ids["IMPORT_ONLY"], ids["IMPORT_LATER"]},
		[]int64{ids["Z_EXPORT_FIRST"], ids["A_EXPORT_SECOND"]}); err != nil {
		t.Fatal(err)
	}
	tmpl := store.PeerTemplate{Name: "LEGACY_TMPL", Role: store.RoleIXPeer, ImportLimitAction: "restart"}
	tmplID, err := st.CreatePeerTemplate(tmpl,
		[]int64{ids["IMPORT_ONLY"], ids["IMPORT_LATER"]},
		[]int64{ids["Z_EXPORT_FIRST"], ids["A_EXPORT_SECOND"]})
	if err != nil {
		t.Fatal(err)
	}
	if err := st.Close(); err != nil {
		t.Fatal(err)
	}

	raw, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	for _, stmt := range []string{
		`ALTER TABLE policies ADD COLUMN direction TEXT NOT NULL DEFAULT 'import'`,
		`ALTER TABLE policies DROP COLUMN match_community_action`,
		`UPDATE policies SET direction = 'export',
			default_route = 'reject', min_len_v4 = 8, max_len_v4 = 24, min_len_v6 = 12, max_len_v6 = 48,
			reject_own_asn = 1, max_as_path_len = 64, bogon_asns = 'all', set_local_pref = 200
			WHERE name LIKE '%_EXPORT_%'`,
		`UPDATE policies SET direction = 'import' WHERE name LIKE 'IMPORT_%'`,
		`UPDATE policies SET direction = 'export' WHERE name LIKE 'EXPORT_%'`,
		`UPDATE policies SET direction = 'import',
			announce_everything = 1, announce_from_customer = 1
			WHERE name = 'IMPORT_LATER'`,
		`INSERT INTO policy_prefix_sets (policy_id, set_id, position)
			SELECT id, ` + strconv.FormatInt(announceSetID, 10) + `, 0 FROM policies WHERE name = 'IMPORT_LATER'`,
		`UPDATE policies SET direction = 'import' WHERE name IN ('IMPORT_ONLY', 'IMPORT_LATER')`,
		`UPDATE policies SET direction = 'export' WHERE name IN ('Z_EXPORT_FIRST', 'A_EXPORT_SECOND')`,
		`CREATE TABLE peer_policies_old (
			peer_id INTEGER NOT NULL REFERENCES peers(id) ON DELETE CASCADE,
			policy_id INTEGER NOT NULL REFERENCES policies(id) ON DELETE RESTRICT,
			position INTEGER NOT NULL DEFAULT 0,
			PRIMARY KEY (peer_id, policy_id))`,
		`INSERT INTO peer_policies_old (peer_id, policy_id, position)
			SELECT peer_id, policy_id, position FROM peer_policies`,
		`DROP TABLE peer_policies`,
		`ALTER TABLE peer_policies_old RENAME TO peer_policies`,
		`CREATE TABLE template_policies_old (
			template_id INTEGER NOT NULL REFERENCES peer_templates(id) ON DELETE CASCADE,
			policy_id INTEGER NOT NULL REFERENCES policies(id) ON DELETE RESTRICT,
			position INTEGER NOT NULL DEFAULT 0,
			PRIMARY KEY (template_id, policy_id))`,
		`INSERT INTO template_policies_old (template_id, policy_id, position)
			SELECT template_id, policy_id, position FROM template_policies`,
		`DROP TABLE template_policies`,
		`ALTER TABLE template_policies_old RENAME TO template_policies`,
		`PRAGMA user_version = 44`,
	} {
		if _, err := raw.Exec(stmt); err != nil {
			t.Fatalf("downgrade %q: %v", stmt, err)
		}
	}
	raw.Close()

	st, err = store.Open(path)
	if err != nil {
		t.Fatalf("open/migrate: %v", err)
	}
	defer st.Close()

	gotImportOnly, err := st.GetPolicyByName("IMPORT_ONLY")
	if err != nil {
		t.Fatal(err)
	}
	if gotImportOnly.DefaultRoute != store.DefaultOnly {
		t.Errorf("old default-route guard changed meaning: %+v", gotImportOnly)
	}
	gotImportLater, err := st.GetPolicyByName("IMPORT_LATER")
	if err != nil {
		t.Fatal(err)
	}
	if gotImportLater.MatchCommunityAction != store.MatchCommunityReject ||
		gotImportLater.DefaultRoute != store.DefaultReject {
		t.Errorf("import policy lost its explicit rules: %+v", gotImportLater)
	}
	if gotImportLater.AnnounceEverything || gotImportLater.AnnounceFromCustomer || len(gotImportLater.SetIDs) != 0 {
		t.Errorf("ignored export fields stayed on the import policy: %+v", gotImportLater)
	}
	gotExportFirst, err := st.GetPolicyByName("Z_EXPORT_FIRST")
	if err != nil {
		t.Fatal(err)
	}
	if gotExportFirst.MatchCommunityAction != store.MatchCommunityAccept || !gotExportFirst.AnnounceFromCustomer {
		t.Errorf("export policy lost its explicit rules: %+v", gotExportFirst)
	}
	if gotExportFirst.DefaultRoute != "" || gotExportFirst.MinLenV4 != 0 || gotExportFirst.MaxLenV4 != 0 ||
		gotExportFirst.MinLenV6 != 0 || gotExportFirst.MaxLenV6 != 0 ||
		gotExportFirst.RejectOwnASN || gotExportFirst.MaxASPathLen != 0 ||
		gotExportFirst.BogonASNs != store.BogonASNsOff || gotExportFirst.SetLocalPref != 0 {
		t.Errorf("ignored import columns became rules on the export policy: %+v", gotExportFirst)
	}
	gotExportSecond, err := st.GetPolicyByName("A_EXPORT_SECOND")
	if err != nil {
		t.Fatal(err)
	}
	if gotExportSecond.MatchCommunityAction != store.MatchCommunityAccept {
		t.Errorf("second export policy action not migrated: %+v", gotExportSecond)
	}

	imports, exports, err := st.PeerPolicies(peerID)
	if err != nil {
		t.Fatal(err)
	}
	wantImports := []string{"IMPORT_ONLY", "IMPORT_LATER"}
	wantExports := []string{"Z_EXPORT_FIRST", "A_EXPORT_SECOND"}
	gotImports, gotExports := policyNames(imports), policyNames(exports)
	if strings.Join(gotImports, ",") != strings.Join(wantImports, ",") ||
		strings.Join(gotExports, ",") != strings.Join(wantExports, ",") {
		t.Fatalf("peer chain order changed: imports=%v exports=%v", gotImports, gotExports)
	}
	tmplStored, err := st.GetPeerTemplate(tmplID)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(policyNames(tmplStored.ImportPolicies), ",") != strings.Join(wantImports, ",") ||
		strings.Join(policyNames(tmplStored.ExportPolicies), ",") != strings.Join(wantExports, ",") {
		t.Fatalf("template chain order changed: %+v", tmplStored)
	}

	in, reason, err := renderinput.BuildInput(st, false)
	if err != nil || reason != "" {
		t.Fatalf("build render input: reason=%q err=%v", reason, err)
	}
	cfg, err := birdconf.Config(in)
	if err != nil {
		t.Fatal(err)
	}
	importFn := functionBody(t, cfg, "IMPORT_ONLY_v4")
	if !strings.Contains(importFn, "\tif net != 0.0.0.0/0 then reject;") ||
		!strings.Contains(importFn, "\tif net = 0.0.0.0/0 then return true;") {
		t.Errorf("migrated default-only guard should reject first and permit the default after:\n%s", importFn)
	}
	laterFn := functionBody(t, cfg, "IMPORT_LATER_v4")
	if !strings.Contains(laterFn, `reject "matched community 65000:666";`) ||
		strings.Contains(laterFn, "return true;") || strings.Contains(laterFn, "FROM_CUSTOMER") ||
		strings.Contains(laterFn, "LEGACY_ANNOUNCE") {
		t.Errorf("migrated import policy gained a permit rule or lost its veto:\n%s", laterFn)
	}
	firstFn := functionBody(t, cfg, "Z_EXPORT_FIRST_v4")
	for _, unwanted := range []string{
		"default route", "our own ASN in AS path", "bogon ASN in AS path",
		"bgp_path.len >", "bgp_local_pref", "net.len <", "prefix length out of bounds",
		`reject "matched community 65000:100"`,
	} {
		if strings.Contains(firstFn, unwanted) {
			t.Errorf("migrated export body gained ignored rule or wrong community verdict %q:\n%s", unwanted, firstFn)
		}
	}
	if !strings.Contains(firstFn, "\tif FROM_CUSTOMER ~ bgp_large_community then return true;") ||
		!strings.Contains(firstFn, "\tif (65000, 100) ~ bgp_community then return true;") {
		t.Errorf("migrated export body lost its explicit permits:\n%s", firstFn)
	}
	secondFn := functionBody(t, cfg, "A_EXPORT_SECOND_v4")
	if !strings.Contains(secondFn, "\tif net = 0.0.0.0/0 then return true;") ||
		!strings.Contains(secondFn, "\tif (65000, 200) ~ bgp_community then return true;") {
		t.Errorf("second export policy lost its explicit permits:\n%s", secondFn)
	}

	importFilter := filterBody(t, cfg, "filter ebgp_in_edge_v4")
	firstCall := strings.Index(importFilter, "chain_verdict = IMPORT_ONLY_v4();")
	laterCall := strings.Index(importFilter, "chain_verdict = IMPORT_LATER_v4();")
	if firstCall < 0 || laterCall < 0 || laterCall < firstCall {
		t.Errorf("import filter call order wrong:\n%s", importFilter)
	}
	if strings.Contains(importFilter, "if chain_verdict then accept;") {
		t.Errorf("an explicit permit from a policy must not short-circuit the import chain:\n%s", importFilter)
	}
	exportFilter := filterBody(t, cfg, "filter ebgp_out_edge_v4")
	firstExport := strings.Index(exportFilter, "chain_verdict = Z_EXPORT_FIRST_v4();")
	secondExport := strings.Index(exportFilter, "chain_verdict = A_EXPORT_SECOND_v4();")
	if firstExport < 0 || secondExport < 0 || secondExport < firstExport {
		t.Errorf("export filter call order wrong:\n%s", exportFilter)
	}
	if !strings.Contains(exportFilter, "if chain_verdict then accept;") ||
		!strings.Contains(exportFilter, "\treject;") {
		t.Errorf("export chain composition missing:\n%s", exportFilter)
	}

	if err := st.Close(); err != nil {
		t.Fatal(err)
	}
	raw, err = sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer raw.Close()
	for _, table := range []struct {
		name string
		want bool
	}{{"policies", false}, {"peer_policies", true}, {"template_policies", true}} {
		has := rawHasColumn(t, raw, table.name, "direction")
		if has != table.want {
			t.Errorf("%s.direction present = %v, want %v", table.name, has, table.want)
		}
	}
}

func policyNames(policies []store.Policy) []string {
	out := make([]string, len(policies))
	for i, p := range policies {
		out[i] = p.Name
	}
	return out
}

func functionBody(t *testing.T, cfg, name string) string {
	t.Helper()
	start := strings.Index(cfg, "function "+name+"() -> bool")
	if start < 0 {
		t.Fatalf("no function %s in:\n%s", name, cfg)
	}
	end := strings.Index(cfg[start:], "\n}\n")
	if end < 0 {
		t.Fatalf("unterminated function %s", name)
	}
	return cfg[start : start+end]
}

func filterBody(t *testing.T, cfg, decl string) string {
	t.Helper()
	start := strings.Index(cfg, decl)
	if start < 0 {
		t.Fatalf("no %s in:\n%s", decl, cfg)
	}
	end := strings.Index(cfg[start:], "\n}\n")
	if end < 0 {
		t.Fatalf("unterminated %s", decl)
	}
	return cfg[start : start+end]
}

func rawHasColumn(t *testing.T, db *sql.DB, table, column string) bool {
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
