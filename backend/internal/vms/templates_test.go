package vms

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestTemplates(t *testing.T) {
	s, _, c := setup(t)
	for _, tt := range []struct {
		name             string
		cores, ram, disk int
		allowed          bool
	}{
		{"", 1, 256, 1, true}, {"custom", 1, 256, 1, true},
		{"windows11", 2, 4096, 64, true}, {"windows11", 1, 4096, 64, false},
		{"windows11", 2, 4095, 64, false}, {"windows11", 2, 4096, 63, false},
		{"windows11", 5, 4096, 64, false}, {"windows11", 2, 8192, 64, false},
		{"debian13", 1, 512, 4, true}, {"debian13", 1, 511, 4, false},
		{"debian13", 1, 512, 3, false}, {"other", 2, 4096, 64, false},
	} {
		c.Template, c.CPUs, c.Memory, c.Disk = tt.name, tt.cores, tt.ram, tt.disk
		if err := c.validate(s.probe()); (err == nil) != tt.allowed {
			t.Errorf("%+v: %v", tt, err)
		}
	}
}

func TestTemplateHardware(t *testing.T) {
	s, _, c := setup(t)
	c.Template, c.Disk, c.Memory = "windows11", 64, 4096
	dir := fixture(t, s, c)
	source := filepath.Join(t.TempDir(), "vars")
	if err := os.WriteFile(source, []byte("Vorlage"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := initWindows(dir, source); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "tpm.bin"), []byte("privat"), 0600); err != nil {
		t.Fatal(err)
	}
	v, err := s.load(testID)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.eject(v); err != nil {
		t.Fatal(err)
	}
	v, err = s.load(testID)
	if err != nil || v.Template != "windows11" || v.ISO != "" {
		t.Fatalf("Profil nach Auswerfen: %+v %v", v, err)
	}
	for name, want := range map[string]string{"uefi.fd": "Vorlage", "tpm.bin": "privat"} {
		b, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil || string(b) != want {
			t.Errorf("%s verändert: %v", name, err)
		}
	}
	for _, kvm := range []bool{false, true} {
		env := v.hardware(kvm, "")
		for _, part := range []string{"q35,smm=on", "secure,value=on", firmware, socket(v.ID, "uefi.fd"), socket(v.ID, "tpm.sock"), "tpm-tis", "DRIVE=ide,index=0", "NIC=e1000e"} {
			if !strings.Contains(env, part) {
				t.Errorf("%q fehlt in %s", part, env)
			}
		}
		if strings.Contains(env, "cdrom") {
			t.Error("ausgeworfene ISO noch eingebunden")
		}
	}
	v.Template = "debian13"
	env := v.hardware(false, "")
	if strings.Contains(env, "tpm") || strings.Contains(env, "pflash") || !strings.Contains(env, "DRIVE=virtio") || !strings.Contains(env, "NIC=virtio-net-pci") {
		t.Fatalf("Debian-Hardware: %s", env)
	}
}

func TestInstallationImage(t *testing.T) {
	image := make([]byte, 20*2048)
	for _, tt := range []struct {
		first, next string
		win, bios   bool
	}{
		{"CD001", "-----", true, true}, {"BEA01", "NSR02", true, false},
		{"BEA01", "NSR03", true, false}, {"BEA01", "TEA01", false, false},
		{"-----", "NSR03", false, false},
	} {
		copy(image[16*2048+1:], tt.first)
		copy(image[17*2048+1:], tt.next)
		if installationImage(bytes.NewReader(image), true) != tt.win || installationImage(bytes.NewReader(image), false) != tt.bios {
			t.Errorf("Erkennungsfolge %+v", tt)
		}
	}
}
