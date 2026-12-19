package web

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/valcryst/birdy-ng/internal/birdc"
	"github.com/valcryst/birdy-ng/internal/store"
)

func TestApplyConfirmRolledBackWhenBirdWontConfirm(t *testing.T) {
	env := applyReady(t)
	if err := os.WriteFile(env.confPath, []byte("# prev\n"), 0o640); err != nil {
		t.Fatal(err)
	}
	if err := env.store.SetAppliedConfigHash(hashBytes([]byte("# prev\n"))); err != nil {
		t.Fatal(err)
	}
	env.do(t, "POST", "/apply", nil)
	env.fc.cfgConfirmFail = true

	env.do(t, "POST", "/apply/confirm", nil)
	// Confirm failed, so the previous config is back and the hash is unchanged.
	data, _ := os.ReadFile(env.confPath)
	if string(data) != "# prev\n" {
		t.Errorf("a failed confirm must restore the previous config, got %q", string(data))
	}
	st, _, _ := env.store.GetSettings()
	if st.AppliedConfigHash != hashBytes([]byte("# prev\n")) {
		t.Error("a failed confirm must not advance the applied hash")
	}
}

// A confirm that finds nothing armed in BIRD ("0019 Nothing to do") means BIRD is
// no longer running the pending config: its timeout fired early by birdy's
// clock, BIRD restarted, or a plain `birdc configure` disarmed it. birdy must not
// write the new config to disk and stamp it as confirmed, disk and the recorded
// hash would then agree with each other while BIRD runs the old config, so no
// drift alert would ever fire. It puts the previous config back and records the
// apply as reverted.
func TestApplyConfirmWhenBirdAlreadyReverted(t *testing.T) {
	env := applyReady(t)
	prev := []byte("# prev\n")
	if err := os.WriteFile(env.confPath, prev, 0o640); err != nil {
		t.Fatal(err)
	}
	if err := env.store.SetAppliedConfigHash(hashBytes(prev)); err != nil {
		t.Fatal(err)
	}
	env.do(t, "POST", "/apply", nil)
	pending, ok, _ := env.store.PendingConfigVersion()
	if !ok {
		t.Fatal("apply should leave a pending version")
	}
	env.fc.cfgConfirmNothing = true
	env.fc.calls = nil

	rec := env.do(t, "POST", "/apply/confirm", nil)
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("confirm: code=%d body=%s", rec.Code, rec.Body.String())
	}
	if data, _ := os.ReadFile(env.confPath); string(data) != string(prev) {
		t.Errorf("the previous config must be back on disk, got %q", data)
	}
	if entries, _ := os.ReadDir(filepath.Join(filepath.Dir(env.confPath), "birdy.d")); len(entries) != 0 {
		t.Errorf("the unconfirmed include files must be removed, found %d", len(entries))
	}
	st, _, _ := env.store.GetSettings()
	if st.AppliedConfigHash != hashBytes(prev) {
		t.Error("an apply BIRD no longer runs must not become the applied hash")
	}
	if _, ok, _ := env.store.PendingConfigVersion(); ok {
		t.Error("the apply must be resolved, not left pending")
	}
	v, err := env.store.GetConfigVersion(pending.ID)
	if err != nil {
		t.Fatal(err)
	}
	if v.Status != store.ConfigReverted {
		t.Errorf("version status = %q, want %q", v.Status, store.ConfigReverted)
	}
	if flash := flashOf(rec); !strings.Contains(flash, "nothing to confirm") {
		t.Errorf("the operator should be told BIRD had already reverted, flash=%q", flash)
	}
	// BIRD reverted on its own, so like an auto-revert the table is pulled back
	// off the unconfirmed filters.
	if got := strings.Join(env.fc.calls, ","); got != "confirm,reload" {
		t.Errorf("calls = %q, want confirm,reload", got)
	}
}

// BIRD arms its revert timer while it handles `configure timeout`. birdy's
// deadline must count from BIRD's answer, never from before the snapshot, the
// writes and `configure check`, a full parse that takes most of a second on a
// full-table router, or birdy reckons the revert happened before BIRD performs
// it.
func TestApplyDeadlineCountsFromBirdsAnswer(t *testing.T) {
	env := applyReady(t)
	env.fc.timeoutDelay = 50 * time.Millisecond
	env.do(t, "POST", "/apply", nil)

	pending, ok, _ := env.store.PendingConfigVersion()
	if !ok {
		t.Fatal("apply should leave a pending version")
	}
	earliest := env.fc.timeoutReturned.Add(time.Duration(env.srv.applyTimeout) * time.Second)
	if pending.Deadline.Before(earliest) {
		t.Fatalf("deadline %s is before BIRD's timer could fire (%s after its answer)",
			pending.Deadline.Format(time.RFC3339Nano), earliest.Format(time.RFC3339Nano))
	}
}

