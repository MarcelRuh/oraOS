-- oraOS – Phase 2–4: Freigaben, Schnappschuss-Regeln, Benachrichtigungen, Apps.
-- Zeiten sind Unix-Sekunden (UTC).

CREATE TABLE shares (
    id           INTEGER PRIMARY KEY,
    name         TEXT NOT NULL UNIQUE COLLATE NOCASE,
    dataset      TEXT NOT NULL,
    comment      TEXT NOT NULL DEFAULT '',
    time_machine INTEGER NOT NULL DEFAULT 0 CHECK (time_machine IN (0, 1)),
    tm_quota     INTEGER NOT NULL DEFAULT 0 CHECK (tm_quota >= 0),
    guest        INTEGER NOT NULL DEFAULT 0 CHECK (guest IN (0, 1)),
    created_at   INTEGER NOT NULL,
    updated_at   INTEGER NOT NULL
) STRICT;

-- principal_id ist die Benutzer- bzw. Gruppen-ID; 0 bei kind = 'everyone'.
CREATE TABLE share_access (
    share_id     INTEGER NOT NULL REFERENCES shares(id) ON DELETE CASCADE,
    kind         TEXT NOT NULL CHECK (kind IN ('user', 'group', 'everyone')),
    principal_id INTEGER NOT NULL DEFAULT 0,
    level        TEXT NOT NULL CHECK (level IN ('read', 'write')),
    PRIMARY KEY (share_id, kind, principal_id)
) STRICT;

CREATE TABLE snapshot_policies (
    dataset    TEXT PRIMARY KEY,
    enabled    INTEGER NOT NULL DEFAULT 1 CHECK (enabled IN (0, 1)),
    hourly     INTEGER NOT NULL DEFAULT 0,
    daily      INTEGER NOT NULL DEFAULT 0,
    weekly     INTEGER NOT NULL DEFAULT 0,
    monthly    INTEGER NOT NULL DEFAULT 0,
    updated_at INTEGER NOT NULL
) STRICT;

-- secret ist mit dem Schlüssel aus <data-dir>/secret.key verschlüsselt.
CREATE TABLE notify_channels (
    id         INTEGER PRIMARY KEY,
    kind       TEXT NOT NULL CHECK (kind IN ('email', 'ntfy', 'telegram')),
    name       TEXT NOT NULL,
    min_level  TEXT NOT NULL CHECK (min_level IN ('info', 'warning', 'critical')),
    enabled    INTEGER NOT NULL DEFAULT 1 CHECK (enabled IN (0, 1)),
    config     TEXT NOT NULL DEFAULT '{}',
    secret     TEXT NOT NULL DEFAULT '',
    last_error TEXT NOT NULL DEFAULT '',
    created_at INTEGER NOT NULL
) STRICT;

CREATE TABLE notifications (
    id      INTEGER PRIMARY KEY,
    at      INTEGER NOT NULL,
    level   TEXT NOT NULL CHECK (level IN ('info', 'warning', 'critical')),
    title   TEXT NOT NULL,
    message TEXT NOT NULL,
    source  TEXT NOT NULL DEFAULT ''
) STRICT;
CREATE INDEX notifications_at ON notifications(at);

CREATE TABLE apps (
    id         TEXT PRIMARY KEY,
    catalog_id TEXT NOT NULL DEFAULT '',
    name       TEXT NOT NULL,
    custom     INTEGER NOT NULL DEFAULT 0 CHECK (custom IN (0, 1)),
    pool       TEXT NOT NULL,
    dataset    TEXT NOT NULL,
    ports      TEXT NOT NULL DEFAULT '{}',
    settings   TEXT NOT NULL DEFAULT '{}',
    version    TEXT NOT NULL DEFAULT '',
    state      TEXT NOT NULL,
    message    TEXT NOT NULL DEFAULT '',
    created_at INTEGER NOT NULL,
    updated_at INTEGER NOT NULL
) STRICT;
