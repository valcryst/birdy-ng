package web

import (
	"fmt"
	"net/http"
	"strings"

	"github.com/valcryst/birdy-ng/internal/store"
)

// handleIRRPrefixes expands an IRR AS-SET with bgpq4 and returns the prefixes as
// text for the prefix-set entries box, so the operator reviews them (and the
// live preview) before saving. Registered only when --bgpq4 is set, since it
// runs an external binary that dials IRR mirrors.
func (s *Server) handleIRRPrefixes(w http.ResponseWriter, r *http.Request) {
	source := strings.TrimSpace(r.URL.Query().Get("source"))
	if source == "" {
		writeJSON(w, map[string]any{"err": "Enter an IRR AS-SET to expand."})
		return
	}
	v6 := r.URL.Query().Get("family") == store.FamilyV6

	client, err := s.irrClient()
	if err != nil {
		writeJSON(w, map[string]any{"err": err.Error()})
		return
	}
	prefixes, err := client.Prefixes(r.Context(), source, v6)
	if err != nil {
		writeJSON(w, map[string]any{"err": err.Error()})
		return
	}
	// As for AS numbers below: bgpq4 has no error for an unknown name, and an empty
	// answer would blank the list.
	if len(prefixes) == 0 {
		family := "IPv4"
		if v6 {
			family = "IPv6"
		}
		writeJSON(w, map[string]any{"err": "The IRR knows no " + family + " prefixes for " + source + ". Check the name and the address family."})
		return
	}

	var b strings.Builder
	for _, p := range prefixes {
		b.WriteString(p.Prefix)
		b.WriteString(p.Modifier)
		b.WriteString("\n")
	}
	writeJSON(w, map[string]any{"entries": b.String(), "count": len(prefixes)})
}

// handleIRRASNs expands an IRR AS-SET into its member AS numbers for the AS-set
// entries box — the origin-filter counterpart of handleIRRPrefixes. Same deal:
// the operator reviews the expansion (and the live preview) before saving.
func (s *Server) handleIRRASNs(w http.ResponseWriter, r *http.Request) {
	source := strings.TrimSpace(r.URL.Query().Get("source"))
	if source == "" {
		writeJSON(w, map[string]any{"err": "Enter an IRR AS-SET to expand."})
		return
	}

	client, err := s.irrClient()
	if err != nil {
		writeJSON(w, map[string]any{"err": err.Error()})
		return
	}
	asns, err := client.ASNs(r.Context(), source)
	if err != nil {
		writeJSON(w, map[string]any{"err": err.Error()})
		return
	}
	// bgpq4 reports an unknown AS-SET as an empty list, not an error. Say so
	// rather than blanking the box the operator is about to save.
	if len(asns) == 0 {
		writeJSON(w, map[string]any{"err": "The IRR knows no members for " + source + ". Check the name (and that it is a set, not a plain ASN with no route objects)."})
		return
	}

	var b strings.Builder
	for _, asn := range asns {
		fmt.Fprintf(&b, "%d\n", asn)
	}
	writeJSON(w, map[string]any{"entries": b.String(), "count": len(asns)})
}