// setPendingDeadline moves the pending apply's recorded deadline, standing in for
// the passage of time.
func setPendingDeadline(t *testing.T, env *testEnv, deadline time.Time) {
	t.Helper()
	sabotageDB(t, env, fmt.Sprintf("UPDATE config_versions SET timeout_deadline = '%s' WHERE status = 'pending'",
		deadline.UTC().Format(time.RFC3339Nano)))
}

// The page reloads itself as the countdown ends, and reconcile then records the
// auto-revert and re-runs the filters. Doing that while BIRD's timer has not
// fired yet reloads the table under the still-running new config (whose routes
// then survive BIRD's soft revert), and lets a new apply stack on top of it. So
// reconcile allows BIRD a grace period past the deadline before acting.
func TestReconcileWaitsForBirdsRevert(t *testing.T) {
	env := applyReady(t)
	env.do(t, "POST", "/apply", nil)
	pending, ok, _ := env.store.PendingConfigVersion()
	if !ok {
		t.Fatal("apply should leave a pending version")
	}

	setPendingDeadline(t, env, time.Now().Add(-time.Second))
	env.fc.calls = nil
	env.do(t, "GET", "/changes", nil)
	if _, ok, _ := env.store.PendingConfigVersion(); !ok {
		t.Fatal("reconcile acted the moment the deadline passed, before BIRD's revert is certain")
	}
	if len(env.fc.calls) != 0 {
		t.Fatalf("nothing may reach BIRD before its revert, calls=%v", env.fc.calls)
	}
	// A new apply in that window would stack on the still-armed config.
	if loc := flashOf(env.do(t, "POST", "/apply", nil)); !strings.Contains(loc, "pending") {
		t.Fatalf("an apply during the grace period must be refused, flash=%q", loc)
	}

	setPendingDeadline(t, env, time.Now().Add(-revertGrace-time.Second))
	env.fc.calls = nil
	env.do(t, "GET", "/changes", nil)
	v, err := env.store.GetConfigVersion(pending.ID)
	if err != nil {
		t.Fatal(err)
	}
	if v.Status != store.ConfigReverted {
		t.Fatalf("past the grace period the apply should be recorded as reverted, status=%q", v.Status)
	}
	if got := strings.Join(env.fc.calls, ","); got != "reload" {
		t.Errorf("calls = %q, want reload", got)
	}
}

// Once `configure timeout` has been written to BIRD, a lost reply does not mean
// nothing happened: BIRD may be running the new config armed. Recording nothing
// would let the next apply stack on it (making it BIRD's undo target), so birdy
// records it as pending, a confirm then tells the two cases apart.
func TestApplyLostTimeoutReplyIsRecordedAsPending(t *testing.T) {
	env := applyReady(t)
	prev := ownedPrev(t, env)
	env.fc.timeoutErr = fmt.Errorf("%w: birdc: read: EOF", birdc.ErrNoReply)

	rec := env.do(t, "POST", "/apply", nil)
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("apply: code=%d body=%s", rec.Code, rec.Body.String())
	}
	if _, ok, _ := env.store.PendingConfigVersion(); !ok {
		t.Fatal("an apply BIRD may have armed must be recorded as pending")
	}
	if data, _ := os.ReadFile(env.confPath); string(data) != string(prev) {
		t.Errorf("the previous config must be on disk while it may be armed, got %q", data)
	}
	if loc := flashOf(rec); !strings.Contains(loc, "may be running") {
		t.Errorf("the operator should be told BIRD may be running it, flash=%q", loc)
	}
	// And nothing stacks on it.
	if loc := flashOf(env.do(t, "POST", "/apply", nil)); !strings.Contains(loc, "pending") {
		t.Errorf("a second apply must be refused while the first may be armed, flash=%q", loc)
	}
}

// A failure before the command reached BIRD changed nothing: roll back, record
// nothing.
func TestApplyUnsentTimeoutRollsBack(t *testing.T) {
	env := applyReady(t)
	prev := ownedPrev(t, env)
	env.fc.timeoutErr = errors.New("birdc: connect /run/bird/bird.ctl: connection refused")

	env.do(t, "POST", "/apply", nil)
	if _, ok, _ := env.store.PendingConfigVersion(); ok {
		t.Error("an apply that never reached BIRD must not be recorded")
	}
	if data, _ := os.ReadFile(env.confPath); string(data) != string(prev) {
		t.Errorf("the previous config must be restored, got %q", data)
	}
}

