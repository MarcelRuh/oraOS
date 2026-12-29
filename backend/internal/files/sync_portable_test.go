package files

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/sys/unix"
)

func TestRecoveryDirectories(t *testing.T) {
	s := newSync(t, "copy")
	s.p.Permissions, s.p.Catalog = true, true
	s.p.Drill, s.p.FullDrill = true, true
	s.save()
	src := filepath.Join(s.tank, "photos")
	if err := os.MkdirAll(filepath.Join(src, "empty"), 0700); err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(src, "one"), "data")
	for _, name := range []string{src, filepath.Join(src, "empty")} {
		if err := os.Chmod(name, 0751); err != nil {
			t.Fatal(err)
		}
	}
	acl, _ := hex.DecodeString("0200000001000700ffffffff04000500ffffffff20000000ffffffff")
	const attr = "system.posix_acl_default"
	if err := unix.Setxattr(src, attr, acl, 0); err == unix.EOPNOTSUPP {
		t.Skip(err)
	} else if err != nil {
		t.Fatal(err)
	}
	s.run()
	q := s.inspectRequest()
	q.RestorePermissions = true
	recoverDir := func() string {
		p := s.rescue(q, "done").Rescue
		req := q
		req.Mode, req.Token, req.Confirm = "salvage", p.Token, true
		out := s.rescue(req, "done").Recovered
		return filepath.Join(s.data, "out", filepath.Base(out), "photos")
	}
	dst := recoverDir()
	checkMode := func(name string, mode os.FileMode) {
		t.Helper()
		if f, err := os.Stat(name); err != nil || f.Mode().Perm() != mode {
			t.Fatalf("%s expected %o got %v %v", name, mode, f, err)
		}
	}
	checkMode(dst, 0751)
	empty := filepath.Join(dst, "empty")
	checkMode(empty, 0751)
	buf := make([]byte, 128)
	if n, err := unix.Getxattr(dst, attr, buf); err != nil || !bytes.Equal(buf[:n], acl) {
		t.Fatal(n, err)
	}
	if err := os.Chmod(dst, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(empty); err != nil {
		t.Fatal(err)
	}
	v, err := s.j.Inventory(s.ctx, "")
	if err != nil {
		t.Fatal(err)
	}
	q = v.Sessions[0].Request
	q.Resume = v.Sessions[0].ID
	recoverDir()
	checkMode(dst, 0700)
	checkMode(empty, 0751)
}

func TestPartialFile(t *testing.T) {
	root := t.TempDir()
	d, err := os.Open(root)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	fd := int(d.Fd())
	const name = "part-test"
	f, err := openPartialFile(fd, name, true, true)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.WriteString("saved"); err != nil {
		t.Fatal(err)
	}
	f.Close()
	if err := os.Symlink(name, filepath.Join(root, "link")); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(root, "sub"), 0700); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"link", "sub/part", "../part", "..", ".", name} {
		for _, fresh := range []bool{false, true} {
			if path == name && !fresh {
				continue
			}
			if got, err := openPartialFile(fd, path, fresh, true); err == nil {
				got.Close()
				t.Fatalf("unexpected open %q fresh=%v", path, fresh)
			}
		}
	}
	f, err = openPartialFile(fd, name, false, true)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if _, err := f.WriteAt([]byte("!"), 5); err != nil {
		t.Fatal(err)
	}
	if b, err := os.ReadFile(filepath.Join(root, name)); err != nil || string(b) != "saved!" {
		t.Fatal(string(b), err)
	}
}

