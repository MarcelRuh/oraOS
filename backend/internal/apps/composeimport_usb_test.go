package apps

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"oraos/internal/external"
	"oraos/internal/files"
	"oraos/internal/safeopen"
)

func TestComposeImportUSB(t *testing.T) {
	e, dir := importExample(t)
	ctx := t.Context()
	const drive = "/mnt/oraos/temp-backup-21a3501d38c7"
	const name = "usb-app"
	parent := t.TempDir()
	const folder = drive + "/Meine Apps/ZimaOS"
	pkg := filepath.Join(parent, "Meine Apps/ZimaOS")
	if err := os.Mkdir(filepath.Dir(pkg), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(dir, pkg); err != nil {
		t.Fatal(err)
	}
	d, err := os.Open(parent)
	if err != nil {
		t.Fatal(err)
	}
	id, err := safeopen.MountID(int(d.Fd()))
	d.Close()
	if err != nil {
		t.Fatal(err)
	}
	mounts := []external.USBMount{{Name: "temp-backup", Path: drive, MountID: id}}
	f := &files.Service{
		USBMounts: func() []external.USBMount { return mounts },
		HostPath:  func(p string) string { return parent },
	}
	e.s.OpenUSBImport = f.OpenUSBImport
	e.s.EnsureFolder = f.EnsureDir
	if _, err := e.s.PreviewComposeImport(ctx, user, folder, name); status(err) != 403 {
		t.Fatalf("admin: %v", err)
	}
	if _, err := e.s.BackupFolder(ctx, folder, true); err == nil {
		t.Fatal("Importquelle für dauerhafte Ablage freigegeben")
	}
	if err := os.Symlink("Meine Apps", filepath.Join(parent, "link")); err != nil {
		t.Fatal(err)
	}
	for _, sel := range []string{drive + "/link/ZimaOS", drive + "/../temp-backup-21a3501d38c7/Meine Apps/ZimaOS", drive + "-other/Meine Apps/ZimaOS", drive + "/missing"} {
		if _, err := e.s.PreviewComposeImport(ctx, admin, sel, name); err == nil {
			t.Fatalf("unsichere USB-Quelle %s", sel)
		}
	}
	preview, err := e.s.PreviewComposeImport(ctx, admin, folder, name)
	if err != nil || len(preview.Mounts) != 4 || !preview.HasEnv {
		t.Fatalf("USB-Vorschau: %v", err)
	}

	// Der lokale Ordner existiert auch ohne USB-Platte. Nie auf ihn zurückfallen.
	driveInfo := mounts[0]
	mounts = nil
	if _, err := e.s.ImportCompose(ctx, admin, folder, name, preview.Revision); status(err) != 409 {
		t.Fatalf("ausgehängt: %v", err)
	}
	mounts = []external.USBMount{driveInfo}
	mounts[0].MountID++
	if _, err := e.s.ImportCompose(ctx, admin, folder, name, preview.Revision); status(err) != 409 {
		t.Fatalf("falscher Mount: %v", err)
	}
	mounts[0] = driveInfo
	// Gleicher Pfad, gleiches Paket, andere Einhängung seit der Vorschau.
	e.s.OpenUSBImport = func(ctx context.Context, path string) (*os.File, uint64, error) {
		d, mount, err := f.OpenUSBImport(ctx, path)
		return d, mount + 1, err
	}
	if _, err := e.s.ImportCompose(ctx, admin, folder, name, preview.Revision); status(err) != 409 {
		t.Fatalf("veraltete Bestätigung: %v", err)
	}
	e.s.OpenUSBImport = f.OpenUSBImport
	e.mustDone(t)(e.s.ImportCompose(ctx, admin, folder, name, preview.Revision))
	for _, rel := range []string{"data/config/.hidden", "data/uploads/photo", "volumes/pgdata/db", "binds/DATA/Media/movie"} {
		src, err := os.ReadFile(filepath.Join(pkg, rel))
		if err != nil || len(src) == 0 {
			t.Fatalf("Quelle verändert: %s %v", rel, err)
		}
		dst, err := os.ReadFile(filepath.Join(e.s.SystemDir, name, "import", rel))
		if err != nil || string(dst) != string(src) {
			t.Fatalf("Daten nicht übernommen: %s %v", rel, err)
		}
	}
	cfg, err := os.ReadFile(filepath.Join(e.s.Dir, name, "compose.yaml"))
	if err != nil || strings.Contains(string(cfg), drive) || !strings.Contains(string(cfg), "/import/data/config") {
		t.Fatal("App darf das USB-Laufwerk nach dem Import nicht benötigen")
	}
	// Das Paket kann auch direkt im Hauptordner liegen.
	f.HostPath = func(string) string { return pkg }
	if _, err := e.s.PreviewComposeImport(ctx, admin, drive, "zweite-app"); err != nil {
		t.Fatalf("Laufwerkswurzel: %v", err)
	}
}
