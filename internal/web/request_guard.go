package web

import (
	"fmt"
	"net/http"
	"net/url"
	"strings"
)

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if !s.accessAllowed(r) {
		// A blocked client gets no HTTP response at all: the connection is closed,
		// so a scanner cannot even tell there is a service listening. Falls back to
		// a bare 403 when the connection cannot be hijacked (e.g. under test).
		if hj, ok := w.(http.Hijacker); ok {
			if conn, _, err := hj.Hijack(); err == nil {
				_ = conn.Close()
				return
			}
		}
		w.WriteHeader(http.StatusForbidden)
		return
	}
	secure := s.cookieSecure(r)
	setSecurityHeaders(w, secure)
	// Nothing birdy answers with is for a cache: pages behind the login, the
	// database and backup downloads, the page that shows a new token once, and
	// the redirects and refusals around them. A browser's disk cache or its
	// back button must not hand any of it to the next person at the machine.
	// Set before the handler runs, so a handler that wants something else just
	// sets its own value over this one. The embedded static assets are public
	// and identical for everyone, and keep the caching they have.
	if !strings.HasPrefix(r.URL.Path, "/static/") {
		w.Header().Set("Cache-Control", "no-store")
	}
	if !s.hostAllowed(r) {
		s.refuseHost(w, r)
		return
	}
	if !sameOriginWrite(r, secure) {
		http.Error(w, "cross-origin write rejected", http.StatusForbidden)
		return
	}
	if !limitRequestBody(w, r) {
		return
	}
	s.mux.ServeHTTP(w, r)
}

// Request-body caps, by route. net/http bounds a form at 10 MB when nothing
// else does, and reads it for anyone: /login parses its form before the login
// limiter is consulted, so each unauthenticated request could have birdy
// buffer 10 MB. The caps are sized from the forms birdy actually has.
const (
	// maxLoginBody: a username (64 characters at most) and a password (72 bytes
	// at most), percent-encoded. 8 KiB is an order of magnitude of headroom.
	maxLoginBody = 8 << 10
	// maxFormBody covers every ordinary form. The largest is the raw config
	// block, bounded at 64 KiB (maxRawConfig), at worst 192 KiB on the wire,
	// with every byte percent-encoded. The seed import sends three short fields
	// per BGP session, so 1 MiB is room for several thousand sessions.
	maxFormBody = 1 << 20
	// maxSetFormBody is for the forms that carry a whole prefix or AS list in a
	// textarea: prefix sets, AS sets and the bogon lists, with their live
	// previews. Nothing bounds how many entries a set has, and a set expanded
	// from the IRR for a large customer cone comes back through the edit form
	// in full, 60,000 IPv6 entries are about 2.5 MB encoded. These keep the
	// 10 MB net/http applied to them before, so no set that could be saved in an
	// earlier release is refused now.
	maxSetFormBody = 10 << 20
)

// postBodyLimit is the cap for a POST to path, or 0 where the handler sets its
// own: the snapshot restore takes a database upload and bounds it itself.
func postBodyLimit(path string) int64 {
	switch {
	case path == "/login":
		return maxLoginBody
	case path == "/api/snapshot/restore":
		return 0
	case path == "/settings/bogons",
		strings.HasPrefix(path, "/library/prefix-sets/"),
		strings.HasPrefix(path, "/library/as-sets/"):
		return maxSetFormBody
	}
	return maxFormBody
}

// limitRequestBody caps the body of every POST and reports whether the request
// may go on. A body that declares itself too large is refused here with a 413
// before a byte of it is read. One that hides its length (chunked) is stopped
// by the reader after the cap: the handler's ParseForm then fails and it
// answers as it does for any unreadable form, without the rest being read.
func limitRequestBody(w http.ResponseWriter, r *http.Request) bool {
	if r.Method != http.MethodPost {
		return true
	}
	limit := postBodyLimit(r.URL.Path)
	if limit == 0 {
		return true
	}
	if r.ContentLength > limit {
		http.Error(w, fmt.Sprintf("request body too large: this form accepts at most %d bytes", limit), http.StatusRequestEntityTooLarge)
		return false
	}
	r.Body = http.MaxBytesReader(w, r.Body, limit)
	return true
}

// sameOriginWrite rejects browser write requests originating on another site.
// SameSite=Strict cookies and CSP form-action already cover modern browsers;
// this validates the request at the server as a separate boundary. Requests
// without browser origin headers remain supported for local CLI automation.
func sameOriginWrite(r *http.Request, secure bool) bool {
	if r.Method != http.MethodPost {
		return true
	}
	if site := strings.ToLower(r.Header.Get("Sec-Fetch-Site")); site == "cross-site" || site == "same-site" {
		return false
	}
	origin := r.Header.Get("Origin")
	if origin == "" {
		return true
	}
	u, err := url.Parse(origin)
	if err != nil || u.Host == "" {
		return false
	}
	expectedScheme := "http"
	if secure {
		expectedScheme = "https"
	}
	return strings.EqualFold(u.Scheme, expectedScheme) && strings.EqualFold(u.Host, r.Host)
}

// setSecurityHeaders hardens every response. birdy serves only its own embedded
// assets and is never framed, so the policy can be tight: no external resource
// loads, no framing, forms post only to birdy itself, and scripts must be loaded
// from embedded static assets. Styles retain inline support because route gauges
// and several compact layout values are data-driven style attributes.
func setSecurityHeaders(w http.ResponseWriter, secure bool) {
	h := w.Header()
	h.Set("X-Frame-Options", "DENY")
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Referrer-Policy", "same-origin")
	h.Set("Cross-Origin-Opener-Policy", "same-origin")
	h.Set("Cross-Origin-Resource-Policy", "same-origin")
	h.Set("Permissions-Policy", "camera=(), microphone=(), geolocation=(), payment=(), usb=()")
	h.Set("Content-Security-Policy",
		"default-src 'self'; object-src 'none'; base-uri 'self'; form-action 'self'; "+
			"frame-ancestors 'none'; img-src 'self' data:; "+
			"style-src 'self' 'unsafe-inline'; script-src 'self'")
	// HSTS only over a secure transport (native TLS, or a trusted loopback proxy
	// that terminated TLS), never on plaintext, where it would pin a scheme birdy
	// is not serving. Pins the browser to HTTPS after the first secure visit,
	// closing the SSL-strip window on later ones.
	if secure {
		h.Set("Strict-Transport-Security", "max-age=31536000")
	}
}
