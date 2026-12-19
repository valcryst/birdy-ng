package web

import (
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"strings"

	"github.com/valcryst/birdy-ng/internal/store"
)

// reloadAccess refreshes the cached access whitelist and allowed host names
// from settings. Called at startup and whenever either list is edited.
//
// A list that cannot be loaded is never replaced by an empty one, because an
// empty access list means "no restriction": a transient database error or a
// stored value that no longer parses would silently open birdy to every
// address. Instead the list already in force stays in force. At startup there
// is none yet, and birdy then answers loopback only, the SSH tunnel every
// lock-out message points to always works, until a load succeeds. Failing the
// start instead would take the UI away from the operator who has to fix it.
func (s *Server) reloadAccess() {
	list, hosts, listErr, hostsErr := s.loadAccess()

	s.accessMu.Lock()
	defer s.accessMu.Unlock()
	first := !s.accessLoaded
	s.accessLoaded = true

	switch {
	case listErr == nil:
		s.accessList = list
	case first:
		s.accessList = loopbackOnly()
		s.log.Error("ACCESS LIST COULD NOT BE LOADED AT STARTUP: birdy is answering loopback only until it can be. "+
			"Reach it over an SSH tunnel and re-save Settings → Access control.", "error", listErr)
	default:
		s.log.Error("access list could not be reloaded; keeping the list already in force", "error", listErr)
	}

	switch {
	case hostsErr == nil:
		s.allowedHosts = hosts
	case first:
		// No names: birdy is then reached by IP address or as localhost only,
		// which is the restrictive reading of an unreadable list.
		s.allowedHosts = map[string]bool{}
		s.log.Error("allowed host names could not be loaded at startup: birdy answers a browser by IP address or as localhost only until they can be", "error", hostsErr)
	default:
		s.log.Error("allowed host names could not be reloaded; keeping the names already in force", "error", hostsErr)
	}
}

// loadAccess reads and parses both lists, each with its own error so that a
// problem with one does not hold back the other. No settings row at all (a
// database `birdy init` has not run on) is not an error: there is no list.
func (s *Server) loadAccess() (list []netip.Prefix, hosts map[string]bool, listErr, hostsErr error) {
	hosts = map[string]bool{}
	settings, ok, err := s.store.GetSettings()
	if err != nil {
		return nil, nil, err, err
	}
	if !ok {
		return nil, hosts, nil, nil
	}
	list, errs := store.ParseAccessWhitelist(settings.AccessWhitelist)
	if len(errs) > 0 {
		listErr = fmt.Errorf("stored access whitelist does not parse: %s", strings.Join(errs, "; "))
	}
	names, errs := store.ParseAllowedHosts(settings.AllowedHosts)
	if len(errs) > 0 {
		hostsErr = fmt.Errorf("stored allowed host names do not parse: %s", strings.Join(errs, "; "))
	}
	for _, name := range names {
		hosts[name] = true
	}
	return list, hosts, listErr, hostsErr
}

// loopbackOnly is the access list installed when the real one cannot be loaded
// at startup. Loopback is allowed whatever the list says (store.AccessAllowed),
// so a list of only loopback admits nothing else, and, being non-empty, it
// also counts as restricted wherever that is asked.
func loopbackOnly() []netip.Prefix {
	return []netip.Prefix{netip.MustParsePrefix("127.0.0.0/8"), netip.MustParsePrefix("::1/128")}
}

func (s *Server) accessAllowed(r *http.Request) bool {
	ip := clientAddr(r)
	if !ip.IsValid() {
		return false
	}
	s.accessMu.RLock()
	defer s.accessMu.RUnlock()
	return store.AccessAllowed(s.accessList, ip)
}

// clientAddr is the request's real TCP peer address, never a spoofable
// X-Forwarded-For header, since birdy is reached directly or over an SSH tunnel,
// not behind a proxy. Callers deny an invalid address rather than letting a
// malformed peer bypass the access allow-list.
func clientAddr(r *http.Request) netip.Addr {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		host = r.RemoteAddr
	}
	addr, err := netip.ParseAddr(host)
	if err != nil {
		return netip.Addr{}
	}
	return addr.Unmap()
}
