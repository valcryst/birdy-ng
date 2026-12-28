package store

import (
	"path/filepath"
	"testing"
)

func TestUpgradeOpensNoNewLookupsAndKeepsTheChoice(t *testing.T) {
	path := filepath.Join(t.TempDir(), "old.db")
	st, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	for _, stmt := range []string{
		`ALTER TABLE settings DROP COLUMN lookup_irr`,
		`ALTER TABLE settings DROP COLUMN lookup_peeringdb`,
		`ALTER TABLE settings DROP COLUMN lookup_rdap`,
		`ALTER TABLE settings DROP COLUMN lookup_irrexplorer`,
		`ALTER TABLE settings DROP COLUMN irrexplorer_url`,
		`PRAGMA user_version = 48`,
	} {
		if _, err := st.db.Exec(stmt); err != nil {
			t.Fatalf("%s: %v", stmt, err)
		}
	}
	st.Close()

	st, err = Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if got, err := st.GetLookupSettings(); err != nil || got != (LookupSettings{IRR: true, PeeringDB: true}) {
		t.Fatalf("after the upgrade = %+v, %v; want only what birdy queried before", got, err)
	}
	if err := st.SaveSettings(Settings{RouterID: "192.0.2.1"}); err != nil {
		t.Fatal(err)
	}
	want := LookupSettings{RDAP: true, IRRExplorer: true, IRRExplorerURL: "https://irr.example.net"}
	if err := st.SaveLookupSettings(want); err != nil {
		t.Fatal(err)
	}
	if got, err := st.GetLookupSettings(); err != nil || got != want {
		t.Errorf("saved %+v, read %+v, %v", want, got, err)
	}
}
