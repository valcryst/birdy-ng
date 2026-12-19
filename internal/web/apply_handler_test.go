package web

import (
	"database/sql"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/valcryst/birdy-ng/internal/store"
)

// applyReady sets a router identity so a config can render, and returns the env.
// bird.conf does not exist yet, so authorship is "absent", a clean slate birdy
// may apply without adopting.
func applyReady(t *testing.T) *testEnv {
	t.Helper()
	env := newTestEnv(t, false)
	if err := env.store.SaveSettings(store.Settings{
		RouterID: "192.0.2.1", LocalASN: sql.NullInt64{Int64: 65551, Valid: true},
		BirdSocketPath: "/run/bird/bird.ctl", ListenAddr: "127.0.0.1:8080",
	}); err != nil {
		t.Fatal(err)
	}
	return env
}

func TestApplyWritesAndArmsTimeout(t *testing.T) {
	env := applyReady(t)

	rec := env.do(t, "POST", "/apply", nil)
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("apply: code=%d body=%s", rec.Code, rec.Body.String())
	}

	// BIRD was asked to check then apply, in that order.
	if got := strings.Join(env.fc.calls, ","); got != "check,timeout" {
		t.Fatalf("configure call sequence = %q, want check,timeout", got)
	}

	// A pending version now exists, holding the rendered config.
	pending, ok, err := env.store.PendingConfigVersion()
	if err != nil || !ok {
		t.Fatalf("expected a pending version: %v %v", ok, err)
	}
	if !strings.Contains(pending.ConfigText, "define BOGON_ASNS") {
		t.Error("the pending version should hold the rendered config")
	}

	// The trick: the file on disk is the PREVIOUS state (here, no file), not the
	// armed config, so a timeout revert leaves disk and daemon consistent.
	if _, err := os.Stat(env.confPath); !os.IsNotExist(err) {
		t.Error("bird.conf should be restored to its previous (absent) state while pending")
	}

	// The applied hash is not set until confirm.
	st, _, _ := env.store.GetSettings()
	if st.AppliedConfigHash != "" {
		t.Error("applied hash must not be set for a merely-pending apply")
	}
}

func TestApplyRequiresAcknowledgementForSeriousLint(t *testing.T) {
	env := applyReady(t)
	if rec := env.do(t, "POST", "/peers/new", peerForm()); rec.Code != http.StatusSeeOther {
		t.Fatalf("create peer: %d", rec.Code)
	}

	env.fc.calls = nil
	env.do(t, "POST", "/apply", url.Values{})
	if len(env.fc.calls) != 0 {
		t.Fatalf("risky apply should stop before BIRD calls, got %v", env.fc.calls)
	}

	env.do(t, "POST", "/apply", url.Values{"ackRisks": {"on"}})
	if got := strings.Join(env.fc.calls, ","); got != "check,timeout" {
		t.Fatalf("acknowledged apply calls = %q, want check,timeout", got)
	}
}

func TestApplyConfirmKeepsConfig(t *testing.T) {
	env := applyReady(t)
	env.do(t, "POST", "/apply", nil)

	rec := env.do(t, "POST", "/apply/confirm", nil)
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("confirm: code=%d body=%s", rec.Code, rec.Body.String())
	}
	if env.fc.calls[len(env.fc.calls)-1] != "confirm" {
		t.Fatalf("last call = %q, want confirm", env.fc.calls[len(env.fc.calls)-1])
	}

	// After confirm, the config is written as bird.conf plus a birdy.d/ of
	// includes. bird.conf itself is just the include list; the rendered content
	// lives in the section files, and the reconstructed logical config carries it.
	entry, err := os.ReadFile(env.confPath)
	if err != nil {
		t.Fatalf("bird.conf not on disk: %v", err)
	}
	if !strings.Contains(string(entry), `include "`) || !strings.Contains(string(entry), "birdy.d/") {
		t.Errorf("bird.conf should be an include list, got:\n%s", entry)
	}
	if strings.Contains(string(entry), "define BOGON_ASNS") {
		t.Error("the rendered content should live in the include files, not bird.conf")
	}

	logical, exists, err := env.srv.readLogicalConfig()
	if err != nil || !exists {
		t.Fatalf("logical config not readable after confirm: exists=%v err=%v", exists, err)
	}
	if !strings.Contains(logical, "define BOGON_ASNS") {
		t.Error("the reconstructed logical config should carry the rendered content")
	}
	st, _, _ := env.store.GetSettings()
	if st.AppliedConfigHash != hashBytes([]byte(logical)) {
		t.Error("applied hash should match the logical config after confirm")
	}
	if _, ok, _ := env.store.PendingConfigVersion(); ok {
		t.Error("no version should be pending after confirm")
	}
}

