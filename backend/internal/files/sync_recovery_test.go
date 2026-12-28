package files

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
	"time"

	"golang.org/x/sys/unix"
	"oraos/internal/store"
)

// Reopen a persisted transfer with a torn block and a changed source.
func TestSyncResumeTorn(t *testing.T) {
	s := newSync(t, "copy")
	s.p.Resume = true
	s.save()
	data := bytes.Repeat([]byte("abcd"), partialMin/4+9)
	write(t, filepath.Join(s.tank, "movie"), string(data))
	roots, err := s.s.syncRoots(s.ctx, s.p)
	if err != nil {
		t.Fatal(err)
	}
	x := syncRun{ctx: s.ctx, roots: roots, jobs: s.j, plan: s.p, trees: []syncTree{{"movie": {kind: "file", fileRef: fileRef{size: int64(len(data))}}}}}
	op := syncOp{"copy", "movie", 0, 1}
	for i := 1; i <= 5; i++ {
		p, e := x.openPartial(op, true)
		if e != nil || p == nil {
			t.Fatalf("open %v", e)
		}
		w := continuingWriter{x: &x, f: p.file}
		for k := 0; k < i; k++ {
			if _, e = w.Write(data[k<<20 : (k+1)<<20]); e != nil {
				t.Fatal(e)
			}
		}
		if _, e = p.file.WriteAt([]byte("torn"), 99); e != nil {
			t.Fatal(e)
		}
		if e = p.file.Sync(); e != nil {
			t.Fatal(e)
		}
		p.file.Close()
		p.bin.Close()
		if _, e = os.Stat(filepath.Join(s.dest, "movie")); !os.IsNotExist(e) {
			t.Fatal("incomplete file visible")
		}
	}
	roots.close()
	s.j = &SyncJobs{Folders: s.j.Folders}
	s.preview()
	d, err := s.j.Destinations(s.ctx)
	if err != nil || len(d) != 1 || d[0].Copied != 0 {
		t.Fatalf("preview %+v %v", d, err)
	}
	st := s.run()
	if st.Continued == 0 || st.Continued >= 5<<20 {
		t.Fatalf("unexpected reuse %d", st.Continued)
	}
	got, err := os.ReadFile(filepath.Join(s.dest, "movie"))
	if err != nil || !bytes.Equal(got, data) {
		t.Fatal("corrupt resume", err)
	}
	d, err = s.j.Destinations(s.ctx)
	if err != nil || d[0].Copied == 0 || d[0].Verified == 0 {
		t.Fatalf("copy %+v %v", d, err)
	}
}
func TestSyncRotationWatch(t *testing.T) {
	p := SyncPlan{Source: "/tank", Targets: []string{"@backup:a", "@backup:b"}, Mode: "copy", Time: "03:00", OnConnect: true, Rotate: true, WarnDays: 5}
	if e := p.validate(); e != nil {
		t.Fatal(e)
	}
	cfg := syncSettings{Plan: p, Disks: []string{"A", "B"}, Keys: []string{"source", "a", "b"}}
	cfg.Evidence = evidenceFor(cfg, syncSettings{}, 100)
	pair := rotation(cfg)
	if len(pair) != 2 || pair[1].Disks[0] != "B" || pair[1].Keys[1] != "b" || pair[1].Plan.Revision == pair[0].Plan.Revision || pair[0].Plan.Rotate {
		t.Fatal(pair)
	}
	a := &pair[0].Evidence[0]
	if _, w := observe(a, 5, false, 100+4*86400); w {
		t.Fatal("early")
	}
	for i := 0; i < 30; i++ {
		now := a.Seen + 5*86400
		if _, w := observe(a, 5, false, now); !w {
			t.Fatal("no alert")
		}
		if _, w := observe(a, 5, false, now+1); w {
			t.Fatal("duplicate")
		}
		if _, w := observe(a, 5, true, now+2); w || a.Missing || a.Seen != now+2 {
			t.Fatal("return")
		}
	}
	if pair[1].Evidence[0].Seen != 100 {
		t.Fatal("crossed disks")
	}
	p.Spread = true
	if p.validate() == nil {
		t.Fatal("spread")
	}
	s := newSync(t, "copy")
	c := s.j.cfg
	c.Plan.Held = true
	c.Plan.Daily = true
	if e := s.j.tickPlan(s.ctx, time.Date(2026, 1, 1, 5, 0, 0, 0, time.UTC), c); e != nil || s.j.Running() {
		t.Fatal("automatic run after restore", e)
	}
}

