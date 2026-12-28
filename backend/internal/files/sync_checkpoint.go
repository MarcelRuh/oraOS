package files

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"path"
	"slices"
	"strings"
	"time"

	"golang.org/x/sys/unix"
	"oraos/internal/backupdest"
	"oraos/internal/svc"
)

// The expected paths and digests belong to the rescue, independently of
// subsequent catalog refreshes, pruning and order of disk reconnections.
type RescueSession struct {
	ID        string   `json:"id"`
	Recovered string   `json:"recovered"`
	Created   int64    `json:"created"`
	Complete  bool     `json:"complete"`
	Request   Recovery `json:"request"`
}
type rescueCheckpoint struct {
	RescueSession
	Key   string
	Base  string
	Inode uint64
	Stamp int64
	db    *sql.DB
	work  *selection
	// DirectoryKey is local to the session record and never exported.
	DirectoryKey string `json:",omitempty"`
	pending      map[string]bool
	createdDirs  []string
}

func (j *SyncJobs) sessions(ctx context.Context) ([]RescueSession, error) {
	db, err := j.Folders.Files.Store.SyncHistory(ctx)
	if err != nil {
		return nil, err
	}
	rows, err := db.QueryContext(ctx, "SELECT record,complete FROM rescue_sessions ORDER BY created DESC,id")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []RescueSession
	for rows.Next() {
		var rec string
		var s RescueSession
		var done bool
		if err = rows.Scan(&rec, &done); err != nil {
			return nil, err
		}
		if err = json.Unmarshal([]byte(rec), &s); err != nil {
			return nil, err
		}
		s.Complete = done
		out = append(out, s)
	}
	return out, rows.Err()
}

func validRescueBase(base string) bool {
	suffix, ok := strings.CutPrefix(base, "Recovered-")
	return ok && len(suffix) == 12 && strings.Trim(suffix, "ABCDEFGHIJKLMNOPQRSTUVWXYZ234567") == ""
}

func (x *syncRun) loadRescue(q Recovery, s *selection) error {
	db, err := x.jobs.Folders.Files.Store.SyncHistory(x.ctx)
	if err != nil {
		return err
	}
	d := x.roots[1]
	c := &rescueCheckpoint{db: db, work: s}
	x.checkpoint = c
	q.Mode, q.Token, q.Confirm = "inspect", "", false
	if q.Resume == "" {
		c.Request = q
		c.ID = rand.Text()
		c.Created = time.Now().Unix()
		c.Key = d.key
		if q.Reuse {
			c.Base = path.Base(q.Folder)
			c.Recovered = q.Folder
			f, e := syncDir(d.dir, c.Base, false)
			if e != nil {
				return e
			}
			defer f.Close()
			var st unix.Stat_t
			if unix.Fstat(int(f.Fd()), &st) != nil || st.Ino == 0 || realDir(f, "") != path.Join(d.host, c.Base) {
				return syncChanged()
			}
			c.Inode = st.Ino
			fmt.Fprintf(s.sum, "reuse %d\n", c.Inode)
			return nil
		}
		c.Base = "Recovered-" + rand.Text()[:12]
		c.Recovered = path.Join(q.Folder, c.Base)
		if backupdest.External(q.Folder) {
			c.Recovered = path.Join(d.mount, c.Base)
		}
		return nil
	}
	var raw string
	if db.QueryRowContext(x.ctx, "SELECT record FROM rescue_sessions WHERE id=?", q.Resume).Scan(&raw) != nil || json.Unmarshal([]byte(raw), c) != nil || c.ID != q.Resume || c.Key != d.key || !strings.HasPrefix(c.Base, "Recovered-") || strings.ContainsAny(c.Base, "/\x00") {
		return syncStale()
	}
	// A disk union may gain more sources, but not silently swap precedence.
	old := c.Request
	if len(old.Disks) > 0 && len(q.Disks) >= len(old.Disks) && slices.Equal(old.Disks, q.Disks[:len(old.Disks)]) {
		old.Disks = q.Disks
	}
	q.Resume = ""
	if old.requestKey() != q.requestKey() {
		return syncStale()
	}
	c.Request = q
	if _, err = c.directory(d); err != nil {
		return err
	}
	fmt.Fprintf(s.sum, "resume %s %d\n", c.ID, c.Inode)
	return nil
}
func (c *rescueCheckpoint) directory(d *syncRoot) (syncEntry, error) {
	f, err := syncDir(d.dir, c.Base, false)
	if err != nil {
		return syncEntry{}, err
	}
	defer f.Close()
	var st unix.Stat_t
	if unix.Fstat(int(f.Fd()), &st) != nil || st.Ino != c.Inode || realDir(f, "") != path.Join(d.host, c.Base) {
		return syncEntry{}, syncChanged()
	}
	return syncEntry{fileRef: ref(c.Base, st), kind: "dir"}, nil
}
func (c *rescueCheckpoint) each(ctx context.Context) func(func(inventoryFile) error) error {
	return func(visit func(inventoryFile) error) error {
		rows, err := c.db.QueryContext(ctx, "SELECT path,coalesce(digest,''),coalesce(bytes,0),record FROM rescue_files FULL OUTER JOIN rescue_permissions USING(session,path) WHERE session=? ORDER BY path", c.ID)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var f inventoryFile
			var raw []byte
			if err = rows.Scan(&f.name, &f.digest, &f.size, &raw); err != nil {
				return err
			}
			if !fs.ValidPath(f.name) || f.name == "." || len(f.name) >= 4096 || strings.ContainsRune(f.name, 0) || f.size < 0 {
				return syncStale()
			}
			if len(raw) > 0 {
				var p filePermissions
				if json.Unmarshal(raw, &p) != nil || !p.valid() {
					return syncStale()
				}
				if c.work != nil {
					if err := c.work.remember(f.name, &p); err != nil {
						return err
					}
				}
				if p.Directory {
					if f.digest != "" || f.size != 0 {
						return syncStale()
					}
					continue
				}
			}
			if len(f.digest) != 64 {
				return syncStale()
			}
			if err = visit(f); err != nil {
				return err
			}
		}
		return rows.Err()
	}
}

