package storage

import (
	"os"
	"path/filepath"
	"testing"

	"oraos/internal/plans"
)

func TestDriveMapLooks(t *testing.T) {
	s, fs, _ := newService(t)
	ctx := t.Context()
	id := fs.Disk("/dev/sdb").ByID()
	look := DriveLook{Name: "  Filme links ", Color: "teal", Icon: "media"}
	if _, err := s.SetDriveLook(ctx, plans.Actor{}, id, look); status(err) != 403 {
		t.Fatalf("ohne Rechte: %v", err)
	}
	for _, bad := range []DriveLook{{Name: "a\nb"}, {Name: "12345678901234567890123456789012345678901"}, {Color: "#fff"}, {Icon: "javascript"}} {
		if _, err := s.SetDriveLook(ctx, admin, id, bad); status(err) != 400 {
			t.Errorf("%+v angenommen: %v", bad, err)
		}
	}
	if _, err := s.SetDriveLook(ctx, admin, "/dev/disk/by-id/ata-gibtsnicht", look); status(err) != 404 {
		t.Fatalf("unbekannte Platte: %v", err)
	}
	if got, err := s.SetDriveLook(ctx, admin, id, look); err != nil || got.Name != "Filme links" {
		t.Fatalf("%+v, %v", got, err)
	}
	find := func() *DriveStatus {
		t.Helper()
		all, err := s.DriveMap(ctx)
		if err != nil {
			t.Fatal(err)
		}
		for i := range all {
			if all[i].ByID == id {
				return &all[i]
			}
		}
		t.Fatal("Platte fehlt")
		return nil
	}
	v := find()
	if v.Look == nil || v.Look.Color != "teal" || v.TemperatureC == nil || *v.TemperatureC != 34 || v.Health != "ok" || v.USB != nil {
		t.Fatalf("%+v", v)
	}
	if _, err := s.SetDriveLook(ctx, admin, id, DriveLook{}); err != nil {
		t.Fatal(err)
	}
	if v = find(); v.Look != nil {
		t.Fatalf("nicht entfernt: %+v", v.Look)
	}
	// Eine beschädigte Einstellung darf die Übersicht nicht verhindern.
	if err := s.Store.SetSetting(ctx, keyLooks, "kaputt"); err != nil {
		t.Fatal(err)
	}
	find()
}

func TestUSBLink(t *testing.T) {
	root := t.TempDir()
	add := func(kernel, port, speed, version string) {
		t.Helper()
		usb := filepath.Join(root, "devices", "pci0000:00", "usb1", port)
		blk := filepath.Join(usb, port+":1.0", "host1", "block", kernel)
		for _, dir := range []string{blk, filepath.Join(root, "block")} {
			if err := os.MkdirAll(dir, 0o755); err != nil {
				t.Fatal(err)
			}
		}
		for name, v := range map[string]string{"busnum": "1", "speed": speed, "version": version} {
			if v == "" {
				continue
			}
			if err := os.WriteFile(filepath.Join(usb, name), []byte(" "+v+"\n"), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		if err := os.Symlink(blk, filepath.Join(root, "block", kernel)); err != nil {
			t.Fatal(err)
		}
	}
	add("sdx", "1-1", "480", "2.10")
	add("sdy", "1-2.4", "480", "2.00")
	add("sdz", "1-3", "5000", "3.20")
	add("sdw", "1-4", "", "2.00")
	for kernel, want := range map[string]USBLink{
		"sdx": {Mbps: 480, Slow: true, USB3: true},
		"sdy": {Mbps: 480, Slow: true, Hub: true},
		"sdz": {Mbps: 5000, USB3: true},
	} {
		if got := usbLink(root, kernel); got == nil || *got != want {
			t.Errorf("%s: %+v, erwartet %+v", kernel, got, want)
		}
	}
	for _, kernel := range []string{"sdw", "sdq", "../sdx", ""} {
		if got := usbLink(root, kernel); got != nil {
			t.Errorf("%q: %+v", kernel, got)
		}
	}
	// Ein Verweis aus dem Gerätebaum hinaus zählt nicht.
	if err := os.Symlink(t.TempDir(), filepath.Join(root, "block", "sdv")); err != nil {
		t.Fatal(err)
	}
	if usbLink(root, "sdv") != nil {
		t.Error("Verweis nach außen gelesen")
	}
}
