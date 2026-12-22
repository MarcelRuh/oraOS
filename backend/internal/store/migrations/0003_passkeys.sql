-- Nur öffentliche Anmeldedaten. Der private Schlüssel bleibt beim Gerät.
CREATE TABLE passkeys (
    id TEXT PRIMARY KEY,
    user_id INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    name TEXT NOT NULL,
    rp_id TEXT NOT NULL,
    origin TEXT NOT NULL,
    handle BLOB NOT NULL,
    data BLOB NOT NULL,
    created_at INTEGER NOT NULL
) STRICT;
CREATE INDEX passkeys_user ON passkeys(user_id);

ALTER TABLE sessions ADD COLUMN passkey_id TEXT REFERENCES passkeys(id) ON DELETE SET NULL;
CREATE INDEX sessions_passkey ON sessions(passkey_id);
