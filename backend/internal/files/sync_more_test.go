package files

import (
	"context"
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestMultiSyncCalendar(t *testing.T) {
	s := newSync(t, "copy")
	first := s.p
	s.action("new", "")
	s.p = s.view().Plan
	if len(s.view().Plans) != 2 || s.p.Revision == first.Revision {
		t.Fatal(s.view())
	}
	s.p.Name = "Fotos"
	s.p.Source = first.Source
	s.p.Targets = first.Targets
	if s.j.Save(s.ctx, s.a, s.p) == nil {
		t.Fatal("shared destination")
	}
	if err := os.Mkdir(filepath.Join(s.data, "second"), 0700); err != nil {
		t.Fatal(err)
	}
	s.p.Targets = []string{"/DATA/second"}
	s.p.Daily = true
	s.p.Frequency = "monthly"
	s.p.Day = 31
	s.save()
	s.action("select", first.Revision)
	s.j = &SyncJobs{Folders: s.j.Folders}
	if s.view().Plan.Revision != first.Revision {
		t.Fatal(s.view())
	}
	now := time.Date(time.Now().Year()+1, 4, 29, 4, 0, 0, 0, time.Local)
	if e := s.j.tick(s.ctx, now); e != nil || s.j.Running() {
		t.Fatal(e)
	}
	if e := s.j.tick(s.ctx, now.AddDate(0, 0, 1)); e != nil {
		t.Fatal(e)
	}
	s.wait("done")
	if s.view().Plan.Name != "Fotos" {
		t.Fatal(s.view())
	}
	s.action("remove", "")
	if len(s.view().Plans) != 1 {
		t.Fatal(s.view())
	}
	p := s.p
	p.Frequency = "weekly"
	p.Day = 7
	if p.scheduled(now) != (now.Weekday() == time.Sunday) {
		t.Fatal(now)
	}
}
func TestMirrorProtectionHistory(t *testing.T) {
	s := newSync(t, "mirror")
	s.p.Exclude = []string{"*.tmp", "skip"}
	s.p.Daily = true
	s.p.TrashDays = 15
	s.save()
	write(t, filepath.Join(s.tank, "skip"), "X")
	if err := os.Mkdir(filepath.Join(s.dest, "sub"), 0700); err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(s.dest, "sub", "keep.tmp"), "keep")
	for i := range 12 {
		write(t, filepath.Join(s.dest, fmt.Sprint(i)), "data")
	}
	if e := s.j.tick(s.ctx, time.Now().AddDate(0, 0, 2).Add(4*time.Hour).Truncate(24*time.Hour).Add(12*time.Hour)); e != nil {
		t.Fatal(e)
	}
	if !s.wait("error").Guarded {
		t.Fatal(s.view())
	}
	s.check(filepath.Join(s.dest, "0"), "data")
	st := s.run()
	if st.Deletes != 12 || !st.SameDevice || !st.Guarded {
		t.Fatal(st)
	}
	s.check(filepath.Join(s.dest, "sub", "keep.tmp"), "keep")
	if _, e := os.Stat(filepath.Join(s.dest, "skip")); !os.IsNotExist(e) {
		t.Fatal(e)
	}
	page, e := s.j.Journal(s.ctx, "trash", "")
	if e != nil || len(page.Rows) != 12 {
		t.Fatal(page, e)
	}
	row := page.Rows[0]
	full := filepath.Join(s.dest, row.Path)
	write(t, full, "new")
	if s.j.Action(s.ctx, s.a, "restore", s.p.Revision, row.ID) == nil {
		t.Fatal("overwrote data")
	}
	s.check(full, "new")
	if err := os.Remove(full); err != nil {
		t.Fatal(err)
	}
	s.action("restore", row.ID)
	s.check(full, "data")
	page, e = s.j.Journal(s.ctx, "history", "")
	if e != nil || len(page.Rows) < 14 {
		t.Fatal(len(page.Rows), e)
	}
}
func TestSyncResumeAndQuick(t *testing.T) {
	s := newSync(t, "copy")
	s.p.Resume = true
	s.p.Quick = true
	s.save()
	s.j.cfg.Interrupted = true
	if err := s.j.store(s.ctx, s.j.cfg); err != nil {
		t.Fatal(err)
	}
	s.j = &SyncJobs{Folders: s.j.Folders}
	if err := s.j.tick(s.ctx, time.Now()); err != nil {
		t.Fatal(err)
	}
	s.wait("done")
	if s.preview().Reused < 1 {
		t.Fatal(s.view())
	}
	write(t, filepath.Join(s.dest, "bild.png"), "changed")
	s.j.cfg.Interrupted = true
	if err := s.j.store(s.ctx, s.j.cfg); err != nil {
		t.Fatal(err)
	}
	s.j = &SyncJobs{Folders: s.j.Folders}
	if err := s.j.tick(s.ctx, time.Now()); err != nil {
		t.Fatal(err)
	}
	s.wait("error")
	s.check(filepath.Join(s.dest, "bild.png"), "changed")
	ctx, cancel := context.WithCancel(s.ctx)
	cancel()
	if err := (&syncRun{ctx: ctx, jobs: s.j, plan: SyncPlan{LimitMiB: 1}}).throttle(512 * 1024); err == nil {
		t.Fatal("not cancelled")
	}
}

