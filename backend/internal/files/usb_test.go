package files

import (
	"os"
	"strings"
	"testing"

	"oraos/internal/external"
	"oraos/internal/safeopen"
)

func TestUSBAccess(t *testing.T) {
	const base = "/mnt/oraos/temp-backup-21a3501d38c7"
	dir := t.TempDir()
	d, err := os.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	id, err := safeopen.MountID(int(d.Fd()))
	d.Close()
	if err != nil {
		t.Fatal(err)
	}
	s := &Service{
		HostPath: func(p string) string { return dir },
		USBMounts: func() []external.USBMount {
			return []external.USBMount{{Name: "temp-backup", Path: base, MountID: id}}
		},
	}
	if _, _, err := s.resolve(t.Context(), base); code(err) != "path_not_found" {
		t.Fatalf("Zugriff ohne Freigabe: %v", err)
	}
	ctx := WithUSB(t.Context())
	r, rel, err := s.resolve(ctx, base)
	if err != nil || r.Kind != RootUSB || rel != "." {
		t.Fatalf("USB-Hauptordner: %v %q %v", r, rel, err)
	}
	p, n, err := s.Upload(ctx, actor, base, "test.txt", strings.NewReader("Test"))
	if err != nil || n != 4 || p != base+"/test.txt" {
		t.Fatalf("Upload: %s %d %v", p, n, err)
	}
	if err := s.MoveToTrash(ctx, actor, p); err != nil {
		t.Fatal(err)
	}
	l, err := s.Trash(ctx)
	if err != nil || len(l.Items) != 1 || l.Items[0].Base != base {
		t.Fatalf("Papierkorb: %+v %v", l, err)
	}
	if restored, err := s.Restore(ctx, actor, base, l.Items[0].ID); err != nil || restored != p {
		t.Fatalf("Wiederherstellen: %q %v", restored, err)
	}
	if data, err := os.ReadFile(dir + "/test.txt"); err != nil || string(data) != "Test" {
		t.Fatalf("Inhalt: %q %v", data, err)
	}
	// Laufwerk zwischen Auswahl und Öffnen gewechselt.
	r.mountID++
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	if folder, err := openDir(r, root, rel); code(err) != "folder_offline" {
		if folder != nil {
			folder.Close()
		}
		t.Errorf("Veralteter USB-Ordner: %v", err)
	}
	if err := dirAt(r, rel); code(err) != "folder_offline" {
		t.Errorf("Veralteter USB-Favorit: %v", err)
	}
}
