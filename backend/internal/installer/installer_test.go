package installer

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const testPassword = "richtig-geheim-123"

// newDev erzeugt einen Installer mit schneller Simulation.
func newDev(t *testing.T) (*Installer, *DevSystem) {
	t.Helper()
	ds, err := NewDevSystem(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	ds.Delay = time.Millisecond
	ds.CopyTime = 20 * time.Millisecond
	env := ds.Env()
	env.PowerDelay = 0
	env.Version = "test"
	in := New(env)
	t.Cleanup(in.Close)
	return in, ds
}

// diskBySerial liefert den by-id-Pfad der Platte mit dieser Seriennummer.
func diskBySerial(t *testing.T, in *Installer, serial string) string {
	t.Helper()
	list, err := in.Disks(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	for _, d := range list.Disks {
		if d.Serial == serial {
			return string(d.ByID)
		}
	}
	t.Fatalf("Platte %s nicht gefunden", serial)
	return ""
}

func validSettings(t *testing.T, in *Installer) Settings {
	t.Helper()
	return Settings{
		Disk: diskBySerial(t, in, "WD-BBB222"), Confirm: "wd-bbb222",
		Hostname: "nas", Timezone: "Europe/Berlin", Keyboard: "de",
		User: "marcel", Password: testPassword,
	}
}

// waitPhase wartet, bis die Installation nicht mehr läuft.
func waitPhase(t *testing.T, in *Installer) Status {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		if st := in.Status(); st.Phase != PhaseRunning {
			return st
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("Installation nicht fertig geworden: %+v", in.Status())
	return Status{}
}

func readFile(t *testing.T, p string) string {
	t.Helper()
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestDisksEligibility(t *testing.T) {
	in, _ := newDev(t)
	list, err := in.Disks(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if list.FailClosed || list.Container != "" || list.MinBytes != MinDiskBytes {
		t.Fatalf("Liste: %+v", list)
	}
	seen := map[string]DiskView{}
	for _, d := range list.Disks {
		seen[d.Serial] = d
	}
	if d, ok := seen["S1SYS0001"]; !ok || d.Eligible || d.Why == "" {
		t.Errorf("Systemplatte darf nicht wählbar sein: %+v", d)
	}
	if d, ok := seen["WD-BBB222"]; !ok || !d.Eligible || d.Confirm != "WD-BBB222" {
		t.Errorf("freie Platte muss wählbar sein: %+v", d)
	}
}

func TestInstallComplete(t *testing.T) {
	in, ds := newDev(t)
	ctx := context.Background()
	s := validSettings(t, in)
	if err := in.Start(ctx, s); err != nil {
		t.Fatal(err)
	}
	st := waitPhase(t, in)
	if st.Phase != PhaseDone {
		t.Fatalf("Phase %s: %s\nBefehle:\n%s", st.Phase, st.Error, strings.Join(ds.Calls(), "\n"))
	}
	if st.Percent != 100 || st.FinishedAt == nil || st.Hostname != "nas" || st.User != "marcel" {
		t.Errorf("Status: %+v", st)
	}
	if ds.Mounted() {
		t.Error("Zielsystem ist noch eingehängt")
	}
	if len(st.Warnings) != 0 {
		t.Errorf("Warnungen: %q", st.Warnings)
	}

	root := ds.Root()
	p := func(rel string) string { return filepath.Join(root, filepath.FromSlash(rel)) }
	passwd := readFile(t, p("etc/passwd"))
	if strings.Contains(passwd, "oraos-kiosk:") || !strings.Contains(passwd, "\nmarcel:") {
		t.Errorf("passwd:\n%s", passwd)
	}
	if !strings.Contains(passwd, "marcel:x:1000:1000:oraOS Konsole:/home/marcel:"+DevLoginShell+"\n") {
		t.Errorf("Konto ohne Login-Shell von root:\n%s", passwd)
	}
	for _, f := range []string{
		"boot/vmlinuz-" + DevKernel, "boot/initrd.img-" + DevKernel, "boot/grub/grub.cfg",
		"boot/efi/EFI/BOOT/BOOTX64.EFI", "boot/grub/i386-pc/core.img",
		"etc/fstab", "etc/default/grub", "etc/network/interfaces",
	} {
		if !exists(p(f)) {
			t.Errorf("%s fehlt", f)
		}
	}
	for _, f := range []string{
		"etc/systemd/system/multi-user.target.wants/oraos-installer.service",
		"etc/systemd/system/graphical.target.wants/oraos-kiosk.service",
		"etc/firefox/policies/policies.json",
		"etc/console-setup/cached_UTF-8_del.kmap.gz",
	} {
		if exists(p(f)) {
			t.Errorf("%s hätte entfernt werden müssen", f)
		}
	}
	if got := readFile(t, p("etc/hostname")); got != "nas\n" {
		t.Errorf("hostname = %q", got)
	}
	if got := readFile(t, p("etc/ssh/ssh_host_ed25519_key")); got != "neuer schlüssel\n" {
		t.Errorf("SSH-Schlüssel nicht erneuert: %q", got)
	}
	if got := readFile(t, p("etc/default/keyboard")); !strings.Contains(got, `XKBLAYOUT="de"`) {
		t.Errorf("Tastatur:\n%s", got)
	}
	if got := readFile(t, p("etc/network/interfaces")); !strings.Contains(got, "enp1s0") {
		t.Errorf("Netzwerk:\n%s", got)
	}
	if target, err := os.Readlink(p("etc/localtime")); err != nil || target != "/usr/share/zoneinfo/Europe/Berlin" {
		t.Errorf("localtime = %q, %v", target, err)
	}

	calls := ds.Calls()
	var purge, grubBIOS bool
	for _, c := range calls {
		if strings.Contains(c, " purge ") && strings.Contains(c, "live-boot") && strings.Contains(c, "cage") && strings.Contains(c, "firefox-esr") {
			purge = true
		}
		if strings.Contains(c, "grub-install") && strings.Contains(c, s.Disk) {
			grubBIOS = true
		}
		if strings.Contains(c, testPassword) {
			t.Errorf("Passwort steht in der Befehlszeile: %s", c)
		}
	}
	if !purge || !grubBIOS {
		t.Errorf("purge=%v grubBIOS=%v\n%s", purge, grubBIOS, strings.Join(calls, "\n"))
	}

	// Nichts darf die Systemplatte berührt haben.
	sys := diskBySerial(t, in, "S1SYS0001")
	for _, c := range calls {
		if strings.Contains(c, sys) {
			t.Errorf("Befehl auf der Systemplatte: %s", c)
		}
	}

	logs, last := in.Log(0)
	if len(logs) == 0 || last != logs[len(logs)-1].Seq {
		t.Fatalf("Protokoll leer oder Seq falsch: %d", last)
	}
	for _, e := range logs {
		if strings.Contains(e.Text, testPassword) {
			t.Errorf("Passwort im Protokoll: %s", e.Text)
		}
	}
	if more, _ := in.Log(last); len(more) != 0 {
		t.Errorf("Log(last) liefert %d Einträge", len(more))
	}

	if err := in.Start(ctx, s); !errors.Is(err, ErrDone) {
		t.Errorf("zweiter Start: %v", err)
	}
}

func TestInstallFailureUnmounts(t *testing.T) {
	in, ds := newDev(t)
	ds.FailOn = "chroot /run/oraos-installer/target /usr/sbin/update-grub"
	if err := in.Start(context.Background(), validSettings(t, in)); err != nil {
		t.Fatal(err)
	}
	st := waitPhase(t, in)
	if st.Phase != PhaseFailed {
		t.Fatalf("Phase %s, erwartet failed\n%s", st.Phase, strings.Join(ds.Calls(), "\n"))
	}
	if !strings.Contains(st.Error, "Startfähig machen") || !strings.Contains(st.Error, "simulierter Fehler") {
		t.Errorf("Fehler: %q", st.Error)
	}
	if ds.Mounted() {
		t.Error("Zielsystem nach dem Fehler noch eingehängt")
	}
	// Nach einem Fehler ist ein neuer Versuch erlaubt.
	if err := in.Start(context.Background(), validSettings(t, in)); err != nil {
		t.Fatalf("Neuer Versuch: %v", err)
	}
	if st := waitPhase(t, in); st.Phase != PhaseDone {
		t.Fatalf("Neuer Versuch: %s %s", st.Phase, st.Error)
	}
}

func TestValidation(t *testing.T) {
	in, _ := newDev(t)
	ctx := context.Background()
	sys := diskBySerial(t, in, "S1SYS0001")
	cases := []struct {
		field string
		edit  func(*Settings)
	}{
		{"disk", func(s *Settings) { s.Disk, s.Confirm = sys, "S1SYS0001" }},
		{"disk", func(s *Settings) { s.Disk = "/dev/sdb" }},
		{"confirm", func(s *Settings) { s.Confirm = "WD-CCC333" }},
		{"confirm", func(s *Settings) { s.Confirm = "" }},
		{"hostname", func(s *Settings) { s.Hostname = "Bad_Name" }},
		{"timezone", func(s *Settings) { s.Timezone = "Mars/Olympus" }},
		{"keyboard", func(s *Settings) { s.Keyboard = "xx" }},
		{"user", func(s *Settings) { s.User = "root" }},
		{"user", func(s *Settings) { s.User = "oraos-kiosk" }},
		{"user", func(s *Settings) { s.User = "Marcel" }},
		{"password", func(s *Settings) { s.Password = "kurz" }},
		{"password", func(s *Settings) { s.Password = "zehn zeichen\x00x" }},
	}
	for _, c := range cases {
		s := validSettings(t, in)
		c.edit(&s)
		err := in.Start(ctx, s)
		var fe *FieldError
		if !errors.As(err, &fe) || fe.Field != c.field {
			t.Errorf("%+v: Fehler %v, erwartet Feld %s", s, err, c.field)
		}
	}
	if st := in.Status(); st.Phase != PhaseIdle {
		t.Errorf("Phase nach ungültigen Eingaben: %s", st.Phase)
	}
}

func TestBusyAndPowerDuringInstall(t *testing.T) {
	in, ds := newDev(t)
	ds.CopyTime = 2 * time.Second
	ctx := context.Background()
	if err := in.Start(ctx, validSettings(t, in)); err != nil {
		t.Fatal(err)
	}
	s := validSettings(t, in)
	s.Disk, s.Confirm = diskBySerial(t, in, "WD-CCC333"), "WD-CCC333"
	if err := in.Start(ctx, s); !errors.Is(err, ErrBusy) {
		t.Errorf("zweiter Start: %v", err)
	}
	if err := in.Power("reboot"); !errors.Is(err, ErrBusy) {
		t.Errorf("Neustart während der Installation: %v", err)
	}
	// Close bricht ab und räumt auf.
	in.Close()
	st := in.Status()
	if st.Phase != PhaseFailed {
		t.Errorf("Phase nach Abbruch: %s", st.Phase)
	}
	if ds.Mounted() {
		t.Error("Zielsystem nach Abbruch noch eingehängt")
	}
}

func TestPower(t *testing.T) {
	in, ds := newDev(t)
	if err := in.Power("format"); !errors.Is(err, ErrBadAction) {
		t.Errorf("Power(format) = %v", err)
	}
	if err := in.Power("reboot"); err != nil {
		t.Fatal(err)
	}
	if err := in.Power("poweroff"); err != nil {
		t.Errorf("zweiter Aufruf: %v", err)
	}
	deadline := time.Now().Add(5 * time.Second)
	for ds.Fake().Power() != "reboot" {
		if time.Now().After(deadline) {
			t.Fatalf("kein Neustart, Power = %q", ds.Fake().Power())
		}
		time.Sleep(5 * time.Millisecond)
	}
	if err := in.Start(context.Background(), validSettings(t, in)); !errors.Is(err, ErrDone) {
		t.Errorf("Start nach Neustart: %v", err)
	}
}

func TestCompareVersions(t *testing.T) {
	cases := []struct {
		a, b string
		want int
	}{
		{"6.12.0-1-amd64", "6.12.0-1-amd64", 0},
		{"6.12.10-amd64", "6.12.9-amd64", 1},
		{"6.1.0-amd64", "6.12.0-amd64", -1},
	}
	for _, c := range cases {
		if got := compareVersions(c.a, c.b); (got > 0) != (c.want > 0) || (got < 0) != (c.want < 0) {
			t.Errorf("compareVersions(%q, %q) = %d, erwartet %d", c.a, c.b, got, c.want)
		}
	}
}

func TestLoginShell(t *testing.T) {
	const login = "/usr/bin/oraos-test-login"
	for _, tc := range []struct {
		name, passwd, shells, want string
	}{
		{"übernommen", "root:x:0:0:root:/root:" + login + "\n", "# Kommentar\n" + login + "\n", login},
		{"nicht in shells", "root:x:0:0:root:/root:" + login + "\n", "/usr/bin/anderes\n", ""},
		{"leer", "root:x:0:0:root:/root:\n", "\n", ""},
		{"ohne root", "anna:x:1000:1000::/home/anna:" + login + "\n", login + "\n", ""},
		{"ohne Dateien", "", "", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			in := &Installer{env: Env{Root: root}}
			if tc.passwd != "" {
				if err := writeDevFile(in.path("/etc/passwd"), tc.passwd); err != nil {
					t.Fatal(err)
				}
			}
			if tc.shells != "" {
				if err := writeDevFile(in.path("/etc/shells"), tc.shells); err != nil {
					t.Fatal(err)
				}
			}
			if got := in.loginShell(); got != tc.want {
				t.Errorf("loginShell() = %q, wollte %q", got, tc.want)
			}
		})
	}
}