func TestPartialAfterHistoryLoss(t *testing.T) {
	s := newSync(t, "copy")
	s.p.Resume = true
	s.save()
	roots, err := s.s.syncRoots(s.ctx, s.p)
	if err != nil {
		t.Fatal(err)
	}
	defer roots.close()
	x := syncRun{ctx: s.ctx, roots: roots, jobs: s.j, plan: s.p}
	src := syncEntry{kind: "file", fileRef: fileRef{size: partialMin + 1}, hash: "same verified file"}
	for _, rescue := range []bool{false, true} {
		op := syncOp{"copy", "video", 0, 1}
		if rescue {
			x.checkpoint = &rescueCheckpoint{Inode: 124}
			x.checkpoint.ID = "first"
			op.name = "Recovered-abcd1234abcd/video"
		}
		p, err := x.partialFor(op, src, true)
		if err != nil || p == nil {
			t.Fatal(err)
		}
		if _, err = p.file.Write(bytes.Repeat([]byte{9}, 1<<18)); err != nil {
			t.Fatal(err)
		}
		if err = p.file.Sync(); err != nil {
			t.Fatal(err)
		}
		before, _ := p.file.Stat()
		p.file.Close()
		p.bin.Close()
		if !strings.HasPrefix(p.name, "part-v2-") {
			t.Skip("no user xattrs")
		}
		if _, err = p.db.Exec("DELETE FROM partials"); err != nil {
			t.Fatal(err)
		}
		if rescue {
			x.checkpoint.ID = "second"
			roots[1].key = "remounted"
		}
		if n, err := x.allocatedPartial(op, src); err != nil || n == 0 {
			t.Errorf("rescue=%t allocation=%d err=%v", rescue, n, err)
		}
		var count int
		if err = p.db.QueryRow("SELECT count(*) FROM partials").Scan(&count); err != nil || count != 0 {
			t.Fatal("preview modified history", err)
		}
		got, err := x.partialFor(op, src, true)
		if err != nil || got == nil {
			t.Fatal(err)
		}
		after, _ := got.file.Stat()
		got.file.Close()
		got.bin.Close()
		if !os.SameFile(before, after) {
			t.Errorf("rescue=%t lost partial", rescue)
		}
	}
}

func TestRecoveryReassignedAccount(t *testing.T) {
	s := newSync(t, "copy")
	s.p.Permissions, s.p.Catalog = true, true
	s.save()
	s.run()
	q := s.inspectRequest()
	q.RestorePermissions = true
	p := s.rescue(q, "done").Rescue
	q.Mode, q.Token, q.Confirm = "salvage", p.Token, true
	out := s.rescue(q, "done").Recovered
	dst := filepath.Join(s.data, "out", filepath.Base(out), "bild.png")
	if err := os.Rename(dst, dst+".saved"); err != nil {
		t.Fatal(err)
	}
	v, err := s.j.Inventory(s.ctx, "")
	if err != nil {
		t.Fatal(err)
	}
	q = v.Sessions[0].Request
	q.Resume = v.Sessions[0].ID
	db, err := s.j.Folders.Files.Store.SyncHistory(s.ctx)
	if err != nil {
		t.Fatal(err)
	}
	// Simulate the same UID/GID belonging to different accounts.
	if _, err = db.Exec("UPDATE rescue_permissions SET record=cast(json_set(cast(record AS text),'$.accountHash',lower(hex(zeroblob(32)))) AS blob) WHERE session=?", q.Resume); err != nil {
		t.Fatal(err)
	}
	p = s.rescue(q, "done").Rescue
	if p.IdentityIssue != "changed" {
		t.Fatal(p.IdentityIssue)
	}
	q.Mode, q.Token, q.Confirm = "salvage", p.Token, true
	if err = s.j.Recover(s.ctx, s.a, q); err == nil {
		s.wait("done")
		t.Fatal("restored with reassigned accounts")
	}
	if _, err = os.Stat(dst); !os.IsNotExist(err) {
		t.Fatal(err)
	}
}

