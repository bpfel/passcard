package store

import (
	"context"
	"database/sql"
	"errors"
	"time"
)

// Request statuses.
const (
	StatusUnverified = "unverified" // email not confirmed yet
	StatusPending    = "pending"    // verified, waiting for the Owner
	StatusApproved   = "approved"
	StatusDeclined   = "declined"
)

// VerifyTTL is how long a magic link works.
const VerifyTTL = 30 * time.Minute

// Retention periods.
const (
	DeclinedRetention = 90 * 24 * time.Hour  // declined or ignored Access Requests
	MessageRetention  = 365 * 24 * time.Hour // Messages
	ReminderAfter     = 48 * time.Hour       // remind the Owner of unanswered requests
)

// Request is an Access Request.
type Request struct {
	ID                               int64
	Lang, Name, Company, Email       string
	Reason, Message, Status          string
	CreatedAt, VerifiedAt, DecidedAt time.Time
	PassID                           int64
}

const requestCols = `id, lang, name, company, email, reason, message, status, created_at, verified_at, decided_at, coalesce(pass_id, 0)`

func scanRequest(row interface{ Scan(...any) error }) (*Request, error) {
	var r Request
	var created int64
	var verified, decided sql.NullInt64
	if err := row.Scan(&r.ID, &r.Lang, &r.Name, &r.Company, &r.Email, &r.Reason, &r.Message, &r.Status, &created, &verified, &decided, &r.PassID); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	r.CreatedAt, r.VerifiedAt, r.DecidedAt = time.Unix(created, 0), fromUnix(verified), fromUnix(decided)
	return &r, nil
}

// NewRequest stores an unverified Access Request and returns its magic-link token.
func (s *Store) NewRequest(ctx context.Context, r *Request) (string, error) {
	tok := Token(24)
	now := s.now()
	res, err := s.db.ExecContext(ctx, `INSERT INTO requests (lang, name, company, email, reason, message, status, verify_hash, verify_expires, created_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`, r.Lang, r.Name, r.Company, r.Email, r.Reason, r.Message, StatusUnverified,
		Hash(tok), unix(now.Add(VerifyTTL)), unix(now))
	if err != nil {
		return "", err
	}
	r.ID, _ = res.LastInsertId()
	r.Status, r.CreatedAt = StatusUnverified, now
	return tok, nil
}

// RequestByVerifyToken finds the unverified request a magic link belongs to.
func (s *Store) RequestByVerifyToken(ctx context.Context, token string) (*Request, error) {
	return scanRequest(s.db.QueryRowContext(ctx, `SELECT `+requestCols+` FROM requests
		WHERE verify_hash = ? AND status = ? AND verify_expires > ?`, Hash(token), StatusUnverified, unix(s.now())))
}

// VerifyRequest confirms the email of a request; the token works once.
func (s *Store) VerifyRequest(ctx context.Context, token string) (*Request, error) {
	r, err := s.RequestByVerifyToken(ctx, token)
	if err != nil {
		return nil, err
	}
	if _, err := s.db.ExecContext(ctx, `UPDATE requests SET status = ?, verified_at = ?, verify_hash = NULL WHERE id = ?`,
		StatusPending, unix(s.now()), r.ID); err != nil {
		return nil, err
	}
	return s.Request(ctx, r.ID)
}

// Request loads one Access Request.
func (s *Store) Request(ctx context.Context, id int64) (*Request, error) {
	return scanRequest(s.db.QueryRowContext(ctx, `SELECT `+requestCols+` FROM requests WHERE id = ?`, id))
}

