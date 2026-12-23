package vms

import (
	"bytes"
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"oraos/internal/plans"
	"oraos/internal/svc"
	"oraos/internal/sysexec"
)

var boss = plans.Actor{UserName: "Test", Admin: true}

// hookCtx ruft hook beim n-ten Err() auf, also mitten in einer Kopie.
type hookCtx struct {
	context.Context
	n    *atomic.Int64
	at   int64
	hook func()
}

func (c hookCtx) Err() error {
	if c.n.Add(1) == c.at {
		c.hook()
	}
	return c.Context.Err()
}

// guest legt eine ausgeschaltete VM mit Daten an Anfang und Ende der Platte an.
func guest(t *testing.T, s *Service, c Config) (dir string, want map[string][]byte) {
	t.Helper()
	dir = fixture(t, s, c)
	want = map[string][]byte{}
	for _, name := range guestFiles(c) {
		data := []byte("Inhalt von " + name)
		if name == "tpm.bin" {
			data = nil // Windows wurde noch nie gestartet
		}
		if err := os.WriteFile(filepath.Join(dir, name), data, 0600); err != nil {
			t.Fatal(err)
		}
		want[name] = data
	}
	f, err := os.OpenFile(filepath.Join(dir, "disk.raw"), os.O_RDWR, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	size := int64(c.Disk) * gib
	if err := f.Truncate(size); err != nil {
		t.Fatal(err)
	}
	if _, err := f.WriteAt([]byte("Ende"), size-4); err != nil {
		t.Fatal(err)
	}
	return dir, want
}

func checkGuest(t *testing.T, dir string, c Config, want map[string][]byte) {
	t.Helper()
	for name, data := range want {
		f, err := os.Open(filepath.Join(dir, name))
		if err != nil {
			t.Fatal(err)
		}
		fi, _ := f.Stat()
		got := make([]byte, len(data))
		_, err = f.ReadAt(got, 0)
		if err != nil && len(got) > 0 || !bytes.Equal(got, data) || fi.Mode() != 0600 {
			t.Errorf("%s: %q, Rechte %v, %v", name, got, fi.Mode(), err)
		}
		if name == "disk.raw" {
			end := make([]byte, 4)
			if _, err := f.ReadAt(end, fi.Size()-4); err != nil || string(end) != "Ende" || fi.Size() != int64(c.Disk)*gib {
				t.Errorf("Plattenende: %q, Größe %d, %v", end, fi.Size(), err)
			}
		} else if fi.Size() != int64(len(data)) {
			t.Errorf("%s: Größe %d", name, fi.Size())
		}
		f.Close()
	}
}

func names(t *testing.T, dir string) []string {
	t.Helper()
	var out []string
	err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			out = append(out, d.Name())
		}
		return err
	})
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		t.Fatal(err)
	}
	return out
}

func stopped(t *testing.T) sysexec.Cmd {
	t.Helper()
	cmd, err := sysexec.VMStatus(testID)
	if err != nil {
		t.Fatal(err)
	}
	return cmd
}

