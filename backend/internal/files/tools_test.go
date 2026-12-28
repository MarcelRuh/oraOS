package files

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"oraos/internal/plans"
	"oraos/internal/svc"
)

func toolCode(err error) string {
	var e *svc.Error
	if errors.As(err, &e) {
		return e.Code
	}
	if err != nil {
		return err.Error()
	}
	return ""
}

func mkdirs(t *testing.T, dirs ...string) {
	t.Helper()
	for _, d := range dirs {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
}

func TestFolderSizes(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	mkdirs(t, filepath.Join(e.data, "a", "b"), filepath.Join(e.data, "leer"), filepath.Join(e.data, TrashDir))
	write(t, filepath.Join(e.data, "a", "x"), strings.Repeat("x", 100))
	write(t, filepath.Join(e.data, "a", "b", "y"), strings.Repeat("y", 50))
	write(t, filepath.Join(e.data, "z.txt"), strings.Repeat("z", 20))
	write(t, filepath.Join(e.data, TrashDir, "weg"), strings.Repeat("w", 999))
	// Hardlinks zählen einmal, Links nach außen gar nicht.
	if err := os.Link(filepath.Join(e.data, "a", "x"), filepath.Join(e.data, "a", "x2")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(e.outside, filepath.Join(e.data, "raus")); err != nil {
		t.Fatal(err)
	}
	got, err := e.s.FolderSizes(ctx, "/DATA")
	if err != nil {
		t.Fatal(err)
	}
	if got.Bytes != 170 || got.Files != 4 || got.Limited || got.Skipped != 0 {
		t.Fatalf("Summe = %+v", got)
	}
	if len(got.Items) != 4 || got.Items[0].Name != "a" || got.Items[0].Bytes != 150 || !got.Items[0].Folder ||
		got.Items[0].Path != "/DATA/a" || got.Items[1].Name != "z.txt" || got.Items[1].Folder {
		t.Fatalf("Einträge = %+v", got.Items)
	}
	if _, err := e.s.FolderSizes(ctx, "/DATA/raus"); err == nil {
		t.Fatal("Link nach außen wurde verfolgt")
	}
	if _, err := e.s.FolderSizes(ctx, "/etc"); toolCode(err) != "path_not_found" {
		t.Fatalf("Pfad außerhalb: %v", err)
	}
	gone, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := e.s.FolderSizes(gone, "/DATA"); !errors.Is(err, context.Canceled) {
		t.Fatalf("abgebrochen: %v", err)
	}
}

func TestLargeFiles(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	now := time.Now()
	for name, v := range map[string]struct {
		size       int
		used, edit time.Duration
	}{
		"alt.iso":     {300, 400, 500},
		"gelesen.iso": {400, 1, 500},
		"neu.iso":     {500, 2, 2},
		"klein.txt":   {5, 400, 400},
	} {
		p := filepath.Join(e.data, name)
		write(t, p, strings.Repeat("x", v.size))
		if err := os.Chtimes(p, now.Add(-v.used*24*time.Hour), now.Add(-v.edit*24*time.Hour)); err != nil {
			t.Fatal(err)
		}
	}
	all, err := e.s.LargeFiles(ctx, "/DATA", 100, 0)
	if err != nil || all.Count != 3 || all.Bytes != 1200 || all.Items[0].Path != "/DATA/neu.iso" {
		t.Fatalf("groß = %+v, %v", all, err)
	}
	old, err := e.s.LargeFiles(ctx, "/DATA", 100, 180)
	if err != nil || old.Count != 1 || old.Items[0].Path != "/DATA/alt.iso" {
		t.Fatalf("ungenutzt = %+v, %v", old, err)
	}
	if d := now.Sub(old.Items[0].Used).Hours() / 24; d < 399 || d > 401 {
		t.Fatalf("zuletzt benutzt vor %.0f Tagen", d)
	}
	if _, err := e.s.LargeFiles(ctx, "/DATA", -1, 0); toolCode(err) != "invalid_filter" {
		t.Fatalf("Größe -1: %v", err)
	}
}

func TestFindDuplicates(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	big := strings.Repeat("a", duplicateHead) + "Ende 1"
	mkdirs(t, filepath.Join(e.data, "k"))
	write(t, filepath.Join(e.data, "eins"), big)
	write(t, filepath.Join(e.data, "k", "zwei"), big)
	// Gleiche Größe und gleicher Anfang, aber anderes Ende.
	write(t, filepath.Join(e.data, "fast"), strings.Repeat("a", duplicateHead)+"Ende 2")
	write(t, filepath.Join(e.data, "s1"), "kurz")
	write(t, filepath.Join(e.data, "s2"), "kurz")
	write(t, filepath.Join(e.data, "leer1"), "")
	write(t, filepath.Join(e.data, "leer2"), "")
	if err := os.Link(filepath.Join(e.data, "eins"), filepath.Join(e.data, "eins-link")); err != nil {
		t.Fatal(err)
	}
	past := time.Now().Add(-1000 * time.Hour)
	for _, n := range []string{"eins", "k/zwei", "fast"} {
		if err := os.Chtimes(filepath.Join(e.data, n), past, past); err != nil {
			t.Fatal(err)
		}
	}
	got, err := e.s.FindDuplicates(ctx, "/DATA", 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Groups) != 2 || got.Groups[0].Count != 2 || got.Groups[0].Bytes != int64(len(big)) || got.Groups[1].Bytes != 4 {
		t.Fatalf("Gruppen = %+v", got.Groups)
	}
	if got.Wasted != int64(len(big))+4 || got.Limited || got.Skipped != 0 {
		t.Fatalf("Ergebnis = %+v", got)
	}
	// Die Suche selbst gilt nicht als Benutzung.
	old, err := e.s.LargeFiles(ctx, "/DATA", 100, 30)
	if err != nil || old.Count != 4 {
		t.Fatalf("nach der Suche ungenutzt = %+v, %v", old, err)
	}
	if got, err = e.s.FindDuplicates(ctx, "/DATA", 100); err != nil || len(got.Groups) != 1 {
		t.Fatalf("ab 100 Bytes = %+v, %v", got, err)
	}
}

func TestCompare(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	p := func(n string) string { return filepath.Join(e.data, n) }
	write(t, p("a"), "eins\nzwei\ndrei\n")
	write(t, p("b"), "eins\nzwei\ndrei\n")
	write(t, p("c"), "eins\nzwölf\ndrei\n")
	write(t, p("kurz"), "eins\n")
	write(t, p("bin"), "eins\nz\x00")
	if err := os.Link(p("a"), p("a2")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(e.outside, "secret.txt"), p("link")); err != nil {
		t.Fatal(err)
	}
	if c, err := e.s.Compare(ctx, "/DATA/a", "/DATA/b"); err != nil || !c.Equal || c.SameFile || c.FirstDifference != nil {
		t.Fatalf("gleich = %+v, %v", c, err)
	}
	if c, err := e.s.Compare(ctx, "/DATA/a", "/DATA/a2"); err != nil || !c.Equal || !c.SameFile {
		t.Fatalf("Hardlink = %+v, %v", c, err)
	}
	c, err := e.s.Compare(ctx, "/DATA/a", "/DATA/c")
	if err != nil || c.Equal || *c.FirstDifference != 7 || c.Line != 2 || c.TextA != "zwei" || c.TextB != "zwölf" {
		t.Fatalf("anders = %+v, %v", c, err)
	}
	if c, err = e.s.Compare(ctx, "/DATA/kurz", "/DATA/a"); err != nil || *c.FirstDifference != 5 || c.TextA != "" || c.TextB != "zwei" {
		t.Fatalf("kürzer = %+v, %v", c, err)
	}
	if c, err = e.s.Compare(ctx, "/DATA/a", "/DATA/bin"); err != nil || c.Equal || c.Line != 0 || c.TextB != "" {
		t.Fatalf("binär = %+v, %v", c, err)
	}
	for _, bad := range []string{"/DATA/link", "/DATA/AppData"} {
		if _, err := e.s.Compare(ctx, "/DATA/a", bad); toolCode(err) != "not_a_file" {
			t.Fatalf("%s: %v", bad, err)
		}
	}
}

func TestRenameRule(t *testing.T) {
	for _, c := range []struct {
		rule RenameRule
		name string
		dir  bool
		want string
	}{
		{RenameRule{Find: "IMG_", Replace: "Urlaub "}, "IMG_0001.JPG", false, "Urlaub 0001.JPG"},
		{RenameRule{Find: "img", Replace: "", IgnoreCase: true}, "IMG-Img.png", false, "-.png"},
		{RenameRule{Find: "jpg", Replace: "png"}, "jpg.jpg", false, "png.jpg"},
		{RenameRule{Find: "jpeg", Replace: "jpg", Extension: true}, "a.jpeg", false, "a.jpg"},
		{RenameRule{Case: "lower"}, "ÄB.TXT", false, "äb.TXT"},
		{RenameRule{Case: "lower", Extension: true}, "ÄB.TXT", false, "äb.txt"},
		{RenameRule{Name: "Foto", Number: true, Start: 9, Digits: 3}, "x.tar.gz", false, "Foto 011.tar.gz"},
		{RenameRule{Prefix: "A-", Suffix: "-Z"}, "v1.2", true, "A-v1.2-Z"},
		{RenameRule{Suffix: "-neu"}, ".profile", false, ".profile-neu"},
	} {
		if got := c.rule.apply(c.name, c.dir, 2); got != c.want {
			t.Errorf("%+v auf %q = %q, erwartet %q", c.rule, c.name, got, c.want)
		}
	}
}

func TestRenameMany(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	admin := plans.Actor{Admin: true}
	dir := filepath.Join(e.data, "f")
	mkdirs(t, dir)
	reset := func(names ...string) (paths []string) {
		t.Helper()
		if err := os.RemoveAll(dir); err != nil {
			t.Fatal(err)
		}
		mkdirs(t, dir)
		for _, n := range names {
			write(t, filepath.Join(dir, n), n)
			paths = append(paths, "/DATA/f/"+n)
		}
		return paths
	}
	expect := func(want map[string]string) {
		t.Helper()
		list, _ := os.ReadDir(dir)
		if len(list) != len(want) {
			t.Fatalf("Ordner = %v, erwartet %v", list, want)
		}
		for n, content := range want {
			if b, err := os.ReadFile(filepath.Join(dir, n)); err != nil || string(b) != content {
				t.Fatalf("%s = %q, %v, erwartet %q", n, b, err, content)
			}
		}
	}

	// Kette: 1 → 2, 2 → 3 (jeder neue Name ist noch belegt).
	paths := reset("Bild 1", "Bild 2")
	rule := RenameRule{Name: "Bild", Number: true, Start: 2}
	pv, err := e.s.PreviewRename(ctx, paths, rule)
	if err != nil || pv.Changes != 2 || pv.Problems != 0 || pv.Items[1].To != "Bild 3" {
		t.Fatalf("Vorschau = %+v, %v", pv, err)
	}
	out, err := e.s.RenameMany(ctx, admin, paths, rule, pv.Token)
	if err != nil || len(out) != 2 || out[0] != (Renamed{"/DATA/f/Bild 1", "/DATA/f/Bild 2"}) {
		t.Fatalf("Kette = %v, %v", out, err)
	}
	expect(map[string]string{"Bild 2": "Bild 1", "Bild 3": "Bild 2"})

	// Tausch im Kreis über die Reihenfolge der Nummern.
	paths = reset("Bild 2", "Bild 1")
	rule.Start = 1
	pv, err = e.s.PreviewRename(ctx, paths, rule)
	if err != nil || pv.Changes != 2 {
		t.Fatalf("Vorschau Tausch = %+v, %v", pv, err)
	}
	if _, err = e.s.RenameMany(ctx, admin, paths, rule, pv.Token); err != nil {
		t.Fatal(err)
	}
	expect(map[string]string{"Bild 1": "Bild 2", "Bild 2": "Bild 1"})

	// Zwei gleiche neue Namen und ein schon vorhandener.
	paths = reset("a1", "a2", "b1", "c1")[:3]
	for _, c := range []struct {
		rule     RenameRule
		problems int
	}{{RenameRule{Name: "x"}, 3}, {RenameRule{Find: "b", Replace: "c"}, 1}, {RenameRule{Find: "b1"}, 1}} {
		pv, err = e.s.PreviewRename(ctx, paths, c.rule)
		if err != nil || pv.Problems != c.problems {
			t.Fatalf("Vorschau %+v = %+v, %v", c.rule, pv, err)
		}
		if _, err = e.s.RenameMany(ctx, admin, paths, c.rule, pv.Token); toolCode(err) != "rename_problems" {
			t.Fatalf("Konflikt %+v: %v", c.rule, err)
		}
	}

	// Seit der Vorschau geändert: nichts anfassen.
	rule = RenameRule{Prefix: "n-"}
	pv, err = e.s.PreviewRename(ctx, paths, rule)
	if err != nil || pv.Problems != 0 {
		t.Fatalf("Vorschau = %+v, %v", pv, err)
	}
	if err := os.Remove(filepath.Join(dir, "a2")); err != nil {
		t.Fatal(err)
	}
	if _, err = e.s.RenameMany(ctx, admin, paths, rule, pv.Token); toolCode(err) != "preview_outdated" {
		t.Fatalf("veraltet: %v", err)
	}
	expect(map[string]string{"a1": "a1", "b1": "b1", "c1": "c1"})

	// Ein Schritt scheitert mittendrin: Die vorherigen werden zurückgenommen.
	paths = reset("a", "b")
	pl, err := e.s.planRename(ctx, paths, rule)
	if err != nil {
		t.Fatal(err)
	}
	defer pl.dir.Close()
	write(t, filepath.Join(dir, "n-b"), "fremd")
	if out, err = pl.run(); toolCode(err) != "name_taken" || len(out) != 0 {
		t.Fatalf("Rücknahme = %v, %v", out, err)
	}
	expect(map[string]string{"a": "a", "b": "b", "n-b": "fremd"})

	// Geschützte Ordner und falsche Eingaben.
	pv, err = e.s.PreviewRename(ctx, []string{"/DATA/AppData"}, rule)
	if err != nil || pv.Items[0].Status != RenameProtected || pv.Items[0].Reason == "" {
		t.Fatalf("geschützt = %+v, %v", pv, err)
	}
	for _, c := range []struct {
		paths []string
		rule  RenameRule
		code  string
	}{
		{nil, rule, "too_many_items"},
		{make([]string, RenameMax+1), rule, "too_many_items"},
		{[]string{"/DATA/f/a", "/DATA/b"}, rule, "different_folders"},
		{[]string{"/DATA/f/a", "/DATA/f/a"}, rule, "duplicate_item"},
		{[]string{"/DATA/f/../f/a"}, rule, "bad_path"},
		{[]string{"/DATA/f/a"}, RenameRule{Prefix: "../"}, "invalid_rule"},
		{[]string{"/etc/passwd"}, rule, "path_not_found"},
	} {
		if _, err := e.s.PreviewRename(ctx, c.paths, c.rule); toolCode(err) != c.code {
			t.Errorf("%v: %v, erwartet %s", c.paths[:min(len(c.paths), 2)], err, c.code)
		}
	}
}
