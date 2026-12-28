package files

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestSyncGuardCatalog(t *testing.T) {
	s := newSync(t, "copy")
	s.p.Catalog = true
	s.save()
	source, target := filepath.Join(s.tank, "photo.jpg"), filepath.Join(s.dest, "photo.jpg")
	write(t, source, "first")
	page := func(want int) {
		t.Helper()
		p, err := s.j.Protection(s.ctx, s.p.Revision, "PHOTO", "")
		if err != nil || len(p.Rows) != 1 || p.Rows[0].Copies != want || p.Rows[0].Independent > 0 {
			t.Fatal(p, err)
		}
	}
	s.preview()
	page(0)
	s.run()
	page(1)
	inv, err := s.j.Inventory(s.ctx, "photo")
	if err != nil || len(inv.Matches) != 1 {
		t.Fatal(inv, err)
	}
	m := inv.Matches[0]
	q := Recovery{Revision: m.Revision, Path: m.Path, Target: m.Target, Stamp: m.Stamp, Digest: m.Digest, Mode: "recover", Confirm: true}
	for _, change := range []func(*Recovery){
		func(z *Recovery) { z.Path = "../photo.jpg" }, func(z *Recovery) { z.Digest = strings.Repeat("a", 64) }, func(z *Recovery) { z.Stamp-- }, func(z *Recovery) { z.Revision = "0" }, func(z *Recovery) { z.Confirm = false }, func(z *Recovery) { z.Target = "/DATA" }, func(z *Recovery) { z.Folder = "../../bad" },
	} {
		bad := q
		change(&bad)
		if e := s.j.Recover(s.ctx, s.a, bad); e == nil {
			t.Fatal("accepted", bad)
		}
	}
	do := func(want string) SyncStatus {
		t.Helper()
		if err := s.j.Recover(s.ctx, s.a, q); err != nil {
			t.Fatal(err)
		}
		return s.wait(want)
	}
	write(t, source, "later")
	result := do("done")
	if !strings.HasPrefix(result.Recovered, "/tank/Recovered-") {
		t.Fatal(result)
	}
	s.check(filepath.Join(s.tank, filepath.Base(result.Recovered)), "first")
	s.check(source, "later")
	write(t, target, "wrong")
	do("error")
	page(0)
	q.Mode = "repair"
	do("error")
	s.check(target, "wrong")
	page(0)
	write(t, source, "first")
	do("done")
	s.check(target, "first")
	trash, e := s.j.Journal(s.ctx, "trash", "")
	if e != nil || len(trash.Rows) != 1 || trash.Rows[0].Path != m.Path {
		t.Fatal(trash, e)
	}
	s.action("verify", "")
	s.wait("done")
	page(1)
	do("error")
	if err = os.Remove(target); err != nil {
		t.Fatal(err)
	}
	if err = os.Symlink(source, target); err != nil {
		t.Fatal(err)
	}
	do("error")
	s.check(source, "first")
	if err = os.Remove(target); err != nil {
		t.Fatal(err)
	}
	do("done")
	s.check(target, "first")
}
func TestSyncGuardMedia(t *testing.T) {
	var p FileProtection
	for _, ids := range []string{"diskA", "diskA", "diskB,diskC", "diskC", "raidMember", ""} {
		p.add("dest", "source,raidMember", ids)
	}
	if p.Copies != 6 || p.Independent != 2 || !p.Unknown {
		t.Fatal(p)
	}
}
func TestSyncGuardSecondDisk(t *testing.T) {
	s := newSync(t, "copy")
	second := filepath.Join(s.data, "second")
	if err := os.Mkdir(second, 0700); err != nil {
		t.Fatal(err)
	}
	s.p.Catalog = true
	s.p.Targets = append(s.p.Targets, "/DATA/second")
	s.save()
	source := filepath.Join(s.tank, "photo.jpg")
	write(t, source, "stable")
	s.run()
	inv, e := s.j.Inventory(s.ctx, "photo.jpg")
	if e != nil || len(inv.Matches) != 2 {
		t.Fatal(inv, e)
	}
	m := inv.Matches[0]
	q := Recovery{Revision: m.Revision, Path: m.Path, Target: m.Target, Stamp: m.Stamp, Digest: m.Digest, Mode: "repair", Confirm: true}
	write(t, source, "edited")
	target := filepath.Join(s.dest, m.Path)
	if m.Target == "/DATA/second" {
		target = filepath.Join(second, m.Path)
	}
	write(t, target, "corrupted")
	if e = s.j.Recover(s.ctx, s.a, q); e != nil {
		t.Fatal(e)
	}
	s.wait("done")
	s.check(target, "stable")
	s.check(source, "edited")
}