func TestBackupRoundtrip(t *testing.T) {
	t.Parallel()
	s, runner, c := setup(t)
	ctx := t.Context()
	runner.On(stopped(t), status("inactive", ""))
	original := c
	c.Autostart, c.StartOrder, c.StartDelay, c.LAN = true, 1, 25, "enp2s0"
	src, want := guest(t, s, c)
	target, err := s.BackupFolder(ctx, "/DATA/Sicherung", true)
	if err != nil {
		t.Fatal(err)
	}
	b, err := s.Backup(ctx, boss, testID, target)
	if err != nil {
		t.Fatal(err)
	}
	fi, err := os.Stat(filepath.Join(target, b.File))
	if err != nil || fi.Mode() != 0600 || fi.Size() != b.Size || b.Size >= gib {
		t.Fatalf("Archiv %+v: %v, %v", b, fi, err)
	}
	if fi, err := os.Stat(filepath.Join(target, testID)); err != nil || fi.Mode().Perm() != 0700 {
		t.Fatalf("Ordner: %v, %v", fi, err)
	}
	list, err := s.ListBackups(ctx, target)
	if err != nil || len(list) != 1 {
		t.Fatalf("Liste: %+v, %v", list, err)
	}
	if got := list[0]; got.File != b.File || got.VM != testID || got.Name != c.Name || got.Disk != 1 || got.Size != b.Size || time.Since(got.Created) > time.Hour {
		t.Errorf("Eintrag: %+v", got)
	}

	// Der Name ist vergeben, solange es das Original gibt.
	_, err = s.RestoreBackup(ctx, boss, target, b.File, strings.ToUpper(c.Name))
	wantCode(t, err, "vm_exists")
	_, err = s.RestoreBackup(ctx, boss, target, b.File, "../x")
	wantCode(t, err, "vm_name")
	_, err = s.RestoreBackup(ctx, plans.Actor{}, target, b.File, "Neu")
	wantCode(t, err, "forbidden")
	probe := s.probe
	s.probe = func() Overview { h := probe(); h.Free = 2 * gib; return h }
	_, err = s.RestoreBackup(ctx, boss, target, b.File, "Neu")
	wantCode(t, err, "vm_space")
	s.probe = func() Overview { h := probe(); h.MaxCPUs = 1; return h }
	_, err = s.RestoreBackup(ctx, boss, target, b.File, "Neu")
	wantCode(t, err, "vm_size")
	s.probe = func() Overview { h := probe(); h.Free = 4 * gib; return h }

	// Die neue VM startet weder automatisch noch direkt im Heimnetz.
	c = original
	if err := os.RemoveAll(src); err != nil {
		t.Fatal(err)
	}
	v, err := s.RestoreBackup(ctx, boss, target, b.File, c.Name)
	if err != nil {
		t.Fatal(err)
	}
	if v.ID == testID || v.State != "stopped" || v.Config != c {
		t.Errorf("Neue VM: %+v", v)
	}
	loaded, err := s.load(v.ID)
	if err != nil || loaded.Config != c {
		t.Errorf("Einstellungen: %+v, %v", loaded, err)
	}
	checkGuest(t, filepath.Join(s.dir, v.ID), c, want)
	if s.Saving() || len(runner.Destructive()) > 0 {
		t.Errorf("Saving %v, Befehle %v", s.Saving(), runner.Destructive())
	}

	// Beschädigte Archive hinterlassen nichts.
	path := filepath.Join(target, b.File)
	good, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	flipped := bytes.Clone(good)
	flipped[len(flipped)/2] ^= 0xff
	for name, raw := range map[string][]byte{"abgeschnitten": good[:len(good)-200], "verändert": flipped} {
		if err := os.WriteFile(path, raw, 0600); err != nil {
			t.Fatal(err)
		}
		_, err = s.RestoreBackup(ctx, boss, target, b.File, "Defekt")
		if err == nil {
			t.Fatalf("%s wurde wiederhergestellt", name)
		}
		wantCode(t, err, "backup_invalid")
	}
	if dirs, _ := os.ReadDir(s.dir); len(dirs) != 1 {
		t.Errorf("Reste: %v", dirs)
	}
	wantCode(t, s.DeleteBackup(ctx, plans.Actor{}, target, b.File), "forbidden")
	if err := s.DeleteBackup(ctx, boss, target, b.File); err != nil {
		t.Fatal(err)
	}
	wantCode(t, s.DeleteBackup(ctx, boss, target, b.File), "backup_not_found")
}

// Windows braucht UEFI-Variablen und TPM. Die Mindestgröße von 64 GiB prüft
// validate; der Dateiweg wird hier mit einer kleinen Platte getestet.
func TestBackupWindows(t *testing.T) {
	t.Parallel()
	s, runner, c := setup(t)
	ctx := t.Context()
	runner.On(stopped(t), status("inactive", ""))
	c.Template, c.ISO = "windows11", "Win11.iso"
	src, want := guest(t, s, c)
	target := t.TempDir()
	b, err := s.Backup(ctx, boss, testID, target)
	if err != nil {
		t.Fatal(err)
	}
	f, err := os.Open(filepath.Join(target, b.File))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	ar, err := openArchive(f)
	if err != nil {
		t.Fatal(err)
	}
	v := VM{ID: "fedcba9876543210", Config: ar.Config}
	if err := s.restore(ctx, ar, v); err != nil {
		t.Fatal(err)
	}
	checkGuest(t, filepath.Join(s.dir, v.ID), c, want)
	checkGuest(t, src, c, want)

	if err := os.Remove(filepath.Join(src, "tpm.bin")); err != nil {
		t.Fatal(err)
	}
	_, err = s.Backup(ctx, boss, testID, target)
	wantCode(t, err, "vm_incomplete")
	if got := names(t, target); len(got) != 1 {
		t.Errorf("Reste: %v", got)
	}
}

