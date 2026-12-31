package files

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"oraos/internal/plans"
	"oraos/internal/storage"
	"oraos/internal/svc"
)

type env struct {
	s       *Service
	base    string
	data    string // Rechner-Pfad von /DATA
	tank    string // Rechner-Pfad von /tank
	outside string
}

func newEnv(t *testing.T) *env {
	t.Helper()
	base := t.TempDir()
	e := &env{base: base, data: filepath.Join(base, "DATA"), tank: filepath.Join(base, "tank"), outside: filepath.Join(base, "outside")}
	for _, d := range []string{e.data, filepath.Join(e.data, "AppData", "jellyfin"), e.tank, filepath.Join(e.tank, "media"), e.outside} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	write(t, filepath.Join(e.outside, "secret.txt"), "geheim")
	e.s = &Service{
		SystemRoot: e.data,
		LegacyRoot: filepath.Join(base, "gibt-es-nicht"),
		HostPath:   func(p string) string { return filepath.Join(base, p) },
		Datasets: func(context.Context) ([]storage.Dataset, error) {
			return []storage.Dataset{
				{Name: "tank/media", Mountpoint: "/tank/media"},
				{Name: "tank", Mountpoint: "/tank"},
				{Name: "rpool/ROOT", Mountpoint: "/"},
				{Name: "rpool/var", Mountpoint: "/var/lib"},
				{Name: "tank/off", Mountpoint: "none"},
				{Name: "tank/data2", Mountpoint: "/DATA/sub"},
			}, nil
		},
		Protected: func(context.Context) map[string]string {
			return map[string]string{
				filepath.Join(e.data, "AppData"):             "App-Daten",
				filepath.Join(e.data, "AppData", "jellyfin"): "Datenordner von Jellyfin",
			}
		},
	}
	return e
}

func write(t *testing.T, p, s string) {
	t.Helper()
	if err := os.WriteFile(p, []byte(s), 0o644); err != nil {
		t.Fatal(err)
	}
}

func code(err error) string {
	var se *svc.Error
	if errors.As(err, &se) {
		return se.Code
	}
	return ""
}

var actor = plans.Actor{UserID: 1, UserName: "admin", Admin: true}

