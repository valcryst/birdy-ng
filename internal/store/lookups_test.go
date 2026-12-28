package store

import (
	"path/filepath"
	"testing"
)

func TestLookupsStayOnAcrossTheUpgradeAndKeepTheChoice(t *testing.T) {
	path := filepath.Join(t.TempDir(), "old.db")
	st, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	for _, stmt := range []string{`ALTER TABLE settings DROP COLUMN lookup_irr`, `PRAGMA user_version = 48`} {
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
	if got, err := st.GetLookupSettings(); err != nil || !got.IRR {
		t.Fatalf("after the upgrade = %+v, %v; want IRR on", got, err)
	}
	if err := st.SaveSettings(Settings{RouterID: "192.0.2.1"}); err != nil {
		t.Fatal(err)
	}
	if err := st.SaveLookupSettings(LookupSettings{IRR: false}); err != nil {
		t.Fatal(err)
	}
	if got, err := st.GetLookupSettings(); err != nil || got.IRR {
		t.Errorf("after switching off = %+v, %v", got, err)
	}
}