func TestSyncGuardRotatingCopies(t *testing.T) {
	s := newSync(t, "copy")
	s.p.Catalog = true
	s.save()
	first := s.p.Revision
	path := "album/photo.jpg"
	src := filepath.Join(s.tank, path)
	if err := os.Mkdir(filepath.Dir(src), 0700); err != nil {
		t.Fatal(err)
	}
	write(t, src, "original")
	s.run()
	s.action("new", "")
	s.p.Revision = s.view().Plan.Revision
	for _, d := range []string{"second", "restored"} {
		if err := os.Mkdir(filepath.Join(s.data, d), 0700); err != nil {
			t.Fatal(err)
		}
	}
	s.p.Targets = []string{"/DATA/second"}
	s.save()
	check := func(want int) {
		t.Helper()
		p, err := s.j.Protection(s.ctx, s.p.Revision, "photo.jpg", "")
		if err != nil || len(p.Rows) != 1 || p.Rows[0].Copies != want || p.Rows[0].Independent > 0 {
			t.Fatal(p, err)
		}
	}
	s.preview()
	check(1)
	s.run()
	check(2)
	write(t, src, "revised")
	s.preview()
	check(0)
	inv, err := s.j.Inventory(s.ctx, "photo.jpg")
	if err != nil || len(inv.Matches) != 2 {
		t.Fatal(inv, err)
	}
	for _, m := range inv.Matches {
		if m.Revision != first {
			continue
		}
		q := Recovery{Revision: first, Path: m.Path, Target: m.Target, Stamp: m.Stamp, Digest: m.Digest, Mode: "recover", Folder: "/DATA/restored", Confirm: true}
		if err := s.j.Recover(s.ctx, s.a, q); err != nil {
			t.Fatal(err)
		}
		res := s.wait("done")
		if !strings.HasPrefix(res.Recovered, "/DATA/restored/Recovered-") {
			t.Fatal(res)
		}
		s.check(filepath.Join(s.data, "restored", filepath.Base(res.Recovered)), "original")
		s.check(src, "revised")
		return
	}
	t.Fatal("first backup missing from catalog")
}

func TestSyncGuardEmptyMirror(t *testing.T) {
	s := newSync(t, "mirror")
	if err := os.Remove(filepath.Join(s.tank, "bild.png")); err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(s.dest, "remaining"), "original")
	s.action("preview", "")
	if !s.wait("error").Guarded || !s.view().Review {
		t.Fatal(s.view())
	}
	s.check(filepath.Join(s.dest, "remaining"), "original")
}

func TestSyncGuardLatch(t *testing.T) {
	s := newSync(t, "mirror")
	s.p.Daily = true
	s.save()
	for _, n := range []string{"a", "b", "c"} {
		write(t, filepath.Join(s.dest, n), "file")
	}
	now := time.Now().UTC().Truncate(24 * time.Hour).Add(60 * time.Hour)
	if err := s.j.tick(s.ctx, now); err != nil {
		t.Fatal(err)
	}
	if !s.wait("error").Guarded || !s.view().Review {
		t.Fatal(s.view())
	}
	s.j = &SyncJobs{Folders: s.j.Folders}
	if err := s.j.tick(s.ctx, now.Add(24*time.Hour)); err != nil || s.j.Running() || !s.view().Review {
		t.Fatal(err)
	}
	s.run()
	if s.view().Review {
		t.Fatal("still held")
	}
}

