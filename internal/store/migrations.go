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
	// 3: Access Requests, Messages, push subscriptions
	`CREATE TABLE requests (
		id INTEGER PRIMARY KEY,
		lang TEXT NOT NULL,
		name TEXT NOT NULL,
		company TEXT NOT NULL DEFAULT '',
		email TEXT NOT NULL,
		reason TEXT NOT NULL,
		message TEXT NOT NULL DEFAULT '',
		status TEXT NOT NULL,
		verify_hash BLOB,
		verify_expires INTEGER,
		created_at INTEGER NOT NULL,
		verified_at INTEGER,
		decided_at INTEGER,
		reminded_at INTEGER,
		pass_id INTEGER REFERENCES passes(id) ON DELETE SET NULL
	);
	CREATE INDEX requests_status ON requests(status, created_at);
	CREATE TABLE messages (
		id INTEGER PRIMARY KEY,
		lang TEXT NOT NULL,
		name TEXT NOT NULL,
		email TEXT NOT NULL,
		body TEXT NOT NULL,
		created_at INTEGER NOT NULL,
		read_at INTEGER
	);
	CREATE TABLE push_subscriptions (
		endpoint TEXT PRIMARY KEY,
		p256dh TEXT NOT NULL,
		auth TEXT NOT NULL,
		user_agent TEXT NOT NULL DEFAULT '',
		created_at INTEGER NOT NULL
	);`,
	// 4: rough places for Pass logs, cookieless daily counts
	`ALTER TABLE devices ADD COLUMN place TEXT NOT NULL DEFAULT '';
	ALTER TABLE events ADD COLUMN place TEXT NOT NULL DEFAULT '';
	CREATE TABLE daily (
		day TEXT NOT NULL,
		key TEXT NOT NULL,
		n INTEGER NOT NULL,
		PRIMARY KEY (day, key)
	) WITHOUT ROWID;`,
	// 5: sessions and notifications belong to a passkey, so removing it ends both.
	// Older ones cannot be matched to a passkey: the Owner signs in once more.
	`ALTER TABLE owner_sessions ADD COLUMN credential_id BLOB;
	ALTER TABLE push_subscriptions ADD COLUMN credential_id BLOB;
	DELETE FROM owner_sessions;
	DELETE FROM push_subscriptions;`,
	// 6: terms a Pass holder agreed to. The proof stands on its own: it outlives the device and the log.
	`ALTER TABLE devices ADD COLUMN agreed TEXT NOT NULL DEFAULT '';
	ALTER TABLE devices ADD COLUMN agreed_at INTEGER NOT NULL DEFAULT 0;
	CREATE TABLE agreements (
		id INTEGER PRIMARY KEY,
		pass_id INTEGER NOT NULL REFERENCES passes(id) ON DELETE CASCADE,
		device_id INTEGER REFERENCES devices(id) ON DELETE SET NULL,
		at INTEGER NOT NULL,
		keep_until INTEGER NOT NULL,
		version TEXT NOT NULL,
		lang TEXT NOT NULL,
		wording TEXT NOT NULL,
		label TEXT NOT NULL DEFAULT '',
		user_agent TEXT NOT NULL DEFAULT '',
		place TEXT NOT NULL DEFAULT ''
	);
	CREATE INDEX agreements_pass ON agreements(pass_id, at);`,
	// 7: the company of a Pass, apart from its label
	`ALTER TABLE passes ADD COLUMN company TEXT NOT NULL DEFAULT '';
	UPDATE passes SET company = coalesce((SELECT trim(r.company) FROM requests r WHERE r.pass_id = passes.id), '');`,
	// 8: notifications belong to a session, so signing out ends them
	`ALTER TABLE push_subscriptions ADD COLUMN session_hash BLOB;`,
}
