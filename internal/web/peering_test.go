package web

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestPeeringDBEndpointGated(t *testing.T) {
	// Default env has PeeringDB off.
	env := newTestEnv(t, false)
	req := httptest.NewRequest("GET", "/api/peeringdb/64500", nil)
	req.AddCookie(env.cookie)
	rec := httptest.NewRecorder()
	env.srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("peeringdb endpoint should be absent when disabled, got %d", rec.Code)
	}

	// The button is hidden on the peer form when disabled.
	body := env.do(t, "GET", "/peers/new", nil).Body.String()
	if strings.Contains(body, "pdb-lookup") {
		t.Error("the PeeringDB button should be hidden when disabled")
	}

	// Enabled: the button appears (the endpoint would dial out, not tested here).
	on := newTestEnv(t, false, func(c *Config) { c.PeeringDB = true })
	body = on.do(t, "GET", "/peers/new", nil).Body.String()
	if !strings.Contains(body, "pdb-lookup") {
		t.Error("the PeeringDB button should show when enabled")
	}
}