func TestRoots(t *testing.T) {
	e := newEnv(t)
	roots, err := e.s.Roots(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, r := range roots {
		got = append(got, r.Kind+":"+r.Path)
	}
	want := "system:/DATA pool:/tank"
	if strings.Join(got, " ") != want {
		t.Fatalf("Roots = %v, erwartet %s", got, want)
	}
}

func TestResolveStaysInside(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	if err := os.Symlink(e.outside, filepath.Join(e.data, "raus")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("../../outside/secret.txt", filepath.Join(e.tank, "media", "geheim")); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{"/etc", "/DATA/../etc", "relativ", "", "/DATAX"} {
		if _, err := e.s.List(ctx, p); err == nil {
			t.Errorf("List(%q): Fehler erwartet", p)
		}
	}
	if _, err := e.s.List(ctx, "/DATA/raus"); code(err) != "outside_root" {
		t.Errorf("Link nach draußen: %v", err)
	}
	if _, _, err := e.s.Open(ctx, "/tank/media/geheim"); code(err) != "outside_root" {
		t.Errorf("Download über Link nach draußen: %v", err)
	}
	if _, _, err := e.s.Open(ctx, "/DATA/raus/secret.txt"); code(err) != "outside_root" {
		t.Errorf("Download durch Link-Ordner: %v", err)
	}
	if _, err := e.s.Mkdir(ctx, actor, "/DATA/raus", "x"); code(err) != "outside_root" {
		t.Errorf("Ordner anlegen hinter Link: %v", err)
	}
	if _, _, err := e.s.Upload(ctx, actor, "/DATA/raus", "x.txt", strings.NewReader("x")); code(err) != "outside_root" {
		t.Errorf("Hochladen hinter Link: %v", err)
	}
	if _, err := os.Stat(filepath.Join(e.outside, "x")); err == nil {
		t.Fatal("Ordner außerhalb angelegt")
	}
}

func TestUploading(t *testing.T) {
	s := newEnv(t).s
	r, w := io.Pipe()
	defer r.Close()
	defer w.Close()
	done := make(chan error, 1)
	go func() {
		_, _, err := s.Upload(t.Context(), actor, "/DATA", "test.txt", r)
		_ = r.CloseWithError(err)
		done <- err
	}()
	if _, err := io.WriteString(w, "Daten"); err != nil {
		t.Fatal(err)
	}
	if !s.Uploading() {
		t.Error("Aktiver Upload fehlt")
	}
	_ = w.CloseWithError(io.ErrUnexpectedEOF)
	if err := <-done; err == nil || s.Uploading() {
		t.Fatal("Upload nach Abbruch noch aktiv oder Fehler fehlt")
	}
}

func TestListAndOps(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	write(t, filepath.Join(e.tank, "b.txt"), "hallo")
	write(t, filepath.Join(e.tank, "A.txt"), "x")
	if err := os.Mkdir(filepath.Join(e.tank, "zz"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("zz", filepath.Join(e.tank, "link")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(e.outside, filepath.Join(e.tank, "raus")); err != nil {
		t.Fatal(err)
	}
	l, err := e.s.List(ctx, "/tank/")
	if err != nil {
		t.Fatal(err)
	}
	if l.Path != "/tank" || l.Root.Path != "/tank" {
		t.Fatalf("Pfad %q, Root %q", l.Path, l.Root.Path)
	}
	var names []string
	for _, en := range l.Entries {
		names = append(names, en.Name+"="+en.Kind)
	}
	want := "link=dir media=dir zz=dir A.txt=file b.txt=file raus=other"
	if strings.Join(names, " ") != want {
		t.Fatalf("Einträge %v, erwartet %s", names, want)
	}
	if !l.Entries[0].Link || l.Entries[4].Size != 5 {
		t.Fatalf("Einträge: %+v", l.Entries)
	}

	// Geschützte Ordner sind markiert.
	d, err := e.s.List(ctx, "/DATA/AppData")
	if err != nil {
		t.Fatal(err)
	}
	if len(d.Entries) != 1 || !d.Entries[0].Protected {
		t.Fatalf("AppData: %+v", d.Entries)
	}

	// Ordner anlegen.
	p, err := e.s.Mkdir(ctx, actor, "/tank", "Neu")
	if err != nil || p != "/tank/Neu" {
		t.Fatalf("Mkdir = %q, %v", p, err)
	}
	if _, err := e.s.Mkdir(ctx, actor, "/tank", "Neu"); code(err) != "name_taken" {
		t.Fatalf("doppelt: %v", err)
	}
	for _, bad := range []string{"", ".", "..", "a/b", "x\x00", " ", strings.Repeat("a", 256)} {
		if _, err := e.s.Mkdir(ctx, actor, "/tank", bad); code(err) != "bad_name" {
			t.Errorf("Mkdir(%q): %v", bad, err)
		}
	}

	// Hochladen, auch mit vorhandenem Namen.
	p, n, err := e.s.Upload(ctx, actor, "/tank/Neu", "foto.jpg", strings.NewReader("12345"))
	if err != nil || p != "/tank/Neu/foto.jpg" || n != 5 {
		t.Fatalf("Upload = %q %d %v", p, n, err)
	}
	p, _, err = e.s.Upload(ctx, actor, "/tank/Neu", "foto.jpg", strings.NewReader("abc"))
	if err != nil || p != "/tank/Neu/foto (2).jpg" {
		t.Fatalf("Upload 2 = %q %v", p, err)
	}
	p, _, err = e.s.Upload(ctx, actor, "/tank/Neu", ".env", strings.NewReader("a"))
	if err != nil || p != "/tank/Neu/.env" {
		t.Fatalf("Upload .env = %q %v", p, err)
	}
	p, _, err = e.s.Upload(ctx, actor, "/tank/Neu", ".env", strings.NewReader("b"))
	if err != nil || p != "/tank/Neu/.env (2)" {
		t.Fatalf("Upload .env 2 = %q %v", p, err)
	}
	b, _ := os.ReadFile(filepath.Join(e.tank, "Neu", "foto (2).jpg"))
	if string(b) != "abc" {
		t.Fatalf("Inhalt %q", b)
	}
	// Abgebrochener Upload hinterlässt nichts.
	_, _, err = e.s.Upload(ctx, actor, "/tank/Neu", "kaputt.bin", io.MultiReader(strings.NewReader("abc"), errReader{}))
	var re *ReadError
	if !errors.As(err, &re) {
		t.Fatalf("abgebrochen: %v", err)
	}
	ents, _ := os.ReadDir(filepath.Join(e.tank, "Neu"))
	if len(ents) != 4 {
		t.Fatalf("nach Abbruch: %d Einträge", len(ents))
	}

	// Herunterladen.
	f, fi, err := e.s.Open(ctx, "/tank/Neu/foto.jpg")
	if err != nil || fi.Size() != 5 {
		t.Fatalf("Open: %v", err)
	}
	f.Close()
	if _, _, err := e.s.Open(ctx, "/tank/Neu"); code(err) != "not_a_file" {
		t.Fatalf("Open Ordner: %v", err)
	}

	// Umbenennen.
	if p, err = e.s.Rename(ctx, actor, "/tank/Neu/foto.jpg", "bild.jpg"); err != nil || p != "/tank/Neu/bild.jpg" {
		t.Fatalf("Rename = %q %v", p, err)
	}
	if _, err := e.s.Rename(ctx, actor, "/tank/Neu/bild.jpg", "foto (2).jpg"); code(err) != "name_taken" {
		t.Fatalf("Rename auf vorhandenen Namen: %v", err)
	}
	if _, err := e.s.Rename(ctx, actor, "/tank", "x"); code(err) != "protected" {
		t.Fatalf("Rename Hauptordner: %v", err)
	}
	if _, err := e.s.Rename(ctx, actor, "/DATA/AppData/jellyfin", "x"); code(err) != "protected" {
		t.Fatalf("Rename App-Ordner: %v", err)
	}

	// Löschen: Links werden nicht verfolgt.
	if err := os.Symlink(e.outside, filepath.Join(e.tank, "Neu", "raus")); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(e.tank, "Neu", "a", "b", "c"), 0o755); err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(e.tank, "Neu", "a", "b", "c", "d.txt"), "d")
	if err := e.s.Delete(ctx, actor, "/tank/Neu"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(filepath.Join(e.tank, "Neu")); !os.IsNotExist(err) {
		t.Fatal("Ordner nicht gelöscht")
	}
	if _, err := os.Stat(filepath.Join(e.outside, "secret.txt")); err != nil {
		t.Fatal("Datei außerhalb gelöscht!")
	}
	if err := e.s.Delete(ctx, actor, "/tank/raus"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(e.outside, "secret.txt")); err != nil {
		t.Fatal("Link-Ziel gelöscht!")
	}
	if err := e.s.Delete(ctx, actor, "/tank/Neu"); code(err) != "path_not_found" {
		t.Fatalf("doppelt löschen: %v", err)
	}
	if err := e.s.Delete(ctx, actor, "/DATA"); code(err) != "protected" {
		t.Fatalf("Hauptordner löschen: %v", err)
	}
	if err := e.s.Delete(ctx, actor, "/DATA/AppData"); code(err) != "protected" {
		t.Fatalf("AppData löschen: %v", err)
	}
	if err := os.Mkdir(filepath.Join(e.data, "x"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("../AppData", filepath.Join(e.data, "x", "apps")); err != nil {
		t.Fatal(err)
	}
	// Über einen Link-Ordner bleibt der Schutz bestehen (tatsächlicher Pfad zählt).
	if err := e.s.Delete(ctx, actor, "/DATA/x/apps/jellyfin"); code(err) != "protected" {
		t.Fatalf("App-Ordner über Link löschen: %v", err)
	}
	if err := e.s.Delete(ctx, actor, "/DATA/x"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(e.data, "AppData", "jellyfin")); err != nil {
		t.Fatal("App-Ordner über Link gelöscht!")
	}
}

type errReader struct{}

func (errReader) Read([]byte) (int, error) { return 0, errors.New("Verbindung weg") }

func TestValidName(t *testing.T) {
	for name, ok := range map[string]bool{
		"a.txt": true, "Ärger & Co (1).pdf": true, ".env": true, "...": true,
		"": false, ".": false, "..": false, "a/b": false, "a\nb": false, "\xff": false,
	} {
		if ValidName(name) != ok {
			t.Errorf("ValidName(%q) = %v", name, !ok)
		}
	}
}

func TestListStopAndOrder(t *testing.T) {
	e := newEnv(t)
	for _, n := range []string{"ÄPFEL", "Äpfel", "Buch", "Buch.txt", "Buch.TXT"} {
		write(t, filepath.Join(e.data, n), "")
	}
	list, err := e.s.List(t.Context(), "/DATA")
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, en := range list.Entries {
		names = append(names, en.Name)
	}
	if strings.Join(names, " ") != "AppData Buch Buch.TXT Buch.txt ÄPFEL Äpfel" {
		t.Fatal(names)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := e.s.List(ctx, "/DATA"); !errors.Is(err, context.Canceled) {
		t.Fatalf("Abbruch: %v", err)
	}
}

func BenchmarkListMixedCase(b *testing.B) {
	d := b.TempDir()
	s := &Service{SystemRoot: d}
	for i := range 1000 {
		if err := os.WriteFile(filepath.Join(d, fmt.Sprintf("Meine_Fotos_Familie_%04d.JPG", i)), nil, 0600); err != nil {
			b.Fatal(err)
		}
	}
	for b.Loop() {
		list, err := s.List(b.Context(), "/DATA")
		if err != nil || len(list.Entries) != 1000 {
			b.Fatal(err)
		}
	}
}