func TestSyncHistoryReadOnly(t *testing.T) {
	s := newSync(t, "mirror")
	write(t, filepath.Join(s.tank, "new"), "new")
	write(t, filepath.Join(s.dest, "old"), "old")
	token := s.preview().Token
	db, err := s.j.Folders.Files.Store.SyncHistory(s.ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = db.ExecContext(s.ctx, "CREATE TRIGGER full BEFORE INSERT ON events BEGIN SELECT RAISE(ABORT, 'no space'); END"); err != nil {
		t.Fatal(err)
	}
	s.action("run", token)
	s.wait("error")
	if _, err := os.Lstat(filepath.Join(s.dest, "new")); !os.IsNotExist(err) {
		t.Fatal("writes despite history failure", err)
	}
	s.check(filepath.Join(s.dest, "old"), "old")
}

func TestSyncLocalBaseline(t *testing.T) {
	s := newSync(t, "both")
	left, right := filepath.Join(s.tank, "letter"), filepath.Join(s.dest, "letter")
	write(t, left, "first")
	s.run()
	st := s.j.Folders.Files.Store
	raw, ok, err := st.Setting(s.ctx, agreedKey)
	if err != nil || !ok || strings.Contains(raw, "letter") {
		t.Fatal("file names in settings", err)
	}
	write(t, right, "second")
	s.run()
	s.check(left, "second")
	// Restoring older settings must never pair them with a more recent comparison.
	if err = st.SetSetting(s.ctx, agreedKey, raw); err != nil {
		t.Fatal(err)
	}
	write(t, right, "third")
	if s.run().Conflicts == 0 {
		t.Fatal("missing comparison must not authorize overwrite")
	}
	s.check(left, "second")
	s.check(right, "third")
}

func TestSync075Upgrade(t *testing.T) {
	s := newSync(t, "both")
	old := s.j.cfg
	write(t, filepath.Join(s.tank, "letter"), "first")
	write(t, filepath.Join(s.dest, "letter"), "second")
	// Original single plan and agreed file map, as stored by v0.75.0.
	if err := s.j.Folders.put(s.ctx, syncKey, map[string]any{"Plan": s.p, "Keys": old.Keys, "Last": old.Last}); err != nil {
		t.Fatal(err)
	}
	if err := s.j.Folders.put(s.ctx, agreedKey, map[string]any{"Keys": old.Keys, "Files": map[string]string{"letter": fmt.Sprintf("%x", sha256.Sum256([]byte("first")))}}); err != nil {
		t.Fatal(err)
	}
	s.j = &SyncJobs{Folders: s.j.Folders}
	if v := s.view(); len(v.Plans) != 1 || v.Plan.Revision != s.p.Revision {
		t.Fatal(v)
	}
	if st := s.run(); st.Conflicts != 0 {
		t.Fatal(st)
	}
	s.check(filepath.Join(s.tank, "letter"), "second")
	s.action("new", "")
	s.p = s.view().Plan
	s.action("select", old.Plan.Revision)
	s.p = s.view().Plan
	s.action("remove", "")
	if _, ok, err := s.j.Folders.Files.Store.Setting(s.ctx, agreedKey); ok || err != nil {
		t.Fatal("obsolete references", err)
	}
}
