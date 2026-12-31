package store

import (
	"context"
	"database/sql"
	"errors"
	"strconv"
	"strings"
	"time"
)

// Pass kinds.
const (
	KindManual      = "manual"      // created by hand in the Owner app
	KindInPerson    = "in_person"   // shown as a QR code to someone met in person
	KindApplication = "application" // put into a job application
	KindRequest     = "request"     // issued by approving an Access Request
	KindPool        = "pool"        // pre-issued for offline use, not handed out yet
)

// InPersonTTL is how long an in-person Pass lasts after it is first used.
const InPersonTTL = 30 * 24 * time.Hour

// Daily bounds per Pass, far above real use: they keep one Pass holder from
// filling the disk.
const (
	MaxEventsPerDay  = 500
	MaxDevicesPerDay = 100
)

// ErrTooMany is returned when a Pass was opened on too many devices today.
var ErrTooMany = errors.New("too many new devices today")

// PoolSize is how many unlabeled Passes the Owner app keeps ready offline.
const PoolSize = 5

// ErrNotFound is returned for unknown ids.
var ErrNotFound = errors.New("not found")

// Pass is a personal, revocable credential for Full.
type Pass struct {
	ID          int64
	Token       string // kept so the Owner can show the link and QR again
	Label       string
	Company     string // optional; extras may show it to the visitor
	Kind        string
	Note        string
	CreatedAt   time.Time
	ExpiresAt   time.Time // zero: never
	RevokedAt   time.Time
	FirstUsedAt time.Time
	LastUsedAt  time.Time
	Devices     int
}

// Status is "active", "revoked", "expired" or "unused".
func (p *Pass) Status(now time.Time) string {
	switch {
	case !p.RevokedAt.IsZero():
		return "revoked"
	case !p.ExpiresAt.IsZero() && !now.Before(p.ExpiresAt):
		return "expired"
	case p.FirstUsedAt.IsZero():
		return "unused"
	}
	return "active"
}

// Valid reports whether the Pass grants Full right now.
func (p *Pass) Valid(now time.Time) bool {
	s := p.Status(now)
	return s == "active" || s == "unused"
}

// DisplayLabel never returns an empty string.
func (p *Pass) DisplayLabel() string {
	if strings.TrimSpace(p.Label) != "" {
		return p.Label
	}
	return "Unlabeled Pass #" + strconv.FormatInt(p.ID, 10)
}

const passCols = `p.id, p.token, p.label, p.company, p.kind, p.note, p.created_at, p.expires_at, p.revoked_at, p.first_used_at, p.last_used_at,
	(SELECT count(*) FROM devices d WHERE d.pass_id = p.id)`

func scanPass(row interface{ Scan(...any) error }) (*Pass, error) {
	var p Pass
	var created int64
	var exp, rev, first, last sql.NullInt64
	if err := row.Scan(&p.ID, &p.Token, &p.Label, &p.Company, &p.Kind, &p.Note, &created, &exp, &rev, &first, &last, &p.Devices); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	p.CreatedAt = time.Unix(created, 0)
	p.ExpiresAt, p.RevokedAt, p.FirstUsedAt, p.LastUsedAt = fromUnix(exp), fromUnix(rev), fromUnix(first), fromUnix(last)
	return &p, nil
}

// NewPass issues a Pass. A zero expiry means it never expires.
func (s *Store) NewPass(ctx context.Context, label, company, kind, note string, expires time.Time) (*Pass, error) {
	id, err := s.insertPass(ctx, s.db, label, company, kind, note, expires)
	if err != nil {
		return nil, err
	}
	return s.Pass(ctx, id)
}

// execer is a database or a transaction.
type execer interface {
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
}

