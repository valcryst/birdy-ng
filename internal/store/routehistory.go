package store

import (
	"database/sql"
	"fmt"
	"time"
)

type RouteCounts struct {
	Imported  int
	Exported  int
	Preferred int
	// Filtered is invalid when the channel does not keep filtered routes: BIRD
	// then prints no number, which is not the same as zero.
	Filtered sql.NullInt64
}

// RouteRun is a stretch of equal readings of one channel, taken every Step from
// From to To. A quiet peer costs one row however long it stays quiet.
type RouteRun struct {
	Protocol string
	Family   string
	From, To time.Time
	Step     time.Duration
	// AfterGap marks a run that follows a session loss, which can be shorter than
	// Step and so invisible in the timestamps.
	AfterGap bool
	RouteCounts
}

// SaveRouteRuns extends a run in place when it was saved before and has grown since.
func (s *Store) SaveRouteRuns(runs []RouteRun) error {
	if len(runs) == 0 {
		return nil
	}
	tx, err := s.db.Begin()
	if err != nil {
		return fmt.Errorf("store: save route history: %w", err)
	}
	defer tx.Rollback()
	stmt, err := tx.Prepare(`
		INSERT INTO route_history (protocol, family, ts, until, step, after_gap, imported, filtered, exported, preferred)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(protocol, family, ts) DO UPDATE SET until = excluded.until`)
	if err != nil {
		return fmt.Errorf("store: save route history: %w", err)
	}
	defer stmt.Close()
	for _, r := range runs {
		if _, err := stmt.Exec(r.Protocol, r.Family, r.From.Unix(), r.To.Unix(), int64(r.Step/time.Second),
			r.AfterGap, r.Imported, r.Filtered, r.Exported, r.Preferred); err != nil {
			return fmt.Errorf("store: save route history: %w", err)
		}
	}
	return tx.Commit()
}

// ListRouteRuns orders by family, then by time. A run that began before since
// counts as long as it reaches it.
func (s *Store) ListRouteRuns(protocol string, since time.Time) ([]RouteRun, error) {
	rows, err := s.db.Query(`
		SELECT protocol, family, ts, until, step, after_gap, imported, filtered, exported, preferred
		FROM route_history WHERE protocol = ? AND until >= ? ORDER BY family, ts`,
		protocol, since.Unix())
	if err != nil {
		return nil, fmt.Errorf("store: list route history: %w", err)
	}
	defer rows.Close()
	var out []RouteRun
	for rows.Next() {
		var (
			r              RouteRun
			from, to, step int64
		)
		if err := rows.Scan(&r.Protocol, &r.Family, &from, &to, &step, &r.AfterGap,
			&r.Imported, &r.Filtered, &r.Exported, &r.Preferred); err != nil {
			return nil, fmt.Errorf("store: list route history: %w", err)
		}
		r.From, r.To, r.Step = time.Unix(from, 0), time.Unix(to, 0), time.Duration(step)*time.Second
		out = append(out, r)
	}
	return out, rows.Err()
}

func (s *Store) PruneRouteHistory(before time.Time) (int64, error) {
	// ts is implied by until, but it is the indexed column.
	res, err := s.db.Exec(`DELETE FROM route_history WHERE ts < ? AND until < ?`, before.Unix(), before.Unix())
	if err != nil {
		return 0, fmt.Errorf("store: prune route history: %w", err)
	}
	return res.RowsAffected()
}

// A nil field was never chosen in Settings, so the server flag decides.
type CollectionSettings struct {
	PollInterval    *time.Duration
	HistoryInterval *time.Duration // 0 records nothing
	HistoryRetain   *time.Duration
}

func (s *Store) GetCollectionSettings() (CollectionSettings, error) {
	var poll, interval, retain sql.NullInt64
	err := s.db.QueryRow(`SELECT poll_interval_s, history_interval_s, history_retain_s FROM settings WHERE id = 1`).
		Scan(&poll, &interval, &retain)
	if err != nil && err != sql.ErrNoRows {
		return CollectionSettings{}, fmt.Errorf("store: get collection settings: %w", err)
	}
	seconds := func(v sql.NullInt64) *time.Duration {
		if !v.Valid {
			return nil
		}
		d := time.Duration(v.Int64) * time.Second
		return &d
	}
	return CollectionSettings{PollInterval: seconds(poll), HistoryInterval: seconds(interval), HistoryRetain: seconds(retain)}, nil
}

func (s *Store) SaveCollectionSettings(c CollectionSettings) error {
	seconds := func(d *time.Duration) any {
		if d == nil {
			return nil
		}
		return int64(*d / time.Second)
	}
	res, err := s.db.Exec(`UPDATE settings SET poll_interval_s = ?, history_interval_s = ?, history_retain_s = ?, updated_at = ? WHERE id = 1`,
		seconds(c.PollInterval), seconds(c.HistoryInterval), seconds(c.HistoryRetain), now())
	if err != nil {
		return fmt.Errorf("store: save collection settings: %w", err)
	}
	return affectedOne(res)
}
