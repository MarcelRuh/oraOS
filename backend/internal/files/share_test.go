package files

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"oraos/internal/safeopen"
	"oraos/internal/storage"
)

func TestShareFolders(t *testing.T) {
	e := newEnv(t)
	e.s.Datasets = func(context.Context) ([]storage.Dataset, error) {
		return []storage.Dataset{
			{Name: "tank", Kind: "pool", Mountpoint: "/tank"},
			{Name: "tank/media", Kind: "folder", Mountpoint: "/tank/media"},
			{Name: "tank/app", Kind: "app", Mountpoint: "/tank/app"},
			{Name: "tank/zvol", Kind: "system", Mountpoint: "/tank/zvol"},
			{Name: "tank/off", Kind: "folder", Offline: "/tank/off"},
		}, nil
	}
	e.s.Protected = func(context.Context) map[string]string {
		return map[string]string{filepath.Join(e.tank, "private", "app"): "App"}
	}
	for _, name := range []string{"media/Filme März/neu", "other", "app/config", "zvol/test", "off/empty", "private/app/logs", ".zfs/snapshot", "lost+found", "media/" + TrashDir} {
		if err := os.MkdirAll(filepath.Join(e.tank, name), 0755); err != nil {
			t.Fatal(err)
		}
	}
	write(t, filepath.Join(e.tank, "file"), "test")
	if err := os.Symlink("media", filepath.Join(e.tank, "link")); err != nil {
		t.Fatal(err)
	}
	open := e.s.ShareFolders(t.Context())
	for p, source := range map[string]string{"/tank/media/Filme März/neu": "tank/media", "/tank/other": "tank", "/tank/media": "tank/media"} {
		dir, got, err := open(p)
		if err != nil {
			t.Fatalf("%s: %v", p, err)
		}
		if got != source || dir.Name() != filepath.Join(e.base, p) {
			t.Errorf("%s: %s %s", p, got, dir.Name())
		}
		dir.Close()
	}
	for _, p := range []string{"", "relative", "/DATA/AppData", "/tank", "/tank/", "/tank//other", "/tank/media/../other", "/tank/link", "/tank/link/Filme März", "/tank/file", "/tank/app/config", "/tank/zvol/test", "/tank/private", "/tank/private/app/logs", "/tank/off/empty", "/tank/media/" + TrashDir, "/tank/.zfs/snapshot", "/tank/lost+found", "/tank/missing", "/etc", "/tank2/other", "/tank/a\nb"} {
		if dir, _, err := open(p); err == nil {
			dir.Close()
			t.Errorf("unzulässiges Ziel %q", p)
		}
	}
}

func TestShareRAIDSubfolder(t *testing.T) {
	base := t.TempDir()
	const rel = "Medien/Filme"
	if err := os.MkdirAll(filepath.Join(base, rel), 0755); err != nil {
		t.Fatal(err)
	}
	root, err := os.Open(base)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	id, err := safeopen.MountID(int(root.Fd()))
	if err != nil {
		t.Fatal(err)
	}
	s := &Service{HostPath: func(p string) string { return p }}
	r := Root{Kind: RootRAID, Path: "/srv/oraos-raid/test", host: base, mountID: id, Name: "raid5"}
	dir, src, err := s.openShareFolder(r, rel, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer dir.Close()
	if src != r.Path || dir.Name() != filepath.Join(base, rel) {
		t.Fatalf("falscher Ordner: %s %s", src, dir.Name())
	}
	if _, _, err = s.openShareFolder(r, ".", nil, nil); err == nil {
		t.Fatal("gesamtes RAID freigegeben")
	}
	r.mountID++
	if _, _, err = s.openShareFolder(r, rel, nil, nil); err == nil {
		t.Fatal("falscher Mount zugelassen")
	}
	for _, kind := range []string{RootLegacy, RootUSB, RootSystem} {
		r.Kind = kind
		if _, _, err = s.openShareFolder(r, rel, nil, nil); err == nil {
			t.Errorf("%s zugelassen", kind)
		}
	}
	r.Kind, r.diskID = RootSingle, "ata-test"
	single, src, err := s.openShareFolder(r, rel, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	single.Close()
	if src != "single:ata-test" {
		t.Error(src)
	}
}
