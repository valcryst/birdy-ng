package web

import (
	"context"
	"database/sql"
	"net/http"
	"net/url"
	"os"
	"strings"
	"sync"
	"testing"

	"github.com/valcryst/birdy-ng/internal/birdc"
	"github.com/valcryst/birdy-ng/internal/store"
)

func TestHistoryListsAppliedVersions(t *testing.T) {
	env := applyReady(t)
	env.do(t, "POST", "/apply", nil)
	env.do(t, "POST", "/apply/confirm", nil)

	body := env.do(t, "GET", "/changes/history", nil).Body.String()
	if !strings.Contains(body, "confirmed") {
		t.Error("a confirmed apply should appear in history")
	}

	// The single version's detail page shows the config, masked.
	versions, _ := env.store.ListConfigVersions(10)
	if len(versions) != 1 {
		t.Fatalf("want 1 version, got %d", len(versions))
	}
	body = env.do(t, "GET", "/changes/history/"+itoa(versions[0].ID), nil).Body.String()
	if !strings.Contains(body, "define BOGON_ASNS") {
		t.Error("the version page should show the applied config")
	}
	if !strings.Contains(body, "on disk now") {
		t.Error("the just-confirmed version should be marked as on disk")
	}
}

// Re-applying a stored version goes through the same timeout-armed pipeline.
func TestReapplyOldVersion(t *testing.T) {
	env := applyReady(t)
	env.do(t, "POST", "/apply", nil)
	env.do(t, "POST", "/apply/confirm", nil)
	v1, _ := env.store.ListConfigVersions(10)
	firstID := v1[0].ID

	// Change the model so a fresh apply differs from version 1, then apply it.
	f := peerForm()
	f.Set("name", "extra_peer")
	f.Set("neighborIp", "198.51.100.9")
	env.do(t, "POST", "/peers/new", f)
	env.do(t, "POST", "/apply", nil)
	env.do(t, "POST", "/apply/confirm", nil)

	// Now re-apply the ORIGINAL version 1, emergency rollback.
	env.fc.calls = nil
	rec := env.do(t, "POST", "/changes/history/"+itoa(firstID)+"/reapply", nil)
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("reapply: code=%d body=%s", rec.Code, rec.Body.String())
	}
	// Emergency re-apply is soft, so the pipeline reloads filters onto the table
	// after arming, otherwise the reverted policy would not take effect.
	if got := strings.Join(env.fc.calls, ","); got != "check,timeout,reload" {
		t.Fatalf("reapply should run the pipeline and reload, calls=%q", got)
	}
	pending, ok, _ := env.store.PendingConfigVersion()
	if !ok || strings.Contains(pending.ConfigText, "extra_peer") {
		t.Error("re-apply should stage the OLD config, without the later peer")
	}
}

func TestReapplyBlockedInReadOnly(t *testing.T) {
	env := applyReady(t)
	env.do(t, "POST", "/apply", nil)
	env.do(t, "POST", "/apply/confirm", nil)
	v, _ := env.store.ListConfigVersions(10)

	ro := newTestEnv(t, true) // fresh read-only env; just needs the route to 403
	_ = v
	rec := ro.do(t, "POST", "/changes/history/1/reapply", nil)
	if rec.Code != http.StatusForbidden {
		t.Errorf("reapply in read-only: code=%d, want 403", rec.Code)
	}
}

func TestApplySoftByDefault(t *testing.T) {
	env := applyReady(t)
	// The button submits soft=on; a soft apply asks BIRD not to bounce sessions.
	env.do(t, "POST", "/apply", url.Values{"soft": {"on"}, "ackRisks": {"on"}})
	if !env.fc.lastSoft {
		t.Error("apply with soft=on should request a soft reconfigure")
	}
	// A soft reconfigure does not re-run filters on routes already in the table,
	// so the apply must reload to make a policy change take effect.
	if got := strings.Join(env.fc.calls, ","); !strings.HasSuffix(got, "timeout,reload") {
		t.Errorf("a soft apply must reload filters after arming, calls=%v", env.fc.calls)
	}
}

func TestApplyHardWhenUnchecked(t *testing.T) {
	env := applyReady(t)
	env.do(t, "POST", "/apply", nil) // no soft field -> hard
	if env.fc.lastSoft {
		t.Error("apply without soft should be a hard reconfigure")
	}
	// A hard reconfigure restarts the affected protocols, which re-runs their
	// filters, so there is nothing to reload.
	for _, c := range env.fc.calls {
		if c == "reload" {
			t.Errorf("a hard apply should not reload, calls=%v", env.fc.calls)
		}
	}
}

// When BIRD cannot refresh a peer (no route-refresh capability), the soft apply
// still succeeds, the config is applied, but the operator is told the import
// change to that peer may need a restart to fully take effect.
func TestApplySoftReloadIssueSurfaced(t *testing.T) {
	env := applyReady(t)
	env.fc.cfgReloadFail = true
	rec := env.do(t, "POST", "/apply", url.Values{"soft": {"on"}, "ackRisks": {"on"}})
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("apply: code=%d", rec.Code)
	}
	// The apply is not rolled back over a reload hiccup.
	if _, ok, _ := env.store.PendingConfigVersion(); !ok {
		t.Fatal("a reload issue must not roll back the apply; it should still be pending")
	}
	// The heads-up rides the flash, URL-escaped into the redirect. "restart" carries
	// no characters that escaping would alter, so match on it directly.
	if loc := flashOf(rec); !strings.Contains(loc, "restart") {
		t.Errorf("operator should be warned a peer could not be refreshed, redirect=%q", loc)
	}
}

