package files

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"oraos/internal/storage"
)

func TestCopyConflictChoice(t *testing.T) {
	e := newEnv(t)
	ctx := t.Context()
	write(t, filepath.Join(e.data, "Brief.txt"), "neu")
	copyTo := func(o CopyOptions) CopyResult {
		t.Helper()
		res, err := e.s.CopyWithOptions(ctx, actor, "/DATA/Brief.txt", "/tank/media", o)
		if err != nil {
			t.Fatal(err)
		}
		return res
	}
	ask := CopyOptions{OnConflict: "ask"}
	if r := copyTo(ask); r.Path != "/tank/media/Brief.txt" || r.Conflict != nil {
		t.Fatalf("freier Name: %+v", r)
	}
	dst := filepath.Join(e.tank, "media", "Brief.txt")
	write(t, dst, "alt")
	c := copyTo(ask).Conflict
	if c == nil || c.Kind != KindFile || c.ReplaceToken == "" {
		t.Fatalf("Dateikonflikt: %+v", c)
	}
	if r := copyTo(CopyOptions{OnConflict: "keep"}); r.Path != "/tank/media/Brief (2).txt" {
		t.Fatalf("beide behalten: %+v", r)
	}
	if b, err := os.ReadFile(dst); err != nil || string(b) != "alt" {
		t.Fatal("Ziel überschrieben")
	}
	replace := CopyOptions{OnConflict: "replace", ReplaceToken: c.ReplaceToken}
	write(t, filepath.Join(e.data, "Brief.txt"), "neue Fassung")
	again := copyTo(replace).Conflict
	if again == nil || again.ReplaceToken == c.ReplaceToken || again.ReplaceToken == "" {
		t.Fatal("Quelle verändert")
	}
	replace.ReplaceToken = again.ReplaceToken
	// Nur ein Auftrag darf dieselbe Bestätigung verwenden.
	var wg sync.WaitGroup
	results := make(chan CopyResult, 2)
	for range 2 {
		wg.Go(func() {
			res, err := e.s.CopyWithOptions(ctx, actor, "/DATA/Brief.txt", "/tank/media", replace)
			if err != nil {
				t.Error(err)
			}
			results <- res
		})
	}
	wg.Wait()
	a, b := <-results, <-results
	if (a.Conflict == nil) == (b.Conflict == nil) {
		t.Fatalf("Doppelte Bestätigung: %+v %+v", a, b)
	}
	if got, err := os.ReadFile(dst); err != nil || string(got) != "neue Fassung" {
		t.Fatal("neue Datei fehlt")
	}
	trash, err := e.s.Trash(ctx)
	if err != nil || len(trash.Items) != 1 || trash.Items[0].Base != "/tank/media" {
		t.Fatalf("Papierkorb: %+v %v", trash, err)
	}
	for _, opt := range []CopyOptions{{OnConflict: "overwrite"}, {OnConflict: "replace"}, {OnConflict: "ask", ReplaceToken: "x"}, {ReplaceToken: "x"}} {
		if _, err := e.s.CopyWithOptions(ctx, actor, "/DATA/Brief.txt", "/tank/media", opt); code(err) != "bad_copy_options" {
			t.Fatalf("Option %+v: %v", opt, err)
		}
	}
}

func TestCopyConflictLongPath(t *testing.T) {
	e := newEnv(t)
	ctx := t.Context()
	write(t, filepath.Join(e.data, "Brief.txt"), "neu")
	write(t, filepath.Join(e.tank, "media", "Brief.txt"), "alt")
	src, err := e.s.open(ctx, "/DATA/Brief.txt", "kopieren")
	if err != nil {
		t.Fatal(err)
	}
	defer src.close()
	r, d, err := e.s.directory(ctx, "/tank/media")
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	// Ein zulässiger Zielordner, der mit Dateiname die Pfadgrenze überschreitet.
	dest := strings.Repeat("/abc", 1023)
	for _, opt := range []CopyOptions{{OnConflict: "ask"}, {OnConflict: "replace", ReplaceToken: "stale"}} {
		x := fileCopy{s: e.s, opt: opt}
		if _, err := x.run(ctx, src, r, d, dest, d.Name()); code(err) != "bad_path" {
			t.Fatalf("zu langer Pfad bei %s: %v", opt.OnConflict, err)
		}
	}
}

func TestCopyConflictProtected(t *testing.T) {
	e := newEnv(t)
	for _, name := range []string{"AppData", "Text", "Link", "Gleich/Gleich", "media"} {
		if err := os.MkdirAll(filepath.Join(e.data, "Quelle", name), 0755); err != nil {
			t.Fatal(err)
		}
	}
	write(t, filepath.Join(e.data, "Text"), "alt")
	if err := os.Symlink(e.outside, filepath.Join(e.data, "Link")); err != nil {
		t.Fatal(err)
	}
	for _, tc := range [][2]string{
		{"AppData", "/DATA"}, {"Text", "/DATA"}, {"Link", "/DATA"}, {"Gleich/Gleich", "/DATA/Quelle"},
		{"Gleich", "/DATA/Quelle"}, {"media", "/tank"},
	} {
		src := "/DATA/Quelle/" + tc[0]
		for _, opt := range []CopyOptions{{OnConflict: "ask"}, {OnConflict: "replace", ReplaceToken: "stale"}} {
			res, err := e.s.CopyWithOptions(t.Context(), actor, src, tc[1], opt)
			if err != nil || res.Conflict == nil || res.Conflict.ReplaceToken != "" {
				t.Fatalf("Schutz %q: %+v %v", tc, res, err)
			}
		}
	}
	res, err := e.s.CopyWithOptions(t.Context(), actor, "/DATA/Quelle/AppData", "/DATA", CopyOptions{OnConflict: "keep"})
	if err != nil || res.Path != "/DATA/AppData (2)" {
		t.Fatalf("nur Kopie: %+v %v", res, err)
	}
}