// A crash can happen between the durable rename and a journal update.
// Re-read every existing file. Never trust a counter or replace a user edit.
func (x *syncRun) existing(s *selection, f inventoryFile) (bool, error) {
	c := x.checkpoint
	if c == nil || c.Inode == 0 {
		return false, nil
	}
	e, err := x.readOne(x.roots[1], path.Join(c.Base, f.name), false)
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if e.hash != f.digest || e.size != f.size {
		return false, svc.Conflict("rescue_changed", "Eine Datei im Rettungsordner wurde verändert. Bitte prüfen oder in einen neuen Ordner retten.")
	}
	fmt.Fprintf(s.sum, "recovered %q %s %d\n", f.name, e.hash, e.ino)
	if want := s.rights[f.name]; c.Request.RestorePermissions && want != nil {
		got, e := e.capturePermissions(x.roots[1])
		if e != nil || !want.equal(got) {
			s.permissionDifference(f.name)
		}
	}
	s.already[f.name] = f
	return true, nil
}

func (x *syncRun) reconcileDisks(s *selection) error {
	err := x.checkpoint.each(x.ctx)(func(f inventoryFile) error {
		if err := x.check(); err != nil {
			return err
		}
		e, found := s.files[f.name]
		if found && (e.kind != "file" || e.hash != f.digest) {
			return syncChanged()
		}
		ok, err := x.existing(s, f)
		if err != nil {
			return err
		}
		if ok && found {
			delete(s.files, f.name)
			s.Files--
			s.Bytes -= e.size
		} else if !ok && !found {
			s.missing[f.name] = f
			fmt.Fprintf(s.sum, "missing %q %s\n", f.name, f.digest)
			s.rows = append(s.rows, RescueRow{Path: f.name, Kind: "missing"})
			s.Missing++
		}
		return nil
	})
	return err
}