// BIRD reports a peer it cannot refresh on a line of its own and still answers
// the reload with an ordinary success code, so the failure has to be read from
// the per-protocol list. direct1 is in every config birdy renders and BIRD can
// never reload a direct protocol, so it is not news and must not cry wolf.
func TestApplySoftReloadNamesPeersBirdCouldNotRefresh(t *testing.T) {
	env := applyReady(t)
	env.fc.reloadFailed = []string{"direct1"}
	rec := env.do(t, "POST", "/apply", url.Values{"soft": {"on"}, "ackRisks": {"on"}})
	if loc := flashOf(rec); strings.Contains(loc, "Heads up") {
		t.Errorf("direct1 always fails to reload; it must not raise a warning, flash=%q", loc)
	}
	env.do(t, "POST", "/apply/rollback", nil)

	env.fc.reloadFailed = []string{"direct1", "edge1", "edge2"}
	rec = env.do(t, "POST", "/apply", url.Values{"soft": {"on"}, "ackRisks": {"on"}})
	loc := flashOf(rec)
	if !strings.Contains(loc, "restart") || !strings.Contains(loc, "edge1, edge2") {
		t.Errorf("the operator should be told which peers could not be refreshed, flash=%q", loc)
	}
	if strings.Contains(loc, "direct1") {
		t.Errorf("direct1 should not be listed, flash=%q", loc)
	}
	if _, ok, _ := env.store.PendingConfigVersion(); !ok {
		t.Error("a peer that cannot be refreshed must not roll the apply back")
	}
}

func TestReapplyIsSoft(t *testing.T) {
	env := applyReady(t)
	env.do(t, "POST", "/apply", nil)
	env.do(t, "POST", "/apply/confirm", nil)
	v, _ := env.store.ListConfigVersions(10)

	// change the model and apply so the old version differs, then re-apply it
	f := peerForm()
	f.Set("name", "another")
	f.Set("neighborIp", "198.51.100.7")
	env.do(t, "POST", "/peers/new", f)
	env.do(t, "POST", "/apply", nil)
	env.do(t, "POST", "/apply/confirm", nil)

	env.do(t, "POST", "/changes/history/"+itoa(v[0].ID)+"/reapply", nil)
	if !env.fc.lastSoft {
		t.Error("emergency re-apply should default to soft")
	}
}

func TestPendingPanelShowsLiveSessions(t *testing.T) {
	env := applyReady(t)
	env.do(t, "POST", "/apply", nil)
	body := env.do(t, "GET", "/changes", nil).Body.String()
	// edge_v4 is Established in the fake client.
	if !strings.Contains(body, "edge_v4") || !strings.Contains(body, "Established") {
		t.Error("a pending apply should show live session states so the operator can judge it")
	}
}

// Apply, confirm and auto-revert reach alert destinations, not just the timeline.
func TestApplyEventsAreNotified(t *testing.T) {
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

	var apply int
	for _, k := range fn.kinds {
		if k == store.EventConfigApply {
			apply++
		}
	}
	if apply < 2 { // one for the timeout-apply, one for the confirm
		t.Fatalf("apply and confirm should both notify, got kinds %v", fn.kinds)
	}
}

// Ten applies fired at once must produce exactly one pending version and one
// write, not ten interleaved ones.
func TestConcurrentAppliesSerialize(t *testing.T) {
	env := applyReady(t)

	var wg sync.WaitGroup
	for i := 0; i < 10; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			env.do(t, "POST", "/apply", nil)
		}()
	}
	wg.Wait()

	versions, err := env.store.ListConfigVersions(100)
	if err != nil {
		t.Fatal(err)
	}
	if len(versions) != 1 {
		t.Fatalf("concurrent applies created %d versions, want exactly 1", len(versions))
	}
	// BIRD's timeout-apply ran exactly once.
	var timeouts int
	for _, c := range env.fc.calls {
		if c == "timeout" {
			timeouts++
		}
	}
	if timeouts != 1 {
		t.Fatalf("configure timeout ran %d times, want 1: %v", timeouts, env.fc.calls)
	}
}

// The pending panel flags a session that was established at apply but dropped.
func TestPendingPanelFlagsRegression(t *testing.T) {
	env := applyReady(t) // edge_v4 is Established in the fake client
	env.do(t, "POST", "/apply", nil)

	// The baseline captured edge_v4 as established.
	v, _, _ := env.store.PendingConfigVersion()
	if !contains(v.BaselineSessions, "edge_v4") {
		t.Fatalf("baseline should include edge_v4, got %q", v.BaselineSessions)
	}

	// Now edge_v4 goes down in the fake client, and the poller re-snapshots.
	env.fc.protocols = []birdc.ProtocolSummary{{Name: "edge_v4", Proto: "BGP", State: "start", Info: "Active"}}
	env.srv.poller.Run(cancelledCtx())

	body := env.do(t, "GET", "/changes", nil).Body.String()
	if !contains(body, "regressed since you applied") {
		t.Error("a dropped baseline session should be flagged on the pending panel")
	}
}

func cancelledCtx() context.Context {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	return ctx
}

// ownedPrev seeds a single-file config birdy owns, so a test can prove it is the
// one on disk afterwards.
func ownedPrev(t *testing.T, env *testEnv) []byte {
	t.Helper()
	prev := []byte("# prev\n")
	if err := os.WriteFile(env.confPath, prev, 0o640); err != nil {
		t.Fatal(err)
	}
	if err := env.store.SetAppliedConfigHash(hashBytes(prev)); err != nil {
		t.Fatal(err)
	}
	return prev
}
