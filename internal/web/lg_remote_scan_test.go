package web

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

type deadlineProbe struct {
	remaining chan time.Duration
	canceled  chan struct{}
}

func (p deadlineProbe) RoundTrip(r *http.Request) (*http.Response, error) {
	deadline, ok := r.Context().Deadline()
	if !ok {
		return nil, fmt.Errorf("request carries no deadline")
	}
	p.remaining <- time.Until(deadline)
	<-r.Context().Done()
	close(p.canceled)
	return nil, r.Context().Err()
}

func remoteLGRequest(t *testing.T, env *testEnv, query string) *http.Request {
	t.Helper()
	id, err := env.store.CreateInstance("scan-edge", "https://scan-edge.example:8080", strings.Repeat("b", 40))
	if err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodGet, "/explore?"+query, nil)
	req.AddCookie(env.cookie)
	req.AddCookie(&http.Cookie{Name: instanceCookieName, Value: fmt.Sprint(id)})
	return req
}

// A remote AS scan needs the local scan bound plus margin; any other remote
// query keeps the short read budget. Cancelling the caller must still end the
// wait at once, not after the 20 s budget.
func TestRemoteLookingGlassBudgetFollowsTheQueryType(t *testing.T) {
	tests := []struct {
		query      string
		wantAtMost time.Duration
		wantOver   time.Duration
	}{
		{"type=origin&target=64500", 20 * time.Second, 19 * time.Second},
		{"type=transit&target=64500", 20 * time.Second, 19 * time.Second},
		{"type=for&target=192.0.2.0/24", 6 * time.Second, 5 * time.Second},
	}
	for _, tt := range tests {
		t.Run(tt.query, func(t *testing.T) {
			env := newTestEnv(t, false)
			probe := deadlineProbe{remaining: make(chan time.Duration, 1), canceled: make(chan struct{})}
			env.srv.instanceHTTP = &http.Client{Transport: probe}
			req := remoteLGRequest(t, env, tt.query)
			ctx, cancel := contextWithCancel(req)
			defer cancel()
			var view LGView
			done := make(chan struct{})
			go func() {
				view = env.srv.runLookingGlass(req.WithContext(ctx))
				close(done)
			}()
			var got time.Duration
			select {
			case got = <-probe.remaining:
			case <-done:
				t.Fatalf("no remote read happened: err=%q", view.Err)
			case <-time.After(5 * time.Second):
				t.Fatal("remote read never started")
			}
			if got > tt.wantAtMost || got <= tt.wantOver {
				t.Errorf("remote deadline = %v, want in (%v, %v]", got, tt.wantOver, tt.wantAtMost)
			}
			cancel()
			select {
			case <-done:
			case <-time.After(2 * time.Second):
				t.Fatal("cancelling the request did not end the remote read")
			}
		})
	}
}

func contextWithCancel(req *http.Request) (context.Context, context.CancelFunc) {
	return context.WithCancel(req.Context())
}
