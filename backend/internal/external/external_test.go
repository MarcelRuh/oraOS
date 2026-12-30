package external

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"

	"oraos/internal/disks"
	"oraos/internal/sysexec"
)

type fake struct {
	volume disks.USBVolume
	mount  string
	calls  int
	busy   bool
}

func (f *fake) Identify(context.Context) (*disks.Inventory, error) {
	return &disks.Inventory{Disks: []*disks.Disk{{Role: disks.RoleAvailable, USB: []disks.USBVolume{f.volume}}}}, nil
}
func (f *fake) Run(ctx context.Context, c sysexec.Cmd) (sysexec.Result, error) {
	if err := sysexec.Authorize(ctx, c); err != nil {
		return sysexec.Result{}, err
	}
	if c.Program() == sysexec.Rclone {
		if !c.HasStdin() || strings.Contains(c.String(), "secret") {
			panic("Passwortübergabe")
		}
		return sysexec.Result{Stdout: []byte("obscured")}, nil
	}
	if c.Class() != sysexec.Change {
		panic("Befehlsklasse")
	}
	f.calls++
	args := c.Args()
	if c.Program() == sysexec.Mount {
		f.mount = "400 1 1:4 / " + args[len(args)-1] + " rw - ext4 /dev/test rw\n"
	} else if c.Program() == sysexec.Umount {
		if f.busy {
			return sysexec.Result{}, errors.New("belegt")
		}
		f.mount = ""
	}
	return sysexec.Result{}, nil
}

func setup(t *testing.T) (*Service, *fake) {
	t.Helper()
	f := &fake{volume: disks.USBVolume{ID: strings.Repeat("a", 64), Device: "/dev/disk/by-id/usb-Samsung_123456-part1", Disk: "/dev/disk/by-id/usb-Samsung_123456", FS: "ext4"}}
	s := New(f, nil, func(_ string, do func() error) error { return do() }, false)
	s.Scanner = f
	s.config = t.TempDir()
	s.mountRoot = filepath.Join(t.TempDir(), "mnt")
	s.mountinfo = func() ([]byte, error) { return []byte(f.mount), nil }
	return s, f
}
func TestConnections(t *testing.T) {
	for _, i := range []Input{
		{Name: "disk", Kind: "usb", Source: strings.Repeat("a", 64)},
		{Name: "network", Kind: "smb", Source: "//office.local/Daten", User: "nobody", Password: "secret"},
		{Name: "nas", Kind: "nfs", Source: "nas:/srv/backup"},
	} {
		t.Run(i.Kind, func(t *testing.T) {
			s, f := setup(t)
			ctx := t.Context()
			if err := s.Change(ctx, "connect", "", i); err != nil {
				t.Fatal(err)
			}
			v, err := s.List(ctx)
			if err != nil || len(v.Entries) != 1 || !v.Entries[0].Online {
				t.Fatalf("%+v %v", v, err)
			}
			raw, _ := json.Marshal(v)
			if strings.Contains(string(raw), "secret") || strings.Contains(string(raw), "nobody") {
				t.Fatal("Zugangsdaten sichtbar")
			}
			id := v.Entries[0].ID
			if i.Kind == "smb" {
				fi, err := os.Stat(filepath.Join(s.config, id, "smb"))
				if err != nil || fi.Mode().Perm() != 0600 {
					t.Fatal("Rechte")
				}
			}
			if err := s.Change(ctx, "connect", "", i); err == nil {
				t.Fatal("doppelter Name")
			}
			f.mount = ""
			s.Reconnect(ctx, func(_ string, e error) { t.Fatal(e) })
			if f.calls != 2 {
				t.Fatal("Neustart")
			}
			f.busy = true
			if err := s.Change(ctx, "remove", id, Input{}); err == nil {
				t.Fatal("belegt")
			}
			f.busy = false
			old := f.mount
			f.mount = "9" + old
			if err := s.Change(ctx, "remove", id, Input{}); err == nil || f.calls != 3 {
				t.Fatal("fremde Einhängung")
			}
			f.mount = old
			if err := s.Change(ctx, "remove", id, Input{}); err != nil {
				t.Fatal(err)
			}
			if v, err := s.List(ctx); err != nil || len(v.Entries) != 0 {
				t.Fatal("Verbindung noch vorhanden")
			}
		})
	}
}
func TestUSBMountsForFiles(t *testing.T) {
	for _, in := range []Input{
		{Name: "temp-backup", Kind: "usb", Source: strings.Repeat("a", 64)},
		{Name: "nas", Kind: "nfs", Source: "nas:/srv/backup"},
	} {
		t.Run(in.Kind, func(t *testing.T) {
			s, f := setup(t)
			if err := s.Change(t.Context(), "connect", "", in); err != nil {
				t.Fatal(err)
			}
			s.Scanner = nil // Kein erneuter Gerätescan beim Öffnen des Dateimanagers.
			e, _ := validate(in)
			got := s.USBMounts()
			if in.Kind != "usb" {
				if len(got) != 0 {
					t.Fatalf("Netzwerkfreigabe in Dateien: %+v", got)
				}
				return
			}
			if len(got) != 1 || got[0].Name != in.Name || got[0].Path != e.Path || got[0].MountID != 400 {
				t.Fatalf("USB fehlt: %+v", got)
			}
			mount := f.mount
			for _, current := range []string{"", "401" + mount[3:], mount + mount,
				mount + "402 400 1:6 / " + e.Path + "/andere rw - ext4 /dev/other rw\n"} {
				f.mount = current
				if got := s.USBMounts(); len(got) != 0 {
					t.Fatalf("Unbekannte oder verschachtelte Einhängung: %+v", got)
				}
			}
			f.mount = mount
			if err := os.WriteFile(filepath.Join(s.config, e.ID, "mount"), []byte("old-boot/400"), 0600); err != nil {
				t.Fatal(err)
			}
			if got := s.USBMounts(); len(got) != 0 {
				t.Fatalf("Alter Start: %+v", got)
			}
		})
	}
}

