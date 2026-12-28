package store

import (
	"context"
	"database/sql"
	"os"
)

// SyncHistory is local to this server. Keeping potentially millions of paths
// out of oraos.db also keeps them outside the size-limited settings export.
func (s *Store) SyncHistory(ctx context.Context) (*sql.DB, error) {
	s.historyMu.Lock()
	defer s.historyMu.Unlock()
	if s.history != nil {
		return s.history, nil
	}
	name := s.path + ".sync-history"
	f, err := os.OpenFile(name, os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return nil, err
	}
	if err = f.Close(); err != nil {
		return nil, err
	}
	db, err := sql.Open("sqlite", name+"?_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)&_pragma=synchronous(FULL)")
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(2)
	if _, err = db.ExecContext(ctx, `
  CREATE TABLE IF NOT EXISTS rescue_sessions (
    id TEXT PRIMARY KEY, created INTEGER NOT NULL, complete INTEGER NOT NULL, record TEXT NOT NULL
  ) WITHOUT ROWID;
  CREATE TABLE IF NOT EXISTS rescue_permissions (
    session TEXT NOT NULL, path TEXT NOT NULL, record BLOB NOT NULL, PRIMARY KEY(session,path)
  ) WITHOUT ROWID;
  CREATE TABLE IF NOT EXISTS rescue_files (
    session TEXT NOT NULL, path TEXT NOT NULL, bytes INTEGER NOT NULL, digest TEXT NOT NULL,
    state TEXT NOT NULL, damaged INTEGER NOT NULL, PRIMARY KEY(session,path)
  ) WITHOUT ROWID;
  CREATE TABLE IF NOT EXISTS sync_snapshots (
    plan TEXT NOT NULL, stamp INTEGER NOT NULL, digest TEXT NOT NULL, manifest BLOB NOT NULL,
    PRIMARY KEY(plan,stamp)
  ) WITHOUT ROWID;
  CREATE TABLE IF NOT EXISTS inventories (
    plan TEXT NOT NULL, target TEXT NOT NULL, stamp INTEGER NOT NULL, files INTEGER NOT NULL, bytes INTEGER NOT NULL,
    PRIMARY KEY(plan,target)
  ) WITHOUT ROWID;
  CREATE TABLE IF NOT EXISTS inventory_media (
    plan TEXT NOT NULL, target TEXT NOT NULL, devices TEXT NOT NULL,
    PRIMARY KEY(plan,target)
  ) WITHOUT ROWID;
  CREATE TABLE IF NOT EXISTS inventory_files (
    plan TEXT NOT NULL, target TEXT NOT NULL, path TEXT NOT NULL, folded TEXT NOT NULL, bytes INTEGER NOT NULL, digest TEXT NOT NULL,
    PRIMARY KEY(plan,target,path)
  ) WITHOUT ROWID;
  CREATE TABLE IF NOT EXISTS baselines (
    plan TEXT PRIMARY KEY, generation TEXT NOT NULL, paths BLOB NOT NULL
  ) WITHOUT ROWID;
  CREATE TABLE IF NOT EXISTS events (
    id TEXT PRIMARY KEY, record TEXT NOT NULL, created INTEGER NOT NULL DEFAULT (unixepoch())
  ) WITHOUT ROWID;
  CREATE INDEX IF NOT EXISTS events_created ON events(created);
  CREATE TABLE IF NOT EXISTS partials (id TEXT PRIMARY KEY, name TEXT NOT NULL, inode TEXT NOT NULL) WITHOUT ROWID;
  CREATE TABLE IF NOT EXISTS trash (
    id TEXT PRIMARY KEY, record TEXT NOT NULL, expires TEXT NOT NULL
  ) WITHOUT ROWID;`); err != nil {
		db.Close()
		return nil, err
	}
	if err = s.restoreSyncIndex(ctx, db); err != nil {
		db.Close()
		return nil, err
	}
	s.history = db
	return db, nil
}
