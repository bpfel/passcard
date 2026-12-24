package store

import (
	"context"
	"time"
)

// Count adds one to today's (UTC) counter for key. Counters hold no
// personal data: no IP, no cookie, no visitor id.
func (s *Store) Count(ctx context.Context, key string) error {
	_, err := s.db.ExecContext(ctx, `INSERT INTO daily (day, key, n) VALUES (?, ?, 1)
		ON CONFLICT (day, key) DO UPDATE SET n = n + 1`, s.now().UTC().Format("2006-01-02"), truncate(key, 120))
	return err
}

// DayCount is one counter on one day.
type DayCount struct {
	Day, Key string
	N        int
}

// Counts returns counters from the last days (today included), oldest first.
func (s *Store) Counts(ctx context.Context, days int) ([]DayCount, error) {
	since := s.now().UTC().AddDate(0, 0, -(days - 1)).Format("2006-01-02")
	rows, err := s.db.QueryContext(ctx, `SELECT day, key, n FROM daily WHERE day >= ? ORDER BY day, key`, since)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []DayCount
	for rows.Next() {
		var c DayCount
		if err := rows.Scan(&c.Day, &c.Key, &c.N); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// Activity lists the latest Pass events across all Passes.
func (s *Store) Activity(ctx context.Context, limit int) ([]Event, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT e.at, e.kind, e.path, e.detail, e.place, coalesce(e.device_id, 0), e.pass_id, p.label
		FROM events e JOIN passes p ON p.id = e.pass_id ORDER BY e.at DESC, e.id DESC LIMIT ?`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Event
	for rows.Next() {
		var e Event
		var at int64
		if err := rows.Scan(&at, &e.Kind, &e.Path, &e.Detail, &e.Place, &e.DeviceID, &e.PassID, &e.Label); err != nil {
			return nil, err
		}
		e.At = time.Unix(at, 0)
		out = append(out, e)
	}
	return out, rows.Err()
}
