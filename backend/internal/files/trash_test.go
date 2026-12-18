package files

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

func TestRootCapacity(t *testing.T) {
	e := newEnv(t)
	roots, err := e.s.Roots(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range roots {
		if r.TotalBytes == 0 || r.AvailableBytes > r.TotalBytes {
			t.Fatalf("%s: Speicherplatz %d/%d", r.Path, r.AvailableBytes, r.TotalBytes)
		}
	}
}

func TestFavoritesAndDefaults(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	if got := e.s.Favorites(ctx); len(got) != 0 {
		t.Fatalf("Favorites vor dem Anlegen = %v", got)
	}
	if err := e.s.EnsureDefaults(ctx); err != nil {
		t.Fatal(err)
	}
	got := e.s.Favorites(ctx)
	if len(got) != len(DefaultFolders) || got[0].Path != "/DATA/Documents" || got[0].Key != "documents" {
		t.Fatalf("Favorites = %v", got)
	}
	// Ein Link statt Ordner zählt nicht.
	if err := os.Remove(filepath.Join(e.data, "Backup")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(e.outside, filepath.Join(e.data, "Backup")); err != nil {
		t.Fatal(err)
	}
	if got := e.s.Favorites(ctx); len(got) != len(DefaultFolders)-1 {
		t.Fatalf("Favorites mit Link = %v", got)
	}
}

func TestTrash(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	write(t, filepath.Join(e.data, "a.txt"), "hallo")
	if err := os.MkdirAll(filepath.Join(e.data, "Ordner", "unter"), 0o755); err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(e.data, "Ordner", "unter", "b.txt"), "123")
	write(t, filepath.Join(e.tank, "media", "film.mkv"), "film")

	for _, p := range []string{"/DATA/a.txt", "/DATA/Ordner", "/tank/media/film.mkv"} {
		if err := e.s.MoveToTrash(ctx, actor, p); err != nil {
			t.Fatalf("MoveToTrash(%s): %v", p, err)
		}
	}
	if _, err := os.Stat(filepath.Join(e.data, "a.txt")); !os.IsNotExist(err) {
		t.Fatal("a.txt liegt noch im Ordner")
	}

	// Der Papierkorb ist in der Liste versteckt und nicht direkt erreichbar.
	l, err := e.s.List(ctx, "/DATA")
	if err != nil {
		t.Fatal(err)
	}
	for _, en := range l.Entries {
		if en.Name == TrashDir {
			t.Fatal("Papierkorb in der Liste sichtbar")
		}
	}
	for _, p := range []string{"/DATA/" + TrashDir, "/tank/media/" + TrashDir + "/x"} {
		if _, err := e.s.List(ctx, p); code(err) != "path_not_found" {
			t.Fatalf("List(%s) = %v", p, err)
		}
	}
	if _, err := e.s.Mkdir(ctx, actor, "/DATA", TrashDir); code(err) != "reserved_name" {
		t.Fatalf("Mkdir(%s) = %v", TrashDir, err)
	}

	tr, err := e.s.Trash(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(tr.Items) != 3 || tr.TotalBytes != 5+3+4 {
		t.Fatalf("Trash = %+v", tr)
	}
	byPath := map[string]TrashItem{}
	for _, it := range tr.Items {
		byPath[it.Path] = it
	}
	if it := byPath["/tank/media/film.mkv"]; it.Base != "/tank/media" || it.Kind != KindFile {
		t.Fatalf("Film im Papierkorb: %+v", it)
	}
	if it := byPath["/DATA/Ordner"]; it.Base != "/DATA" || it.Kind != KindDir || it.Size != 3 {
		t.Fatalf("Ordner im Papierkorb: %+v", it)
	}

	// Wiederherstellen mit belegtem Namen → „a (2).txt“.
	write(t, filepath.Join(e.data, "a.txt"), "neu")
	p, err := e.s.Restore(ctx, actor, "/DATA", byPath["/DATA/a.txt"].ID)
	if err != nil || p != "/DATA/a (2).txt" {
		t.Fatalf("Restore = %q, %v", p, err)
	}
	if b, _ := os.ReadFile(filepath.Join(e.data, "a (2).txt")); string(b) != "hallo" {
		t.Fatalf("Inhalt nach Restore = %q", b)
	}
	if _, err := e.s.Restore(ctx, actor, "/DATA", byPath["/DATA/a.txt"].ID); code(err) != "trash_not_found" {
		t.Fatalf("zweites Restore = %v", err)
	}
	if _, err := e.s.Restore(ctx, actor, "/DATA", "../../etc"); code(err) != "trash_not_found" {
		t.Fatalf("Restore mit fremder ID = %v", err)
	}

	// Alter Ordner fehlt → in den Ordner mit dem Papierkorb.
	if err := os.MkdirAll(filepath.Join(e.data, "weg"), 0o755); err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(e.data, "weg", "c.txt"), "c")
	if err := e.s.MoveToTrash(ctx, actor, "/DATA/weg/c.txt"); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(e.data, "weg")); err != nil {
		t.Fatal(err)
	}
	tr, _ = e.s.Trash(ctx)
	var cID string
	for _, it := range tr.Items {
		if it.Name == "c.txt" {
			cID = it.ID
		}
	}
	if p, err := e.s.Restore(ctx, actor, "/DATA", cID); err != nil || p != "/DATA/c.txt" {
		t.Fatalf("Restore ohne alten Ordner = %q, %v", p, err)
	}

	// Endgültig löschen und leeren.
	if err := e.s.DeleteTrash(ctx, actor, "/DATA", byPath["/DATA/Ordner"].ID); err != nil {
		t.Fatal(err)
	}
	if err := e.s.EmptyTrash(ctx, actor); err != nil {
		t.Fatal(err)
	}
	tr, _ = e.s.Trash(ctx)
	if len(tr.Items) != 0 || tr.TotalBytes != 0 {
		t.Fatalf("Trash nach dem Leeren = %+v", tr)
	}
	left, _ := os.ReadDir(filepath.Join(e.tank, "media", TrashDir))
	if len(left) != 0 {
		t.Fatalf("Reste im Papierkorb: %v", left)
	}

	// Geschütztes bleibt geschützt.
	if err := e.s.MoveToTrash(ctx, actor, "/DATA/AppData/jellyfin"); code(err) != "protected" {
		t.Fatalf("MoveToTrash(App-Daten) = %v", err)
	}
	if err := e.s.MoveToTrash(ctx, actor, "/tank/media"); code(err) != "protected" {
		t.Fatalf("MoveToTrash(Dataset) = %v", err)
	}
}
