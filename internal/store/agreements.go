package store

import (
	"context"
	"database/sql"
	"time"
)

// Agreement is the proof that a Pass holder agreed to the Owner's terms.
type Agreement struct {
	At        time.Time
	KeepUntil time.Time
	Version   string // of the wording, over all languages
	Lang      string
	Wording   string // exactly as shown
	Label     string // of the Pass at that time
	UserAgent string
	Place     string
	DeviceID  int64 // zero once the device is deleted
}

// Agree records an agreement on a device that already holds the Pass.
func (s *Store) Agree(ctx context.Context, h *Holder, a Agreement) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := agree(ctx, tx, h.Pass, h.DeviceID, a, s.now()); err != nil {
		return err
	}
	return tx.Commit()
}

func agree(ctx context.Context, tx *sql.Tx, p *Pass, device int64, a Agreement, now time.Time) error {
	if _, err := tx.ExecContext(ctx, `INSERT INTO agreements (pass_id, device_id, at, keep_until, version, lang, wording, label, user_agent, place)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`, p.ID, device, unix(now), unix(a.KeepUntil), a.Version, a.Lang, a.Wording,
		p.DisplayLabel(), truncate(a.UserAgent, 300), truncate(a.Place, 80)); err != nil {
		return err
	}
	_, err := tx.ExecContext(ctx, `UPDATE devices SET agreed = ?, agreed_at = ? WHERE id = ?`, a.Version, unix(now), device)
	return err
}

// PassAgreements lists what was agreed to with a Pass, newest first.
func (s *Store) PassAgreements(ctx context.Context, passID int64) ([]Agreement, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT at, keep_until, version, lang, wording, label, user_agent, place, coalesce(device_id, 0)
		FROM agreements WHERE pass_id = ? ORDER BY at DESC, id DESC`, passID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Agreement
	for rows.Next() {
		var a Agreement
		var at, keep int64
		if err := rows.Scan(&at, &keep, &a.Version, &a.Lang, &a.Wording, &a.Label, &a.UserAgent, &a.Place, &a.DeviceID); err != nil {
			return nil, err
		}
		a.At, a.KeepUntil = time.Unix(at, 0), time.Unix(keep, 0)
		out = append(out, a)
	}
	return out, rows.Err()
}
