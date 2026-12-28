package web

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"
)

const goodPassword = "correct horse battery staple"

// loginFrom posts the login form as admin from remoteAddr and returns where the
// server redirected: "/" for a session, "/login?error=…" otherwise.
func loginFrom(env *testEnv, remoteAddr, password string) string {
	form := url.Values{"username": {"admin"}, "password": {password}}
	req := httptest.NewRequest(http.MethodPost, "/login", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.RemoteAddr = remoteAddr
	rec := httptest.NewRecorder()
	env.srv.ServeHTTP(rec, req)
	return rec.Header().Get("Location")
}

// Wrong guesses fired in parallel from one address must not all be evaluated.
// The lockout used to be checked before bcrypt and recorded after it, so every
// guess already in flight passed the check while the first ones were hashing.
func TestLoginLockoutHoldsUnderParallelGuesses(t *testing.T) {
	env := newTestEnv(t, false)
	// The production cost gives the guesses time to overlap inside bcrypt.
	hash, err := HashPassword(goodPassword)
	if err != nil {
		t.Fatal(err)
	}
	if err := env.store.RotatePasswordSession(1, hash, env.cookie.Value, time.Now().Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	const n = 60
	locs := make([]string, n)
	var wg sync.WaitGroup
	for i := range n {
		wg.Add(1)
		go func() {
			defer wg.Done()
			locs[i] = loginFrom(env, "198.51.100.7:4000", "wrong")
		}()
	}
	wg.Wait()

	evaluated := 0
	for _, loc := range locs {
		if loc == "/login?error=1" {
			evaluated++
		}
	}
	if evaluated > env.srv.login.max {
		t.Fatalf("%d of %d parallel guesses were evaluated; the limit is %d", evaluated, n, env.srv.login.max)
	}
	if loc := loginFrom(env, "198.51.100.7:4001", goodPassword); loc != "/login?error=locked" {
		t.Fatalf("after the flood the address should be locked out, got %q", loc)
	}
}

// One IPv6 subscriber usually holds a whole /64, so a lockout keyed on the full
// address gave an attacker a fresh set of tries per address.
func TestLoginLockoutKeysIPv6OnSlash64(t *testing.T) {
	env := newTestEnv(t, false)
	for i := 1; i <= env.srv.login.max; i++ {
		if loc := loginFrom(env, fmt.Sprintf("[2001:db8:1:2::%x]:4000", i), "wrong"); loc != "/login?error=1" {
			t.Fatalf("guess %d: %q", i, loc)
		}
	}
	if loc := loginFrom(env, "[2001:db8:1:2:ffff:ffff:ffff:fff0]:4000", goodPassword); loc != "/login?error=locked" {
		t.Fatalf("another address in the same /64 should be locked out too, got %q", loc)
	}
	if loc := loginFrom(env, "[2001:db8:1:3::1]:4000", goodPassword); loc != "/" {
		t.Fatalf("a different /64 is a different client and should sign in, got %q", loc)
	}
}

// Spreading guesses over many addresses must run into a router-wide budget, but
// the budget must not become a way to lock the real admin out: loopback (an SSH
// tunnel) and an address that has signed in before are never charged against it.
func TestLoginGlobalThrottleSlowsDistributedGuessing(t *testing.T) {
	env := newTestEnv(t, false)
	// A smaller budget than the default keeps the bcrypt bill down under -race;
	// TestLoginLimiterBudgetRefills covers the default.
	env.srv.login.tokens, env.srv.login.burst = 6, 6
	if loc := loginFrom(env, "203.0.113.5:4000", goodPassword); loc != "/" {
		t.Fatalf("admin's first login: %q", loc)
	}

	const attempts = 20
	evaluated, throttled := 0, 0
	for i := range attempts {
		// Every guess from its own /64, so no per-client lockout ever triggers.
		switch loc := loginFrom(env, fmt.Sprintf("[2001:db8:%x::1]:4000", i), "wrong"); loc {
		case "/login?error=1":
			evaluated++
		case "/login?error=throttled":
			throttled++
		default:
			t.Fatalf("guess %d: unexpected %q", i, loc)
		}
	}
	if throttled == 0 || evaluated > int(env.srv.login.burst) {
		t.Fatalf("%d distributed guesses were evaluated (%d throttled); the router-wide budget is %v",
			evaluated, throttled, env.srv.login.burst)
	}

	if loc := loginFrom(env, "[2001:db8:ffff::1]:4000", goodPassword); loc != "/login?error=throttled" {
		t.Errorf("a new remote address is slowed while the budget is spent, got %q", loc)
	}
	page := httptest.NewRecorder()
	env.srv.ServeHTTP(page, httptest.NewRequest(http.MethodGet, "/login?error=throttled", nil))
	if !strings.Contains(page.Body.String(), "SSH tunnel") {
		t.Errorf("the throttled message should point at the SSH tunnel:\n%s", page.Body.String())
	}
	if loc := loginFrom(env, "127.0.0.1:4000", goodPassword); loc != "/" {
		t.Errorf("loopback (an SSH tunnel) must always get in, got %q", loc)
	}
	if loc := loginFrom(env, "203.0.113.5:4001", goodPassword); loc != "/" {
		t.Errorf("an address that signed in before must not be throttled, got %q", loc)
	}
}

// The dummy hash a missing user is compared against is in the source. Matching
// it must not count as a successful login, or anyone could clear their own
// lockout (and skip the router-wide budget) by "logging in" as nobody.
func TestLoginDummyHashMatchDoesNotResetLockout(t *testing.T) {
	env := newTestEnv(t, false)
	for range env.srv.login.max - 1 {
		loginFrom(env, "198.51.100.9:4000", "wrong")
	}
	form := url.Values{"username": {"nobody"}, "password": {"birdy-login-timing-guard"}}
	req := httptest.NewRequest(http.MethodPost, "/login", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.RemoteAddr = "198.51.100.9:4000"
	rec := httptest.NewRecorder()
	env.srv.ServeHTTP(rec, req)
	if loc := rec.Header().Get("Location"); loc != "/login?error=1" {
		t.Fatalf("matching the dummy hash must fail, got %q", loc)
	}
	if loc := loginFrom(env, "198.51.100.9:4000", goodPassword); loc != "/login?error=locked" {
		t.Fatalf("the dummy match should have used up the last try, got %q", loc)
	}
}
