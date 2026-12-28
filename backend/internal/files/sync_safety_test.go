package files

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestMirrorTrashExpiry(t *testing.T) {
	s := newSync(t, "mirror")
	bin := filepath.Join(s.dest, TrashDir)
	for _, n := range []string{"keep", "expired", "changed"} {
		write(t, filepath.Join(s.dest, n), n)
	}
	s.run()
	page, e := s.j.Journal(s.ctx, "trash", "")
	if e != nil || len(page.Rows) != 3 {
		t.Fatal(page, e)
	}
	var entries int
	if err := s.j.Folders.Files.Store.DB().QueryRow("SELECT count(*) FROM settings WHERE key GLOB 'files.sync.trash.*'").Scan(&entries); err != nil || entries != 0 {
		t.Fatal("trash index inside settings backup", entries, err)
	}
	files := map[string]string{}
	write(t, filepath.Join(bin, "sync-foreign"), "other")
	for _, r := range page.Rows {
		full := filepath.Join(bin, "sync-"+r.ID)
		files[r.Path] = full
		if r.Path == "keep" {
			continue
		}
		var item recycled
		if err := s.j.loadTrash(s.ctx, r.ID, &item); err != nil {
			t.Fatal(err)
		}
		item.Expires = time.Now().Add(-time.Hour).UTC().Format(time.RFC3339)
		if err := s.j.saveTrash(s.ctx, item); err != nil {
			t.Fatal(err)
		}
		if r.Path == "changed" {
			write(t, full, "manually changed")
		}
	}
	if err := s.j.cleanup(s.ctx, time.Now()); err != nil {
		t.Fatal(err)
	}
	s.check(files["keep"], "keep")
	s.check(files["changed"], "manually changed")
	s.check(filepath.Join(bin, "sync-foreign"), "other")
	if _, e := os.Stat(files["expired"]); !os.IsNotExist(e) {
		t.Fatal(e)
	}
}
func TestMirrorTrashRefusesLink(t *testing.T) {
	s := newSync(t, "mirror")
	other := t.TempDir()
	if e := os.Symlink(other, filepath.Join(s.dest, TrashDir)); e != nil {
		t.Fatal(e)
	}
	write(t, filepath.Join(s.dest, "protected"), "v")
	s.action("run", s.preview().Token)
	s.wait("error")
	s.check(filepath.Join(s.dest, "protected"), "v")
	if a, e := os.ReadDir(other); e != nil || len(a) != 0 {
		t.Fatal(a, e)
	}
}
func TestSyncPagesAndCache(t *testing.T) {
	s := newSync(t, "copy")
	s.p.Quick = true
	s.save()
	for i := range 270 {
		write(t, filepath.Join(s.tank, fmt.Sprint(i)), "data")
	}
	done := s.run()
	seen := map[string]bool{}
	for before := ""; ; {
		page, e := s.j.Journal(s.ctx, "history", before)
		if e != nil || len(page.Rows) > 100 {
			t.Fatal(e)
		}
		for _, r := range page.Rows {
			if r.Action != "copy" {
				continue
			}
			if seen[r.Path] {
				t.Fatal("duplicate", r)
			}
			seen[r.Path] = true
		}
		if page.Next == "" {
			break
		}
		before = page.Next
	}
	if len(seen) != done.Copies {
		t.Fatal(len(seen), done.Copies)
	}
	var entries int
	if err := s.j.Folders.Files.Store.DB().QueryRow("SELECT count(*) FROM settings WHERE key GLOB ?", "files.sync.history.*").Scan(&entries); err != nil || entries != 0 {
		t.Fatal("transfer log in settings backup", entries, err)
	}
	if s.preview().Reused < 270 {
		t.Fatal("cache missing")
	}
	s.j.full = time.Now().Add(-8 * 24 * time.Hour)
	if s.preview().Reused != 0 {
		t.Fatal("old cache used")
	}
}
func TestSyncBusy(t *testing.T) {
	s := newSync(t, "copy")
	s.p.Daily = true
	s.save()
	s.j.Folders.Location = func(context.Context) *time.Location { return time.UTC }
	if err := s.j.Folders.put(s.ctx, folderKey, FolderPlan{Enabled: true, Time: "00:00"}); err != nil {
		t.Fatal(err)
	}
	s.j.Folders.Busy = func() bool { return true }
	if err := s.j.Folders.Start(s.ctx, s.a, nil, true); err != nil {
		t.Fatal(err)
	}
	s.j.Busy = s.j.Folders.Busy
	if err := s.j.tick(s.ctx, time.Now().Add(48*time.Hour)); err != nil || s.j.Running() {
		t.Fatal(err)
	}
	s.run()
}

func TestSyncResumeWaitsForMount(t *testing.T) {
	s := newSync(t, "copy")
	s.p.Resume = true
	s.save()
	s.j.cfg.Interrupted = true
	if err := s.j.store(s.ctx, s.j.cfg); err != nil {
		t.Fatal(err)
	}
	s.j = &SyncJobs{Folders: s.j.Folders}
	if err := os.Rename(s.dest, s.dest+".offline"); err != nil {
		t.Fatal(err)
	}
	if err := s.j.tick(s.ctx, time.Now()); err != nil {
		t.Fatal(err)
	}
	if s.j.Running() {
		s.wait("error")
	}
	if !s.j.cfg.Interrupted {
		t.Fatal("lost pending job before mount became available")
	}
	if err := os.Rename(s.dest+".offline", s.dest); err != nil {
		t.Fatal(err)
	}
	if err := s.j.tick(s.ctx, time.Now().Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	s.wait("done")
}
