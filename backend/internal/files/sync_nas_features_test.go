package files

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestNASRules(t *testing.T) {
	p := SyncPlan{Mode: "copy", Source: "/tank", Targets: []string{"/DATA/one", "/DATA/two"}, Time: "11:00", Catalog: true, Rules: []CopyRule{{".", 2}, {"Fotos/2026", 2}, {"Fotos", 3}}}
	if err := p.validate(); err != nil {
		t.Fatal(err)
	}
	for name, want := range map[string]int{"Fotos/a": 3, "Fotos/2026/a": 2, "Fotos/2026x/x": 3, "Fotos-alt/a": 2, "a": 2} {
		if n := p.copiesFor(name); n != want {
			t.Fatal(name, n)
		}
	}
	for _, bad := range []CopyRule{{"..", 2}, {"Fotos", 2}, {"A", 4}, {"/A", 2}, {"A//B", 2}, {"A", 1}, {" Fotos", 2}} {
		q := p
		q.Rules = append(q.Rules, bad)
		if q.validate() == nil {
			t.Fatal(bad)
		}
	}
	p.FillOnly = true
	if p.validate() == nil {
		t.Fatal("requires connection trigger")
	}
	p.Targets[1] = "@backup:" + strings.Repeat("a", 32)
	p.OnConnect = true
	if err := p.validate(); err != nil {
		t.Fatal(err)
	}
	for _, mode := range []string{"mirror", "both"} {
		p.Mode = mode
		if p.validate() == nil {
			t.Fatal(mode)
		}
	}
	p.Mode = "copy"
	src := syncTree{"new": {kind: "file", hash: "ok"}, "changed": {kind: "file", hash: "different"}}
	dst := syncTree{"prior": {kind: "file", hash: "old"}, "changed": {kind: "file", hash: "v1"}}
	b, err := planSync(p, []syncTree{src, dst, {}}, []int64{100, 100, 100}, nil)
	if err != nil || len(b.ops) != 2 || b.ops[0].action != "conflict" || b.ops[1].action != "copy" || b.ops[1].name != "new" || b.ops[1].to != 1 {
		t.Fatal(b, err)
	}
}

func TestNASLossAndContents(t *testing.T) {
	s := newSync(t, "copy")
	second := filepath.Join(s.data, "second")
	for _, d := range []string{second, filepath.Join(s.tank, "Fotos")} {
		if err := os.Mkdir(d, 0700); err != nil {
			t.Fatal(err)
		}
	}
	s.p.Targets = append(s.p.Targets, "/DATA/second")
	s.p.Catalog = true
	s.p.Rules = []CopyRule{{".", 2}, {"Fotos", 3}}
	s.save()
	for _, name := range []string{"Fotos/one", "Fotos/two", "Fotos/three"} {
		data := "1234"
		if name == "Fotos/three" {
			data = "5678"
		}
		write(t, filepath.Join(s.tank, name), data)
	}
	s.run()
	s.check(filepath.Join(second, "Fotos/one"), "1234")
	if _, err := os.Stat(filepath.Join(second, "bild.png")); !os.IsNotExist(err) {
		t.Fatal(err)
	}
	db, err := s.s.Store.SyncHistory(s.ctx)
	if err != nil {
		t.Fatal(err)
	}
	media := func(ids string) {
		t.Helper()
		if _, e := db.Exec("UPDATE inventory_media SET devices=CASE target WHEN '' THEN 'A,B' WHEN '/DATA/copies' THEN 'A' ELSE ? END", ids); e != nil {
			t.Fatal(e)
		}
	}
	cover := func(failed, analysis string) ProtectionPage {
		t.Helper()
		page, e := s.j.Coverage(s.ctx, s.p.Revision, "", "", failed, analysis, false)
		if e != nil {
			t.Fatal(e)
		}
		return page
	}
	media("C")
	both := cover("source+/DATA/second", "")
	if both.Loss == nil || both.Loss.Risk != 4 {
		t.Fatal(both)
	}
	p := cover("source", "")
	if p.Loss == nil || p.Loss.Total != 4 || p.Loss.Risk != 1 || p.Loss.Below != 4 || p.Rows[0].Independent != 1 || p.Rows[0].Required != 3 {
		t.Fatal(p)
	}
	risk, err := s.j.Coverage(s.ctx, s.p.Revision, "", "", "source", "", true)
	if err != nil || len(risk.Rows) != 1 || risk.Rows[0].Path != "bild.png" || *risk.Loss != *p.Loss {
		t.Fatal(err, risk)
	}
	if p = cover("/DATA/second", ""); p.Loss.Risk != 0 {
		t.Fatal(p)
	}
	media("")
	if p = cover("source", ""); p.Loss.Risk != 4 || !p.Loss.Unknown {
		t.Fatal(p)
	}
	if _, e := s.j.Coverage(s.ctx, s.p.Revision, "", "", "/another-disk", "", false); e == nil {
		t.Fatal("foreign disk")
	}
	if g := cover("", "space").Analysis; len(g) != 1 || g[0].Bytes != 12 || g[0].Count != 3 {
		t.Fatal(g)
	}
	if g := cover("", "largest").Analysis; len(g) != 4 || g[0].Name != "bild.png" {
		t.Fatal(g)
	}
	if g := cover("", "duplicates").Analysis; len(g) != 1 || g[0].Count != 2 || g[0].Name != "Fotos/one" || g[0].Other != "Fotos/two" {
		t.Fatal(g)
	}
	dupes, e := s.j.Coverage(s.ctx, s.p.Revision, "os/tw", "", "", "duplicateFiles", false)
	if e != nil || len(dupes.Analysis) != 1 || dupes.Analysis[0].Name != "Fotos/two" || dupes.Analysis[0].Other != "Fotos/one" {
		t.Fatal(e, dupes)
	}
	write(t, filepath.Join(s.tank, "Fotos/one"), "changed")
	s.preview()
	media("C")
	p = cover("", "")
	if len(p.Rows) != 4 || strings.Join(p.Rows[0].Missing, " ") != "/DATA/copies /DATA/second" || len(p.Rows[3].Missing) > 0 {
		t.Fatal(p)
	}
	if p = cover("source", ""); p.Loss.Risk != 2 {
		t.Fatal(p)
	}
}

