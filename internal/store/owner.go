package store

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/go-webauthn/webauthn/webauthn"
)

// OwnerSessionTTL is how long an Owner stays signed in on a device.
const OwnerSessionTTL = 30 * 24 * time.Hour

// OwnerCredential is a registered passkey.
type OwnerCredential struct {
	Name       string
	CreatedAt  time.Time
	LastUsedAt time.Time
	Credential webauthn.Credential
}

// OwnerCredentials lists the registered passkeys.
func (s *Store) OwnerCredentials(ctx context.Context) ([]OwnerCredential, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT data, name, created_at, last_used_at FROM owner_credentials ORDER BY created_at`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []OwnerCredential
	for rows.Next() {
		var data string
		var c OwnerCredential
		var created int64
		var used sql.NullInt64
		if err := rows.Scan(&data, &c.Name, &created, &used); err != nil {
			return nil, err
		}
		if err := json.Unmarshal([]byte(data), &c.Credential); err != nil {
			return nil, err
		}
		c.CreatedAt, c.LastUsedAt = time.Unix(created, 0), fromUnix(used)
		out = append(out, c)
	}
	return out, rows.Err()
}

// HasOwner reports whether any passkey is registered.
func (s *Store) HasOwner(ctx context.Context) (bool, error) {
	var n int
	err := s.db.QueryRowContext(ctx, `SELECT count(*) FROM owner_credentials`).Scan(&n)
	return n > 0, err
}

// AddOwnerCredential stores a new passkey.
func (s *Store) AddOwnerCredential(ctx context.Context, name string, c *webauthn.Credential) error {
	data, err := json.Marshal(c)
	if err != nil {
		return err
	}
	_, err = s.db.ExecContext(ctx, `INSERT INTO owner_credentials (id, data, name, created_at) VALUES (?, ?, ?, ?)`,
		c.ID, string(data), name, unix(s.now()))
	return err
}

// ReplaceOwnerCredentials stores the passkey made after a recovery and, in the
// same step, removes every other one with its sessions and notifications: a
// lost device's passkey must not keep working. There is never a moment
// without a passkey, so setup can't be reopened.
func (s *Store) ReplaceOwnerCredentials(ctx context.Context, name string, c *webauthn.Credential) error {
	data, err := json.Marshal(c)
	if err != nil {
		return err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, q := range []string{`DELETE FROM owner_credentials`, `DELETE FROM owner_sessions`, `DELETE FROM push_subscriptions`} {
		if _, err := tx.ExecContext(ctx, q); err != nil {
			return err
		}
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO owner_credentials (id, data, name, created_at) VALUES (?, ?, ?, ?)`,
		c.ID, string(data), name, unix(s.now())); err != nil {
		return err
	}
	return tx.Commit()
}

// UpdateOwnerCredential stores the sign counter and flags after a login.
func (s *Store) UpdateOwnerCredential(ctx context.Context, c *webauthn.Credential) error {
	data, err := json.Marshal(c)
	if err != nil {
		return err
	}
	_, err = s.db.ExecContext(ctx, `UPDATE owner_credentials SET data = ?, last_used_at = ? WHERE id = ?`, string(data), unix(s.now()), c.ID)
	return err
}

