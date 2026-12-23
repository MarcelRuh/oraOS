package files

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"oraos/internal/storage"
)

// snapEnv baut /tank/media mit drei Snapshots nach; unverändert gebliebene
// Dateien sind wie bei ZFS derselbe Inode.
func snapEnv(t *testing.T) *env {
	t.Helper()
	e := newEnv(t)
	media := filepath.Join(e.tank, "media")
	for _, l := range []string{"alt", "mitte", "neu", "fremd"} {
		if err := os.MkdirAll(filepath.Join(media, ".zfs", "snapshot", l, "ordner"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Mkdir(filepath.Join(media, "ordner"), 0o755); err != nil {
		t.Fatal(err)
	}
	snap := func(l string) string { return filepath.Join(media, ".zfs", "snapshot", l, "ordner", "a.txt") }
	write(t, filepath.Join(media, "ordner", "a.txt"), "aktuell")
	write(t, snap("alt"), "erster Stand")
	link(t, snap("alt"), snap("mitte"))
	link(t, filepath.Join(media, "ordner", "a.txt"), snap("neu"))
	write(t, snap("fremd"), "fremd")
	e.s.Snapshots = func(_ context.Context, ds string) ([]storage.Snapshot, error) {
		if ds != "tank/media" {
			return nil, nil
		}
		return []storage.Snapshot{
			{Dataset: ds, Label: "alt", CreatedAt: "2026-12-01T10:00:00Z"},
			{Dataset: ds, Label: "neu", CreatedAt: "2026-12-03T10:00:00Z"},
			{Dataset: ds, Label: "mitte", CreatedAt: "2026-12-02T10:00:00Z"},
			{Dataset: ds, Label: "leer", CreatedAt: "2026-11-30T10:00:00Z"},
			{Dataset: ds, Label: "../..", CreatedAt: "2026-11-29T10:00:00Z"},
			{Dataset: ds + "/kind", Label: "fremd", CreatedAt: "2026-12-04T10:00:00Z"},
		}, nil
	}
	return e
}

func link(t *testing.T, from, to string) {
	t.Helper()
	if err := os.Link(from, to); err != nil {
		t.Fatal(err)
	}
}

func TestVersions(t *testing.T) {
	e := snapEnv(t)
	ctx := t.Context()
	const p = "/tank/media/ordner/a.txt"
	list, err := e.s.Versions(ctx, p)
	if err != nil || len(list.Items) != 1 || list.Items[0].Snapshot != "mitte" || list.Items[0].Size != 12 || list.Reason != "" || list.Skipped != 0 {
		t.Fatalf("Versionen %+v %v", list, err)
	}
	pv, err := e.s.Preview(ctx, p, "alt")
	if err != nil || pv.Kind != PreviewText || pv.Text != "erster Stand" || pv.Name != "a.txt" {
		t.Fatalf("Vorschau %+v %v", pv, err)
	}
	saved, err := e.s.RestoreVersion(ctx, actor, p, "alt")
	if err != nil || !strings.HasPrefix(saved, "/tank/media/ordner/a (Version 2026-12-01 ") || !strings.HasSuffix(saved, ").txt") {
		t.Fatalf("Kopie %q %v", saved, err)
	}
	if b, _ := os.ReadFile(filepath.Join(e.base, saved)); string(b) != "erster Stand" {
		t.Errorf("Kopie enthält %q", b)
	}
	if b, _ := os.ReadFile(filepath.Join(e.base, p)); string(b) != "aktuell" {
		t.Errorf("Original geändert: %q", b)
	}
	if again, err := e.s.RestoreVersion(ctx, actor, p, "alt"); err != nil || again == saved {
		t.Errorf("zweite Kopie %q %v", again, err)
	}
	for _, label := range []string{"gibt-es-nicht", "leer", "fremd", "../..", "alt/../neu"} {
		if _, _, err := e.s.OpenVersion(ctx, p, label); code(err) != "version_not_found" {
			t.Errorf("Snapshot %q: %v", label, err)
		}
	}
}

// Ein Link im Snapshot zeigt auf den heutigen Rechner, nicht in den Snapshot.
func TestVersionsNoSymlinks(t *testing.T) {
	e := snapEnv(t)
	snap := filepath.Join(e.tank, "media", ".zfs", "snapshot")
	swap(t, filepath.Join(e.outside, "secret.txt"), filepath.Join(snap, "alt", "ordner", "a.txt"))
	if err := os.RemoveAll(filepath.Join(snap, "mitte", "ordner")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(e.outside, filepath.Join(snap, "mitte", "ordner")); err != nil {
		t.Fatal(err)
	}
	list, err := e.s.Versions(t.Context(), "/tank/media/ordner/a.txt")
	if err != nil || len(list.Items) != 0 || list.Skipped != 2 {
		t.Errorf("Versionen %+v %v", list, err)
	}
	if _, _, err := e.s.OpenVersion(t.Context(), "/tank/media/ordner/a.txt", "alt"); code(err) != "version_not_found" {
		t.Errorf("Link geöffnet: %v", err)
	}
}

func TestVersionsWithoutZFS(t *testing.T) {
	e := snapEnv(t)
	e.s.Snapshots = nil
	list, err := e.s.Versions(t.Context(), "/tank/media/ordner/a.txt")
	if err != nil || list.Reason == "" || list.Items == nil {
		t.Errorf("ohne ZFS: %+v %v", list, err)
	}
}

func TestPreview(t *testing.T) {
	e := newEnv(t)
	long := strings.Repeat("a", maxPreviewText-1) + "ü" + "Rest"
	for name, tc := range map[string]struct {
		content, kind string
		truncated     bool
	}{
		"notiz.md":   {"# Hallo Ü", PreviewText, false},
		"leer.txt":   {"", PreviewText, false},
		"lang.log":   {long, PreviewText, true},
		"seite.html": {"<script>alert(1)</script>", PreviewText, false},
		"bild.svg":   {"<svg/>", PreviewText, false},
		"foto.JPG":   {"\xff\xd8", PreviewImage, false},
		"film.mp4":   {"x", PreviewVideo, false},
		"lied.flac":  {"x", PreviewAudio, false},
		"daten.bin":  {"a\x00b", PreviewNone, false},
		"alt.txt":    {"M\xfcnchen", PreviewNone, false},
	} {
		t.Run(name, func(t *testing.T) {
			write(t, filepath.Join(e.data, name), tc.content)
			got, err := e.s.Preview(t.Context(), "/DATA/"+name, "")
			if err != nil || got.Kind != tc.kind || got.Truncated != tc.truncated || got.Size != int64(len(tc.content)) {
				t.Fatalf("Vorschau %s/%v/%d %v", got.Kind, got.Truncated, got.Size, err)
			}
			if tc.kind == PreviewText && !strings.HasPrefix(tc.content, got.Text) {
				t.Error("Text verändert")
			}
			if (got.Reason != "") != (tc.kind == PreviewNone) {
				t.Errorf("Grund %q", got.Reason)
			}
			f, _, mime, err := e.s.Media(t.Context(), "/DATA/"+name, "")
			if media := tc.kind != PreviewText && tc.kind != PreviewNone; media != (err == nil) {
				t.Fatalf("Medium: %v", err)
			} else if media {
				if b, _ := io.ReadAll(f); string(b) != tc.content || !strings.HasPrefix(mime, tc.kind+"/") {
					t.Errorf("Medium %q %q", mime, b)
				}
				f.Close()
			}
		})
	}
}