func TestNASFolder(t *testing.T) {
	s := newSync(t, "copy")
	s.p.Catalog = true
	s.save()
	out := filepath.Join(s.data, "restore")
	for _, d := range []string{out, filepath.Join(s.tank, "Fotos/Leer"), filepath.Join(s.tank, "Fotos/Urlaub"), filepath.Join(s.tank, "Fotos2")} {
		if err := os.MkdirAll(d, 0700); err != nil {
			t.Fatal(err)
		}
	}
	write(t, filepath.Join(out, "keep"), "existing")
	write(t, filepath.Join(s.tank, "Fotos/Urlaub/a"), "original")
	write(t, filepath.Join(s.tank, "Fotos/keep"), "other")
	write(t, filepath.Join(s.tank, "Fotos2/f"), "outside")
	s.run()
	inv, err := s.j.Inventory(s.ctx, "Urlaub/a")
	if err != nil || len(inv.Matches) != 1 {
		t.Fatal(inv, err)
	}
	m := inv.Matches[0]
	q := Recovery{Revision: m.Revision, Target: m.Target, Stamp: m.Stamp, Path: m.Path, Digest: m.Digest, Mode: "folder", Prefix: "Fotos", Folder: "/DATA/restore", Confirm: true}
	for _, prefix := range []string{"", "..", "Fotos2", "Foto", "Fotos/..", "/"} {
		bad := q
		bad.Prefix = prefix
		if e := s.j.Recover(s.ctx, s.a, bad); e == nil {
			t.Fatal(bad)
		}
	}
	recoverTo := func(phase string) string {
		t.Helper()
		if err := s.j.Recover(s.ctx, s.a, q); err != nil {
			t.Fatal(err)
		}
		st := s.wait(phase)
		if phase == "error" && st.Recovered != "" {
			t.Fatal(st)
		}
		return filepath.Join(out, filepath.Base(st.Recovered))
	}
	dest := recoverTo("done")
	s.check(filepath.Join(dest, "Urlaub/a"), "original")
	s.check(filepath.Join(dest, "keep"), "other")
	s.check(filepath.Join(out, "keep"), "existing")
	if info, e := os.Stat(filepath.Join(dest, "Leer")); e != nil || !info.IsDir() {
		t.Fatal(info, e)
	}
	if _, e := os.Stat(filepath.Join(dest, "bild.png")); !os.IsNotExist(e) {
		t.Fatal(e)
	}
	q.Prefix, q.Path, q.Digest = ".", ".", ""
	entire := recoverTo("done")
	s.check(filepath.Join(entire, "Fotos2/f"), "outside")
	s.check(filepath.Join(entire, "Fotos/Urlaub/a"), "original")
	damaged := filepath.Join(s.dest, "Fotos/keep")
	write(t, damaged, "corrupt")
	recoverTo("error")
	if err = os.Remove(damaged); err != nil {
		t.Fatal(err)
	}
	recoverTo("error")
	if err = os.Symlink(filepath.Join(out, "keep"), damaged); err != nil {
		t.Fatal(err)
	}
	recoverTo("error")
	if items, e := os.ReadDir(out); e != nil || len(items) != 3 {
		t.Fatal(items, e)
	}
}

