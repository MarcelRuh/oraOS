package files

import (
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"testing"

	"golang.org/x/sys/unix"
)

// Stop at the durable boundary after mkdir, without invoking the normal
// deferred finalizer. Reopen through the public inspect/salvage workflow.
func TestPendingRecoveryDirectories(t *testing.T) {
	s := newSync(t, "copy")
	s.p.Catalog, s.p.Permissions = true, true
	s.save()
	s.run()
	q := s.inspectRequest()
	q.RestorePermissions = true
	dest, err := s.s.localSyncRoot(s.ctx, q.Folder, true, false)
	if err != nil {
		t.Fatal(err)
	}
	defer dest.dir.Close()
	if err := unix.Setxattr(dest.host, "user.oraos_test", []byte("ok"), 0); err == unix.EOPNOTSUPP {
		t.Skip(err)
	} else if err != nil {
		t.Fatal(err)
	}
	x := syncRun{ctx: s.ctx, jobs: s.j, roots: syncRoots{dest, dest}, trees: []syncTree{{}, {}}}
	work := &selection{RescuePreview: &RescuePreview{Stamp: 1}, rights: map[string]*filePermissions{}}
	if err = x.loadRescue(q, work); err != nil {
		t.Fatal(err)
	}
	c := x.checkpoint
	names := []string{"private", "edited", "other", "replaced"}
	for _, name := range names {
		p := &filePermissions{Directory: true, UID: uint32(os.Geteuid()), GID: uint32(os.Getegid()), Mode: 0751}
		p.AccountHash, _, err = accountCache{}.fingerprint(p)
		if err != nil {
			t.Fatal(err)
		}
		work.rights[name] = p
	}
	base := filepath.Join(dest.host, c.Base)
	if err = os.Mkdir(base, 0700); err != nil {
		t.Fatal(err)
	}
	d, err := os.Open(base)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	var st unix.Stat_t
	if err = unix.Fstat(int(d.Fd()), &st); err != nil {
		t.Fatal(err)
	}
	if err = c.begin(s.ctx, st.Ino); err != nil {
		t.Fatal(err)
	}
	for _, name := range names {
		op := syncOp{action: "mkdir", to: 1, name: c.Base + "/" + name}
		if name == "other" {
			err = os.Mkdir(filepath.Join(base, name), 0700)
		} else {
			err = x.mkdir(op, d)
		}
		if err != nil {
			t.Fatal(err)
		}
	}
	if err = os.Chmod(filepath.Join(base, "edited"), 0710); err != nil {
		t.Fatal(err)
	}
	old := filepath.Join(base, "replaced")
	if err = os.Rename(old, old+".old"); err != nil {
		t.Fatal(err)
	}
	if err = os.Mkdir(old, 0700); err != nil {
		t.Fatal(err)
	}
	s.j = &SyncJobs{Folders: s.j.Folders}
	q.Resume = c.ID
	p := s.rescue(q, "done").Rescue
	if p.PermissionDirs != 1 {
		t.Fatalf("expected one unfinished directory, got %+v", p)
	}
	page, err := s.j.RescuePage(p.Token, 0)
	if err != nil || len(page.Rows) != 3 {
		t.Fatal(page, err)
	}
	for _, row := range page.Rows {
		if row.Kind != "permissions" || row.Path == "private" {
			t.Fatal(row)
		}
	}
	q.Mode, q.Token, q.Confirm = "salvage", p.Token, true
	s.rescue(q, "done")
	for name, want := range map[string]os.FileMode{"private": 0751, "edited": 0710, "other": 0700, "replaced": 0700} {
		if st, err := os.Stat(filepath.Join(base, name)); err != nil || st.Mode().Perm() != want {
			t.Errorf("%s wanted %o, got %v %v", name, want, st, err)
		}
	}
}

func TestFullDrillChecksSavedAccounts(t *testing.T) {
	s := newSync(t, "copy")
	s.p.Catalog, s.p.Permissions, s.p.Drill, s.p.FullDrill = true, true, true, true
	s.save()
	s.run()
	s.action("verify", "")
	s.wait("done")
	db, err := s.s.Store.SyncHistory(s.ctx)
	if err != nil {
		t.Fatal(err)
	}
	var data []byte
	if err = db.QueryRow("SELECT manifest FROM sync_snapshots").Scan(&data); err != nil {
		t.Fatal(err)
	}
	z, err := gzip.NewReader(bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	raw, err := io.ReadAll(z)
	if err != nil {
		t.Fatal(err)
	}
	z.Close()
	var b bytes.Buffer
	out := gzip.NewWriter(&b)
	for i, line := range bytes.Split(bytes.TrimSpace(raw), []byte("\n")) {
		if i > 0 {
			var row catalogRow
			if err = json.Unmarshal(line, &row); err != nil || row.Permissions == nil {
				t.Fatal(err)
			}
			if row.Permissions.Directory {
				row.Permissions.AccountHash = fmt.Sprintf("%064d", 0)
			}
			line, err = json.Marshal(row)
			if err != nil {
				t.Fatal(err)
			}
		}
		fmt.Fprintln(out, string(line))
	}
	if err = out.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec("UPDATE sync_snapshots SET manifest=?, digest=?", b.Bytes(), fmt.Sprintf("%x", sha256.Sum256(b.Bytes()))); err != nil {
		t.Fatal(err)
	}
	s.action("verify", "")
	s.wait("error")
	s.check(filepath.Join(s.dest, "bild.png"), "Inhalt")
}

func TestRescueReportsDamagedFallback(t *testing.T) {
	s := newSync(t, "copy")
	if err := os.Mkdir(filepath.Join(s.data, "second"), 0700); err != nil {
		t.Fatal(err)
	}
	s.p.Targets = append(s.p.Targets, "/DATA/second")
	s.p.Catalog = true
	s.save()
	s.run()
	write(t, filepath.Join(s.dest, "bild.png"), "corrupt")
	p := s.rescue(s.inspectRequest(), "done").Rescue
	page, err := s.j.RescuePage(p.Token, 0)
	if err != nil || p.Missing != 0 || p.Damaged != 1 || len(page.Rows) != 1 || page.Rows[0].Kind != "damaged" || page.Rows[0].Path != "bild.png" {
		t.Fatal(p, page, err)
	}
}

func TestSyncGuardThresholds(t *testing.T) {
	for _, tc := range []struct {
		files, deleted int
		want           bool
	}{
		{4, 2, false}, {7, 3, false}, {6, 3, true},
		{50, 9, false}, {51, 10, false}, {50, 10, true},
		{1000, 99, false}, {1000, 100, true},
	} {
		trees := []syncTree{{}, {}}
		var b syncBatch
		for i := range tc.files {
			name := fmt.Sprint(i)
			trees[1][name] = syncEntry{kind: "file"}
			if i < tc.deleted {
				b.ops = append(b.ops, syncOp{action: "delete", name: name, to: 1})
			}
		}
		if b.guarded(trees) != tc.want {
			t.Errorf("%d deletions out of %d: want guard=%t", tc.deleted, tc.files, tc.want)
		}
	}
}
