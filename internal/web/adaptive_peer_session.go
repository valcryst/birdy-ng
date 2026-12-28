package web

import (
	"net/http"
	"net/url"
	"strings"

	"github.com/valcryst/birdy-ng/internal/birdversion"
	"github.com/valcryst/birdy-ng/internal/store"
)

func (s *Server) handleAdaptivePeerEnable(w http.ResponseWriter, r *http.Request) {
	s.adaptivePeerSessionAction(w, r, true)
}

func (s *Server) handleAdaptivePeerDisable(w http.ResponseWriter, r *http.Request) {
	s.adaptivePeerSessionAction(w, r, false)
}

// adaptivePeerSessionAction sends one enable or disable command for a peer's running
// session. It stores no draft and writes no config file, so the session returns to
// what the block declares as soon as BIRD loads the configuration again.
func (s *Server) adaptivePeerSessionAction(w http.ResponseWriter, r *http.Request, enable bool) {
	verb, past, done, effect := "disable", "Disabled", "disabled", "is shut now"
	if enable {
		verb, past, done, effect = "enable", "Enabled", "enabled", "starts now"
	}
	adaptive, ok := s.adaptiveConfigMode(w)
	if !ok {
		return
	}
	if !adaptive {
		s.flashRedirect(w, r, "/peers", "Switching a session at run time is an adaptive-mode action."+
			" Native mode switches the peer in birdy's model; use the toggle in the list and apply it to reach BIRD.", true)
		return
	}
	name := r.PathValue("name")
	if !s.sessionCommandAllowed(w, r, name, "/peers", verb) {
		return
	}
	changed, err := s.client.SetProtocolEnabled(r.Context(), name, enable)
	if err != nil {
		s.flashRedirect(w, r, "/peers", "Could not "+verb+" "+name+": "+err.Error(), true)
		return
	}
	if !changed {
		s.flashRedirect(w, r, "/peers", "BIRD reported "+name+" was already "+done+
			". The config files are unchanged.", false)
		return
	}
	s.auditAs(r, store.EventSessionToggle, done+" the BGP session "+name+" in BIRD; the config files are unchanged")
	s.flashRedirect(w, r, "/peers", past+" "+name+" in BIRD. The session "+effect+
		"; the config files are unchanged, so a reconfigure or restart puts it back to what the block declares.", false)
}

// handlePeerReload refreshes routes over the running session. It changes neither the
// model nor a config file, so both config modes offer it.
func (s *Server) handlePeerReload(w http.ResponseWriter, r *http.Request) {
	name, back := r.PathValue("name"), "/peers"
	if r.FormValue("back") == "session" {
		back = "/peer/" + url.PathEscape(name)
	}
	direction := r.FormValue("direction")
	done, ok := map[string]string{
		"":    "Asked the neighbor of " + name + " for its routes and sent ours again",
		"in":  "Asked the neighbor of " + name + " to send its routes again",
		"out": "Sent our routes to the neighbor of " + name + " again",
	}[direction]
	if !ok {
		http.Error(w, "unknown reload direction", http.StatusBadRequest)
		return
	}
	if selectedInstanceID(r) != 0 {
		s.flashRedirect(w, r, back, "Routes can only be reloaded on the local router; nothing was sent.", true)
		return
	}
	if !s.sessionCommandAllowed(w, r, name, back, "reload") {
		return
	}
	skipped, err := s.client.ReloadBGP(r.Context(), name, direction)
	if err != nil {
		s.flashRedirect(w, r, back, "Could not reload "+name+": "+err.Error(), true)
		return
	}
	message := done + ". The session stays up."
	if len(skipped) != 0 {
		message = "BIRD reloaded " + name + " only in part: " + strings.Join(skipped, "; ") + "."
	}
	s.auditAs(r, store.EventSessionToggle, strings.TrimSpace("reloaded the BGP session "+name+" "+direction))
	s.flashRedirect(w, r, back, message, false)
}

// sessionCommandAllowed answers the request itself when nothing may be sent.
func (s *Server) sessionCommandAllowed(w http.ResponseWriter, r *http.Request, name, back, verb string) bool {
	if s.readOnly {
		s.flashRedirect(w, r, back, "birdy is running read-only, so it sends no commands to BIRD.", true)
		return false
	}
	// The command addresses one protocol by name, so it goes only to a BGP session the
	// last poll read under exactly this name. A name BIRD does not run is an error at
	// best, and a pattern or "all" would hit protocols that are not this peer.
	live, polled := s.adaptiveLiveSessions()
	switch {
	case !polled:
		s.flashRedirect(w, r, back, "birdy has no completed poll, so it cannot tell whether BIRD runs "+
			name+"; nothing was sent.", true)
		return false
	case live[name].Name == "":
		s.flashRedirect(w, r, back, "BIRD is not running a BGP protocol named "+name+
			" (as of birdy's last poll), so there is nothing to "+verb+".", true)
		return false
	}
	if s.bird3Writer() != nil {
		if err := birdversion.CheckBinary(r.Context(), s.birdBinary); err != nil {
			s.flashRedirect(w, r, back, "BIRD write blocked: "+err.Error(), true)
			return false
		}
	}
	return true
}
