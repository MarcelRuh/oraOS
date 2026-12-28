package files

import (
	"crypto/rand"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestNASIndependent(t *testing.T) {
	a, b := "@backup:"+strings.Repeat("a", 32), "@backup:"+strings.Repeat("b", 32)
	p := SyncPlan{Mode: "copy", Source: "/tank", Targets: []string{a, b}, Catalog: true, OnConnect: true, Independent: true, Time: "03:00", Rules: []CopyRule{{".", 2}, {"Fotos", 3}}}
	if err := p.validate(); err != nil {
		t.Fatal(err)
	}
	c := syncSettings{Plan: p, Keys: []string{"source", a, b}, Connection: "boot/-/34"}
	v, s, err := c.online()
	if err != nil || len(s) != 1 || s[0] != a || v.Keys[1] != b || v.Plan.Targets[0] != b || v.Plan.copiesFor("x") != 1 || v.Plan.copiesFor("Fotos/A") != 2 || c.Plan.Rules[0].Copies != 2 {
		t.Fatal(err, v, s)
	}
	if newMount("boot/12/34", c.Connection) || !newMount(c.Connection, "boot/44/34") {
		t.Fatal("mount trigger")
	}
	c.Connection = "boot/-/-"
	if _, _, err = c.online(); err == nil {
		t.Fatal("all missing")
	}
	p.Mode = "mirror"
	if p.validate() == nil {
		t.Fatal("mirror")
	}
}
func TestNASContentGuard(t *testing.T) {
	s := newSync(t, "copy")
	s.p.Quick = true
	s.save()
	file := filepath.Join(s.tank, "report")
	original := strings.Repeat("text ", 1000)
	write(t, file, original)
	s.run()
	data := make([]byte, 4096)
	rand.Read(data)
	write(t, file, string(data))
	s.j.mu.Lock()
	err := s.j.start(s.ctx, s.a, "auto", "")
	s.j.mu.Unlock()
	if err != nil {
		t.Fatal(err)
	}
	st := s.wait("error")
	if !st.Guarded || st.Suspicious != 1 || !s.view().Review {
		t.Fatal(st)
	}
	s.check(filepath.Join(s.dest, "report"), original)
	v := s.preview()
	if v.Suspicious != 1 || !v.Guarded || len(v.SuspiciousPaths) != 1 || v.SuspiciousPaths[0] != "report" {
		t.Fatal(v)
	}
	s.action("run", v.Token)
	s.wait("done")
	s.check(filepath.Join(s.dest, "report"), string(data))
	if contentProfile(append([]byte("%PDF-"), data...)) != structured {
		t.Fatal("PDF")
	}
}
func TestNASCombinedRecovery(t *testing.T) {
	s := newSync(t, "copy")
	second := filepath.Join(s.data, "second")
	out := filepath.Join(s.data, "out")
	for _, d := range []string{second, out, filepath.Join(s.tank, "photos")} {
		if err := os.Mkdir(d, 0700); err != nil {
			t.Fatal(err)
		}
	}
	s.p.Targets = append(s.p.Targets, "/DATA/second")
	s.p.Catalog = true
	s.save()
	write(t, filepath.Join(s.tank, "photos/a"), "a")
	write(t, filepath.Join(s.tank, "other"), "b")
	s.run()
	inv, err := s.j.Inventory(s.ctx, "photos/a")
	if err != nil || len(inv.Matches) != 2 {
		t.Fatal(inv, err)
	}
	var q Recovery
	for _, m := range inv.Matches {
		if m.Target == "/DATA/copies" {
			q = Recovery{Revision: m.Revision, Target: m.Target, Stamp: m.Stamp, Path: ".", Prefix: ".", Mode: "merge", Folder: "/DATA/out", Confirm: true}
		}
	}
	write(t, filepath.Join(s.dest, "photos/a"), "bad")
	write(t, filepath.Join(second, "other"), "lost")
	if err = os.Rename(s.tank, s.tank+".gone"); err != nil {
		t.Fatal(err)
	}
	if err = s.j.Recover(s.ctx, s.a, q); err != nil {
		t.Fatal(err)
	}
	result := filepath.Join(out, filepath.Base(s.wait("done").Recovered))
	s.check(filepath.Join(result, "photos/a"), "a")
	s.check(filepath.Join(result, "other"), "b")
	q.Mode, q.Folder, q.Confirm = "heal", "", false
	if s.j.Recover(s.ctx, s.a, q) == nil {
		t.Fatal("no confirmation")
	}
	q.Confirm = true
	if err = s.j.Recover(s.ctx, s.a, q); err != nil {
		t.Fatal(err)
	}
	if st := s.wait("done"); st.Copies != 1 || st.Total != st.Done {
		t.Fatal(st)
	}
	s.check(filepath.Join(s.dest, "photos/a"), "a")
	write(t, filepath.Join(s.dest, "other"), "corrupt")
	if err = s.j.Recover(s.ctx, s.a, q); err != nil {
		t.Fatal(err)
	}
	s.wait("error")
	s.check(filepath.Join(s.dest, "other"), "corrupt")
	q.Mode, q.Folder = "merge", "/DATA/out"
	if err = s.j.Recover(s.ctx, s.a, q); err != nil {
		t.Fatal(err)
	}
	s.wait("error")
	if entries, err := os.ReadDir(out); err != nil || len(entries) != 1 {
		t.Fatal(entries, err)
	}
	q.Mode, q.Stamp, q.Target, q.Disks = "emergency", 0, "", []string{"/DATA/copies"}
	if s.j.Recover(s.ctx, s.a, q) == nil {
		t.Fatal("local source in emergency")
	}
}

func TestNASHeatAndUSB(t *testing.T) {
	dir := t.TempDir()
	for z, typ := range []string{"cpu-thermal", "other"} {
		p := filepath.Join(dir, []string{"thermal_zone0", "thermal_zone1"}[z])
		if err := os.Mkdir(p, 0700); err != nil {
			t.Fatal(err)
		}
		write(t, filepath.Join(p, "type"), typ)
		write(t, filepath.Join(p, "temp"), []string{"76000", "95000"}[z])
	}
	if n, reason := (loadSample{heat: processorTemp(dir)}).cap(loadSample{}); n != 8 || reason != "heat" {
		t.Fatal(n, reason)
	}
	if n, _ := (loadSample{heat: 83000, ramLow: true}).cap(loadSample{}); n != 2 {
		t.Fatal(n)
	}
	before := usbSample{target: "usb", busy: 10, sectors: 10, known: true, errors: 3}
	after := usbSample{busy: 20010, sectors: 131082, known: true, errors: 5}
	if w := before.warning(after); !w.Slow || w.Errors != 2 || w.Target != "usb" {
		t.Fatal(w)
	}
	after.busy = 2000
	after.known = false
	if w := before.warning(after); w.Slow || w.Errors > 0 {
		t.Fatal(w)
	}
	s := newSync(t, "copy")
	s.p.PowerSave = true
	if s.p.validate() == nil {
		t.Fatal("requires eject")
	}
}