func TestBackupLocksAndAbort(t *testing.T) {
	t.Parallel()
	s, runner, c := setup(t)
	runner.On(stopped(t), status("inactive", ""))
	src, want := guest(t, s, c)
	target := t.TempDir()
	base, cancel := context.WithCancel(t.Context())
	defer cancel()
	called := false
	ctx := hookCtx{base, new(atomic.Int64), 200, func() {
		called = true
		ctx := t.Context()
		wantCode(t, s.Action(ctx, boss, testID, Request{Action: "start"}), "vm_saving")
		_, err := s.Preview(ctx, boss, testID, "delete")
		wantCode(t, err, "vm_saving")
		_, err = s.Backup(ctx, boss, testID, target)
		wantCode(t, err, "vm_busy")
		_, err = s.Create(ctx, boss, c)
		wantCode(t, err, "vm_busy")
		wantCode(t, s.PreparePower(ctx), "vm_saving")
		if got := names(t, target); len(got) != 1 || !strings.HasSuffix(got[0], ".part") {
			t.Errorf("Während der Sicherung: %v", got)
		}
		cancel()
	}}
	if _, err := s.Backup(ctx, boss, testID, target); !errors.Is(err, context.Canceled) {
		t.Fatalf("Abbruch: %v", err)
	}
	if got := names(t, target); !called || len(got) != 0 || s.Saving() {
		t.Errorf("Nach Abbruch: %v, Saving %v", got, s.Saving())
	}
	checkGuest(t, src, c, want)
	if _, err := s.Preview(t.Context(), boss, testID, "delete"); err != nil {
		t.Errorf("Sperre bleibt: %v", err)
	}
}

func TestBackupDetectsChange(t *testing.T) {
	t.Parallel()
	s, runner, c := setup(t)
	// Beim Kontrollblick nach dem Schreiben läuft die VM.
	runner.On(stopped(t), status("inactive", "")).On(stopped(t), status("active", "aa"))
	guest(t, s, c)
	target := t.TempDir()
	_, err := s.Backup(t.Context(), boss, testID, target)
	wantCode(t, err, "vm_changed")
	if got := names(t, target); len(got) != 0 {
		t.Errorf("Reste: %v", got)
	}
}

func TestBackupRefuses(t *testing.T) {
	for state, code := range map[string]string{
		"active": "vm_running", "activating": "vm_running", "deactivating": "vm_running", "seltsam": "vm_unknown",
	} {
		t.Run(state, func(t *testing.T) {
			s, runner, c := setup(t)
			runner.On(stopped(t), status(state, "aa"))
			fixture(t, s, c)
			_, err := s.Backup(t.Context(), boss, testID, t.TempDir())
			wantCode(t, err, code)
			if got := runner.Destructive(); len(got) > 0 || s.Saving() {
				t.Errorf("Eingriff: %v", got)
			}
		})
	}
	s, _, _ := setup(t)
	ctx := t.Context()
	_, err := s.Backup(ctx, plans.Actor{}, testID, t.TempDir())
	wantCode(t, err, "forbidden")
	_, err = s.Backup(ctx, boss, testID, t.TempDir())
	wantCode(t, err, "vm_missing")
	s.powerUntil = time.Now().Add(time.Minute)
	_, err = s.Backup(ctx, boss, testID, t.TempDir())
	wantCode(t, err, "vm_power")
	s.create.Lock()
	_, err = s.RestoreBackup(ctx, boss, t.TempDir(), "", "Neu")
	s.create.Unlock()
	wantCode(t, err, "vm_busy")
}

func TestBackupFolder(t *testing.T) {
	s, _, _ := setup(t)
	ctx := t.Context()
	for _, bad := range []string{"", "DATA", "relativ/x"} {
		_, err := s.BackupFolder(ctx, bad, false)
		wantCode(t, err, "invalid_target")
	}
	for _, bad := range []string{"/DATA/../../etc", "/etc"} {
		var se *svc.Error
		if dir, err := s.BackupFolder(ctx, bad, true); !errors.As(err, &se) {
			t.Errorf("%s: %q, %v", bad, dir, err)
		}
	}
	dir, err := s.BackupFolder(ctx, "/DATA/VMs", true)
	if err != nil {
		t.Fatal(err)
	}
	s.dir = filepath.Join(dir, "gäste")
	_, err = s.BackupFolder(ctx, "/DATA/VMs", true)
	wantCode(t, err, "invalid_target")
}

