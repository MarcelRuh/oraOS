//go:build integration

package vms

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"oraos/internal/sysexec"
)

const qemu = "/usr/bin/qemu-system-x86_64"

// running startet echtes QEMU (ohne KVM) mit der Platte einer Test-VM. Über
// den zweiten Monitor schreibt der Test wie ein Gast.
func running(t *testing.T, c Config) (*Service, string, map[string][]byte, *monitor) {
	t.Helper()
	if _, err := os.Stat(qemu); err != nil || testing.Short() {
		t.Skip("QEMU fehlt")
	}
	s, runner, _ := setup(t)
	s.probe = func() Overview { return Overview{Available: true, MaxCPUs: 4, MaxMemory: 4096, Free: 8 * gib} }
	dir, want := guest(t, s, c)
	fill(t, filepath.Join(dir, "disk.raw"))
	runner.On(stopped(t), status("active", "aa"))
	run, err := os.MkdirTemp("/tmp", "ovm") // Unix-Pfade sind auf 108 Zeichen begrenzt
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(run) })
	s.monitor = func(string) string { return filepath.Join(run, "qmp") }
	sysexec.StartTestGuest(t, dir, run, c.Template == "windows11")
	if c.Template == "windows11" {
		delete(want, "uefi.fd") // die Firmware schreibt selbst hinein
	}
	var m *monitor
	for range 100 {
		if m, err = dialMonitor(t.Context(), run+"/test"); err == nil {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	if err != nil {
		t.Fatal(err)
	}
	_ = m.c.SetDeadline(time.Now().Add(5 * time.Minute))
	t.Cleanup(m.Close)
	return s, dir, want, m
}

// fill belegt 400 MiB, damit die Kopie eine Weile dauert.
func fill(t *testing.T, path string) {
	t.Helper()
	f, err := os.OpenFile(path, os.O_RDWR, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	block := bytes.Repeat([]byte("Daten des Gastes"), 1<<16)
	for i := range int64(400) {
		if _, err := f.WriteAt(block, (100+i)<<20); err != nil {
			t.Fatal(err)
		}
	}
}

// write schreibt 64 KiB voller n über das Laufwerk des Gastes.
func write(t *testing.T, m *monitor, n byte, offset int64) {
	t.Helper()
	var out string
	err := m.do("human-monitor-command", args{"command-line": fmt.Sprintf("qemu-io virtio0 \"write -P %d %d 64k\"", n, offset)}, &out)
	if err != nil || !strings.HasPrefix(out, "wrote 65536/65536") && out != "" {
		t.Errorf("Schreiben als Gast: %q %v", out, err)
	}
}

func clean(t *testing.T, s *Service, m *monitor) {
	t.Helper()
	jobs, err := m.jobs()
	if err != nil || len(jobs) > 0 {
		t.Errorf("Aufträge übrig: %v %v", jobs, err)
	}
	var raw json.RawMessage
	if err := m.do("query-named-block-nodes", nil, &raw); err != nil || strings.Contains(string(raw), liveMark) {
		t.Errorf("Knoten übrig: %v", err)
	}
	if err := m.do("query-fdsets", nil, &raw); err != nil || strings.Contains(string(raw), liveMark) {
		t.Errorf("Deskriptoren übrig: %s %v", raw, err)
	}
	if left, _ := filepath.Glob(filepath.Join(s.dir, ".create-*")); len(left) > 0 || s.Saving() || s.Busy() {
		t.Errorf("Reste: %v, gesperrt %v/%v", left, s.Saving(), s.Busy())
	}
}

// Der gesicherte Stand gehört zu genau einem Augenblick, auch wenn die VM
// während der ganzen Kopie schreibt.
func TestLiveBackup(t *testing.T) {
	c := Config{Name: "Läuft", CPUs: 1, Memory: 256, Disk: 1, ISO: "/DATA/Linux.ISO"}
	s, dir, want, m := running(t, c)
	const first, second = 1 << 20, 900 << 20
	write(t, m, 1, first)
	write(t, m, 1, second)
	stop := make(chan struct{})
	var wg sync.WaitGroup
	wg.Add(1)
	last := byte(1)
	go func() {
		defer wg.Done()
		for n := byte(2); ; n = n%250 + 1 {
			select {
			case <-stop:
				return
			default:
			}
			write(t, m, n, first)
			write(t, m, n, second)
			last = n
		}
	}()
	dest := t.TempDir()
	b, err := s.Backup(t.Context(), boss, testID, dest)
	close(stop)
	wg.Wait()
	if err != nil {
		t.Fatal(err)
	}
	clean(t, s, m)
	v, err := s.RestoreBackup(t.Context(), boss, dest, b.File, "Neu")
	if err != nil {
		t.Fatal(err)
	}
	restored := filepath.Join(s.dir, v.ID)
	checkGuest(t, restored, c, want)
	at := func(path string, offset int64) byte {
		f, err := os.Open(path)
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		b := make([]byte, 64<<10)
		if _, err := f.ReadAt(b, offset); err != nil {
			t.Fatal(err)
		}
		for _, x := range b {
			if x != b[0] {
				t.Fatalf("Zerrissener Block bei %d: %d und %d", offset, b[0], x)
			}
		}
		return b[0]
	}
	a, z := at(restored+"/disk.raw", first), at(restored+"/disk.raw", second)
	if z != a && a != z%250+1 {
		t.Errorf("Zwei verschiedene Zeitpunkte: %d und %d", a, z)
	}
	if now := at(dir+"/disk.raw", first); now != last {
		t.Errorf("Die laufende VM hat Schreibzugriffe verloren: %d statt %d", now, last)
	}
	t.Logf("gesichert: Stand %d/%d, VM am Ende bei %d", a, z, last)
	// Direkt danach geht es noch einmal.
	if _, err := s.Backup(t.Context(), boss, testID, dest); err != nil {
		t.Fatal(err)
	}
	clean(t, s, m)
}

func TestLiveBackupWindows(t *testing.T) {
	c := Config{Template: "windows11", Name: "Win", CPUs: 2, Memory: 4096, Disk: 1}
	s, dir, want, m := running(t, c)
	tpm := filepath.Join(dir, "tpm.bin")
	if err := os.WriteFile(tpm, []byte("Schlüssel"), 0600); err != nil {
		t.Fatal(err)
	}
	want["tpm.bin"] = []byte("Schlüssel")
	dest := t.TempDir()
	b, err := s.Backup(t.Context(), boss, testID, dest)
	if err != nil {
		t.Fatal(err)
	}
	clean(t, s, m)
	f, err := os.Open(filepath.Join(dest, b.File))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	ar, err := openStored(s.Crypt, f)
	if err != nil {
		t.Fatal(err)
	}
	restored := t.TempDir()
	if err := ar.extract(t.Context(), func(f archiveFile, r io.Reader) error {
		return unpack(filepath.Join(restored, f.Name), f.Size, r)
	}); err != nil {
		t.Fatal(err)
	}
	checkGuest(t, restored, c, want)
	if fi, err := os.Stat(filepath.Join(restored, "uefi.fd")); err != nil || fi.Size() < 500<<10 {
		t.Errorf("UEFI-Speicher: %v %v", fi, err)
	}

	// Ein sich ständig ändernder TPM-Speicher passt zu keinem Plattenstand.
	stop, done := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(done)
		for n := uint64(0); ; n++ {
			select {
			case <-stop:
				return
			default:
				_ = os.WriteFile(tpm, binary.BigEndian.AppendUint64(nil, n), 0600)
			}
		}
	}()
	_, err = s.Backup(t.Context(), boss, testID, dest)
	close(stop)
	<-done
	wantCode(t, err, "vm_live_tpm")
	clean(t, s, m)
}

func TestLiveBackupFailures(t *testing.T) {
	c := Config{Name: "Läuft", CPUs: 1, Memory: 256, Disk: 1}
	s, _, _, m := running(t, c)
	dest := t.TempDir()

	full := s.probe
	s.probe = func() Overview { h := full(); h.Free = 2 * gib; return h }
	_, err := s.Backup(t.Context(), boss, testID, dest)
	wantCode(t, err, "vm_live_space")
	s.probe = full

	// Abbruch mitten in der Kopie: Der Status wird dabei regelmäßig gelesen.
	ctx, cancel := context.WithTimeout(t.Context(), 300*time.Millisecond)
	defer cancel()
	if _, err := s.Backup(ctx, boss, testID, dest); err == nil {
		t.Error("Abbruch blieb folgenlos")
	}
	clean(t, s, m)

	// Reste eines abgestürzten orad räumt der nächste Start ab.
	f, err := os.Create(filepath.Join(t.TempDir(), "alt"))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err := f.Truncate(gib); err != nil {
		t.Fatal(err)
	}
	source := filepath.Join(filepath.Dir(s.monitor("")), "disk.raw")
	if err := startLive(t.Context(), s.monitor(""), []liveFile{{source, f}}); err != nil {
		t.Fatal(err)
	}
	if err := startLive(t.Context(), s.monitor(""), []liveFile{{source, f}}); err == nil {
		t.Error("Zwei Kopien gleichzeitig")
	}
	s.releaseAllLive(t.Context())
	clean(t, s, m)

	// Die VM endet während der Sicherung.
	s2, _, _, m2 := running(t, c)
	_ = m2.do("quit", nil, nil)
	time.Sleep(200 * time.Millisecond)
	if _, err := s2.Backup(t.Context(), boss, testID, dest); err == nil {
		t.Error("Beendete VM gesichert")
	}
	if got := names(t, dest); len(got) > 0 {
		t.Errorf("Unvollständige Sicherungen: %v", got)
	}
}

// Ein nachgestellter Monitor zeigt, was echtes QEMU selten liefert.
