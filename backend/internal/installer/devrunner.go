package installer

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"oraos/internal/disks"
	"oraos/internal/fakesys"
	"oraos/internal/sysexec"
)

// DevKernel ist die Kernel-Version des simulierten Systemabbilds.
const DevKernel = "6.12.0-oraos-dev"

// DevLoginShell ist das Anmelde-Programm von root im simulierten
// Systemabbild (steht dort auch in /etc/shells).
const DevLoginShell = "/usr/bin/oraos-dev-login"

// devImageSize ist die angebliche Größe des simulierten Systemabbilds.
const devImageSize = 2 << 30

// DevSystem simuliert die Installation für die Entwicklung (orad installer
// -dev) und für Tests: Platten kommen aus fakesys, die Installer-Befehle
// werden nachgestellt und schreiben ein winziges Zielsystem in einen
// Testordner. Es wird nie ein echter Befehl ausgeführt.
//
// Wie im echten Betrieb prüft jeder verändernde Befehl vorher die Freigabe
// (sysexec.Authorize) – die Simulation testet also auch die Prüfungen.
type DevSystem struct {
	fs      *fakesys.System
	scanner *disks.Scanner
	root    string
	medium  string

	// Delay ist die simulierte Laufzeit je Befehl.
	Delay time.Duration
	// CopyTime ist die simulierte Laufzeit des Entpackens.
	CopyTime time.Duration
	// FailOn lässt den ersten Befehl fehlschlagen, dessen Text so beginnt
	// (für Tests, "" = nie).
	FailOn string

	mu     sync.Mutex
	target string // by-id der eingehängten Zielplatte ("" = nichts eingehängt)
	esp    bool
	copied uint64
	calls  []string
}

// NewDevSystem legt die Simulation unter dir an (Zielordner und Medium).
func NewDevSystem(dir string) (*DevSystem, error) {
	s := &DevSystem{
		root:     filepath.Join(dir, "target"),
		medium:   filepath.Join(dir, "medium"),
		Delay:    150 * time.Millisecond,
		CopyTime: 8 * time.Second,
	}
	s.fs = fakesys.New()
	s.scanner = s.fs.Scanner(true)
	if err := os.MkdirAll(s.root, 0o755); err != nil {
		return nil, err
	}
	live := filepath.Join(s.medium, "live")
	if err := os.MkdirAll(live, 0o755); err != nil {
		return nil, err
	}
	if err := os.WriteFile(filepath.Join(live, "filesystem.size"), fmt.Appendf(nil, "%d\n", devImageSize), 0o644); err != nil {
		return nil, err
	}
	if err := os.WriteFile(filepath.Join(live, "vmlinuz"), []byte("oraOS Entwicklungs-Kernel\n"), 0o644); err != nil {
		return nil, err
	}
	return s, nil
}

// Env liefert die Umgebung für den Installer (Run, Disks, Root, Medium,
// Used). Now, Log und Version setzt der Aufrufer.
func (s *DevSystem) Env() Env {
	return Env{
		Run:        s,
		Disks:      s,
		Root:       s.root,
		Medium:     s.medium,
		Used:       s.Used,
		NICs:       []string{"enp1s0"},
		PowerDelay: time.Second,
	}
}

// Fake liefert das simulierte System (Platten, Aufrufe).
func (s *DevSystem) Fake() *fakesys.System { return s.fs }

// Root ist der Ordner mit dem simulierten Zielsystem.
func (s *DevSystem) Root() string { return s.root }

// Calls liefert alle Befehle in der Reihenfolge ihres Aufrufs.
func (s *DevSystem) Calls() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.calls)
}

// Mounted meldet, ob das Zielsystem gerade eingehängt ist.
func (s *DevSystem) Mounted() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.target != ""
}

// Used liefert die „belegten“ Bytes des Zielsystems (Fortschritt beim
// Entpacken).
func (s *DevSystem) Used(string) (uint64, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.copied, nil
}

// Identify liest die Platten wie disks.Scanner und markiert die
// eingehängte Zielplatte.
func (s *DevSystem) Identify(ctx context.Context) (*disks.Inventory, error) {
	inv, err := s.scanner.Identify(ctx)
	if err != nil {
		return nil, err
	}
	s.markMounted(inv)
	return inv, nil
}

// Scan liest die Platten samt Datenhinweisen.
func (s *DevSystem) Scan(ctx context.Context) (*disks.Inventory, error) {
	inv, err := s.scanner.Scan(ctx)
	if err != nil {
		return nil, err
	}
	s.markMounted(inv)
	return inv, nil
}