func TestAccountVerification(t *testing.T) {
	a := accountCache{{false, 7}: "anna", {true, 8}: "team", {false, 9}: "reader", {true, 10}: "other"}
	p := &filePermissions{UID: 7, GID: 8, Directory: true}
	p.ACL, _ = hex.DecodeString("020000000200040009000000")
	p.DefaultACL, _ = hex.DecodeString("02000000080005000a000000")
	if a.check(p, true) != "legacy" || a.check(p, false) != "legacy" {
		t.Fatal("numeric-only portable catalog")
	}
	var err error
	if p.AccountHash, _, err = a.fingerprint(p); err != nil {
		t.Fatal(err)
	}
	if a.check(p, true) != "" {
		t.Fatal("expected same accounts")
	}
	for k, name := range a {
		a[k] = name + "2"
		if a.check(p, true) != "changed" {
			t.Fatalf("missed reassigned account %+v", k)
		}
		a[k] = name
	}
	a[accountID{true, 10}] = ""
	p.AccountHash, _, _ = a.fingerprint(p)
	if a.check(p, true) != "unknown" || a.check(p, false) != "" {
		t.Fatal("unresolved numeric ID")
	}
	p.DefaultACL = p.DefaultACL[:8]
	if a.check(p, true) != "unknown" {
		t.Fatal("truncated ACL")
	}
}

// Recreate the job service and select a saved catalog and the same output
// folder. Nothing in the replacement store knows the original transfer.
func TestRescuePartialFreshStore(t *testing.T) {
	s := newSync(t, "copy")
	s.p.Catalog, s.p.Permissions = true, true
	s.save()
	data := bytes.Repeat([]byte("abcd"), partialMin/4+9)
	write(t, filepath.Join(s.tank, "video"), string(data))
	s.run()
	m, err := (&syncRun{ctx: s.ctx, jobs: s.j}).historical(s.j.cfg, 0)
	if err != nil || m == nil {
		t.Fatal(err)
	}
	backup, err := s.s.localSyncRoot(s.ctx, s.p.Targets[0], false, false)
	if err != nil {
		t.Fatal(err)
	}
	defer backup.dir.Close()
	if err = m.publish(s.ctx, backup); err != nil {
		t.Fatal(err)
	}
	q := s.inspectRequest()
	const base = "Recovered-ABCDEFGH2345"
	q.Folder += "/" + base
	q.Reuse, q.RestorePermissions = true, true
	q.PortableHash = m.digest
	q.Disks = []string{"@backup:disk"}
	dir := filepath.Join(s.data, "out", base)
	if err = os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	dest, err := s.s.localSyncRoot(s.ctx, "/DATA/out", false, false)
	if err != nil {
		t.Fatal(err)
	}
	defer dest.dir.Close()
	prepare := func(j *SyncJobs) (*syncRun, *selection) {
		x := &syncRun{ctx: s.ctx, jobs: j, roots: syncRoots{dest, dest, backup}, plan: SyncPlan{Mode: "copy", Resume: true}, budget: 128 << 20}
		sel := &selection{RescuePreview: &RescuePreview{}, files: syncTree{}, origins: map[string]int{}, sum: sha256.New(), damaged: map[string]bool{}, missing: map[string]inventoryFile{}, already: map[string]inventoryFile{}}
		if err := x.loadRescue(q, sel); err != nil {
			t.Fatal(err)
		}
		if err := x.fromPortable(q.PortableHash, sel); err != nil || sel.Files != 2 || !sel.Verified {
			t.Fatal(err, sel.Files)
		}
		return x, sel
	}
	x, sel := prepare(s.j)
	op := syncOp{"copy", base + "/video", 2, 1}
	src := sel.files["video"]
	p, err := x.partialFor(op, src, true)
	if err != nil || p == nil {
		t.Fatal(err)
	}
	if _, err = p.file.Write(data[:3<<20]); err != nil {
		t.Fatal(err)
	}
	if _, err = p.file.WriteAt([]byte("torn"), 99); err != nil {
		t.Fatal(err)
	}
	if err = p.file.Sync(); err != nil {
		t.Fatal(err)
	}
	p.file.Close()
	p.bin.Close()
	if !strings.HasPrefix(p.name, "part-v2-") {
		t.Skip("no user xattrs")
	}
	replacement := newSync(t, "copy")
	next, work := prepare(replacement.j)
	if n, err := next.allocatedPartial(op, src); err != nil || n <= 0 {
		t.Fatal(n, err)
	}
	if _, err = next.restoreTree(q, work.files, work.Bytes, work.origins); err != nil {
		t.Fatal(err)
	}
	if n := replacement.j.status.Continued; n <= 0 || n >= 3<<20 {
		t.Fatal("did not repair and reuse partial", n)
	}
	final := filepath.Join(dir, "video")
	if got, err := os.ReadFile(final); err != nil || !bytes.Equal(got, data) {
		t.Fatal("incomplete", err)
	}
	if _, err = unix.Getxattr(final, partialAttr, nil); !errors.Is(err, unix.ENODATA) {
		t.Fatal("leaked internal marker", err)
	}
	if _, err = os.Stat(filepath.Join(s.data, "out", TrashDir, p.name)); !os.IsNotExist(err) {
		t.Fatal("partial not consumed", err)
	}
}