func TestPruneAndPick(t *testing.T) {
	s, _, _ := setup(t)
	ctx := t.Context()
	target := t.TempDir()
	const other = "fedcba9876543210"
	put := func(id, name string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Join(target, id), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(target, id, name), []byte("x"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	for _, at := range []string{"20260101-040000", "20260102-040000", "20260102-040000-2", "20260103-040000"} {
		put(testID, testID+"-"+at+".vm.tar.gz")
	}
	put(testID, testID+"-20250101-040000.tar.gz") // Schema der App-Sicherungen
	put(testID, "notizen.txt")
	put(other, other+"-20200101-040000.vm.tar.gz")
	latest := testID + "/" + testID + "-20260103-040000.vm.tar.gz"
	before := names(t, target)
	missing := testID + "/" + testID + "-20260104-040000.vm.tar.gz"
	if err := s.PruneBackups(target, missing, 1, nil); err == nil || strings.Join(names(t, target), " ") != strings.Join(before, " ") {
		t.Fatalf("Trotz fehlendem Archiv aufgeräumt: %s", missing)
	}
	// Nach einer Uhrkorrektur nur ein älteres Archiv entfernen, die
	// geprüfte Sicherung und beide neueren Einträge bleiben bestehen.
	checked := testID + "/" + testID + "-20260102-040000.vm.tar.gz"
	if err := s.PruneBackups(target, checked, 1, nil); err != nil || len(names(t, target)) != len(before)-1 {
		t.Fatalf("Aufbewahrung bei Uhrkorrektur: %v, %v", err, names(t, target))
	}
	if _, err := os.Stat(filepath.Join(target, checked)); err != nil {
		t.Fatal(err)
	}
	if err := s.PruneBackups(target, latest, 2, nil); err != nil {
		t.Fatal(err)
	}
	got := strings.Join(names(t, target), " ")
	for name, keep := range map[string]bool{
		testID + "-20260103-040000.vm.tar.gz": true, testID + "-20260102-040000-2.vm.tar.gz": true,
		testID + "-20260102-040000.vm.tar.gz": false, testID + "-20260101-040000.vm.tar.gz": false,
		testID + "-20250101-040000.tar.gz": true, "notizen.txt": true, other + "-20200101-040000.vm.tar.gz": true,
	} {
		if strings.Contains(got, name) != keep {
			t.Errorf("%s: behalten %v, Rest %s", name, !keep, got)
		}
	}
	wantCode(t, s.PruneBackups(target, latest, 0, nil), "invalid_input")
	wantCode(t, s.PruneBackups(target, "../x", 1, nil), "invalid_input")

	list, err := s.ListBackups(ctx, target)
	if err != nil || len(list) != 3 || list[0].Name != "Beschädigte Sicherung" || list[2].VM != other {
		t.Fatalf("Liste: %+v, %v", list, err)
	}
	link := testID + "-20260104-040000.vm.tar.gz"
	if err := os.Symlink("/etc/passwd", filepath.Join(target, testID, link)); err != nil {
		t.Fatal(err)
	}
	for file, code := range map[string]string{
		"": "invalid_backup", "../" + testID: "invalid_backup", testID + "/../" + link: "invalid_backup",
		other + "/" + link: "invalid_backup", testID + "/notizen.txt": "invalid_backup",
		testID + "/" + link: "backup_not_found", testID + "/" + testID + "-20300101-040000.vm.tar.gz": "backup_not_found",
	} {
		wantCode(t, s.DeleteBackup(ctx, boss, target, file), code)
	}
	if list, err := s.ListBackups(ctx, filepath.Join(target, "fehlt")); err != nil || list == nil || len(list) != 0 {
		t.Errorf("Fehlender Ordner: %v, %v", list, err)
	}
	// Alte Reste eines Absturzes verschwinden, frische bleiben.
	old, fresh := "."+testID+"-alt.part", "."+testID+"-neu.part"
	put(testID, old)
	put(testID, fresh)
	past := time.Now().Add(-48 * time.Hour)
	if err := os.Chtimes(filepath.Join(target, testID, old), past, past); err != nil {
		t.Fatal(err)
	}
	root, err := os.OpenRoot(filepath.Join(target, testID))
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	d, err := root.Open(".")
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	removeStale(root, d, testID, time.Now())
	if got := strings.Join(names(t, target), " "); strings.Contains(got, old) || !strings.Contains(got, fresh) {
		t.Errorf("Reste: %s", got)
	}
}