// The apply pipeline writes a bird.conf that includes one file per section under
// birdy.d/, and birdy stays the owner (in sync) afterwards.
func TestApplyProducesSplitLayout(t *testing.T) {
	env := applyReady(t)
	env.do(t, "POST", "/apply", nil)
	env.do(t, "POST", "/apply/confirm", nil)

	incDir := filepath.Join(filepath.Dir(env.confPath), "birdy.d")
	entries, err := os.ReadDir(incDir)
	if err != nil {
		t.Fatalf("birdy.d not created: %v", err)
	}
	var haveHeader, havePeer bool
	for _, e := range entries {
		if !strings.HasSuffix(e.Name(), ".conf") {
			t.Errorf("unexpected file in birdy.d: %s", e.Name())
		}
		if strings.Contains(e.Name(), "header") {
			haveHeader = true
		}
		if strings.Contains(e.Name(), "peers-") {
			havePeer = true
		}
	}
	if !haveHeader {
		t.Error("birdy.d should contain a header section file")
	}
	_ = havePeer // peers are optional depending on the seeded model

	// bird.conf's includes point into birdy.d.
	if got := env.srv.birdyIncludes(readFile(t, env.confPath)); len(got) != len(entries) {
		t.Errorf("bird.conf includes %d files, birdy.d has %d", len(got), len(entries))
	}

	// The Changes page reports in sync, the logical config on disk matches the model.
	body := env.do(t, "GET", "/changes", nil).Body.String()
	if !strings.Contains(body, "In sync") {
		t.Error("after apply+confirm the router should read as in sync")
	}
}

// In the split layout bird.conf is only a banner and the include list, so
// ownership used to hash just the birdy.d bodies, and anything added to
// bird.conf itself went unseen: authorship stayed "owned", no drift alert fired,
// the page said "in sync", and the next apply silently deleted it. BIRD parses
// those lines, so they are part of the config and count as drift.
func TestEntryFileEditIsDrift(t *testing.T) {
	fn := &fakeNotifier{}
	env := newTestEnv(t, false, func(c *Config) { c.Notifier = fn })
	if err := env.store.SaveSettings(store.Settings{
		RouterID: "192.0.2.1", LocalASN: sql.NullInt64{Int64: 65551, Valid: true},
		BirdSocketPath: "/run/bird/bird.ctl", ListenAddr: "127.0.0.1:8080",
	}); err != nil {
		t.Fatal(err)
	}
	env.do(t, "POST", "/apply", nil)
	env.do(t, "POST", "/apply/confirm", nil)
	st, _, _ := env.store.GetSettings()

	entry := readFile(t, env.confPath)
	added := "protocol static emergency {\n\tipv4;\n\troute 203.0.113.0/24 blackhole;\n}\n"
	if err := os.WriteFile(env.confPath, []byte(entry+added), 0o640); err != nil {
		t.Fatal(err)
	}

	if auth, _, err := env.srv.birdConfState(st.AppliedConfigHash); err != nil || auth != authEdited {
		t.Fatalf("authorship after editing bird.conf = %v (err %v), want edited", auth, err)
	}
	var last string
	env.srv.checkDrift(&last)
	if countKind(fn.kinds, store.EventConfigDrift) != 1 {
		t.Errorf("an edit to bird.conf should raise a drift alert, kinds=%v", fn.kinds)
	}
	body := env.do(t, "GET", "/changes", nil).Body.String()
	if strings.Contains(body, "In sync") {
		t.Error("the page must not say in sync while bird.conf carries an unmodelled protocol")
	}
	if !strings.Contains(body, "emergency") {
		t.Error("the diff should show the hand-added protocol that an apply would remove")
	}
}