// If the previous config cannot be put back on disk after BIRD armed the new
// one, BIRD is still armed: the apply must be recorded so it can be confirmed or
// rolled back, and resolving it must make another attempt at the files.
func TestApplyRecordedWhenPostArmRestoreFails(t *testing.T) {
	env := applyReady(t)
	prev := ownedPrev(t, env)
	var hidden, backupConf string
	env.fc.afterTimeout = func() {
		dirs, _ := filepath.Glob(filepath.Join(filepath.Dir(env.confPath), "bird-backups", "bird.*"))
		if len(dirs) != 1 {
			t.Fatalf("want one backup dir, got %v", dirs)
		}
		backupConf = filepath.Join(dirs[0], "bird.conf")
		hidden = backupConf + ".away"
		if err := os.Rename(backupConf, hidden); err != nil {
			t.Fatal(err)
		}
	}

	rec := env.do(t, "POST", "/apply", nil)
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("apply: code=%d body=%s", rec.Code, rec.Body.String())
	}
	if _, ok, _ := env.store.PendingConfigVersion(); !ok {
		t.Fatal("BIRD is armed; the apply must be recorded even though the restore failed")
	}
	if loc := flashOf(rec); !strings.Contains(loc, "WARNING") {
		t.Errorf("the operator should be warned the files were not restored, flash=%q", loc)
	}

	// The backup is readable again; rolling back must put it on disk.
	if err := os.Rename(hidden, backupConf); err != nil {
		t.Fatal(err)
	}
	env.do(t, "POST", "/apply/rollback", nil)
	if data, _ := os.ReadFile(env.confPath); string(data) != string(prev) {
		t.Errorf("rolling back must restore the previous config on disk, got %q", data)
	}
}

// If the version cannot be recorded, nothing would ever resolve the armed config
// and the next apply would stack on it. BIRD's state is known at that point:
// birdy armed it a moment ago, so it is undone right away.
func TestApplyUndoneWhenVersionCannotBeRecorded(t *testing.T) {
	env := applyReady(t)
	prev := ownedPrev(t, env)
	sabotageDB(t, env, "CREATE TRIGGER no_versions BEFORE INSERT ON config_versions BEGIN SELECT RAISE(ABORT, 'disk full'); END")

	rec := env.do(t, "POST", "/apply", url.Values{"soft": {"on"}, "ackRisks": {"on"}})
	if got := strings.Join(env.fc.calls, ","); got != "check,timeout,reload,undo,reload" {
		t.Errorf("calls = %q, want the armed config undone and the filters re-run", got)
	}
	if data, _ := os.ReadFile(env.confPath); string(data) != string(prev) {
		t.Errorf("the previous config must be on disk, got %q", data)
	}
	if loc := flashOf(rec); !strings.Contains(loc, "undone") {
		t.Errorf("the operator should be told the apply was undone, flash=%q", loc)
	}
}

// A confirm that cannot write the new files must not leave half of them on disk:
// a BIRD restart would load that mix. Put the previous config back; BIRD is
// still armed, so the apply stays pending for another try.
func TestConfirmWriteFailureRestoresFiles(t *testing.T) {
	env := applyReady(t)
	prev := ownedPrev(t, env)
	env.do(t, "POST", "/apply", nil)
	pending, ok, _ := env.store.PendingConfigVersion()
	if !ok {
		t.Fatal("apply should leave a pending version")
	}
	var set struct {
		Includes []struct{ Name string } `json:"includes"`
	}
	if err := json.Unmarshal([]byte(pending.ConfigFiles), &set); err != nil || len(set.Includes) < 2 {
		t.Fatalf("pending file set: %v (%d includes)", err, len(set.Includes))
	}
	// A directory where the second include goes makes the write fail after the
	// first include is already in place.
	dir := filepath.Dir(env.confPath)
	blocker := filepath.Join(dir, filepath.FromSlash(set.Includes[1].Name))
	if err := os.MkdirAll(filepath.Join(blocker, "x"), 0o750); err != nil {
		t.Fatal(err)
	}
	env.fc.calls = nil

	env.do(t, "POST", "/apply/confirm", nil)
	if data, _ := os.ReadFile(env.confPath); string(data) != string(prev) {
		t.Errorf("bird.conf must be the previous config, got %q", data)
	}
	if _, err := os.Stat(filepath.Join(dir, filepath.FromSlash(set.Includes[0].Name))); !os.IsNotExist(err) {
		t.Errorf("the include written before the failure must be removed again (stat err %v)", err)
	}
	if len(env.fc.calls) != 0 {
		t.Errorf("BIRD must not be asked to confirm what is not on disk, calls=%v", env.fc.calls)
	}
	if _, ok, _ := env.store.PendingConfigVersion(); !ok {
		t.Error("BIRD is still armed; the apply must stay pending")
	}
}
