package web

import (
	"errors"
	"net/http"

	"github.com/valcryst/birdy-ng/internal/irr"
	"github.com/valcryst/birdy-ng/internal/store"
)

const irrSwitchedOff = "IRR expansion is switched off under Settings, Lookups."

type irrImport struct {
	// Missing replaces the field with a note that bgpq4 has to be installed.
	Missing  bool
	Endpoint string
	Noun     string
	// Families offers the address family: a prefix set in a config file does not
	// name one.
	Families bool
}

func (s *Server) irrImportFor(form irrImport) *irrImport {
	if !s.irrEnabled() {
		return nil
	}
	form.Missing = !irr.New(s.bgpq4Bin).Available()
	return &form
}

// irrEnabled says whether the operator allows IRR queries, not whether bgpq4 is
// installed. It fails closed: with unreadable settings birdy cannot tell whether the
// operator allowed outgoing queries.
func (s *Server) irrEnabled() bool {
	if s.bgpq4Bin == "" {
		return false
	}
	lookups, err := s.store.GetLookupSettings()
	if err != nil {
		s.log.Warn("read lookup settings", "error", err)
		return false
	}
	return lookups.IRR
}

func (s *Server) irrClient() (*irr.Client, error) {
	if !s.irrEnabled() {
		return nil, errors.New(irrSwitchedOff)
	}
	client := irr.New(s.bgpq4Bin)
	if !client.Available() {
		return nil, errors.New("bgpq4 is not installed on the router. Install it, then try again.")
	}
	return client, nil
}

func (s *Server) handleSettingsLookups(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		http.Error(w, "bad form", http.StatusBadRequest)
		return
	}
	saved, err := s.store.GetLookupSettings()
	if err != nil {
		s.serverError(w, "read lookup settings", err)
		return
	}
	next := saved
	switch r.FormValue("irr") {
	case "on":
		next.IRR = true
	case "off":
		next.IRR = false
	default:
		http.Error(w, "unknown value for irr", http.StatusBadRequest)
		return
	}
	if err := s.store.SaveLookupSettings(next); err != nil {
		s.serverError(w, "save lookup settings", err)
		return
	}
	if next != saved {
		s.audit(r, "updated lookups: "+describeLookups(next))
	}
	s.settingsRedirect(w, r, "lookups", "Lookup settings saved")
}

func describeLookups(l store.LookupSettings) string {
	if l.IRR {
		return "IRR expansion on"
	}
	return "IRR expansion off"
}