// What birdy itself writes to bird.conf is comments, blank lines and its include
// list. The banner names the birdy version, so an upgrade changes it; comments
// and blank lines mean nothing to BIRD. None of that may read as drift.
func TestEntryFileCommentsAreNotDrift(t *testing.T) {
	env := applyReady(t)
	env.do(t, "POST", "/apply", nil)
	env.do(t, "POST", "/apply/confirm", nil)
	st, _, _ := env.store.GetSettings()

	entry := readFile(t, env.confPath)
	entry = strings.Replace(entry, "# bird.conf generated by birdy", "# bird.conf generated by birdy 9.9.9, was", 1)
	entry = "# a note an operator left\n\n" + entry + "\n   \n# trailing note\n"
	if err := os.WriteFile(env.confPath, []byte(entry), 0o640); err != nil {
		t.Fatal(err)
	}
	if auth, _, err := env.srv.birdConfState(st.AppliedConfigHash); err != nil || auth != authOwned {
		t.Fatalf("authorship after comment-only edits = %v (err %v), want owned", auth, err)
	}
}

func readFile(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestApplyRollbackRevertsAndUndoes(t *testing.T) {
	env := applyReady(t)
	env.do(t, "POST", "/apply", nil)

	rec := env.do(t, "POST", "/apply/rollback", nil)
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("rollback: code=%d", rec.Code)
	}
	// The initial apply here is hard (no soft field), so it does not reload; the
	// rollback undoes the armed config and then reloads to pull the table back to
	// the restored filters.
	if got := strings.Join(env.fc.calls, ","); !strings.HasSuffix(got, "undo,reload") {
		t.Fatalf("rollback should undo then reload filters, calls=%v", env.fc.calls)
	}
	// Disk stays at the previous (absent) state; birdy never took ownership.
	if _, err := os.Stat(env.confPath); !os.IsNotExist(err) {
		t.Error("bird.conf should remain absent after rolling back a first apply")
	}
	st, _, _ := env.store.GetSettings()
	if st.AppliedConfigHash != "" {
		t.Error("rolled-back apply must not leave an applied hash")
	}
}

// A config BIRD rejects must never stick, and the file must be restored.
func TestApplyRolledBackWhenBirdRejects(t *testing.T) {
	env := applyReady(t)
	// Seed a config birdy owns, so we can prove it is restored intact.
	if err := os.WriteFile(env.confPath, []byte("# previously applied\n"), 0o640); err != nil {
		t.Fatal(err)
	}
	if err := env.store.SetAppliedConfigHash(hashBytes([]byte("# previously applied\n"))); err != nil {
		t.Fatal(err)
	}
	env.fc.cfgApplyFail = true // BIRD refuses the timeout-apply

	rec := env.do(t, "POST", "/apply", nil)
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("code=%d", rec.Code)
	}
	data, _ := os.ReadFile(env.confPath)
	if string(data) != "# previously applied\n" {
		t.Errorf("the previous config must be restored after a rejected apply, got %q", string(data))
	}
	if _, ok, _ := env.store.PendingConfigVersion(); ok {
		t.Error("a rejected apply must not leave a pending version")
	}
}

