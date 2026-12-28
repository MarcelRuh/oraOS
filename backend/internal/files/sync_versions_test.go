package files

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestSyncVersions(t *testing.T) {
	for _, mode := range []string{"copy", "mirror", "both"} {
		t.Run(mode, func(t *testing.T) {
			s := newSync(t, mode)
			a, b := filepath.Join(s.tank, "old.txt"), filepath.Join(s.dest, "old.txt")
			write(t, a, "original")
			s.run()
			if mode == "both" {
				a, b = b, a
			}
			write(t, a, "replacement")
			s.run()
			s.check(b, "replacement")
			page, err := s.j.Journal(s.ctx, "trash", "")
			if err != nil || len(page.Rows) != 1 || page.Rows[0].Action != "version" {
				t.Fatal(page, err)
			}
			row := page.Rows[0]
			if row.Message == "" || row.Message == "old.txt" {
				t.Fatal(row)
			}
			restored := filepath.Join(filepath.Dir(b), row.Message)
			write(t, restored, "occupied")
			if err := s.j.Action(s.ctx, s.a, "restore", s.p.Revision, row.ID); err == nil {
				t.Fatal("overwritten")
			}
			s.check(restored, "occupied")
			if err := os.Remove(restored); err != nil {
				t.Fatal(err)
			}
			s.action("restore", row.ID)
			s.check(restored, "original")
			s.check(b, "replacement")
		})
	}
}
func TestSyncSuspicious(t *testing.T) {
	for _, suffix := range []string{"", ".locked"} {
		t.Run("change"+suffix, func(t *testing.T) {
			s := newSync(t, "copy")
			s.p.Daily = true
			s.save()
			for i := range 12 {
				name := fmt.Sprintf("%d.jpg", i)
				write(t, filepath.Join(s.dest, name), "safe")
				write(t, filepath.Join(s.tank, name+suffix), "changed")
			}
			if err := s.j.tick(s.ctx, time.Now().Add(48*time.Hour).Truncate(24*time.Hour).Add(12*time.Hour)); err != nil {
				t.Fatal(err)
			}
			if !s.wait("error").Guarded {
				t.Fatal("no alert")
			}
			s.check(filepath.Join(s.dest, "1.jpg"), "safe")
			if suffix != "" {
				if _, e := os.Stat(filepath.Join(s.dest, "1.jpg"+suffix)); !os.IsNotExist(e) {
					t.Fatal(e)
				}
			}
		})
	}
}

func TestSyncVersionsPrivateBinRequired(t *testing.T) {
	for _, name := range []string{"link", "public"} {
		t.Run(name, func(t *testing.T) {
			s := newSync(t, "copy")
			old := filepath.Join(s.dest, "x")
			write(t, old, "original")
			write(t, filepath.Join(s.tank, "x"), "new")
			bin := filepath.Join(s.dest, TrashDir)
			var err error
			if name == "link" {
				err = os.Symlink(t.TempDir(), bin)
			} else if err = os.Mkdir(bin, 0700); err == nil {
				err = os.Chmod(bin, 0750)
			}
			if err != nil {
				t.Fatal(err)
			}
			s.action("run", s.preview().Token)
			s.wait("error")
			s.check(old, "original")
			if rows, err := os.ReadDir(bin); err != nil || len(rows) != 0 {
				t.Fatal(rows, err)
			}
		})
	}
}

func TestSyncVersionsRetention(t *testing.T) {
	s := newSync(t, "copy")
	s.p.TrashDays = 7
	s.save()
	write(t, filepath.Join(s.dest, "x"), "original")
	write(t, filepath.Join(s.tank, "x"), "new")
	s.run()
	page, err := s.j.Journal(s.ctx, "trash", "")
	if err != nil || len(page.Rows) != 1 {
		t.Fatal(page, err)
	}
	v := page.Rows[0]
	at, _ := time.Parse(time.RFC3339, v.At)
	end, err := time.Parse(time.RFC3339, v.Expires)
	if err != nil || end.Sub(at) != 7*24*time.Hour {
		t.Fatal(v, err)
	}
	var item recycled
	if err := s.j.loadTrash(s.ctx, v.ID, &item); err != nil {
		t.Fatal(err)
	}
	// Simulate a crash after the exchange, before saving the final timestamp.
	item.Changed.Sec, item.Changed.Nsec = 0, 0
	item.Expires = time.Now().Add(-time.Hour).UTC().Format(time.RFC3339)
	if err := s.j.saveTrash(s.ctx, item); err != nil {
		t.Fatal(err)
	}
	if err := s.j.cleanup(s.ctx, time.Now()); err != nil {
		t.Fatal(err)
	}
	s.action("restore", v.ID)
	s.check(filepath.Join(s.dest, v.Message), "original")
	s.check(filepath.Join(s.dest, "x"), "new")
}