func TestPartialRejectsReplacement(t *testing.T) {
	s := newSync(t, "copy")
	s.p.Resume = true
	s.save()
	roots, err := s.s.syncRoots(s.ctx, s.p)
	if err != nil {
		t.Fatal(err)
	}
	defer roots.close()
	x := syncRun{ctx: s.ctx, roots: roots, jobs: s.j, plan: s.p}
	src := syncEntry{kind: "file", fileRef: fileRef{size: partialMin}}
	op := syncOp{"copy", "video", 0, 1}
	p, err := x.partialFor(op, src, true)
	if err != nil || p == nil {
		t.Fatal(err)
	}
	p.file.Close()
	p.bin.Close()
	if !strings.HasPrefix(p.name, "part-v2-") {
		t.Skip("no user xattrs")
	}
	if _, err = p.db.Exec("DELETE FROM partials"); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(s.dest, TrashDir, p.name)
	other := file + ".other"
	if err = os.Link(file, other); err != nil {
		t.Fatal(err)
	}
	reject := func() {
		t.Helper()
		for _, create := range []bool{false, true} {
			if part, err := x.partialFor(op, src, create); err == nil || part != nil {
				t.Fatal("accepted foreign file", err)
			}
		}
	}
	reject()
	if err = os.Remove(file); err != nil {
		t.Fatal(err)
	}
	if err = os.Symlink(other, file); err != nil {
		t.Fatal(err)
	}
	reject()
	if err = os.Remove(file); err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(file, []byte("foreign"), 0600); err != nil {
		t.Fatal(err)
	}
	reject()
	if err = unix.Setxattr(file, partialAttr, []byte("stale"), 0); err != nil {
		t.Fatal(err)
	}
	reject()
	s.check(file, "foreign")
}

func TestRecoveryEmptyDirectoryOnly(t *testing.T) {
	s := newSync(t, "copy")
	s.p.Catalog, s.p.Permissions = true, true
	s.save()
	if err := os.Remove(filepath.Join(s.tank, "bild.png")); err != nil {
		t.Fatal(err)
	}
	// The fixture already contains an empty media directory.
	s.run()
	q := s.inspectRequest()
	q.RestorePermissions = true
	p := s.rescue(q, "done").Rescue
	if p.Files != 0 || p.PermissionDirs != 1 || p.Bytes != 0 {
		t.Fatal(p)
	}
	q.Mode, q.Token, q.Confirm = "salvage", p.Token, true
	out := s.rescue(q, "done").Recovered
	dst := filepath.Join(s.data, "out", filepath.Base(out), "media")
	if st, err := os.Stat(dst); err != nil || !st.IsDir() {
		t.Fatal(st, err)
	}
}

func TestPermissionDatasetBoundaries(t *testing.T) {
	r := &syncRoot{host: "/tank", nested: map[string]bool{"/tank/media": true}}
	for rel, allowed := range map[string]bool{"media": true, "media/film.mkv": true, "media2": false, "x/media": false, ".": false} {
		if r.allowsNested(rel) != allowed {
			t.Errorf("unexpected mount handling for %s", rel)
		}
	}
}