// Requests lists verified requests, pending first, newest first.
func (s *Store) Requests(ctx context.Context) ([]*Request, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+requestCols+` FROM requests WHERE status != ?
		ORDER BY status = 'pending' DESC, created_at DESC LIMIT 200`, StatusUnverified)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*Request
	for rows.Next() {
		r, err := scanRequest(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// ApproveRequest issues a Pass for the request and links it.
func (s *Store) ApproveRequest(ctx context.Context, id int64) (*Request, *Pass, error) {
	r, err := s.Request(ctx, id)
	if err != nil {
		return nil, nil, err
	}
	errDecided := errors.New("only pending requests can be approved")
	if r.Status != StatusPending {
		return nil, nil, errDecided
	}
	label := r.Name
	if r.Company != "" {
		label += ", " + r.Company
	}
	// One transaction that claims the request first: a double tap can't
	// issue two Passes.
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, nil, err
	}
	defer tx.Rollback()
	res, err := tx.ExecContext(ctx, `UPDATE requests SET status = ?, decided_at = ? WHERE id = ? AND status = ?`,
		StatusApproved, unix(s.now()), id, StatusPending)
	if err != nil {
		return nil, nil, err
	}
	if n, _ := res.RowsAffected(); n != 1 {
		return nil, nil, errDecided
	}
	pid, err := s.insertPass(ctx, tx, label, r.Company, KindRequest, "Access Request: "+r.Reason, time.Time{})
	if err != nil {
		return nil, nil, err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE requests SET pass_id = ? WHERE id = ?`, pid, id); err != nil {
		return nil, nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, nil, err
	}
	p, err := s.Pass(ctx, pid)
	if err != nil {
		return nil, nil, err
	}
	r, err = s.Request(ctx, id)
	return r, p, err
}

// DeclineRequest marks a request declined; nobody is told.
func (s *Store) DeclineRequest(ctx context.Context, id int64) error {
	_, err := s.db.ExecContext(ctx, `UPDATE requests SET status = ?, decided_at = ? WHERE id = ? AND status = ?`,
		StatusDeclined, unix(s.now()), id, StatusPending)
	return err
}

// RecentRequestsFrom counts requests from an email address since t (rate limit).
func (s *Store) RecentRequestsFrom(ctx context.Context, email string, since time.Time) (int, error) {
	var n int
	err := s.db.QueryRowContext(ctx, `SELECT count(*) FROM requests WHERE email = ? AND created_at > ?`, email, unix(since)).Scan(&n)
	return n, err
}

// DueReminders returns pending requests older than ReminderAfter that have
// not been reminded about. MarkReminded marks them once the reminder is out.
func (s *Store) DueReminders(ctx context.Context) ([]*Request, error) {
	cutoff := unix(s.now().Add(-ReminderAfter))
	rows, err := s.db.QueryContext(ctx, `SELECT `+requestCols+` FROM requests WHERE status = ? AND verified_at < ? AND reminded_at IS NULL`, StatusPending, cutoff)
	if err != nil {
		return nil, err
	}
	var out []*Request
	for rows.Next() {
		r, err := scanRequest(rows)
		if err != nil {
			rows.Close()
			return nil, err
		}
		out = append(out, r)
	}
	rows.Close()
	return out, rows.Err()
}

// MarkReminded records that the Owner was reminded about these requests.
func (s *Store) MarkReminded(ctx context.Context, reqs []*Request) error {
	for _, r := range reqs {
		if _, err := s.db.ExecContext(ctx, `UPDATE requests SET reminded_at = ? WHERE id = ?`, unix(s.now()), r.ID); err != nil {
			return err
		}
	}
	return nil
}

// Message is a note sent through the contact form.
type Message struct {
	ID                int64
	Lang, Name, Email string
	Body              string
	CreatedAt, ReadAt time.Time
}

// NewMessage stores a Message.
func (s *Store) NewMessage(ctx context.Context, m *Message) error {
	res, err := s.db.ExecContext(ctx, `INSERT INTO messages (lang, name, email, body, created_at) VALUES (?, ?, ?, ?, ?)`,
		m.Lang, m.Name, m.Email, m.Body, unix(s.now()))
	if err != nil {
		return err
	}
	m.ID, _ = res.LastInsertId()
	return nil
}

// MessagesSince counts the Messages that came in after t.
func (s *Store) MessagesSince(ctx context.Context, t time.Time) (n int, err error) {
	err = s.db.QueryRowContext(ctx, `SELECT count(*) FROM messages WHERE created_at > ?`, unix(t)).Scan(&n)
	return
}

// Messages lists Messages, newest first.
func (s *Store) Messages(ctx context.Context) ([]*Message, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id, lang, name, email, body, created_at, read_at FROM messages ORDER BY created_at DESC LIMIT 1000`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*Message
	for rows.Next() {
		var m Message
		var created int64
		var read sql.NullInt64
		if err := rows.Scan(&m.ID, &m.Lang, &m.Name, &m.Email, &m.Body, &created, &read); err != nil {
			return nil, err
		}
		m.CreatedAt, m.ReadAt = time.Unix(created, 0), fromUnix(read)
		out = append(out, &m)
	}
	return out, rows.Err()
}

// MarkMessagesRead marks the Messages up to id read: the ones the Owner has
// seen, not one that came in meanwhile.
func (s *Store) MarkMessagesRead(ctx context.Context, upTo int64) error {
	_, err := s.db.ExecContext(ctx, `UPDATE messages SET read_at = ? WHERE read_at IS NULL AND id <= ?`, unix(s.now()), upTo)
	return err
}

// DeleteMessage removes one Message.
func (s *Store) DeleteMessage(ctx context.Context, id int64) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM messages WHERE id = ?`, id)
	return err
}

// InboxCounts returns pending requests and unread Messages.
func (s *Store) InboxCounts(ctx context.Context) (pending, unread int, err error) {
	err = s.db.QueryRowContext(ctx, `SELECT (SELECT count(*) FROM requests WHERE status = ?), (SELECT count(*) FROM messages WHERE read_at IS NULL)`,
		StatusPending).Scan(&pending, &unread)
	return
}

// PushSubscription is one browser the Owner allowed notifications on.
type PushSubscription struct {
	Endpoint, P256dh, Auth string
}

// AddPushSubscription stores or refreshes a subscription of the device that
// is signed in with the given session.
func (s *Store) AddPushSubscription(ctx context.Context, p PushSubscription, session, ua string) error {
	_, err := s.db.ExecContext(ctx, `INSERT INTO push_subscriptions (endpoint, p256dh, auth, user_agent, created_at, credential_id, session_hash)
		VALUES (?, ?, ?, ?, ?, (SELECT credential_id FROM owner_sessions WHERE token_hash = ?), ?)
		ON CONFLICT (endpoint) DO UPDATE SET p256dh = excluded.p256dh, auth = excluded.auth, credential_id = excluded.credential_id, session_hash = excluded.session_hash`,
		p.Endpoint, p.P256dh, p.Auth, truncate(ua, 200), unix(s.now()), Hash(session), Hash(session))
	return err
}

// PushSubscriptions lists all subscriptions.
func (s *Store) PushSubscriptions(ctx context.Context) ([]PushSubscription, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT endpoint, p256dh, auth FROM push_subscriptions`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []PushSubscription
	for rows.Next() {
		var p PushSubscription
		if err := rows.Scan(&p.Endpoint, &p.P256dh, &p.Auth); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// DeletePushSubscription forgets a subscription the push service rejected.
func (s *Store) DeletePushSubscription(ctx context.Context, endpoint string) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM push_subscriptions WHERE endpoint = ?`, endpoint)
	return err
}

// Cleanup applies the retention periods. It returns how many rows went.
func (s *Store) Cleanup(ctx context.Context) (int64, error) {
	now := s.now()
	var total int64
	for _, q := range []struct {
		sql  string
		args []any
	}{
		// Unverified requests die with their magic link (kept a day for rate limiting).
		{`DELETE FROM requests WHERE status = ? AND created_at < ?`, []any{StatusUnverified, unix(now.Add(-24 * time.Hour))}},
		{`DELETE FROM requests WHERE status = ? AND decided_at < ?`, []any{StatusDeclined, unix(now.Add(-DeclinedRetention))}},
		{`DELETE FROM requests WHERE status = ? AND verified_at < ?`, []any{StatusPending, unix(now.Add(-DeclinedRetention))}},
		// Approved ones go together with the log of their Pass.
		{`DELETE FROM requests WHERE status = ? AND decided_at < ? AND NOT EXISTS (SELECT 1 FROM passes p WHERE p.id = requests.pass_id
			AND (p.revoked_at IS NULL OR p.revoked_at >= ?) AND (p.expires_at IS NULL OR p.expires_at >= ?))`,
			[]any{StatusApproved, unix(now.Add(-LogRetention)), unix(now.Add(-LogRetention)), unix(now.Add(-LogRetention))}},
		{`DELETE FROM messages WHERE created_at < ?`, []any{unix(now.Add(-MessageRetention))}},
		{`DELETE FROM agreements WHERE keep_until < ?`, []any{unix(now)}},
	} {
		res, err := s.db.ExecContext(ctx, q.sql, q.args...)
		if err != nil {
			return total, err
		}
		n, _ := res.RowsAffected()
		total += n
	}
	n, err := s.cleanupMore(ctx, now)
	return total + n, err
}

// LogRetention is how long a Pass's log outlives the Pass's validity.
const LogRetention = 90 * 24 * time.Hour

// cleanupMore deletes the logs and devices of Passes revoked or expired
// more than LogRetention ago, and clears whom they were for. The Pass itself
// stays, as a record; what was agreed to is kept apart, in agreements.
func (s *Store) cleanupMore(ctx context.Context, now time.Time) (int64, error) {
	cutoff := unix(now.Add(-LogRetention))
	dead := `SELECT id FROM passes WHERE (revoked_at IS NOT NULL AND revoked_at < ?) OR (expires_at IS NOT NULL AND expires_at < ?)`
	var total int64
	for _, q := range []string{
		`DELETE FROM events WHERE pass_id IN (` + dead + `)`,
		`DELETE FROM devices WHERE pass_id IN (` + dead + `)`,
		`UPDATE passes SET label = '', company = '', note = '' WHERE (label != '' OR company != '' OR note != '') AND id IN (` + dead + `)`,
	} {
		res, err := s.db.ExecContext(ctx, q, cutoff, cutoff)
		if err != nil {
			return total, err
		}
		n, _ := res.RowsAffected()
		total += n
	}
	return total, nil
}
