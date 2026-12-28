package store

import (
	"database/sql"
	"errors"
	"fmt"
	"net/url"
	"strings"
)

// LookupSettings says which outside services birdy may query. A server flag that
// disables a service wins over it.
type LookupSettings struct {
	IRR         bool
	PeeringDB   bool
	RDAP        bool
	IRRExplorer bool
	// IRRExplorerURL is empty for the public instance.
	IRRExplorerURL string
}

func (l *LookupSettings) Validate() string {
	l.IRRExplorerURL = strings.TrimRight(strings.TrimSpace(l.IRRExplorerURL), "/")
	if l.IRRExplorerURL == "" {
		return ""
	}
	u, err := url.Parse(l.IRRExplorerURL)
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return "Enter an address such as https://irrexplorer.example.net, or leave it blank for the public one."
	}
	return ""
}

func (s *Store) GetLookupSettings() (LookupSettings, error) {
	l := LookupSettings{IRR: true, PeeringDB: true}
	err := s.db.QueryRow(`SELECT lookup_irr, lookup_peeringdb, lookup_rdap, lookup_irrexplorer, irrexplorer_url FROM settings WHERE id = 1`).
		Scan(&l.IRR, &l.PeeringDB, &l.RDAP, &l.IRRExplorer, &l.IRRExplorerURL)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return LookupSettings{}, fmt.Errorf("store: get lookup settings: %w", err)
	}
	return l, nil
}

func (s *Store) SaveLookupSettings(l LookupSettings) error {
	res, err := s.db.Exec(`UPDATE settings SET lookup_irr = ?, lookup_peeringdb = ?, lookup_rdap = ?, lookup_irrexplorer = ?, irrexplorer_url = ?, updated_at = ? WHERE id = 1`,
		l.IRR, l.PeeringDB, l.RDAP, l.IRRExplorer, l.IRRExplorerURL, now())
	if err != nil {
		return fmt.Errorf("store: save lookup settings: %w", err)
	}
	return affectedOne(res)
}
