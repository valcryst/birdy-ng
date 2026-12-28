package web

import (
	"cmp"
	"errors"
	"net/http"
	"strings"

	"github.com/valcryst/birdy-ng/internal/irr"
	"github.com/valcryst/birdy-ng/internal/lookup"
	"github.com/valcryst/birdy-ng/internal/store"
)

const irrSwitchedOff = "IRR expansion is switched off under Settings, Lookups."

type irrImport struct {
	// Missing replaces the field with a note that bgpq4 has to be installed.
	Missing bool
	// Source prefills the name when Network Lookup leads here.
	Source   string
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
// installed.
func (s *Server) irrEnabled() bool {
	return s.lookupServices().IRR
}

// lookupServices is what flags and settings allow together. Unreadable settings allow
// nothing, since birdy then cannot tell what the operator chose.
func (s *Server) lookupServices() store.LookupSettings {
	allowed, err := s.store.GetLookupSettings()
	if err != nil {
		s.log.Warn("read lookup settings", "error", err)
		return store.LookupSettings{}
	}
	allowed.PeeringDB = allowed.PeeringDB && s.peeringDB
	allowed.IRR = allowed.IRR && s.bgpq4Bin != ""
	return allowed
}

// prefill ignores anything that is no AS number or AS-SET: the value comes from a link.
func (f *irrImport) prefill(r *http.Request) {
	if f == nil {
		return
	}
	if query, ok := lookup.ParseQuery(r.URL.Query().Get("irr")); ok && query.Kind != lookup.KindPrefix {
		f.Source = query.Text
	}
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

type lookupSwitch struct {
	Name, Label, Hint, Help string
	On, Locked              bool
}

func (v SettingsView) LookupSwitches() []lookupSwitch {
	irrHint := "Queries an IRR server when you look up an AS-SET in the Library."
	switch {
	case v.IRROffByFlag:
		irrHint = "Turned off by the server flag --bgpq4."
	case v.IRRMissing:
		irrHint = "Needs bgpq4, which is not installed on this router. It works as soon as you install it."
	}
	peeringDBHint := "Name, AS-SET, prefix limits and exchange addresses of a network."
	if v.PeeringDBOffByFlag {
		peeringDBHint = "Turned off by the server flag --peeringdb."
	}
	return []lookupSwitch{
		{Name: "irr", Label: "IRR expansion", Hint: irrHint, On: v.Lookups.IRR && !v.IRROffByFlag, Locked: v.IRROffByFlag,
			Help: "Fills prefix sets and AS sets from an AS-SET with bgpq4. The query leaves from this router, so it needs access to an IRR server, by default rr.ntt.net on TCP port 43. Off also stops the scheduled refresh in Native."},
		{Name: "peeringdb", Label: "PeeringDB", Hint: peeringDBHint, On: v.Lookups.PeeringDB && !v.PeeringDBOffByFlag, Locked: v.PeeringDBOffByFlag,
			Help: "Queries www.peeringdb.com over HTTPS, for Network Lookup and for the peer form in Native. Without an account PeeringDB allows 20 queries a minute from one address."},
		{Name: "rdap", Label: "Registration and contacts", Hint: "Holder, admin, technical and abuse contacts of an AS.", On: v.Lookups.RDAP,
			Help: "Queries the registry responsible for the AS over HTTPS: AFRINIC, APNIC, ARIN, LACNIC or RIPE NCC. data.iana.org says which one that is. The answer can contain names and phone numbers of people. Birdy shows it and keeps it in memory for ten minutes."},
		{Name: "irrexplorer", Label: "IRR Explorer", Hint: "Compares the prefixes of a network in BGP, IRR and RPKI.", On: v.Lookups.IRRExplorer,
			Help: "Queries NLNOG's IRR Explorer over HTTPS, or your own copy if you enter its address below."},
	}
}

// handleSettingsLookups leaves out what the form does not send: a switch locked by a
// server flag keeps its stored value.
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
	var changes []string
	for _, field := range []struct {
		name, label string
		target      *bool
	}{
		{"irr", "IRR expansion", &next.IRR},
		{"peeringdb", "PeeringDB", &next.PeeringDB},
		{"rdap", "registration lookup", &next.RDAP},
		{"irrexplorer", "IRR Explorer", &next.IRRExplorer},
	} {
		if !r.Form.Has(field.name) {
			continue
		}
		value := r.FormValue(field.name)
		if value != "on" && value != "off" {
			http.Error(w, "unknown value for "+field.name, http.StatusBadRequest)
			return
		}
		if on := value == "on"; on != *field.target {
			*field.target = on
			changes = append(changes, field.label+" "+value)
		}
	}
	if r.Form.Has("irrexplorerUrl") {
		next.IRRExplorerURL = r.FormValue("irrexplorerUrl")
	}
	if problem := next.Validate(); problem != "" {
		s.renderSettings(w, SettingsView{Active: "settings", Tab: "lookups", ReadOnly: s.readOnly, Lookups: next, LookupsErr: problem})
		return
	}
	if next.IRRExplorerURL != saved.IRRExplorerURL {
		changes = append(changes, "IRR Explorer address "+cmp.Or(next.IRRExplorerURL, "reset to the public one"))
	}
	if err := s.store.SaveLookupSettings(next); err != nil {
		s.serverError(w, "save lookup settings", err)
		return
	}
	if len(changes) != 0 {
		// An answer from the previous address must not outlive the switch to another.
		s.lookupCache.clear()
		s.audit(r, "updated lookups: "+strings.Join(changes, ", "))
	}
	s.settingsRedirect(w, r, "lookups", "Lookup settings saved")
}
