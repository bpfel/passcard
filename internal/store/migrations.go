package store

// migrations are applied in order; never edit one that has shipped.
var migrations = []string{
	// 1: Owner sign-in
	`CREATE TABLE settings (key TEXT PRIMARY KEY, value BLOB NOT NULL);
	CREATE TABLE owner_credentials (
		id BLOB PRIMARY KEY,
		data TEXT NOT NULL,
		name TEXT NOT NULL,
		created_at INTEGER NOT NULL,
		last_used_at INTEGER
	);
	CREATE TABLE owner_sessions (
		token_hash BLOB PRIMARY KEY,
		created_at INTEGER NOT NULL,
		expires_at INTEGER NOT NULL,
		user_agent TEXT NOT NULL DEFAULT ''
	);
	CREATE TABLE recovery_codes (code_hash BLOB PRIMARY KEY, used_at INTEGER);`,
}