// markMounted setzt die Zielplatte auf „belegt“, solange das Zielsystem
// eingehängt ist – so wie der echte Scanner sie über findmnt sähe.
func (s *DevSystem) markMounted(inv *disks.Inventory) {
	s.mu.Lock()
	target, esp := s.target, s.esp
	s.mu.Unlock()
	if target == "" {
		return
	}
	d, ok := inv.Lookup(target)
	if !ok {
		return
	}
	d.Role = disks.RoleInUse
	d.Reasons = []string{disks.MountedReason(sysexec.TargetRoot)}
	if esp {
		d.Reasons = append(d.Reasons, disks.MountedReason(sysexec.TargetRoot+"/boot/efi"))
	}
}

// devPrograms sind die Programme, die die Simulation selbst nachstellt;
// alle anderen (lsblk, wipefs, udevadm, systemctl …) übernimmt fakesys.
var devPrograms = map[sysexec.Program]bool{
	sysexec.Sgdisk: true, sysexec.MkfsFat: true, sysexec.Mke2fs: true,
	sysexec.Mount: true, sysexec.Umount: true, sysexec.Unsquashfs: true,
	sysexec.Chroot: true,
}

// Run führt einen Befehl simuliert aus.
func (s *DevSystem) Run(ctx context.Context, c sysexec.Cmd) (sysexec.Result, error) {
	s.mu.Lock()
	s.calls = append(s.calls, c.String())
	s.mu.Unlock()
	if !devPrograms[c.Program()] {
		return s.fs.Run(ctx, c)
	}
	// Prüfen ohne Sperre: Authorize ruft Identify auf.
	if err := sysexec.Authorize(ctx, c); err != nil {
		return sysexec.Result{}, err
	}
	if err := sleepCtx(ctx, s.Delay); err != nil {
		return sysexec.Result{}, err
	}
	s.mu.Lock()
	fail := s.FailOn != "" && strings.HasPrefix(c.String(), s.FailOn)
	if fail {
		s.FailOn = ""
	}
	s.mu.Unlock()
	if fail {
		msg := "simulierter Fehler\n"
		return sysexec.Result{ExitCode: 1, Stderr: []byte(msg)},
			&sysexec.ExitError{Cmd: c.String(), Code: 1, Stderr: msg}
	}
	var err error
	switch c.Program() {
	case sysexec.Unsquashfs:
		err = s.unpack(ctx)
	case sysexec.Mke2fs:
		err = s.format()
	case sysexec.Mount:
		err = s.mount(c.Args())
	case sysexec.Umount:
		s.mu.Lock()
		s.target, s.esp = "", false
		s.mu.Unlock()
	case sysexec.Chroot:
		err = s.chroot(c.Args())
	}
	if err != nil {
		msg := err.Error() + "\n"
		return sysexec.Result{ExitCode: 1, Stderr: []byte(msg)},
			&sysexec.ExitError{Cmd: c.String(), Code: 1, Stderr: msg}
	}
	return sysexec.Result{}, nil
}