// DeleteOwnerCredential removes a passkey, but never the last one. Devices
// signed in with it are signed out and get no more notifications.
func (s *Store) DeleteOwnerCredential(ctx context.Context, id []byte) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var n int
	if err := tx.QueryRowContext(ctx, `SELECT count(*) FROM owner_credentials`).Scan(&n); err != nil {
		return err
	}
	if n <= 1 {
		return errors.New("the last passkey cannot be removed")
	}
	for _, table := range []string{"owner_credentials WHERE id", "owner_sessions WHERE credential_id", "push_subscriptions WHERE credential_id"} {
		if _, err := tx.ExecContext(ctx, `DELETE FROM `+table+` = ?`, id); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// NewOwnerSession creates a session for a passkey and returns its token.
func (s *Store) NewOwnerSession(ctx context.Context, credentialID []byte, userAgent string) (string, error) {
	tok := Token(32)
	now := s.now()
	_, err := s.db.ExecContext(ctx, `INSERT INTO owner_sessions (token_hash, credential_id, created_at, expires_at, user_agent) VALUES (?, ?, ?, ?, ?)`,
		Hash(tok), credentialID, unix(now), unix(now.Add(OwnerSessionTTL)), truncate(userAgent, 200))
	return tok, err
}

// ValidOwnerSession reports whether the token is a live session.
func (s *Store) ValidOwnerSession(ctx context.Context, token string) (bool, error) {
	if token == "" {
		return false, nil
	}
	var exp int64
	err := s.db.QueryRowContext(ctx, `SELECT expires_at FROM owner_sessions WHERE token_hash = ?`, Hash(token)).Scan(&exp)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return s.now().Unix() < exp, nil
}

// EndOwnerSession signs a device out and stops its notifications.
func (s *Store) EndOwnerSession(ctx context.Context, token string) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM push_subscriptions WHERE session_hash = ?; DELETE FROM owner_sessions WHERE token_hash = ?`, Hash(token), Hash(token))
	return err
}

// EndAllOwnerSessions signs every device out and stops its notifications
// (after recovery).
func (s *Store) EndAllOwnerSessions(ctx context.Context) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM owner_sessions; DELETE FROM push_subscriptions`)
	return err
}

// NewRecoveryCodes replaces all recovery codes with n fresh ones and returns them.
func (s *Store) NewRecoveryCodes(ctx context.Context, n int) ([]string, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `DELETE FROM recovery_codes`); err != nil {
		return nil, err
	}
	codes := make([]string, n)
	for i := range codes {
		codes[i] = recoveryCode()
		if _, err := tx.ExecContext(ctx, `INSERT INTO recovery_codes (code_hash) VALUES (?)`, Hash(normalizeCode(codes[i]))); err != nil {
			return nil, err
		}
	}
	return codes, tx.Commit()
}

// UseRecoveryCode consumes a recovery code; it works once.
func (s *Store) UseRecoveryCode(ctx context.Context, code string) (bool, error) {
	res, err := s.db.ExecContext(ctx, `UPDATE recovery_codes SET used_at = ? WHERE code_hash = ? AND used_at IS NULL`,
		unix(s.now()), Hash(normalizeCode(code)))
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n == 1, err
}

// SetupCode returns the one-time code for registering the first passkey,
// creating it if needed. It returns "" once an Owner exists.
func (s *Store) SetupCode(ctx context.Context) (string, error) {
	if ok, err := s.HasOwner(ctx); err != nil || ok {
		return "", err
	}
	if v, err := s.Setting(ctx, "setup_code"); err != nil || v != nil {
		return string(v), err
	}
	code := recoveryCode()
	return code, s.SetSetting(ctx, "setup_code", []byte(code))
}

// CheckSetupCode compares in constant time.
func (s *Store) CheckSetupCode(ctx context.Context, code string) (bool, error) {
	want, err := s.SetupCode(ctx)
	if err != nil || want == "" {
		return false, err
	}
	return subtle.ConstantTimeCompare([]byte(normalizeCode(want)), []byte(normalizeCode(code))) == 1, nil
}

// recoveryCode is 4 groups of 4 from an unambiguous alphabet (~80 bits).
func recoveryCode() string {
	const alphabet = "abcdefghjkmnpqrstuvwxyz23456789"
	raw := make([]byte, 16)
	if _, err := rand.Read(raw); err != nil {
		panic(err)
	}
	var b strings.Builder
	for i := 0; i < 16; i++ {
		if i > 0 && i%4 == 0 {
			b.WriteByte('-')
		}
		b.WriteByte(alphabet[int(raw[i])%len(alphabet)])
	}
	return b.String()
}

func normalizeCode(c string) string {
	return strings.ToLower(strings.NewReplacer("-", "", " ", "").Replace(strings.TrimSpace(c)))
}

func truncate(s string, n int) string {
	if len(s) > n {
		return s[:n]
	}
	return s
}
