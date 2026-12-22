package files

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"oraos/internal/storage"
)

// Der leere Ordner eines nicht eingehängten Speicherbereichs gehört zum
// Speicher darüber: Was dort landet, verschwindet beim Einhängen.
func TestOfflineDataset(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	for _, d := range []string{"media/deep", "media/x", "offen"} {
		if err := os.MkdirAll(filepath.Join(e.tank, d), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	write(t, filepath.Join(e.tank, "offen", "a.txt"), "a")
	if err := os.Symlink("../media/x", filepath.Join(e.tank, "offen", "link")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("..", filepath.Join(e.tank, "offen", "hoch")); err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(e.tank, "media", "alt.txt"), "alt")
	if err := os.Symlink("../media/alt.txt", filepath.Join(e.tank, "offen", "datei")); err != nil {
		t.Fatal(err)
	}
	e.s.Datasets = func(context.Context) ([]storage.Dataset, error) {
		return []storage.Dataset{
			{Name: "tank", Mountpoint: "/tank"},
			{Name: "tank/media", Offline: "/tank/media"},
			{Name: "tank/neu", Offline: "/tank/neu"},
			{Name: "tank/media/deep", Mountpoint: "/tank/media/deep"},
			{Name: "fremd", Offline: "/DATA"}, // sperrt nicht die Systemplatte
			{Name: "kalt", Offline: "/kalt"},
		}, nil
	}
	roots, err := e.s.Roots(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range roots {
		if r.Path == "/kalt" || r.Path == "/tank/media" {
			t.Errorf("Hauptordner trotz fehlender Einhängung: %s", r.Path)
		}
	}
	try := map[string]func() error{
		"List":       func() error { _, err := e.s.List(ctx, "/tank/media"); return err },
		"List tief":  func() error { _, err := e.s.List(ctx, "/tank/media/x"); return err },
		"List Link":  func() error { _, err := e.s.List(ctx, "/tank/offen/link"); return err },
		"HostDir":    func() error { _, err := e.s.HostDir(ctx, "/tank/media"); return err },
		"Mkdir":      func() error { _, err := e.s.Mkdir(ctx, actor, "/tank/media", "n"); return err },
		"Mkdir Link": func() error { _, err := e.s.Mkdir(ctx, actor, "/tank/offen/link", "n"); return err },
		"Mkdir Name": func() error { _, err := e.s.Mkdir(ctx, actor, "/tank", "neu"); return err },
		"Upload": func() error {
			_, _, err := e.s.Upload(ctx, actor, "/tank/media", "n", strings.NewReader("x"))
			return err
		},
		"Upload Name":     func() error { _, _, err := e.s.Upload(ctx, actor, "/tank", "neu", strings.NewReader("x")); return err },
		"Rename Name":     func() error { _, err := e.s.Rename(ctx, actor, "/tank/offen", "neu"); return err },
		"Open über Link":  func() error { _, _, err := e.s.Open(ctx, "/tank/offen/datei"); return err },
		"Mkdir über Link": func() error { _, err := e.s.Mkdir(ctx, actor, "/tank/offen/hoch", "neu"); return err },
		"Upload über Link": func() error {
			_, _, err := e.s.Upload(ctx, actor, "/tank/offen/hoch", "neu", strings.NewReader("x"))
			return err
		},
		"Rename über Link":    func() error { _, err := e.s.Rename(ctx, actor, "/tank/offen/hoch/offen", "neu"); return err },
		"EnsureDir":           func() error { _, err := e.s.EnsureDir(ctx, "/tank/neu/a", true); return err },
		"EnsureDir über Link": func() error { _, err := e.s.EnsureDir(ctx, "/tank/offen/hoch/neu/a", true); return err },
		"EnsureDir nur prüfen": func() error {
			_, err := e.s.EnsureDir(ctx, "/tank/offen/hoch/neu", false)
			return err
		},
		"Rename darin": func() error { _, err := e.s.Rename(ctx, actor, "/tank/media/x", "y"); return err },
	}
	for name, f := range try {
		if err := f(); code(err) != "folder_offline" {
			t.Errorf("%s: %v", name, err)
		}
	}
	if _, err := e.s.Rename(ctx, actor, "/tank/media", "weg"); err == nil {
		t.Error("Einhängeordner umbenannt")
	}
	if _, err := os.Lstat(filepath.Join(e.tank, "neu")); !os.IsNotExist(err) {
		t.Errorf("Ordner des nicht eingehängten Speichers angelegt: %v", err)
	}
	for _, p := range []string{"/tank/media/deep", "/tank/offen", "/DATA"} {
		if _, err := e.s.List(ctx, p); err != nil {
			t.Errorf("List(%s): %v", p, err)
		}
	}
	l, err := e.s.List(ctx, "/tank")
	if err != nil {
		t.Fatal(err)
	}
	for _, en := range l.Entries {
		if en.Protected != (en.Name == "media") {
			t.Errorf("%s: geschützt = %v", en.Name, en.Protected)
		}
	}
	if left, _ := os.ReadDir(filepath.Join(e.tank, "media", "x")); len(left) != 0 {
		t.Errorf("trotzdem geschrieben: %v", left)
	}
}

// Wird ein Ordner darüber umbenannt, liegen geschützte Ordner und
// Speicherbereiche nicht mehr dort, wo oraOS sie erwartet.
func TestRenameParentOfProtected(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	for _, d := range []string{"a/off", "b/on", "c/app", "d/frei"} {
		if err := os.MkdirAll(filepath.Join(e.tank, d), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	e.s.Datasets = func(context.Context) ([]storage.Dataset, error) {
		return []storage.Dataset{
			{Name: "tank", Mountpoint: "/tank"},
			{Name: "tank/off", Offline: "/tank/a/off"},
			{Name: "tank/on", Mountpoint: "/tank/b/on"},
		}, nil
	}
	e.s.Protected = func(context.Context) map[string]string {
		return map[string]string{filepath.Join(e.tank, "c", "app"): "App-Daten"}
	}
	for _, p := range []string{"/tank/a", "/tank/b", "/tank/c"} {
		if _, err := e.s.Rename(ctx, actor, p, "weg"); code(err) != "protected" {
			t.Errorf("Rename(%s): %v", p, err)
		}
	}
	if _, err := e.s.Rename(ctx, actor, "/tank/d", "weg"); err != nil {
		t.Errorf("Rename ohne geschützte Ordner: %v", err)
	}
}

// /DATA darf selbst ein Link in einen Pool sein.
func TestOfflineSystemRootLink(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	for _, d := range []string{"fotos", "frei"} {
		if err := os.MkdirAll(filepath.Join(e.tank, d), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	link := filepath.Join(e.base, "daten")
	if err := os.Symlink(e.tank, link); err != nil {
		t.Fatal(err)
	}
	e.s.SystemRoot = link
	e.s.Datasets = func(context.Context) ([]storage.Dataset, error) {
		return []storage.Dataset{
			{Name: "tank", Mountpoint: "/tank"},
			{Name: "tank/fotos", Offline: "/tank/fotos"},
			{Name: "tank/neu", Offline: "/tank/neu"},
		}, nil
	}
	for name, f := range map[string]func() error{
		"Mkdir":      func() error { _, err := e.s.Mkdir(ctx, actor, "/DATA/fotos", "n"); return err },
		"Mkdir Name": func() error { _, err := e.s.Mkdir(ctx, actor, "/DATA", "neu"); return err },
		"EnsureDir":  func() error { _, err := e.s.EnsureDir(ctx, "/DATA/neu/a", true); return err },
	} {
		if err := f(); code(err) != "folder_offline" {
			t.Errorf("%s: %v", name, err)
		}
	}
	if _, err := e.s.Rename(ctx, actor, "/DATA/fotos", "weg"); code(err) != "protected" {
		t.Errorf("Einhängeordner umbenannt: %v", err)
	}
	if _, err := e.s.Mkdir(ctx, actor, "/DATA/frei", "n"); err != nil {
		t.Errorf("gewöhnlicher Ordner gesperrt: %v", err)
	}
	if _, err := e.s.Rename(ctx, actor, "/DATA/frei", "anders"); err != nil {
		t.Errorf("gewöhnlicher Ordner nicht umbenannt: %v", err)
	}
}

// Führen zwei Einhängepunkte über einen Link zum selben Ordner, zählt der
// eingehängte, unabhängig von der Reihenfolge.
func TestOfflineSameHostPath(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	if err := os.MkdirAll(filepath.Join(e.tank, "fotos"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("tank", filepath.Join(e.base, "alt")); err != nil {
		t.Fatal(err)
	}
	e.s.Datasets = func(context.Context) ([]storage.Dataset, error) {
		return []storage.Dataset{
			{Name: "tank", Mountpoint: "/tank"},
			{Name: "tank/fotos", Mountpoint: "/tank/fotos"},
			{Name: "tank/alt", Offline: "/alt/fotos"},
		}, nil
	}
	for i := range 30 {
		if _, err := e.s.List(ctx, "/tank/fotos"); err != nil {
			t.Fatalf("Durchlauf %d: %v", i, err)
		}
	}
}