func TestSyncNASVersion(t *testing.T) {
	s := newSync(t, "copy")
	write(t, filepath.Join(s.tank, "movie"), "new")
	write(t, filepath.Join(s.dest, "movie"), "original")
	roots, err := s.s.syncRoots(s.ctx, s.p)
	if err != nil {
		t.Fatal(err)
	}
	defer roots.close()
	roots[1].network = true
	roots[1].external = true
	x := syncRun{ctx: s.ctx, roots: roots, jobs: s.j, plan: s.p}
	for i := range roots {
		tree, e := x.scan(i)
		if e != nil {
			t.Fatal(e)
		}
		x.trees = append(x.trees, tree)
	}
	if err = x.copy(syncOp{"copy", "movie", 0, 1}, roots[1].dir); err != nil {
		t.Fatal(err)
	}
	page, err := s.j.Journal(s.ctx, "trash", "")
	if err != nil || len(page.Rows) != 1 {
		t.Fatal(page, err)
	}
	s.action("restore", page.Rows[0].ID)
	s.check(filepath.Join(s.dest, page.Rows[0].Message), "original")
	s.check(filepath.Join(s.dest, "movie"), "new")
}

func TestSyncNASReservation(t *testing.T) {
	s := newSync(t, "copy")
	roots, err := s.s.syncRoots(s.ctx, s.p)
	if err != nil {
		t.Fatal(err)
	}
	defer roots.close()
	d := roots[1]
	bin, err := d.bin(true)
	if err != nil {
		t.Fatal(err)
	}
	defer bin.Close()
	fd, bf := int(d.dir.Fd()), int(bin.Fd())
	entry := func(name, value string) syncEntry {
		write(t, filepath.Join(s.dest, name), value)
		var st unix.Stat_t
		if err := unix.Fstatat(fd, name, &st, unix.AT_SYMLINK_NOFOLLOW); err != nil {
			t.Fatal(err)
		}
		return syncEntry{fileRef: ref(name, st), kind: "file", ctime: st.Ctim}
	}
	old, fresh := entry("movie", "original"), entry("temp", "incoming")
	private := filepath.Join(s.dest, TrashDir)
	write(t, filepath.Join(private, "taken"), "preserve")
	reserve := func(slot string) error { return reserveVersion(fd, bf, "temp", "movie", slot, old, fresh) }
	if err = reserve("taken"); err == nil {
		t.Fatal("overwrote a private file")
	}
	s.check(filepath.Join(private, "taken"), "preserve")
	s.check(filepath.Join(s.dest, "movie"), "original")
	if err = reserve("saved"); err != nil {
		t.Fatal(err)
	}
	entry("movie", "concurrent")
	if err = installNew(true, fd, "temp", fd, "movie"); err == nil {
		t.Fatal("overwrote concurrent file")
	}
	s.check(filepath.Join(s.dest, "movie"), "concurrent")
	s.check(filepath.Join(private, "saved"), "original")
	if err = reserve("stale"); err == nil {
		t.Fatal("moved a concurrent replacement")
	}
	if _, err = os.Stat(filepath.Join(private, "stale")); !os.IsNotExist(err) {
		t.Fatal("stale reservation")
	}
}

func TestSyncLargeScanBudget(t *testing.T) {
	small := "MemTotal: 1048576 kB\nMemAvailable: 262144 kB\n"
	if scanBudget(small, 1) != 64<<20 || scanBudget(small, 8) >= 64<<20 || scanBudget("MemAvailable: 8388608 kB", 1) != 640<<20 {
		t.Fatal("scan budget")
	}
}

// The independent history database is gone. Recover an actual version
// using only the exported database copy and the original destination.
func TestSyncRecoveryFromExport(t *testing.T) {
	s := newSync(t, "copy")
	write(t, filepath.Join(s.tank, "movie"), "new")
	write(t, filepath.Join(s.dest, "movie"), "old")
	s.run()
	dir := t.TempDir()
	dst := filepath.Join(dir, store.FileName)
	if _, err := s.s.Store.DB().ExecContext(s.ctx, "VACUUM INTO ?", dst); err != nil {
		t.Fatal(err)
	}
	if n, truncated, err := s.s.Store.AddSyncIndex(s.ctx, dst, 48<<20); err != nil || n != 1 || truncated {
		t.Fatal(n, truncated, err)
	}
	st, err := store.Open(s.ctx, dir, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	prev := s.s.Store
	defer func() { s.s.Store = prev }()
	s.s.Store = st
	s.j = &SyncJobs{Folders: s.j.Folders}
	page, err := s.j.Journal(s.ctx, "trash", "")
	if err != nil || len(page.Rows) != 1 {
		t.Fatal(page, err)
	}
	row := page.Rows[0]
	s.action("restore", row.ID)
	s.check(filepath.Join(s.dest, row.Message), "old")
	s.check(filepath.Join(s.dest, "movie"), "new")
}
