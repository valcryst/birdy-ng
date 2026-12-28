package store

import (
	"database/sql"
	"path/filepath"
	"testing"
	"time"
)

func TestRouteRunsExtendListAndPrune(t *testing.T) {
	st := openTest(t)
	base := time.Date(2026, 7, 12, 10, 0, 0, 0, time.UTC)
	run := func(family string, from, to int, imported int) RouteRun {
		return RouteRun{Protocol: "edge", Family: family, Step: time.Minute,
			From: base.Add(time.Duration(from) * time.Minute), To: base.Add(time.Duration(to) * time.Minute),
			RouteCounts: RouteCounts{Imported: imported, Filtered: sql.NullInt64{Int64: 0, Valid: family == "ipv6"}}}
	}
	if err := st.SaveRouteRuns([]RouteRun{run("ipv4", 0, 1, 10), run("ipv4", 2, 3, 20), run("ipv6", 0, 1, 7)}); err != nil {
		t.Fatal(err)
	}
	if err := st.SaveRouteRuns([]RouteRun{run("ipv6", 0, 9, 7)}); err != nil {
		t.Fatal(err)
	}

	got, err := st.ListRouteRuns("edge", base.Add(2*time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0].Imported != 20 || got[1].Family != "ipv6" || !got[1].To.Equal(base.Add(9*time.Minute)) {
		t.Fatalf("want the second ipv4 run and the extended ipv6 run, got %+v", got)
	}
	if got[0].Filtered.Valid || !got[1].Filtered.Valid {
		t.Error("an unreported filtered count must not come back as zero")
	}

	// The ipv6 run starts before the cutoff and is still current.
	if n, err := st.PruneRouteHistory(base.Add(5 * time.Minute)); err != nil || n != 2 {
		t.Fatalf("pruned %d runs (%v), want 2", n, err)
	}
	if got, _ := st.ListRouteRuns("edge", base); len(got) != 1 || got[0].Family != "ipv6" {
		t.Errorf("after pruning got %+v", got)
	}
}

func TestMigrateDropsMixedFamilySamples(t *testing.T) {
	path := filepath.Join(t.TempDir(), "old.db")
	st, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	for _, stmt := range []string{
		`CREATE TABLE route_samples (id INTEGER PRIMARY KEY, ts TEXT, protocol TEXT, imported INTEGER, exported INTEGER)`,
		`ALTER TABLE settings DROP COLUMN poll_interval_s`,
		`ALTER TABLE settings DROP COLUMN history_interval_s`,
		`ALTER TABLE settings DROP COLUMN history_retain_s`,
		`PRAGMA user_version = 46`,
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
	var n int
	if err := st.db.QueryRow(`SELECT COUNT(*) FROM sqlite_master WHERE name LIKE '%samples%'`).Scan(&n); err != nil || n != 0 {
		t.Errorf("%d leftovers of route_samples (%v)", n, err)
	}
	if c, err := st.GetCollectionSettings(); err != nil || c != (CollectionSettings{}) {
		t.Errorf("collection settings after the upgrade = %+v, %v; want all unset", c, err)
	}
}
