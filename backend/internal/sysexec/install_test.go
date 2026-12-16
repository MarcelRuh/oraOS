package sysexec

import (
	"slices"
	"strings"
	"testing"

	"oraos/internal/rules"
)

const testDisk = ByID("/dev/disk/by-id/virtio-ORATEST1")

func TestParsePart(t *testing.T) {
	good := []string{
		"/dev/disk/by-id/virtio-ORATEST1-part1",
		"/dev/disk/by-id/ata-Samsung_SSD_870_S5Y1NX0R-part3",
		"/dev/disk/by-id/nvme-eui.0025385b71b1a2c3-part12",
	}
	for _, s := range good {
		p, err := ParsePart(s)
		if err != nil {
			t.Errorf("%s: %v", s, err)
			continue
		}
		if !strings.HasPrefix(s, string(p.Disk())+"-part") || p.Number() < 1 {
			t.Errorf("%s: Platte %s, Nummer %d", s, p.Disk(), p.Number())
		}
	}
	bad := []string{
		"", "/dev/sda1", "/dev/disk/by-id/virtio-ORATEST1",
		"/dev/disk/by-id/virtio-ORATEST1-part0", "/dev/disk/by-id/virtio-ORATEST1-part100",
		"/dev/disk/by-id/../sda-part1", "/dev/disk/by-id/x y-part1",
		"/dev/disk/by-id/-part1", "/dev/disk/by-id/a-part1-part2",
		"/dev/disk/by-id/" + strings.Repeat("a", 250) + "-part1",
	}
	for _, s := range bad {
		if _, err := ParsePart(s); err == nil {
			t.Errorf("%q: angenommen", s)
		}
	}
	p, err := PartOf(testDisk, 3)
	if err != nil || p.Disk() != testDisk || p.Number() != 3 {
		t.Fatalf("PartOf: %v %v", p, err)
	}
	for _, n := range []int{0, -1, 100} {
		if _, err := PartOf(testDisk, n); err == nil {
			t.Errorf("PartOf(%d) angenommen", n)
		}
	}
}

func TestPartitionsOnlyForInstallerPrograms(t *testing.T) {
	part := string(testDisk) + "-part3"
	for p := range partitionPrograms {
		if _, err := newCmd(p, defaultTimout, part); err != nil {
			t.Errorf("%s mit Partition abgelehnt: %v", p, err)
		}
	}
	for _, p := range []Program{Wipefs, Zpool, Smartctl, Sgdisk, Lsblk} {
		if _, err := newCmd(p, defaultTimout, part); err == nil {
			t.Errorf("%s mit Partition angenommen", p)
		}
	}
}

func TestDevicesMapsPartitionsToDisk(t *testing.T) {
	p3 := mustPart(t, testDisk, 3)
	c := must(Mke2fsRoot(p3, "0b7c3a52-2f43-4c3e-9d1b-3c1f2a6b7d8e"))(t)
	if got := c.Devices(); !slices.Equal(got, []ByID{testDisk}) {
		t.Fatalf("Devices = %v", got)
	}
	c = must(GrubInstallBIOS(testDisk))(t)
	if got := c.Devices(); !slices.Equal(got, []ByID{testDisk}) {
		t.Fatalf("Devices = %v", got)
	}
}

func TestChrootValidation(t *testing.T) {
	good := [][]string{
		{TargetRoot, "/usr/sbin/update-grub"},
		{TargetRoot, chrootEnv, aptNonInterac, aptGet, "-y", "autoremove"},
	}
	for _, a := range good {
		if _, err := newCmd(Chroot, defaultTimout, a...); err != nil {
			t.Errorf("%v: %v", a, err)
		}
	}
	bad := [][]string{
		{},
		{TargetRoot},
		{"/", "/usr/sbin/update-grub"},
		{TargetRoot + "/", "/usr/sbin/update-grub"},
		{"--userspec=0:0", TargetRoot, "/usr/sbin/update-grub"},
		{TargetRoot, "/usr/bin/oraos-test-login"},
		{TargetRoot, "/usr/bin/python3", "-c", "1"},
		{TargetRoot, chrootEnv, "/usr/sbin/update-grub"},
		{TargetRoot, chrootEnv, aptNonInterac, "/usr/bin/perl"},
		{TargetRoot, "usr/sbin/update-grub"},
	}
	for _, a := range bad {
		if _, err := newCmd(Chroot, defaultTimout, a...); err == nil {
			t.Errorf("%v: angenommen", a)
		}
	}
}