func TestNASTimeline(t *testing.T) {
	s := newSync(t, "copy")
	f := filepath.Join(s.tank, "Test.txt")
	write(t, f, "one")
	s.run()
	write(t, f, "two")
	s.run()
	write(t, f, "three")
	s.run()
	page, e := s.j.Timeline(s.ctx, "", "test.txt")
	if e != nil || len(page.Rows) != 2 {
		t.Fatal(e, page)
	}
	older, e := s.j.Timeline(s.ctx, page.Rows[0].ID, ".txt")
	if e != nil || len(older.Rows) != 1 || older.Rows[0].ID != page.Rows[1].ID {
		t.Fatal(e, older)
	}
	s.action("restore", older.Rows[0].ID)
	s.check(filepath.Join(s.dest, older.Rows[0].Message), "one")
	s.check(filepath.Join(s.dest, "Test.txt"), "three")
	if empty, e := s.j.Timeline(s.ctx, "", "absent"); e != nil || len(empty.Rows) != 0 {
		t.Fatal(empty, e)
	}
}

func TestTransferGate(t *testing.T) {
	var g transferGate
	both := map[string]bool{"a": true, "b": true}
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
	defer cancel()
	slot := func(keys map[string]bool) func() {
		t.Helper()
		done, err := g.acquire(ctx, keys)
		if err != nil {
			t.Fatal(err)
		}
		return done
	}
	a, b := slot(both), slot(map[string]bool{"a": true})
	defer b()
	other := slot(map[string]bool{"b": true})
	other()
	wait, stop := context.WithTimeout(ctx, 10*time.Millisecond)
	defer stop()
	if _, e := g.acquire(wait, both); !errors.Is(e, context.DeadlineExceeded) {
		t.Fatal(e)
	}
	a()
	slot(both)()
}

// File downloads and the sync worker share a physical drive budget. Pausing
// releases its slot and resuming must reclaim it before allowing any I/O.
func TestTransferGatePause(t *testing.T) {
	s := newSync(t, "copy")
	a, err := os.Open(s.tank)
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	b, err := os.Open(s.dest)
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	ctx, stop := context.WithTimeout(t.Context(), 5*time.Second)
	defer stop()
	download, err := s.s.Transfer(ctx, a)
	if err != nil {
		t.Fatal(err)
	}
	defer download()
	x := syncRun{jobs: s.j, ctx: ctx}
	release, err := x.reserve(&syncRoot{dir: b})
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	full := func() {
		t.Helper()
		short, cancel := context.WithTimeout(ctx, 20*time.Millisecond)
		defer cancel()
		if end, e := s.s.Transfer(short, a); !errors.Is(e, context.DeadlineExceeded) {
			if end != nil {
				end()
			}
			t.Fatalf("third concurrent transfer: %v", e)
		}
	}
	full()
	s.j.pause = make(chan struct{})
	done := make(chan error, 1)
	go func() { done <- x.check() }()
	other, e := s.s.Transfer(ctx, a)
	s.j.mu.Lock()
	close(s.j.pause)
	s.j.pause = nil
	s.j.mu.Unlock()
	if other != nil {
		other()
	}
	if err = <-done; err != nil || e != nil {
		t.Fatal(err, e)
	}
	full()
}
