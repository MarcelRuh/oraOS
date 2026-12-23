package vms

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"testing"

	"oraos/internal/plans"
)

func cloneSetup(t *testing.T, change func(*Config)) (*Service, Config, string) {
	t.Helper()
	s, run, c := setup(t)
	c.ISO = "Linux.ISO"
	change(&c)
	dir := fixture(t, s, c)
	run.On(stopped(t), status("inactive", ""))
	probe := s.probe
	s.probe = func() Overview { o := probe(); o.Free = 8 * gib; return o }
	disk, err := os.Create(filepath.Join(dir, "disk.raw"))
	if err != nil {
		t.Fatal(err)
	}
	defer disk.Close()
	if err := disk.Truncate(int64(c.Disk) * gib); err != nil {
		t.Fatal(err)
	}
	if _, err := disk.WriteAt([]byte("Gastdaten"), 5<<20); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "boot.iso"), []byte("abbild"), 0600); err != nil {
		t.Fatal(err)
	}
	return s, c, dir
}

func TestClone(t *testing.T) {
	s, c, dir := cloneSetup(t, func(c *Config) {
		c.Autostart, c.StartOrder, c.StartDelay, c.LAN, c.Devices = true, 3, 20, "enp1s0", stickID
	})
	v, err := s.Clone(context.Background(), admin(), testID, "Kopie")
	if err != nil {
		t.Fatal(err)
	}
	if v.ID == testID || v.MAC == macAddress(testID) || v.MAC != macAddress(v.ID) {
		t.Errorf("Kennung nicht neu: %+v", v)
	}
	want := Config{Name: "Kopie", CPUs: c.CPUs, Memory: c.Memory, Disk: c.Disk, ISO: c.ISO}
	stored, err := s.load(v.ID)
	if err != nil || stored.Config != want {
		t.Errorf("Einstellungen: %+v %v", stored.Config, err)
	}
	f, err := os.Open(filepath.Join(s.dir, v.ID, "disk.raw"))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	b := make([]byte, 9)
	if _, err := f.ReadAt(b, 5<<20); err != nil || string(b) != "Gastdaten" {
		t.Errorf("Platte: %q %v", b, err)
	}
	if fi, _ := f.Stat(); fi.Size() != int64(c.Disk)*gib || fi.Mode().Perm() != 0600 {
		t.Errorf("Platte: %v", fi)
	}
	if iso, _ := os.ReadFile(filepath.Join(s.dir, v.ID, "boot.iso")); !bytes.Equal(iso, []byte("abbild")) {
		t.Errorf("ISO: %q", iso)
	}
	if original, err := s.load(testID); err != nil || original.Config != c {
		t.Errorf("Original verändert: %+v %v", original, err)
	}
	if _, err := os.Stat(filepath.Join(dir, "disk.raw")); err != nil {
		t.Error(err)
	}
}

func TestCloneRejects(t *testing.T) {
	ctx := context.Background()
	for name, tc := range map[string]struct {
		as     plans.Actor
		target string
		change func(*Service, string)
		code   string
	}{
		"Name vergeben": {admin(), "gäste 1", func(*Service, string) {}, "vm_exists"},
		"Name ungültig": {admin(), "../weg", func(*Service, string) {}, "vm_name"},
		"Platte fehlt":  {admin(), "Kopie", func(_ *Service, dir string) { _ = os.Remove(filepath.Join(dir, "disk.raw")) }, "vm_disk"},
		"kein Platz": {admin(), "Kopie", func(s *Service, _ string) {
			p := s.probe
			s.probe = func() Overview { o := p(); o.Free = 3*gib - 1; return o }
		}, "vm_space"},
		"ISO ist ein Link": {admin(), "Kopie", func(_ *Service, dir string) {
			_ = os.Remove(filepath.Join(dir, "boot.iso"))
			_ = os.Symlink("/etc/shadow", filepath.Join(dir, "boot.iso"))
		}, "vm_disk"},
	} {
		t.Run(name, func(t *testing.T) {
			s, _, dir := cloneSetup(t, func(*Config) {})
			tc.change(s, dir)
			_, err := s.Clone(ctx, tc.as, testID, tc.target)
			wantCode(t, err, tc.code)
			entries, _ := os.ReadDir(s.dir)
			if len(entries) != 1 {
				t.Errorf("Reste: %v", entries)
			}
		})
	}
	s, _, _ := cloneSetup(t, func(*Config) {})
	if _, err := s.Clone(ctx, plans.Actor{UserName: "gast"}, testID, "Kopie"); err == nil {
		t.Error("ohne Adminrechte kopiert")
	}
	ctx, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := s.Clone(ctx, admin(), testID, "Kopie"); err == nil {
		t.Error("trotz Abbruch kopiert")
	}
	if entries, _ := os.ReadDir(s.dir); len(entries) != 1 {
		t.Errorf("Reste: %v", entries)
	}
}

func TestCloneRunning(t *testing.T) {
	s, run, c := setup(t)
	fixture(t, s, c)
	run.On(stopped(t), status("active", "a"))
	if _, err := s.Clone(context.Background(), admin(), testID, "Kopie"); err == nil {
		t.Fatal("laufende VM kopiert")
	}
}