func TestSyncGuardQueue(t *testing.T) {
	for _, stale := range []bool{false, true} {
		s := newSync(t, "copy")
		write(t, filepath.Join(s.tank, "photo.jpg"), "data")
		st := s.preview()
		if !slices.ContainsFunc(st.Items, func(item SyncItem) bool {
			return item.Path == "photo.jpg" && item.After != nil && *item.After == 4 && item.Before == nil
		}) {
			t.Fatal(st)
		}
		s.action("enqueue", st.Token)
		if s.j.Save(s.ctx, s.a, s.p) == nil {
			t.Fatal("changed queued plan")
		}
		s.action("new", "")
		s.p.Revision = s.view().Plan.Revision
		dest := filepath.Join(s.data, "second")
		if err := os.Mkdir(dest, 0700); err != nil {
			t.Fatal(err)
		}
		s.p.Targets = []string{"/DATA/second"}
		s.save()
		s.action("enqueue", s.preview().Token)
		entries := s.view().Queue
		if len(entries) != 2 {
			t.Fatal(entries)
		}
		s.action("promote", entries[1].ID)
		if s.j.Action(s.ctx, s.a, "dispatch", s.p.Revision, entries[0].ID) == nil {
			t.Fatal("stale dispatch")
		}
		if stale {
			write(t, filepath.Join(s.tank, "photo.jpg"), "changed")
		}
		s.action("dispatch", entries[1].ID)
		if stale {
			s.wait("error")
			if !s.view().Review || len(s.view().Queue) != 1 || s.view().Dispatching {
				t.Fatal(s.view())
			}
			for _, dir := range []string{dest, s.dest} {
				if _, e := os.Stat(filepath.Join(dir, "photo.jpg")); !os.IsNotExist(e) {
					t.Fatal(e)
				}
			}
			s.action("dequeue", entries[0].ID)
		} else {
			s.wait("done")
			s.check(filepath.Join(dest, "photo.jpg"), "data")
			s.check(filepath.Join(s.dest, "photo.jpg"), "data")
		}
		if len(s.view().Queue) != 0 || s.view().Dispatching {
			t.Fatal(s.view())
		}
	}
}
func TestSyncGuardQueueRestart(t *testing.T) {
	s := newSync(t, "copy")
	s.p.Resume = true
	s.save()
	write(t, filepath.Join(s.tank, "photo.jpg"), "first")
	s.action("enqueue", s.preview().Token)
	// Block completion until we have read the persisted crash marker just
	// as another process would after an unclean shutdown.
	fresh := &SyncJobs{Folders: s.j.Folders}
	s.j.mu.Lock()
	startErr := s.j.dispatch(s.ctx)
	view, readErr := fresh.View(s.ctx)
	s.j.mu.Unlock()
	if startErr != nil || readErr != nil || !view.Review || fresh.cfg.Interrupted || len(view.Queue) != 0 || view.Dispatching {
		t.Fatal(startErr, readErr, view)
	}
	s.wait("done")
	s.check(filepath.Join(s.dest, "photo.jpg"), "first")
	if s.view().Review {
		t.Fatal("completed queue left a crash marker")
	}
}

func TestSyncGuardPressure(t *testing.T) {
	prev := loadSample{at: time.Now(), ticks: 1, disk: map[string]uint64{"sda": 100}}
	s := loadSample{at: prev.at.Add(2 * time.Second), ticks: 100, idle: 80}
	if n, _ := s.cap(prev); n != 0 {
		t.Fatal(n)
	}
	s.idle = 12
	if n, r := s.cap(prev); n != 12 || r != "cpu" {
		t.Fatal(n, r)
	}
	s.disk = map[string]uint64{"sda": 1940}
	if n, r := s.cap(prev); n != 8 || r != "io" {
		t.Fatal(n, r)
	}
	s.ramLow = true
	if n, r := s.cap(prev); n != 4 || r != "ram" {
		t.Fatal(n, r)
	}
}

func TestSyncGuardZFS(t *testing.T) {
	got := mountedPools("11 10 0:27 / /tank rw - zfs tank rw\n12 10 0:28 / /tank/media rw - zfs tank/media rw\n13 10 8:16 / /usb rw - ext4 /dev/sdb rw\n14 10 0:30 / /other rw - zfs missing rw", map[string][]uint64{"tank": {1, 2, 3}})
	if len(got) != 2 || !slices.Equal(got["0:27"], []uint64{1, 2, 3}) || !slices.Equal(got["0:28"], got["0:27"]) {
		t.Fatal(got)
	}
}