// Commit the whole work list before publishing any file. Keep interrupted
// sessions, retain the latest 32 completed exports.
func (c *rescueCheckpoint) begin(ctx context.Context, ino uint64) error {
	c.Inode = ino
	if c.Request.RestorePermissions && c.DirectoryKey == "" {
		c.DirectoryKey = rand.Text()
	}
	s := c.work
	c.Stamp = s.Stamp
	raw, err := json.Marshal(c)
	if err != nil {
		return err
	}
	tx, err := c.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err = tx.ExecContext(ctx, `INSERT OR REPLACE INTO rescue_sessions VALUES (?,?,0,?)`, c.ID, c.Created, string(raw)); err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, `DELETE FROM rescue_sessions WHERE id IN (SELECT id FROM rescue_sessions WHERE complete=1 ORDER BY created DESC,id LIMIT -1 OFFSET 32)`); err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, `DELETE FROM rescue_files WHERE session NOT IN (SELECT id FROM rescue_sessions)`); err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, "DELETE FROM rescue_permissions WHERE session NOT IN (SELECT id FROM rescue_sessions)"); err != nil {
		return err
	}
	if c.Request.RestorePermissions {
		insert, e := tx.PrepareContext(ctx, "INSERT OR IGNORE INTO rescue_permissions VALUES(?,?,?)")
		if e != nil {
			return e
		}
		defer insert.Close()
		for name, p := range s.rights {
			data, e := json.Marshal(p)
			if e != nil {
				return e
			}
			if _, e = insert.ExecContext(ctx, c.ID, name, data); e != nil {
				return e
			}
		}
	}
	stmt, err := tx.PrepareContext(ctx, `INSERT INTO rescue_files VALUES (?,?,?,?,?,?) ON CONFLICT(session,path) DO UPDATE SET state=excluded.state,damaged=max(damaged,excluded.damaged) WHERE digest=excluded.digest`)
	if err != nil {
		return err
	}
	defer stmt.Close()
	save := func(f inventoryFile, state string) error {
		result, e := stmt.ExecContext(ctx, c.ID, f.name, f.size, f.digest, state, s.damaged[f.name])
		if e != nil {
			return e
		}
		if n, _ := result.RowsAffected(); n != 1 {
			return syncStale()
		}
		return nil
	}
	for _, name := range slices.Sorted(maps.Keys(s.files)) {
		e := s.files[name]
		if e.kind == "file" {
			if err = save(inventoryFile{name, e.hash, e.size}, "pending"); err != nil {
				return err
			}
		}
	}
	for _, f := range s.already {
		if err = save(f, "recovered"); err != nil {
			return err
		}
	}
	for _, f := range s.missing {
		state := "missing"
		if s.damaged[f.name] {
			state = "damaged"
		}
		if err = save(f, state); err != nil {
			return err
		}
	}
	return tx.Commit()
}
func (c *rescueCheckpoint) mark(ctx context.Context, name string) error {
	_, err := c.db.ExecContext(ctx, `UPDATE rescue_files SET state='recovered' WHERE session=? AND path=?`, c.ID, strings.TrimPrefix(name, c.Base+"/"))
	return err
}

type rescueLine struct {
	Path    string `json:"path"`
	Bytes   int64  `json:"bytes"`
	Digest  string `json:"sha256"`
	State   string `json:"state"`
	Damaged bool   `json:"damagedCopy"`
}

// Stream an attachment without building a second copy of the full catalog.
func (j *SyncJobs) RescueLog(ctx context.Context, id string, w io.Writer) error {
	if id == "" || len(id) > 64 {
		return syncStale()
	}
	db, err := j.Folders.Files.Store.SyncHistory(ctx)
	if err != nil {
		return err
	}
	rows, err := db.QueryContext(ctx, "SELECT path,bytes,digest,state,damaged FROM rescue_files WHERE session=? ORDER BY path", id)
	if err != nil {
		return err
	}
	defer rows.Close()
	enc := json.NewEncoder(w)
	found := false
	for rows.Next() {
		var row rescueLine
		if err = rows.Scan(&row.Path, &row.Bytes, &row.Digest, &row.State, &row.Damaged); err != nil {
			return err
		}
		if err = enc.Encode(row); err != nil {
			return err
		}
		found = true
	}
	if err = rows.Err(); err != nil {
		return err
	}
	if !found {
		return syncStale()
	}
	return nil
}

func (x *syncRun) resumeDir(c *rescueCheckpoint, op syncOp, d *os.File) error {
	if op.name == c.Base {
		e, err := c.directory(x.roots[1])
		if err != nil {
			return err
		}
		x.trees[1][op.name] = e
		return nil
	}
	want := c.work.files[strings.TrimPrefix(op.name, c.Base+"/")]
	f, err := syncDir(d, path.Base(op.name), false)
	if errors.Is(err, os.ErrNotExist) {
		if want.ino != 0 {
			return syncChanged()
		}
		return x.mkdir(op, d)
	}
	if err != nil {
		return err
	}
	defer f.Close()
	var st unix.Stat_t
	if err = unix.Fstat(int(f.Fd()), &st); err != nil {
		return err
	}
	if want.ino != 0 && (st.Dev != want.dev || st.Ino != want.ino) {
		return syncChanged()
	}
	if c.pending[op.name] {
		if !c.marked(f, op.name) {
			return syncChanged()
		}
		c.createdDirs = append(c.createdDirs, op.name)
	} else if want.ino == 0 && c.Request.RestorePermissions {
		// It appeared after the preview. Never adopt it as our own.
		return syncChanged()
	}
	x.trees[1][op.name] = syncEntry{fileRef: ref(op.name, st), kind: "dir"}
	return nil
}
