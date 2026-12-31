package vms

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"oraos/internal/single"
)

const storageUUID = "bbbbbbbb-1111-2222-3333-0123456789ab"

func withDisk(t *testing.T, s *Service) *single.VirtualDisk {
	t.Helper()
	d := &single.VirtualDisk{ID: "single:" + storageUUID, Name: "SSD", Root: t.TempDir(), Free: 8 * gib}
	s.Single = func() *single.VirtualDisk { return d }
	s.host.units = t.TempDir()
	return d
}

func TestSingleVMStorage(t *testing.T) {
	s, _, c := setup(t)
	d := withDisk(t, s)
	data := make([]byte, 17*2048)
	copy(data[16*2048+1:], "CD001")
	if err := os.WriteFile(filepath.Join(s.files.SystemRoot, "Linux.ISO"), data, 0600); err != nil {
		t.Fatal(err)
	}
	c.Storage = "single:../../DATA"
	_, err := s.Create(t.Context(), admin(), c)
	wantCode(t, err, "vm_storage")
	c.Storage = d.ID
	// Local free space is insufficient even for the installation media.
	v, err := s.Create(t.Context(), admin(), c)
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(d.Root, "vms-"+storageUUID, v.ID)
	for _, file := range []string{"disk.raw", "config.json", "boot.iso"} {
		a, err := os.Stat(filepath.Join(dir, file))
		if err != nil {
			t.Fatal(err)
		}
		b, err := os.Stat(filepath.Join(s.dir, v.ID, file))
		if err != nil || !os.SameFile(a, b) {
			t.Fatalf("VM index: %s %v", file, err)
		}
	}
	if got, err := s.load(v.ID); err != nil || got.Storage != d.ID {
		t.Fatalf("load: %+v %v", got, err)
	}
	original := d.ID
	d.ID = "single:aaaaaaaa-1111-2222-3333-0123456789ab"
	_, err = s.load(v.ID)
	wantCode(t, err, "vm_storage")
	d.ID = original
	available := s.Single
	s.Single = nil
	guests, err := s.inventory()
	if err != nil || len(guests) != 1 || !guests[0].broken || guests[0].Storage != original {
		t.Fatalf("offline: %+v %v", guests, err)
	}
	_, err = s.current(t.Context(), v.ID)
	wantCode(t, err, "vm_storage")
	wantCode(t, s.remove(v.ID), "vm_storage")
	s.Single = available
	// A damaged config must not make an SSD guest look like a local one.
	if err := os.WriteFile(filepath.Join(dir, "config.json"), []byte("{"), 0600); err != nil {
		t.Fatal(err)
	}
	guests, err = s.inventory()
	if err != nil || len(guests) != 1 || !guests[0].broken || guests[0].Storage != original {
		t.Fatalf("damaged config: %+v %v", guests, err)
	}
	if err := s.remove(v.ID); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{dir, filepath.Join(s.dir, v.ID)} {
		if _, err := os.Lstat(p); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("leftover: %s", p)
		}
	}
}

func TestSingleVMClone(t *testing.T) {
	s, _, _ := cloneSetup(t, func(*Config) {})
	d := withDisk(t, s)
	d.Free = gib
	_, err := s.CloneTo(t.Context(), admin(), testID, "Kopie", d.ID)
	wantCode(t, err, "vm_space")
	d.Free = 8 * gib
	v, err := s.CloneTo(t.Context(), admin(), testID, "Kopie", d.ID)
	if err != nil {
		t.Fatal(err)
	}
	list, err := s.inventory()
	if err != nil || len(list) != 2 || v.Storage != d.ID {
		t.Fatalf("clone: %+v %v", list, err)
	}
	// Snapshot restore exchanges directories on the selected drive, never the link.
	root := filepath.Join(d.Root, "vms-"+storageUUID)
	stage, err := os.MkdirTemp(root, ".create-")
	if err != nil {
		t.Fatal(err)
	}
	if err := config(stage, v.Config); err != nil {
		t.Fatal(err)
	}
	if err := s.publish(stage, v, true); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(stage, "disk.raw")); err != nil {
		t.Fatal(err)
	}
	if _, err := s.load(v.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.load(testID); err != nil {
		t.Fatal(err)
	}
}

func TestSingleVMRejectsForeignPaths(t *testing.T) {
	s, _, c := setup(t)
	d := withDisk(t, s)
	c.Storage = d.ID
	foreign := t.TempDir()
	if err := config(foreign, c); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(foreign, filepath.Join(s.dir, testID)); err != nil {
		t.Fatal(err)
	}
	_, err := s.load(testID)
	wantCode(t, err, "vm_storage")
	if err := os.Symlink(foreign, filepath.Join(d.Root, "vms-"+storageUUID)); err != nil {
		t.Fatal(err)
	}
	_, _, err = s.storage(d.ID, 0, true)
	wantCode(t, err, "vm_storage")
}

func TestSingleVMRestore(t *testing.T) {
	t.Parallel()
	s, runner, c := setup(t)
	ctx := t.Context()
	runner.On(stopped(t), status("inactive", ""))
	_, want := guest(t, s, c)
	target, err := s.BackupFolder(ctx, "/DATA/Sicherung", true)
	if err != nil {
		t.Fatal(err)
	}
	b, err := s.Backup(ctx, boss, testID, target)
	if err != nil {
		t.Fatal(err)
	}
	d := withDisk(t, s)
	probe := s.probe
	s.probe = func() Overview { h := probe(); h.Free = 0; return h }
	d.Free = gib
	_, err = s.RestoreBackupTo(ctx, boss, target, b.File, "Neu", d.ID)
	wantCode(t, err, "vm_space")
	d.Free = 8 * gib
	v, err := s.RestoreBackupTo(ctx, boss, target, b.File, "Neu", d.ID)
	if err != nil {
		t.Fatal(err)
	}
	got, err := s.load(v.ID)
	if err != nil || got.Storage != d.ID || got.Name != "Neu" {
		t.Fatalf("restore: %+v %v", got, err)
	}
	checkGuest(t, filepath.Join(d.Root, "vms-"+storageUUID, v.ID), c, want)
}
