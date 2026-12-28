package store

import (
	"database/sql"
	"errors"
	"fmt"
)

// LookupSettings says which outside services birdy may query. A server flag that
// disables a service wins over it.
type LookupSettings struct {
	IRR bool
}

func (s *Store) GetLookupSettings() (LookupSettings, error) {
	l := LookupSettings{IRR: true}
	err := s.db.QueryRow(`SELECT lookup_irr FROM settings WHERE id = 1`).Scan(&l.IRR)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return LookupSettings{}, fmt.Errorf("store: get lookup settings: %w", err)
	}
	return l, nil
}

func (s *Store) SaveLookupSettings(l LookupSettings) error {
	res, err := s.db.Exec(`UPDATE settings SET lookup_irr = ?, updated_at = ? WHERE id = 1`, l.IRR, now())
	if err != nil {
		return fmt.Errorf("store: save lookup settings: %w", err)
	}
	return affectedOne(res)
}