func TestChrootProgramsHaveNoShell(t *testing.T) {
	for _, p := range ChrootPrograms() {
		if rules.IsShell(p) {
			t.Errorf("%s ist eine Shell", p)
		}
		if !strings.HasPrefix(p, "/usr/") {
			t.Errorf("%s ist kein absoluter Pfad unter /usr", p)
		}
	}
	if rules.IsShell(chrootEnv) {
		t.Errorf("%s ist eine Shell", chrootEnv)
	}
}

func TestInstallerBuilderInputs(t *testing.T) {
	p2 := mustPart(t, testDisk, 2)
	if _, err := MkfsFatESP(p2, "0a1b2c3d"); err == nil {
		t.Error("Volume-ID klein angenommen")
	}
	if _, err := MkfsFatESP(p2, "0A1B2C3"); err == nil {
		t.Error("Volume-ID kurz angenommen")
	}
	if _, err := Mke2fsRoot(p2, "nicht-uuid"); err == nil {
		t.Error("UUID angenommen")
	}
	if _, err := MountTargetRoot(Part("/dev/sda3")); err == nil {
		t.Error("Kernel-Name angenommen")
	}
	if _, err := MountTargetBind("/run"); err == nil {
		t.Error("/run gebunden")
	}
	if _, err := AptPurge(); err == nil {
		t.Error("leere Paketliste angenommen")
	}
	for _, p := range []string{"-y", "a;b", "Live-Boot", "x"} {
		if _, err := AptPurge(p); err == nil {
			t.Errorf("Paket %q angenommen", p)
		}
	}
	for _, k := range []string{"", "../6.12", "6", "6.12 x", "-k"} {
		if _, err := UpdateInitramfs(k, false); err == nil {
			t.Errorf("Kernel %q angenommen", k)
		}
	}
	for _, n := range []string{"root", KioskUser, "Anna", ""} {
		if _, err := ChrootUseradd(n, "/usr/bin/oraos-test-login"); err == nil {
			t.Errorf("Konto %q angenommen", n)
		}
	}
	for _, s := range []string{"relativ", "/usr/../x", "/a b", "/usr//x", "-x"} {
		if _, err := ChrootUseradd("anna", s); err == nil {
			t.Errorf("Anmelde-Programm %q angenommen", s)
		}
	}
	if c, err := ChrootUseradd("anna", ""); err != nil || slices.Contains(c.Args(), "-s") {
		t.Errorf("ohne Anmelde-Programm: %v %v", c.Args(), err)
	}
	if c, err := ChrootUseradd("anna", "/usr/bin/oraos-test-login"); err != nil ||
		!slices.Contains(c.Args(), "/usr/bin/oraos-test-login") || c.Args()[len(c.Args())-1] != "anna" {
		t.Errorf("mit Anmelde-Programm: %v %v", c.Args(), err)
	}
	if _, err := ChrootChpasswd("anna", ""); err == nil {
		t.Error("leeres Passwort angenommen")
	}
	if _, err := ChrootChpasswd("anna", "a\nb"); err == nil {
		t.Error("Zeilenumbruch im Passwort angenommen")
	}
	c := must(ChrootChpasswd("anna", "geheim-geheim"))(t)
	if strings.Contains(c.String(), "geheim") || slices.Contains(c.Args(), "geheim-geheim") {
		t.Error("Passwort sichtbar")
	}
}

func mustPart(t *testing.T, d ByID, n int) Part {
	t.Helper()
	p, err := PartOf(d, n)
	if err != nil {
		t.Fatal(err)
	}
	return p
}