// The authorship guard: birdy must refuse to overwrite a config it did not write.
func TestApplyRefusesForeignConfig(t *testing.T) {
	env := applyReady(t)
	if err := os.WriteFile(env.confPath, []byte("# hand-written by a human\n"), 0o640); err != nil {
		t.Fatal(err)
	}
	// applied_config_hash is empty, so this file is foreign.

	rec := env.do(t, "POST", "/apply", nil)
	loc := flashOf(rec)
	if !strings.Contains(loc, "adopt") {
		t.Fatalf("apply should refuse a foreign config, redirect=%q", loc)
	}
	if len(env.fc.calls) != 0 {
		t.Error("BIRD must not be touched when the guard refuses")
	}
	data, _ := os.ReadFile(env.confPath)
	if string(data) != "# hand-written by a human\n" {
		t.Error("the foreign config must be left untouched")
	}
}

// The changes page surfaces the foreign state as an adopt prompt.
func TestChangesShowsAdoptForForeignConfig(t *testing.T) {
	env := applyReady(t)
	if err := os.WriteFile(env.confPath, []byte("# hand-written\n"), 0o640); err != nil {
		t.Fatal(err)
	}
	body := env.do(t, "GET", "/changes", nil).Body.String()
	if !strings.Contains(body, "has not adopted this router") {
		t.Error("a foreign config should prompt for adoption")
	}
}

func TestAdoptTakesOwnership(t *testing.T) {
	env := applyReady(t)
	foreign := []byte("# hand-written\n")
	if err := os.WriteFile(env.confPath, foreign, 0o640); err != nil {
		t.Fatal(err)
	}

	if rec := env.do(t, "POST", "/apply/adopt", nil); rec.Code != http.StatusSeeOther {
		t.Fatalf("adopt: code=%d", rec.Code)
	}
	st, _, _ := env.store.GetSettings()
	if st.AppliedConfigHash != hashBytes(foreign) {
		t.Error("adopt should record the on-disk hash as birdy's baseline")
	}
	// Now apply is allowed.
	if rec := env.do(t, "POST", "/apply", nil); rec.Code != http.StatusSeeOther {
		t.Fatalf("apply after adopt: code=%d", rec.Code)
	}
	if _, ok, _ := env.store.PendingConfigVersion(); !ok {
		t.Error("apply should proceed once the router is adopted")
	}
}

// Read-only is the hard boundary: every write endpoint must refuse.
func TestApplyEndpointsBlockedInReadOnly(t *testing.T) {
	env := newTestEnv(t, true)
	for _, path := range []string{"/apply", "/apply/confirm", "/apply/rollback", "/apply/adopt"} {
		rec := env.do(t, "POST", path, nil)
		if rec.Code != http.StatusForbidden {
			t.Errorf("%s in read-only: code=%d, want 403", path, rec.Code)
		}
	}
	if len(env.fc.calls) != 0 {
		t.Error("read-only mode must never reach BIRD")
	}
}

// Only one armed reconfigure at a time, BIRD holds only one previous config.
func TestApplyRefusesSecondPending(t *testing.T) {
	env := applyReady(t)
	env.do(t, "POST", "/apply", nil)

	rec := env.do(t, "POST", "/apply", nil)
	loc := flashOf(rec)
	if !strings.Contains(loc, "pending") {
		t.Fatalf("a second apply should be refused while one is pending, redirect=%q", loc)
	}
}

func TestApplyNoopWhenInSync(t *testing.T) {
	env := applyReady(t)
	// Apply and confirm, so the on-disk config matches the model.
	env.do(t, "POST", "/apply", nil)
	env.do(t, "POST", "/apply/confirm", nil)

	env.fc.calls = nil
	rec := env.do(t, "POST", "/apply", nil)
	if loc := flashOf(rec); !strings.Contains(loc, "Already applied") {
		t.Fatalf("re-applying an unchanged config should be a no-op, redirect=%q", loc)
	}
	if len(env.fc.calls) != 0 {
		t.Error("an in-sync apply must not touch BIRD")
	}
}