func sleepCtx(ctx context.Context, d time.Duration) error {
	if d <= 0 {
		return ctx.Err()
	}
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

func (s *DevSystem) path(p string) string {
	return filepath.Join(s.root, filepath.FromSlash(strings.TrimPrefix(p, "/")))
}

// format leert den Zielordner (wie ein frisches Dateisystem).
func (s *DevSystem) format() error {
	ents, err := os.ReadDir(s.root)
	if err != nil {
		return err
	}
	for _, e := range ents {
		if err := os.RemoveAll(filepath.Join(s.root, e.Name())); err != nil {
			return err
		}
	}
	s.mu.Lock()
	s.copied = 0
	s.mu.Unlock()
	return nil
}

func (s *DevSystem) mount(args []string) error {
	if len(args) >= 3 && args[0] == "-t" {
		dev := args[2]
		if args[1] == "vfat" && len(args) >= 5 {
			dev = args[4]
		}
		p, err := sysexec.ParsePart(dev)
		if err != nil {
			return err
		}
		s.mu.Lock()
		defer s.mu.Unlock()
		switch args[1] {
		case "ext4":
			s.target = string(p.Disk())
		case "vfat":
			if s.target == "" {
				return errors.New("Zielsystem nicht eingehängt")
			}
			s.esp = true
		}
	}
	return nil
}

// unpack stellt das Entpacken nach: Der Zähler für Used steigt in
// Schritten, danach liegt ein Mini-System im Zielordner.
func (s *DevSystem) unpack(ctx context.Context) error {
	const steps = 20
	for i := 1; i <= steps; i++ {
		if err := sleepCtx(ctx, s.CopyTime/steps); err != nil {
			return err
		}
		s.mu.Lock()
		s.copied = uint64(devImageSize) * uint64(i) / steps
		s.mu.Unlock()
	}
	files := map[string]string{
		"/etc/passwd": "root:x:0:0:root:/root:" + DevLoginShell + "\n" +
			sysexec.KioskUser + ":x:999:999:oraOS Installer:/home/" + sysexec.KioskUser + ":" + sysexec.NologinShell + "\n",
		"/etc/shells":   DevLoginShell + "\n",
		"/etc/hostname": "oraos-live\n",
		"/var/lib/dpkg/status": "Package: live-boot\nStatus: install ok installed\n\n" +
			"Package: cage\nStatus: install ok installed\n\n" +
			"Package: firefox-esr\nStatus: install ok installed\n\n" +
			"Package: openssh-server\nStatus: install ok installed\n",
		"/usr/bin/ssh-keygen":                         "",
		grubKernelHook:                                "",
		"/usr/sbin/dkms":                              "",
		"/etc/ssh/ssh_host_ed25519_key":               "live-schlüssel\n",
		"/etc/console-setup/cached_UTF-8_del.kmap.gz": "",
		"/etc/systemd/system/multi-user.target.wants/oraos-installer.service": "",
		"/etc/firefox/policies/policies.json":                                 "{}",
		"/etc/systemd/system/graphical.target.wants/oraos-kiosk.service":      "",
	}
	for p, content := range files {
		if err := writeDevFile(s.path(p), content); err != nil {
			return err
		}
	}
	return os.MkdirAll(s.path("/usr/lib/modules/"+DevKernel), 0o755)
}

func writeDevFile(p, content string) error {
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		return err
	}
	return os.WriteFile(p, []byte(content), 0o644)
}

// chroot stellt die Programme im Zielsystem nach (nur die Spuren, die der
// Installer danach prüft).
func (s *DevSystem) chroot(args []string) error {
	if len(args) < 2 || args[0] != sysexec.TargetRoot {
		return errors.New("chroot außerhalb des Zielsystems")
	}
	last := args[len(args)-1]
	switch args[1] {
	case "/usr/sbin/useradd":
		shell := "" // Vorgabe von useradd: im Probesystem leer
		if i := slices.Index(args, "-s"); i > 0 && i+1 < len(args) {
			shell = args[i+1]
		}
		return appendDevFile(s.path("/etc/passwd"),
			last+":x:1000:1000:oraOS Konsole:/home/"+last+":"+shell+"\n")
	case "/usr/sbin/userdel":
		b, err := os.ReadFile(s.path("/etc/passwd"))
		if err != nil {
			return err
		}
		var keep []string
		for _, l := range strings.SplitAfter(string(b), "\n") {
			if l != "" && !strings.HasPrefix(l, last+":") {
				keep = append(keep, l)
			}
		}
		return os.WriteFile(s.path("/etc/passwd"), []byte(strings.Join(keep, "")), 0o644)
	case "/usr/sbin/update-initramfs":
		return writeDevFile(s.path("/boot/initrd.img-"+last), "initramfs\n")
	case "/usr/sbin/update-grub":
		return writeDevFile(s.path("/boot/grub/grub.cfg"), "# oraOS (Simulation)\n")
	case "/usr/sbin/grub-install":
		if slices.Contains(args, "--target=x86_64-efi") {
			return writeDevFile(s.path("/boot/efi/EFI/BOOT/BOOTX64.EFI"), "")
		}
		return writeDevFile(s.path("/boot/grub/i386-pc/core.img"), "")
	case "/usr/bin/ssh-keygen":
		return writeDevFile(s.path("/etc/ssh/ssh_host_ed25519_key"), "neuer schlüssel\n")
	}
	return nil
}

func appendDevFile(p, line string) error {
	f, err := os.OpenFile(p, os.O_WRONLY|os.O_APPEND|os.O_CREATE, 0o644)
	if err != nil {
		return err
	}
	if _, err := f.WriteString(line); err != nil {
		f.Close()
		return err
	}
	return f.Close()
}
