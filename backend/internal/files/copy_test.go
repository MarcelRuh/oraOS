package files

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"testing"

	"golang.org/x/sys/unix"
)

func TestCopyTree(t *testing.T) {
	e := newEnv(t)
	ctx := t.Context()
	src := filepath.Join(e.data, "Fotos.2026")
	if err := os.MkdirAll(filepath.Join(src, "Urlaub", "leer"), 0755); err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(src, "Urlaub", ".notiz"), "Original")
	for _, name := range []string{"Fotos.2026", "Fotos.2026 (2)"} {
		p, err := e.s.Copy(ctx, actor, "/DATA/Fotos.2026", "/tank/media")
		if err != nil || p != "/tank/media/"+name {
			t.Fatalf("Ziel: %q, %v", p, err)
		}
		dir := filepath.Join(e.tank, "media", name, "Urlaub")
		if fi, err := os.Stat(filepath.Join(dir, "leer")); err != nil || !fi.IsDir() {
			t.Fatalf("Leerer Ordner: %v", err)
		}
		if b, err := os.ReadFile(filepath.Join(dir, ".notiz")); err != nil || string(b) != "Original" {
			t.Fatalf("Datei: %q, %v", b, err)
		}
		write(t, filepath.Join(dir, ".notiz"), "Kopie")
	}
	if b, err := os.ReadFile(filepath.Join(src, "Urlaub", ".notiz")); err != nil || string(b) != "Original" {
		t.Fatal("Original verändert")
	}
}

func TestCopyConcurrentNoReplace(t *testing.T) {
	e := newEnv(t)
	write(t, filepath.Join(e.data, "Text.txt"), "A")
	write(t, filepath.Join(e.data, "Text (2).txt"), "B")
	var wg sync.WaitGroup
	for range 4 {
		wg.Go(func() {
			if _, err := e.s.Copy(t.Context(), actor, "/DATA/Text.txt", "/DATA"); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	for i := 1; i <= 6; i++ {
		name, want := fmt.Sprintf("Text (%d).txt", i), "A"
		if i == 1 {
			name = "Text.txt"
		} else if i == 2 {
			want = "B"
		}
		if b, err := os.ReadFile(filepath.Join(e.data, name)); err != nil || string(b) != want {
			t.Fatalf("%s: %q, %v", name, b, err)
		}
	}
}

func TestCopyGuardsAndRollback(t *testing.T) {
	e := newEnv(t)
	src := filepath.Join(e.data, "Quelle")
	if err := os.MkdirAll(filepath.Join(src, "innen"), 0755); err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(src, "Datei"), "Inhalt")
	if err := os.Symlink(e.outside, filepath.Join(src, "Link")); err != nil {
		t.Fatal(err)
	}
	if err := unix.Mkfifo(filepath.Join(e.data, "Pipe"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(e.tank, "media"), filepath.Join(e.tank, "alias")); err != nil {
		t.Fatal(err)
	}
	for _, tc := range [][2]string{
		{"/DATA", "/tank"}, {"/DATA/AppData", "/tank/media"},
		{"/DATA/Quelle", "/DATA/Quelle/innen"}, {"/DATA/Quelle", "/tank/media"},
		{"/DATA/Quelle/Link", "/tank/media"}, {"/DATA/Pipe", "/tank/media"},
		{"/DATA/Quelle/Datei", "/tank/alias"}, {"/DATA/Quelle/Datei", "/etc"},
		{"/DATA/Quelle/Datei", "/tank/../tank/media"}, {"/DATA/Quelle/Datei", "/tank/.oraos-trash"},
	} {
		if p, err := e.s.Copy(t.Context(), actor, tc[0], tc[1]); err == nil || p != "" {
			t.Errorf("%v zugelassen: %q, %v", tc, p, err)
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := e.s.Copy(ctx, actor, "/DATA/Quelle/Datei", "/tank/media"); err == nil {
		t.Fatal("Kopie trotz Abbruch")
	}
	for _, d := range []string{filepath.Join(e.tank, "media"), filepath.Join(src, "innen")} {
		if entries, err := os.ReadDir(d); err != nil || len(entries) != 0 {
			t.Fatalf("Reste in %s: %v, %v", d, entries, err)
		}
	}
}
