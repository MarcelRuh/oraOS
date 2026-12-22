package files

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"oraos/internal/store"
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

func (e *env) favs(t *testing.T, uid int64) []Favorite {
	t.Helper()
	roots, err := e.s.Roots(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	return e.s.Favorites(context.Background(), uid, roots)
}

func favPaths(f []Favorite) []string {
	out := []string{}
	for _, x := range f {
		out = append(out, x.Path)
	}
	return out
}

func TestFavoritesAndDefaults(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	// AppData gibt es schon (Apps), die Standardordner noch nicht.
	if got := e.favs(t, 1); len(got) != 1 || got[0].Path != "/DATA/AppData" || got[0].Key != "appdata" || got[0].Name != "AppData" {
		t.Fatalf("Favorites vor dem Anlegen = %v", got)
	}
	if err := e.s.EnsureDefaults(ctx); err != nil {
		t.Fatal(err)
	}
	got := e.favs(t, 1)
	if len(got) != len(DefaultFolders)+1 || got[0].Path != "/DATA/Documents" || got[0].Key != "documents" || got[0].Name != "Documents" || got[len(got)-1].Key != "appdata" {
		t.Fatalf("Favorites = %v", got)
	}
	// Ein Link statt Ordner zählt nicht.
	if err := os.Remove(filepath.Join(e.data, "Backup")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(e.outside, filepath.Join(e.data, "Backup")); err != nil {
		t.Fatal(err)
	}
	if got := e.favs(t, 1); len(got) != len(DefaultFolders) {
		t.Fatalf("Favorites mit Link = %v", got)
	}
	// Ohne Datenbank lässt sich nichts ändern.
	if err := e.s.RemoveFavorite(ctx, 1, "/DATA/Documents"); code(err) != "favorites_unavailable" {
		t.Fatalf("RemoveFavorite ohne Store: %v", err)
	}
}

func TestFavoritesEdit(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	st, err := store.Open(ctx, t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	e.s.Store = st
	if err := e.s.EnsureDefaults(ctx); err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(e.data, "a.txt"), "x")

	// Entfernen gilt nur für diesen Benutzer.
	if err := e.s.RemoveFavorite(ctx, 1, "/DATA/Downloads/"); err != nil {
		t.Fatal(err)
	}
	if got := favPaths(e.favs(t, 1)); slices.Contains(got, "/DATA/Downloads") || len(got) != len(DefaultFolders) {
		t.Fatalf("nach dem Entfernen = %v", got)
	}
	if got := e.favs(t, 2); len(got) != len(DefaultFolders)+1 {
		t.Fatalf("anderer Benutzer = %v", got)
	}

	// Hinzufügen: Ordner auf Pools und Hauptordner ja, Dateien nein.
	for _, p := range []string{"/tank/media", "/DATA/AppData/jellyfin", "/tank/media"} {
		if err := e.s.AddFavorite(ctx, 1, p); err != nil {
			t.Fatalf("AddFavorite(%s): %v", p, err)
		}
	}
	for p, want := range map[string]string{
		"/DATA/a.txt":       "not_a_folder",
		"/DATA/fehlt":       "path_not_found",
		"/etc":              "path_not_found",
		"relativ":           "bad_path",
		"/DATA/../etc":      "path_not_found",
		"/DATA/" + TrashDir: "path_not_found",
	} {
		if err := e.s.AddFavorite(ctx, 1, p); code(err) != want {
			t.Fatalf("AddFavorite(%s) = %v, erwartet %s", p, err, want)
		}
	}
	got := e.favs(t, 1)
	last := got[len(got)-1]
	if len(got) != len(DefaultFolders)+2 || got[len(got)-2].Path != "/tank/media" || last.Path != "/DATA/AppData/jellyfin" || last.Name != "jellyfin" || last.Key != "" {
		t.Fatalf("nach dem Hinzufügen = %v", got)
	}
	if got[len(got)-2].Name != "media" {
		t.Fatalf("Name im Pool = %q", got[len(got)-2].Name)
	}
	if err := e.s.AddFavorite(ctx, 1, "/DATA"); err != nil {
		t.Fatal(err)
	}
	if got := e.favs(t, 1); got[len(got)-1].Name != "Systemplatte" {
		t.Fatalf("Name des Hauptordners = %q", got[len(got)-1].Name)
	}

	// Ein gelöschter Ordner verschwindet, lässt sich aber trotzdem entfernen.
	if err := os.Remove(filepath.Join(e.data, "Media")); err != nil {
		t.Fatal(err)
	}
	if got := favPaths(e.favs(t, 1)); slices.Contains(got, "/DATA/Media") {
		t.Fatalf("gelöschter Ordner = %v", got)
	}
	if err := e.s.RemoveFavorite(ctx, 1, "/DATA/Media"); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(e.data, "Media"), 0o755); err != nil {
		t.Fatal(err)
	}
	if got := favPaths(e.favs(t, 1)); slices.Contains(got, "/DATA/Media") {
		t.Fatalf("entfernter Ordner kommt zurück = %v", got)
	}

	// Umbenennen zieht den Favoriten und alles darunter mit.
	if err := os.MkdirAll(filepath.Join(e.data, "Projekte", "Sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{"/DATA/Projekte", "/DATA/Projekte/Sub"} {
		if err := e.s.AddFavorite(ctx, 1, p); err != nil {
			t.Fatal(err)
		}
	}
	to, err := e.s.Rename(ctx, actor, "/DATA/Projekte", "Arbeit")
	if err != nil {
		t.Fatal(err)
	}
	e.s.MoveFavorites(ctx, 1, "/DATA/Projekte/", to)
	if got := favPaths(e.favs(t, 1)); !slices.Contains(got, "/DATA/Arbeit") || !slices.Contains(got, "/DATA/Arbeit/Sub") || slices.Contains(got, "/DATA/Projekte") {
		t.Fatalf("nach dem Umbenennen = %v", got)
	}

	// Alles entfernen bleibt leer (keine Standardordner zurück).
	for _, f := range e.favs(t, 1) {
		if err := e.s.RemoveFavorite(ctx, 1, f.Path); err != nil {
			t.Fatal(err)
		}
	}
	if got := e.favs(t, 1); len(got) != 0 {
		t.Fatalf("alle entfernt = %v", got)
	}
	if err := e.s.RemoveFavorite(ctx, 1, "/DATA/gibt-es-nicht"); err != nil {
		t.Fatalf("Entfernen ohne Favorit: %v", err)
	}
}

// Wer schon Favoriten gespeichert hat (vor 0.12), bekommt AppData einmal
// dazu – und nach dem Entfernen nicht wieder.
func TestFavoritesAppDataMigration(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	st, err := store.Open(ctx, t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	e.s.Store = st
	if err := e.s.EnsureDefaults(ctx); err != nil {
		t.Fatal(err)
	}
	if err := st.SetSetting(ctx, favoritesKey+"7", `["/DATA/Documents","/tank/media"]`); err != nil {
		t.Fatal(err)
	}
	want := []string{"/DATA/Documents", "/tank/media", "/DATA/AppData"}
	if got := favPaths(e.favs(t, 7)); !slices.Equal(got, want) {
		t.Fatalf("nach der Umstellung = %v", got)
	}
	if err := e.s.RemoveFavorite(ctx, 7, "/DATA/AppData"); err != nil {
		t.Fatal(err)
	}
	if got := favPaths(e.favs(t, 7)); slices.Contains(got, "/DATA/AppData") {
		t.Fatalf("AppData kommt zurück = %v", got)
	}
	// Wer zuerst etwas entfernt (Standardliste wird gespeichert), bekommt
	// AppData nach dem Entfernen ebenfalls nicht zurück.
	if err := e.s.RemoveFavorite(ctx, 8, "/DATA/AppData"); err != nil {
		t.Fatal(err)
	}
	if got := favPaths(e.favs(t, 8)); slices.Contains(got, "/DATA/AppData") || len(got) != len(DefaultFolders) {
		t.Fatalf("Benutzer 8 = %v", got)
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

// Was sich beim Leeren nicht löschen lässt, bleibt im Papierkorb sichtbar.
func TestEmptyTrashKeepsUndeletable(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("braucht einen Nutzer ohne Root-Rechte")
	}
	e := newEnv(t)
	ctx := context.Background()
	write(t, filepath.Join(e.data, "a.txt"), "hallo")
	if err := os.MkdirAll(filepath.Join(e.data, "Ordner", "fest"), 0o755); err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(e.data, "Ordner", "fest", "b.txt"), "123")
	for _, p := range []string{"/DATA/a.txt", "/DATA/Ordner"} {
		if err := e.s.MoveToTrash(ctx, actor, p); err != nil {
			t.Fatal(err)
		}
	}
	m, _ := filepath.Glob(filepath.Join(e.data, TrashDir, "*", "*", "fest"))
	if len(m) != 1 {
		t.Fatalf("Ordner im Papierkorb: %v", m)
	}
	_ = os.Chmod(m[0], 0o555)
	t.Cleanup(func() { _ = os.Chmod(m[0], 0o755) })
	if err := e.s.EmptyTrash(ctx, actor); err == nil {
		t.Fatal("Leeren meldet Erfolg")
	}
	tr, err := e.s.Trash(ctx)
	if err != nil || len(tr.Items) != 1 || tr.Items[0].Path != "/DATA/Ordner" {
		t.Fatalf("Papierkorb = %+v, %v", tr, err)
	}
	_ = os.Chmod(m[0], 0o755)
	if err := e.s.EmptyTrash(ctx, actor); err != nil {
		t.Fatal(err)
	}
	if left, _ := os.ReadDir(filepath.Join(e.data, TrashDir)); len(left) != 0 {
		t.Fatalf("Reste im Papierkorb: %v", left)
	}
}