func (s *Store) insertPass(ctx context.Context, db execer, label, company, kind, note string, expires time.Time) (int64, error) {
	var exp any
	if !expires.IsZero() {
		exp = unix(expires)
	}
	res, err := db.ExecContext(ctx, `INSERT INTO passes (token, label, company, kind, note, created_at, expires_at) VALUES (?, ?, ?, ?, ?, ?, ?)`,
		Token(18), strings.TrimSpace(label), strings.TrimSpace(company), kind, strings.TrimSpace(note), unix(s.now()), exp)
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

// Pass loads one Pass by id.
func (s *Store) Pass(ctx context.Context, id int64) (*Pass, error) {
	return scanPass(s.db.QueryRowContext(ctx, `SELECT `+passCols+` FROM passes p WHERE p.id = ?`, id))
}

// PassByToken loads the Pass a link carries.
func (s *Store) PassByToken(ctx context.Context, token string) (*Pass, error) {
	if token == "" {
		return nil, ErrNotFound
	}
	return scanPass(s.db.QueryRowContext(ctx, `SELECT `+passCols+` FROM passes p WHERE p.token = ?`, token))
}

// Passes lists all Passes except the offline pool, newest first.
func (s *Store) Passes(ctx context.Context) ([]*Pass, error) {
	return s.queryPasses(ctx, `SELECT `+passCols+` FROM passes p WHERE p.kind != ? ORDER BY coalesce(p.last_used_at, p.created_at) DESC`, KindPool)
}

// Pool lists the pre-issued Passes, oldest first.
func (s *Store) Pool(ctx context.Context) ([]*Pass, error) {
	return s.queryPasses(ctx, `SELECT `+passCols+` FROM passes p WHERE p.kind = ? AND p.revoked_at IS NULL ORDER BY p.id`, KindPool)
}

func (s *Store) queryPasses(ctx context.Context, q string, args ...any) ([]*Pass, error) {
	rows, err := s.db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*Pass
	for rows.Next() {
		p, err := scanPass(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// FillPool tops the offline pool up to PoolSize. Counting and topping up are
// one transaction, so requests arriving together can't overfill it.
func (s *Store) FillPool(ctx context.Context) ([]*Pass, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	var n int
	if err := tx.QueryRowContext(ctx, `SELECT count(*) FROM passes WHERE kind = ? AND revoked_at IS NULL`, KindPool).Scan(&n); err != nil {
		return nil, err
	}
	for ; n < PoolSize; n++ {
		if _, err := s.insertPass(ctx, tx, "", "", KindPool, "", time.Time{}); err != nil {
			return nil, err
		}
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return s.Pool(ctx)
}

// RevokePool revokes every pre-issued Pass that nobody has used yet.
func (s *Store) RevokePool(ctx context.Context) error {
	_, err := s.db.ExecContext(ctx, `UPDATE passes SET revoked_at = ? WHERE kind = ? AND revoked_at IS NULL`, unix(s.now()), KindPool)
	return err
}

// UpdatePass changes label, company, note and expiry. Labeling a pooled Pass takes
// it out of the pool as an in-person Pass; without an expiry of its own it then
// lasts InPersonTTL from now, as if it had been opened.
func (s *Store) UpdatePass(ctx context.Context, id int64, label, company, note string, expires time.Time) error {
	var exp any
	if !expires.IsZero() {
		exp = unix(expires)
	}
	label = strings.TrimSpace(label)
	// SET expressions see the row as it was, so kind here is the old kind.
	res, err := s.db.ExecContext(ctx, `UPDATE passes SET label = ?, company = ?, note = ?,
		expires_at = CASE WHEN kind = ? AND ? != '' AND ? IS NULL THEN ? ELSE ? END,
		kind = CASE WHEN kind = ? AND ? != '' THEN ? ELSE kind END WHERE id = ?`,
		label, strings.TrimSpace(company), strings.TrimSpace(note),
		KindPool, label, exp, unix(s.now().Add(InPersonTTL)), exp,
		KindPool, label, KindInPerson, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// RevokePass ends a Pass immediately, on every device.
func (s *Store) RevokePass(ctx context.Context, id int64) error {
	_, err := s.db.ExecContext(ctx, `UPDATE passes SET revoked_at = ? WHERE id = ? AND revoked_at IS NULL`, unix(s.now()), id)
	return err
}

// Visit is what opening a Pass link produced.
type Visit struct {
	Pass      *Pass
	Session   string // new device session token for the cookie
	FirstUse  bool
	NewDevice int       // device count after this visit
	PrevUsed  time.Time // when the Pass was last used before this visit
}

// OpenPass records a Pass link being opened on a new device and returns a
// device session. A pooled Pass leaves the pool on first use and starts its
// in-person expiry. a is what the visitor agreed to, or nil without terms.
func (s *Store) OpenPass(ctx context.Context, p *Pass, userAgent, place string, a *Agreement) (*Visit, error) {
	now := s.now()
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	var today int
	if err := tx.QueryRowContext(ctx, `SELECT count(*) FROM devices WHERE pass_id = ? AND first_seen > ?`, p.ID, unix(now.Add(-24*time.Hour))).Scan(&today); err != nil {
		return nil, err
	}
	if today >= MaxDevicesPerDay {
		return nil, ErrTooMany
	}
	first := p.FirstUsedAt.IsZero()
	if first {
		if p.Kind == KindPool {
			if _, err := tx.ExecContext(ctx, `UPDATE passes SET kind = ?, expires_at = ? WHERE id = ?`, KindInPerson, unix(now.Add(InPersonTTL)), p.ID); err != nil {
				return nil, err
			}
		}
		if _, err := tx.ExecContext(ctx, `UPDATE passes SET first_used_at = ? WHERE id = ? AND first_used_at IS NULL`, unix(now), p.ID); err != nil {
			return nil, err
		}
	}
	if _, err := tx.ExecContext(ctx, `UPDATE passes SET last_used_at = ? WHERE id = ?`, unix(now), p.ID); err != nil {
		return nil, err
	}
	tok := Token(32)
	res, err := tx.ExecContext(ctx, `INSERT INTO devices (pass_id, session_hash, user_agent, place, first_seen, last_seen) VALUES (?, ?, ?, ?, ?, ?)`,
		p.ID, Hash(tok), truncate(userAgent, 300), truncate(place, 80), unix(now), unix(now))
	if err != nil {
		return nil, err
	}
	devID, _ := res.LastInsertId()
	if _, err := tx.ExecContext(ctx, `INSERT INTO events (pass_id, device_id, at, kind, place) VALUES (?, ?, ?, 'open', ?)`, p.ID, devID, unix(now), truncate(place, 80)); err != nil {
		return nil, err
	}
	if a != nil {
		if err := agree(ctx, tx, p, devID, *a, now); err != nil {
			return nil, err
		}
	}
	var n int
	if err := tx.QueryRowContext(ctx, `SELECT count(*) FROM devices WHERE pass_id = ?`, p.ID).Scan(&n); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	fresh, err := s.Pass(ctx, p.ID)
	if err != nil {
		return nil, err
	}
	return &Visit{Pass: fresh, Session: tok, FirstUse: first, NewDevice: n, PrevUsed: p.LastUsedAt}, nil
}

// Holder is a device that holds a Pass.
type Holder struct {
	Pass     *Pass
	DeviceID int64
	Agreed   string // version of the terms agreed to on this device
	AgreedAt time.Time
}

// HolderBySession resolves a device session cookie. It returns nil if the
// session is unknown or its Pass no longer grants Full.
func (s *Store) HolderBySession(ctx context.Context, session string) (*Holder, error) {
	if session == "" {
		return nil, nil
	}
	var passID, devID int64
	var agreed string
	var agreedAt int64
	err := s.db.QueryRowContext(ctx, `SELECT pass_id, id, agreed, agreed_at FROM devices WHERE session_hash = ?`, Hash(session)).Scan(&passID, &devID, &agreed, &agreedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	p, err := s.Pass(ctx, passID)
	if err != nil {
		return nil, err
	}
	if !p.Valid(s.now()) {
		return nil, nil
	}
	return &Holder{Pass: p, DeviceID: devID, Agreed: agreed, AgreedAt: time.Unix(agreedAt, 0)}, nil
}

// Record logs what a Pass holder did, up to MaxEventsPerDay.
func (s *Store) Record(ctx context.Context, h *Holder, kind, path, detail, place string) error {
	now := unix(s.now())
	if _, err := s.db.ExecContext(ctx, `INSERT INTO events (pass_id, device_id, at, kind, path, detail, place)
		SELECT ?, ?, ?, ?, ?, ?, ? WHERE (SELECT count(*) FROM events WHERE pass_id = ? AND at > ?) < ?`,
		h.Pass.ID, h.DeviceID, now, kind, truncate(path, 200), truncate(detail, 200), truncate(place, 80),
		h.Pass.ID, now-86400, MaxEventsPerDay); err != nil {
		return err
	}
	// Two calls: in one multi-statement Exec the driver binds the first two
	// arguments to both statements.
	if _, err := s.db.ExecContext(ctx, `UPDATE devices SET last_seen = ? WHERE id = ?`, now, h.DeviceID); err != nil {
		return err
	}
	_, err := s.db.ExecContext(ctx, `UPDATE passes SET last_used_at = ? WHERE id = ?`, now, h.Pass.ID)
	return err
}

// Event is one logged action.
type Event struct {
	At       time.Time
	Kind     string
	Path     string
	Detail   string
	Place    string
	DeviceID int64
	PassID   int64
	Label    string // of the Pass, in Activity
}

// PassEvents lists a Pass's log, newest first.
func (s *Store) PassEvents(ctx context.Context, passID int64, limit int) ([]Event, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT at, kind, path, detail, place, coalesce(device_id, 0) FROM events WHERE pass_id = ? ORDER BY at DESC, id DESC LIMIT ?`, passID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Event
	for rows.Next() {
		var e Event
		var at int64
		if err := rows.Scan(&at, &e.Kind, &e.Path, &e.Detail, &e.Place, &e.DeviceID); err != nil {
			return nil, err
		}
		e.At = time.Unix(at, 0)
		out = append(out, e)
	}
	return out, rows.Err()
}

// Device is one browser holding a Pass.
type Device struct {
	ID                  int64
	UserAgent, Place    string
	FirstSeen, LastSeen time.Time
}

// PassDevices lists the devices of a Pass, oldest first.
func (s *Store) PassDevices(ctx context.Context, passID int64) ([]Device, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id, user_agent, place, first_seen, last_seen FROM devices WHERE pass_id = ? ORDER BY first_seen`, passID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Device
	for rows.Next() {
		var d Device
		var f, l int64
		if err := rows.Scan(&d.ID, &d.UserAgent, &d.Place, &f, &l); err != nil {
			return nil, err
		}
		d.FirstSeen, d.LastSeen = time.Unix(f, 0), time.Unix(l, 0)
		out = append(out, d)
	}
	return out, rows.Err()
}

// PassStats counts active Passes and Passes opened in the last 7 days.
func (s *Store) PassStats(ctx context.Context) (active, opened7d int, err error) {
	now := unix(s.now())
	err = s.db.QueryRowContext(ctx, `SELECT
		(SELECT count(*) FROM passes WHERE kind != ? AND revoked_at IS NULL AND (expires_at IS NULL OR expires_at > ?)),
		(SELECT count(DISTINCT pass_id) FROM events WHERE at > ?)`, KindPool, now, now-7*86400).Scan(&active, &opened7d)
	return active, opened7d, err
}