func TestUSBRecheck(t *testing.T) {
	s, f := setup(t)
	s.MountUSB = func(_ string, do func() error) error { f.volume.ID = "getauscht"; return do() }
	if err := s.Change(t.Context(), "connect", "", Input{Name: "usb", Kind: "usb", Source: f.volume.ID}); err == nil || f.calls != 0 {
		t.Fatal("Plattentausch nicht erkannt")
	}
}

func TestWebDAV(t *testing.T) {
	s, _ := setup(t)
	i := Input{Name: "cloud", Kind: "webdav", Source: "https://cloud.example/webdav", User: "alex", Password: "secret"}
	e, err := validate(i)
	if err != nil {
		t.Fatal(err)
	}
	if err = s.save(t.Context(), i, e); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(filepath.Join(s.config, e.ID, "rclone.conf"))
	if err != nil || strings.Contains(string(b), "secret") || !strings.Contains(string(b), "pass = obscured") {
		t.Fatal("WebDAV-Konfiguration")
	}
}
func TestCloudFailure(t *testing.T) {
	s, f := setup(t)
	i := Input{Name: "cloud", Kind: "webdav", Source: "https://cloud.example/webdav", User: "alex", Password: "secret"}
	if s.Change(t.Context(), "connect", "", i) == nil {
		t.Fatal("Dienst ohne Einhängung akzeptiert")
	}
	if entries, err := s.entries(); err != nil || len(entries) != 0 || f.calls != 2 {
		t.Fatal("Dienst oder Zugangsdaten nach Fehler übrig", entries, err, f.calls)
	}
}
func TestCloudDisconnect(t *testing.T) {
	s, f := setup(t)
	ctx := t.Context()
	i := Input{Name: "cloud", Kind: "webdav", Source: "https://cloud.example/webdav", User: "alex", Password: "secret"}
	e, _ := validate(i)
	if err := s.save(ctx, i, e); err != nil {
		t.Fatal(err)
	}
	f.mount = "444 1 1:4 / " + e.Path + " rw - fuse.rclone cloud rw\n"
	mount, err := s.mounted(e)
	if err != nil || mount == "" {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(s.config, e.ID, "mount"), []byte(mount), 0600); err != nil {
		t.Fatal(err)
	}
	s.stat = func(string) (os.FileInfo, error) { return nil, syscall.EIO }
	if err = s.Change(ctx, "retry", e.ID, Input{}); err != nil || f.calls != 0 {
		t.Fatal("Trennung bei allgemeinem Lesefehler")
	}
	s.stat = func(string) (os.FileInfo, error) {
		return nil, &os.PathError{Op: "stat", Path: e.Path, Err: syscall.ENOTCONN}
	}
	v, err := s.List(ctx)
	if err != nil || len(v.Entries) != 1 || v.Entries[0].Online {
		t.Fatal("Verwaister FUSE-Mount gilt als online")
	}
	// Der Testdienst erzeugt keine neue Einhängung. Die Verbindung muss für weitere Versuche erhalten bleiben.
	if s.Change(ctx, "retry", e.ID, Input{}) == nil || f.mount != "" || f.calls != 3 {
		t.Fatal("Kein erneutes Verbinden nach Absturz", f.calls)
	}
	if entries, err := s.entries(); err != nil || len(entries) != 1 {
		t.Fatal("Zugangsdaten beim Neuverbinden entfernt")
	}
}
func TestExistingMountpoint(t *testing.T) {
	s, f := setup(t)
	i := Input{Name: "disk", Kind: "usb", Source: f.volume.ID}
	e, _ := validate(i)
	if err := os.MkdirAll(filepath.Join(s.mountRoot, e.ID), 0700); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(s.mountRoot, e.ID, "behalten")
	if err := os.WriteFile(file, []byte("Datenträger"), 0600); err != nil {
		t.Fatal(err)
	}
	if s.Change(t.Context(), "connect", "", i) == nil || f.calls != 0 {
		t.Fatal("Unterordner überschattet")
	}
	if _, err := os.Stat(file); err != nil {
		t.Fatal(err)
	}
}
func TestInvalid(t *testing.T) {
	for _, i := range []Input{
		{"../a", "usb", "123", "", ""},
		{"disk", "usb", "/dev/sda", "", ""},
		{"bad", "nfs", "nas:/data,exec", "", ""},
		{"bad", "smb", "//host/data", "admin", "pass\nuser=x"},
		{"bad", "webdav", "https://user:pass@nas.example/", "admin", "pw"},
		{"bad", "webdav", "http://nas.example/", "admin", "pw"},
		{"bad", "webdav", "https://nas.example/\ncommand=test", "admin", "pw"},
	} {
		if _, err := validate(i); err == nil {
			t.Fatalf("%s zugelassen", i.Kind)
		}
	}
}