// Nach dem Kopieren, aber noch vor dem Austausch, kann eine andere Anwendung
// das Ziel anlegen oder eine Datei unterhalb des Zielordners ändern.
func TestCopyConflictDuringCopy(t *testing.T) {
	for _, action := range []string{"ask", "replace"} {
		t.Run(action, func(t *testing.T) {
			e := newEnv(t)
			ctx := t.Context()
			for _, dir := range []string{e.data, e.tank} {
				if err := os.Mkdir(filepath.Join(dir, "Fotos"), 0755); err != nil {
					t.Fatal(err)
				}
			}
			dst := filepath.Join(e.tank, "Fotos", "Foto")
			src := "/DATA/Fotos"
			opt := CopyOptions{OnConflict: "ask"}
			staged := func() bool {
				paths, err := filepath.Glob(filepath.Join(e.tank, ".oraos-upload-*.part", "Fotos"))
				if err != nil {
					t.Fatal(err)
				}
				return len(paths) > 0
			}
			if action == "ask" {
				if err := os.Remove(filepath.Dir(dst)); err != nil {
					t.Fatal(err)
				}
				protected := e.s.Protected
				e.s.Protected = func(ctx context.Context) map[string]string {
					if staged() {
						if err := os.MkdirAll(filepath.Dir(dst), 0755); err != nil {
							t.Fatal(err)
						}
						write(t, dst, "parallel")
					}
					return protected(ctx)
				}
			} else {
				write(t, dst, "alt")
				first, err := e.s.CopyWithOptions(ctx, actor, src, "/tank", opt)
				if err != nil || first.Conflict == nil || first.Conflict.ReplaceToken == "" {
					t.Fatalf("Konflikt: %+v %v", first, err)
				}
				opt = CopyOptions{OnConflict: "replace", ReplaceToken: first.Conflict.ReplaceToken}
				datasets := e.s.Datasets
				e.s.Datasets = func(ctx context.Context) ([]storage.Dataset, error) {
					if staged() {
						write(t, dst, "parallel")
					}
					return datasets(ctx)
				}
			}
			result, err := e.s.CopyWithOptions(ctx, actor, src, "/tank", opt)
			if err != nil || result.Conflict == nil || result.Conflict.ReplaceToken == opt.ReplaceToken || result.Path != "" {
				t.Fatalf("neue Bestätigung fehlt: %+v %v", result, err)
			}
			if got, err := os.ReadFile(dst); err != nil || string(got) != "parallel" || staged() {
				t.Fatal("Ziel oder Zwischenstand unerwartet")
			}
			if trash, err := e.s.Trash(ctx); err != nil || len(trash.Items) != 0 {
				t.Fatal("Unerwarteter Eintrag im Papierkorb")
			}
		})
	}
}

func TestCopyConflictFailureKeepsTarget(t *testing.T) {
	for _, test := range []string{"cancel", "copy", "trash"} {
		t.Run(test, func(t *testing.T) {
			e := newEnv(t)
			src, dst := filepath.Join(e.data, "Fotos"), filepath.Join(e.tank, "Fotos")
			for _, d := range []string{src, dst} {
				if err := os.Mkdir(d, 0755); err != nil {
					t.Fatal(err)
				}
			}
			write(t, filepath.Join(dst, "alt"), "alt")
			if test == "copy" {
				if err := os.Symlink(e.outside, filepath.Join(src, "link")); err != nil {
					t.Fatal(err)
				}
			}
			if test == "trash" {
				write(t, filepath.Join(e.tank, TrashDir), "gesperrt")
			}
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			q, err := e.s.CopyWithOptions(ctx, actor, "/DATA/Fotos", "/tank", CopyOptions{OnConflict: "ask"})
			if err != nil || q.Conflict == nil || q.Conflict.ReplaceToken == "" {
				t.Fatalf("kein Konflikt: %+v %v", q, err)
			}
			if test == "cancel" {
				cancel()
			}
			if _, err := e.s.CopyWithOptions(ctx, actor, "/DATA/Fotos", "/tank", CopyOptions{OnConflict: "replace", ReplaceToken: q.Conflict.ReplaceToken}); err == nil {
				t.Fatal("Fehler erwartet")
			}
			if b, err := os.ReadFile(filepath.Join(dst, "alt")); err != nil || string(b) != "alt" {
				t.Fatal("alte Version fehlt")
			}
			if tmp, err := filepath.Glob(filepath.Join(e.tank, ".oraos-upload-*")); err != nil || len(tmp) != 0 {
				t.Fatalf("Zwischenstand %v %v", tmp, err)
			}
		})
	}
}
