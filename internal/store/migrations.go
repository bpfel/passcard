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
	// 2: Passes, the devices that use them, and what they do
	`CREATE TABLE passes (
		id INTEGER PRIMARY KEY,
		token TEXT NOT NULL UNIQUE,
		label TEXT NOT NULL DEFAULT '',
		kind TEXT NOT NULL,
		note TEXT NOT NULL DEFAULT '',
		created_at INTEGER NOT NULL,
		expires_at INTEGER,
		revoked_at INTEGER,
		first_used_at INTEGER,
		last_used_at INTEGER
	);
	CREATE TABLE devices (
		id INTEGER PRIMARY KEY,
		pass_id INTEGER NOT NULL REFERENCES passes(id) ON DELETE CASCADE,
		session_hash BLOB NOT NULL UNIQUE,
		user_agent TEXT NOT NULL DEFAULT '',
		first_seen INTEGER NOT NULL,
		last_seen INTEGER NOT NULL
	);
	CREATE INDEX devices_pass ON devices(pass_id);
	CREATE TABLE events (
		id INTEGER PRIMARY KEY,
		pass_id INTEGER REFERENCES passes(id) ON DELETE CASCADE,
		device_id INTEGER REFERENCES devices(id) ON DELETE CASCADE,
		at INTEGER NOT NULL,
		kind TEXT NOT NULL,
		path TEXT NOT NULL DEFAULT '',
		detail TEXT NOT NULL DEFAULT ''
	);
	CREATE INDEX events_pass ON events(pass_id, at);`,
}
