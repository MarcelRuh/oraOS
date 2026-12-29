package files

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/unix"
	"oraos/internal/backupcrypt"
	"oraos/internal/notify"
)

func TestDisabledFolderScheduleSkipsClock(t *testing.T) {
	e, a := newLinkEnv(t)
	j := &FolderJobs{Files: e.s, Location: func(context.Context) *time.Location {
		t.Fatal("looked up time zone for disabled schedule")
		return time.UTC
	}}
	if err := j.Start(t.Context(), a, nil, true); err != nil || j.Running() {
		t.Fatalf("disabled schedule: %v, running=%v", err, j.Running())
	}
}

func TestFolderRoundTrip(t *testing.T) {
	e, a := newLinkEnv(t)
	ctx := t.Context()
	j := &FolderJobs{Files: e.s, Context: ctx, Location: func(context.Context) *time.Location { return time.UTC }, Crypt: &backupcrypt.Service{Store: e.s.Store, Path: filepath.Join(e.base, "backup.key")}}
	j.Notify = &notify.Service{Store: e.s.Store}
	t.Cleanup(j.Notify.Wait)
	key, err := j.Crypt.Create()
	if err != nil {
		t.Fatal(err)
	}
	st := backupcrypt.Defaults()
	st.Encrypt = true
	st.Key = key
	if err = j.Crypt.Save(ctx, st, true); err != nil {
		t.Fatal(err)
	}
	p := FolderPlan{Paths: []string{"/tank"}, Folder: "/tank/media", Enabled: true, Time: "00:00"}
	if err = j.Save(ctx, a, p); code(err) != "overlap" {
		t.Fatalf("Überlappung: %v", err)
	}
	if err = os.Chmod(e.data, 0770); err != nil {
		t.Fatal(err)
	}
	p.CheckRestore = true
	p.Folder = "/DATA"
	if err = j.Save(ctx, a, p); err != nil {
		t.Fatal(err)
	}
	if err = os.Symlink(e.outside, filepath.Join(e.tank, "link")); err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(e.tank, "media", "größer"), "Inhalt")
	if err = j.Start(ctx, a, nil, true); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(10 * time.Second)
	for j.Running() && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	_, status, err := j.View(ctx)
	if err != nil || !status.Checked || !strings.HasSuffix(status.Result, ".age") || status.Day == "" {
		t.Fatalf("%+v %v", status, err)
	}
	if err = j.Start(ctx, a, nil, true); err != nil || j.Running() {
		t.Fatalf("doppelter Start: %v", err)
	}
	notes, err := e.s.Store.ListNotifications(ctx, 10)
	if err != nil || len(notes) != 1 || notes[0].Source != "backup" || notes[0].Level != notify.Info || notes[0].Title != "Ordnersicherung fertig" {
		t.Fatalf("Meldungen: %+v %v", notes, err)
	}
	list, err := j.Archives(ctx, p.Folder)
	if err != nil || len(list) != 1 {
		t.Fatalf("Liste: %v %v", list, err)
	}
	if matches, _ := filepath.Glob(filepath.Join(e.base, ".oraos-test-*")); len(matches) > 0 {
		t.Fatal(matches)
	}
	if _, err = j.restoreInto(ctx, p.Folder, status.Result, "", true); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		out, err := j.restore(ctx, p.Folder, status.Result, p.Folder)
		if err != nil {
			t.Fatal(err)
		}
		dest := filepath.Join(e.base, out, "01-tank")
		b, err := os.ReadFile(filepath.Join(dest, "media", "größer"))
		if err != nil || string(b) != "Inhalt" {
			t.Fatal(err, string(b))
		}
		for name, mode := range map[string]os.FileMode{dest: 0770, filepath.Join(dest, "media", "größer"): 0660} {
			st, err := os.Stat(name)
			if err != nil || st.Mode().Perm() != mode {
				t.Fatalf("Zielrechte %s: %v %v", name, st, err)
			}
		}
		if _, err = os.Lstat(filepath.Join(dest, "link")); !os.IsNotExist(err) {
			t.Fatal("Link gesichert")
		}
	}
	file := filepath.Join(e.data, status.Result)
	if err = os.Truncate(file, list[0].Bytes-8); err != nil {
		t.Fatal(err)
	}
	if _, err = j.restore(ctx, p.Folder, status.Result, p.Folder); err == nil {
		t.Fatal("Abgeschnittenes Archiv akzeptiert")
	}
}
func TestFolderArchiveRejectsEscape(t *testing.T) {
	e := newEnv(t)
	j := FolderJobs{Files: e.s}
	name := "oraos-files-20260101-120000-0123456789abcdef.tar.gz"
	f, err := os.Create(filepath.Join(e.data, name))
	if err != nil {
		t.Fatal(err)
	}
	gz := gzip.NewWriter(f)
	tw := tar.NewWriter(gz)
	if err = tw.WriteHeader(&tar.Header{Name: "../outside", Mode: 0600}); err != nil {
		t.Fatal(err)
	}
	tw.Close()
	gz.Close()
	f.Close()
	if _, err = j.restore(t.Context(), "/DATA", name, "/tank"); err == nil {
		t.Fatal("Pfad angenommen")
	}
	if entries, _ := os.ReadDir(e.tank); len(entries) != 1 {
		t.Fatal(entries)
	}
}
func TestSpaceReserve(t *testing.T) {
	st := unix.Statfs_t{Bsize: 4096, Blocks: 1 << 25, Bavail: 1 << 18}
	if enoughSpace(st, 1) {
		t.Fatal("Systemreserve unterschritten")
	}
	st.Bavail++
	if !enoughSpace(st, 4096) || enoughSpace(st, 4097) {
		t.Fatal("Rundung auf Blöcke")
	}
	st.Blocks = 100
	st.Bavail = 6
	if !enoughSpace(st, 1) || enoughSpace(st, 4097) {
		t.Fatal("Reserve bei kleinem Speicher")
	}
}

func TestAnalysis(t *testing.T) {
	e := newEnv(t)
	write(t, filepath.Join(e.tank, "media", "a"), "abc")
	write(t, filepath.Join(e.tank, "b"), "abc")
	write(t, filepath.Join(e.tank, "c"), "xyz")
	if err := os.Link(filepath.Join(e.tank, "c"), filepath.Join(e.tank, "d")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(e.outside, filepath.Join(e.tank, "link")); err != nil {
		t.Fatal(err)
	}
	a, err := e.s.Analyze(t.Context(), "/tank", true)
	if err != nil || a.Count != 4 || a.Bytes != 12 || len(a.Duplicates) != 1 || len(a.Folders) != 1 || a.Folders[0].Bytes != 3 {
		t.Fatal(a, err)
	}
}

func TestEmptyFolderArchiveNeverReportsSuccess(t *testing.T) {
	e := newEnv(t)
	j := FolderJobs{Files: e.s}
	name := "oraos-files-20260101-120000-0123456789abcdef.tar.gz"
	f, err := os.Create(filepath.Join(e.data, name))
	if err != nil {
		t.Fatal(err)
	}
	gz := gzip.NewWriter(f)
	if err := tar.NewWriter(gz).Close(); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := j.restore(t.Context(), "/DATA", name, "/tank"); err == nil {
		t.Fatal("Archiv ohne Quellordner akzeptiert")
	}
	if dirs, err := os.ReadDir(e.tank); err != nil || len(dirs) != 1 {
		t.Fatalf("Reste: %v, %v", dirs, err)
	}
}
