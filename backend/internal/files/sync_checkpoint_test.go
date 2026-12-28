package files

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestNASRescueContinue(t *testing.T) {
	s := newSync(t, "copy")
	second := filepath.Join(s.data, "second")
	if err := os.Mkdir(second, 0700); err != nil {
		t.Fatal(err)
	}
	s.p.Targets = append(s.p.Targets, "/DATA/second")
	s.p.Catalog = true
	s.save()
	write(t, filepath.Join(s.tank, "lost"), "secret")
	write(t, filepath.Join(s.tank, "damaged"), "secret")
	s.run()
	if err := os.Rename(second, second+".offline"); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(s.dest, "lost")); err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(s.dest, "damaged"), "bad")
	q := s.inspectRequest()
	for _, v := range []string{"../bad", "/root", "..", "a/../b", "."} {
		q.Priority = []string{v}
		if s.j.Recover(s.ctx, s.a, q) == nil {
			t.Fatal(v)
		}
	}
	q.Priority = []string{"Fotos", "Dokumente"}
	p := s.rescue(q, "done").Rescue
	if p.Files != 1 || p.Damaged != 1 || p.Missing != 2 {
		t.Fatal(p)
	}
	q.Token, q.Confirm, q.Mode = p.Token, true, "salvage"
	out := s.rescue(q, "done").Recovered
	s.j = &SyncJobs{Folders: s.j.Folders}
	v, err := s.j.Inventory(s.ctx, "")
	if err != nil || len(v.Sessions) != 1 || v.Sessions[0].Complete {
		t.Fatal(v, err)
	}
	rec := v.Sessions[0]
	var log bytes.Buffer
	if err = s.j.RescueLog(s.ctx, rec.ID, &log); err != nil || log.Len() == 0 {
		t.Fatal(log.String(), err)
	}
	for _, state := range []string{"recovered", "missing", "damaged"} {
		if !strings.Contains(log.String(), `"state":"`+state+`"`) {
			t.Fatal(log.String())
		}
	}
	if err = os.Rename(second+".offline", second); err != nil {
		t.Fatal(err)
	}
	old := filepath.Join(s.data, "out", filepath.Base(out), "bild.png")
	f, err := os.Stat(old)
	if err != nil {
		t.Fatal(err)
	}
	q = rec.Request
	q.Resume = rec.ID
	p = s.rescue(q, "done").Rescue
	if p.Files != 2 || p.Missing != 0 || p.Already != 1 || p.Bytes != 12 {
		t.Fatal(p)
	}
	q.Token, q.Confirm, q.Mode = p.Token, true, "salvage"
	result := s.rescue(q, "done")
	if result.Copies != 2 || result.Recovered != out {
		t.Fatal(result)
	}
	now, err := os.Stat(old)
	if err != nil || !os.SameFile(f, now) {
		t.Fatal("rewrote", err)
	}
	s.check(filepath.Join(filepath.Dir(old), "lost"), "secret")
	v, err = s.j.Inventory(s.ctx, "")
	if err != nil || len(v.Sessions) != 1 || !v.Sessions[0].Complete {
		t.Fatal(v, err)
	}
	log.Reset()
	if err = s.j.RescueLog(s.ctx, rec.ID, &log); err != nil || strings.Count(log.String(), `"state":"recovered"`) != 3 {
		t.Fatal(log.String(), err)
	}
	write(t, old, "user edit")
	q = rec.Request
	q.Resume = rec.ID
	s.rescue(q, "error")
	s.check(old, "user edit")
}

func TestNASAutomaticReport(t *testing.T) {
	s := newSync(t, "copy")
	s.p.ReportFolder = "/DATA/copies"
	if s.j.Save(s.ctx, s.a, s.p) == nil {
		t.Fatal("overlapping report folder")
	}
	dir := filepath.Join(s.data, "reports")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	s.p.ReportFolder = "/DATA/reports"
	s.p.Catalog = true
	s.save()
	s.preview()
	entries, _ := os.ReadDir(dir)
	if len(entries) != 0 {
		t.Fatal("preview generated report")
	}
	for i := 1; i <= 2; i++ {
		s.run()
		entries, _ = os.ReadDir(dir)
		if len(entries) != i {
			t.Fatalf("expected %d reports, got %v", i, entries)
		}
		b, err := os.ReadFile(filepath.Join(dir, entries[0].Name()))
		if err != nil || !bytes.Contains(b, []byte("/DATA/copies")) || !bytes.Contains(b, []byte("Notfallbericht")) {
			t.Fatal(err, string(b))
		}
	}
	if err := os.Rename(dir, dir+".old"); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	s.action("preview", "")
	s.wait("error")
}

func TestNASRequireEncrypted(t *testing.T) {
	s := newSync(t, "copy")
	s.p.RequireEncrypted = true
	if s.j.Save(s.ctx, s.a, s.p) == nil {
		t.Fatal("accepted plain target")
	}
}