func TestReconnectSyncVolume(t *testing.T) {
	s, f := setup(t)
	ctx := t.Context()
	i := Input{Name: "archive", Kind: "usb", Source: f.volume.ID}
	if err := s.Change(ctx, "connect", "", i); err != nil {
		t.Fatal(err)
	}
	e, err := s.entries()
	if err != nil || len(e) != 1 {
		t.Fatal(e, err)
	}
	f.mount = ""
	mounts := f.calls
	s.ReconnectSyncUSB(ctx, []string{"/mnt/other"})
	if f.calls != mounts {
		t.Fatal("unselected disk mounted")
	}
	f.volume.ID = strings.Repeat("b", 64)
	s.ReconnectSyncUSB(ctx, []string{e[0].Path})
	if f.calls != mounts {
		t.Fatal("wrong volume mounted")
	}
	f.volume.ID = i.Source
	s.ReconnectSyncUSB(ctx, []string{e[0].Path})
	s.ReconnectSyncUSB(ctx, []string{e[0].Path})
	if f.calls != mounts+1 {
		t.Fatal(f.calls, mounts)
	}
}

func TestSyncUSBEject(t *testing.T) {
	s, f := setup(t)
	ctx := t.Context()
	i := Input{Name: "archive", Kind: "usb", Source: f.volume.ID}
	if err := s.Change(ctx, "connect", "", i); err != nil {
		t.Fatal(err)
	}
	entries, err := s.entries()
	if err != nil || len(entries) != 1 {
		t.Fatal(entries, err)
	}
	e := entries[0]
	// Model the device node that is replaced when the same disk returns.
	node := filepath.Join(t.TempDir(), "node")
	if err := os.WriteFile(node, nil, 0600); err != nil {
		t.Fatal(err)
	}
	s.stat = func(name string) (os.FileInfo, error) { return os.Stat(node) }
	f.busy = true
	if err := s.Change(ctx, "eject", e.ID, Input{}); err == nil || f.mount == "" {
		t.Fatal("busy disk ejected")
	}
	f.busy = false
	if err := s.Change(ctx, "eject", e.ID, Input{}); err != nil {
		t.Fatal(err)
	}
	if f.mount != "" {
		t.Fatal("still mounted")
	}
	s.ReconnectSyncUSB(ctx, []string{e.Path})
	s.Reconnect(ctx, func(_ string, e error) { t.Fatal(e) })
	if f.mount != "" {
		t.Fatal("remounted while still plugged in")
	}
	if err := os.Rename(node, node+".previous"); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(node, nil, 0600); err != nil {
		t.Fatal(err)
	}
	s.ReconnectSyncUSB(ctx, []string{e.Path})
	if f.mount == "" {
		t.Fatal("did not reconnect")
	}
	if err := s.Change(ctx, "eject", e.ID, Input{}); err != nil {
		t.Fatal(err)
	}
	if err := s.Change(ctx, "retry", e.ID, Input{}); err != nil || f.mount == "" {
		t.Fatal("manual reconnect", err)
	}
}
