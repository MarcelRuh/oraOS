package files

import (
	"crypto/sha256"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func (s *syncTest) rescue(q Recovery, phase string) SyncStatus {
	s.t.Helper()
	if err := s.j.Recover(s.ctx, s.a, q); err != nil {
		s.t.Fatal(err)
	}
	return s.wait(phase)
}
func (s *syncTest) inspectRequest() Recovery {
	s.t.Helper()
	if err := os.Mkdir(filepath.Join(s.data, "out"), 0700); err != nil {
		s.t.Fatal(err)
	}
	return Recovery{Revision: s.p.Revision, Path: ".", Prefix: ".", Mode: "inspect", Folder: "/DATA/out", Strategy: "both"}
}

func TestNASRescuePartialAndBinding(t *testing.T) {
	s := newSync(t, "copy")
	second := filepath.Join(s.data, "second")
	if err := os.Mkdir(second, 0700); err != nil {
		t.Fatal(err)
	}
	s.p.Targets = append(s.p.Targets, "/DATA/second")
	s.p.Catalog, s.p.Drill = true, true
	s.save()
	for n := range 102 {
		write(t, filepath.Join(s.tank, fmt.Sprintf("file%d", n)), "a")
	}
	s.run()
	inv, err := s.j.Inventory(s.ctx, "")
	if err != nil || len(inv.Routes) != 2 || inv.Routes[0].DrillFiles != 3 || inv.Routes[1].DrillAt == 0 {
		t.Fatal(inv, err)
	}
	for _, d := range []string{s.tank, second} {
		if err = os.Rename(d, d+".lost"); err != nil {
			t.Fatal(err)
		}
	}
	for n := range 102 {
		write(t, filepath.Join(s.dest, fmt.Sprintf("file%d", n)), "b")
	}
	q := s.inspectRequest()
	for _, dest := range []string{s.p.Source, s.p.Targets[0], s.p.Targets[0] + "/child", "/DATA", "/DATA/out/../out"} {
		bad := q
		bad.Folder = dest
		if s.j.Recover(s.ctx, s.a, bad) == nil {
			t.Fatal("accepted overlapping or ambiguous destination", dest)
		}
	}
	p := s.rescue(q, "done").Rescue
	if p == nil || !p.Verified || p.Files != 1 || p.Bytes != 6 || p.Missing != 102 || !p.SpaceOK || len(p.Offline) != 1 || p.Seconds == 0 {
		t.Fatal(p)
	}
	a, err := s.j.RescuePage(p.Token, 0)
	if err != nil || len(a.Rows) != 100 || !a.More || a.Rows[0].Path != "file0" || !a.Rows[0].DamagedCopy || a.Rows[0].Kind != "missing" {
		t.Fatal(a, err)
	}
	b, err := s.j.RescuePage(p.Token, 100)
	if err != nil || len(b.Rows) != 2 || b.More || b.Rows[1].Path != "file99" {
		t.Fatal(b, err)
	}
	if _, err = s.j.RescuePage("wrong", 0); err == nil {
		t.Fatal("token")
	}
	if _, err = s.j.RescuePage(p.Token, -1); err == nil {
		t.Fatal("offset")
	}
	wr := q
	wr.Mode, wr.Token = "salvage", p.Token
	if s.j.Recover(s.ctx, s.a, wr) == nil {
		t.Fatal("no confirmation")
	}
	wr.Confirm = true
	wr.Strategy = "first"
	if s.j.Recover(s.ctx, s.a, wr) == nil {
		t.Fatal("strategy changed")
	}
	wr.Strategy = q.Strategy
	write(t, filepath.Join(s.dest, "file0"), "a")
	s.rescue(wr, "error")
	if out, _ := os.ReadDir(filepath.Join(s.data, "out")); len(out) != 0 {
		t.Fatal(out)
	}
	p = s.rescue(q, "done").Rescue
	wr.Token = p.Token
	result := s.rescue(wr, "done")
	if result.Copies != 2 || result.Rescue.Missing != 101 {
		t.Fatal(result)
	}
	out := filepath.Join(s.data, "out", filepath.Base(result.Recovered))
	s.check(filepath.Join(out, "bild.png"), "Inhalt")
	s.check(filepath.Join(out, "file0"), "a")
	if _, err = os.Stat(filepath.Join(out, "file1")); !os.IsNotExist(err) {
		t.Fatal(err)
	}
	if s.j.Recover(s.ctx, s.a, wr) == nil {
		t.Fatal("token reused")
	}
	if _, err = s.j.RescuePage(p.Token, 100); err != nil {
		t.Fatal(err)
	}
}

func TestNASRescueHistorical(t *testing.T) {
	s := newSync(t, "copy")
	s.p.Catalog = true
	s.save()
	s.run()
	q := s.inspectRequest()
	p := s.rescue(q, "done").Rescue
	q.At = p.Stamp
	if p.Stamp == 0 {
		t.Fatal(p)
	}
	for time.Now().Unix() == q.At {
		time.Sleep(10 * time.Millisecond)
	}
	write(t, filepath.Join(s.tank, "bild.png"), "new")
	write(t, filepath.Join(s.tank, "newfile"), "later")
	s.run()
	if err := os.Rename(s.tank, s.tank+".lost"); err != nil {
		t.Fatal(err)
	}
	old := s.rescue(q, "done").Rescue
	if old.Files != 1 || old.Missing != 0 || old.Stamp != q.At {
		t.Fatal(old)
	}
	q.Mode, q.Token, q.Confirm = "salvage", old.Token, true
	result := s.rescue(q, "done")
	out := filepath.Join(s.data, "out", filepath.Base(result.Recovered))
	s.check(filepath.Join(out, "bild.png"), "Inhalt")
	if _, err := os.Stat(filepath.Join(out, "newfile")); !os.IsNotExist(err) {
		t.Fatal(err)
	}
	s.check(filepath.Join(s.dest, "bild.png"), "new")
	q.Mode, q.Token, q.Confirm, q.At = "inspect", "", false, p.Stamp-1
	s.rescue(q, "error")
	q.At = 0
	if latest := s.rescue(q, "done").Rescue; latest.Files != 2 || latest.Stamp <= p.Stamp {
		t.Fatal(latest)
	}
	s.p.Catalog = false
	s.save()
	db, _ := s.s.Store.SyncHistory(s.ctx)
	var n int
	if err := db.QueryRow("SELECT count(*) FROM sync_snapshots").Scan(&n); err != nil || n != 0 {
		t.Fatal(err, n)
	}
}

func TestNASRescueManifestAndDrill(t *testing.T) {
	s := newSync(t, "copy")
	s.p.Drill = true
	if s.p.validate() == nil {
		t.Fatal("no catalog")
	}
	s.p.Catalog, s.p.Portable = true, true
	if s.p.validate() == nil {
		t.Fatal("portable on local folder")
	}
	s.p.Portable = false
	s.save()
	s.run()
	s.action("verify", "")
	if st := s.wait("done"); st.proofs[s.p.Targets[0]].count != 1 {
		t.Fatal("no sample during verification", st.proofs)
	}
	r, err := s.s.localSyncRoot(s.ctx, s.p.Targets[0], false, false)
	if err != nil {
		t.Fatal(err)
	}
	defer r.dir.Close()
	x := syncRun{ctx: s.ctx, jobs: s.j, roots: syncRoots{r, r, r}}
	tree, err := x.scan(2)
	if err != nil {
		t.Fatal(err)
	}
	x.trees = []syncTree{tree}
	m, err := x.snapshot()
	if err != nil {
		t.Fatal(err)
	}
	if err = m.publish(s.ctx, r); err != nil {
		t.Fatal(err)
	}
	bin, err := r.bin(false)
	if err != nil {
		t.Fatal(err)
	}
	defer bin.Close()
	if _, err = readManifest(s.ctx, bin, catalogName, strings.Repeat("0", 64)); err == nil {
		t.Fatal("wrong proof")
	}
	p := &selection{RescuePreview: &RescuePreview{}, files: syncTree{}, origins: map[string]int{}, sum: sha256.New(), damaged: map[string]bool{}, missing: map[string]inventoryFile{}}
	if err = x.fromPortable(m.digest, p); err != nil || p.Files != 1 || p.Missing != 0 || p.Stamp != m.stamp || !p.Verified {
		t.Fatal(err, p)
	}
	write(t, filepath.Join(s.dest, "bild.png"), "Broken")
	if err = x.trial(r, "bild.png", tree["bild.png"]); err == nil {
		t.Fatal("drill missed corruption")
	}
	file := filepath.Join(s.dest, TrashDir, catalogName)
	if err = os.Remove(file); err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(file, []byte("unrelated"), 0600); err != nil {
		t.Fatal(err)
	}
	if m.publish(s.ctx, r) == nil {
		t.Fatal("overwrote unrelated data")
	}
	s.check(file, "unrelated")
	if err = os.Remove(file); err != nil {
		t.Fatal(err)
	}
	if err = os.Symlink(filepath.Join(s.dest, "bild.png"), file); err != nil {
		t.Fatal(err)
	}
	if m.publish(s.ctx, r) == nil {
		t.Fatal("replaced link")
	}
	if _, err = readManifest(s.ctx, bin, catalogName, m.digest); err == nil {
		t.Fatal("read link")
	}
	s.check(filepath.Join(s.dest, "bild.png"), "Broken")
}

func TestNASRescueReminders(t *testing.T) {
	p := SyncPlan{WarnDays: 2, Remind: true}
	d := Destination{Seen: 1000}
	for i, expected := range []bool{false, false, true, false, true, false, true} {
		_, warn := checkReminder(&d, p, false, 1000+86400*int64(i))
		if warn != expected {
			t.Fatalf("day %d: %+v", i, d)
		}
	}
	if _, warn := checkReminder(&d, p, true, 700000); warn || d.Missing || d.LastReminder != 0 {
		t.Fatal(d)
	}
	p.Remind = false
	checkReminder(&d, p, false, 900000)
	if _, warn := checkReminder(&d, p, false, 1200000); warn {
		t.Fatal(d)
	}
}

func TestNASRescueRetention(t *testing.T) {
	s := newSync(t, "copy")
	db, err := s.s.Store.SyncHistory(s.ctx)
	if err != nil {
		t.Fatal(err)
	}
	tx, err := db.BeginTx(s.ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	m := manifest{data: []byte("test"), digest: "test"}
	for i := int64(1); i <= 32; i++ {
		m.stamp = i
		if err = m.save(s.ctx, tx, "plan-a"); err != nil {
			t.Fatal(err)
		}
	}
	m.stamp = 1
	if err = m.save(s.ctx, tx, "plan-b"); err != nil {
		t.Fatal(err)
	}
	var n, first int
	if err = tx.QueryRow("SELECT count(*),min(stamp) FROM sync_snapshots WHERE plan='plan-a'").Scan(&n, &first); err != nil || n != 30 || first != 3 {
		t.Fatal(n, first, err)
	}
	if err = tx.QueryRow("SELECT count(*) FROM sync_snapshots WHERE plan='plan-b'").Scan(&n); err != nil || n != 1 {
		t.Fatal(n, err)
	}
}

func TestSyncBufferedTrial(t *testing.T) {
	s := newSync(t, "copy")
	s.p.Catalog, s.p.Drill, s.p.FullDrill = true, true, true
	s.save()
	// Crossing the scratch-file boundary triggers a nested read while
	// the next input block is still in use. Its bytes must survive.
	large := strings.Repeat("a", 16<<20) + strings.Repeat("b", syncBufferSize) + "tail"
	write(t, filepath.Join(s.tank, "large"), large)
	write(t, filepath.Join(s.tank, "empty"), "")
	st := s.run()
	if st.proofs[s.p.Targets[0]].count != 3 {
		t.Fatal(st.proofs)
	}
	s.check(filepath.Join(s.dest, "large"), large)
	s.check(filepath.Join(s.dest, "empty"), "")
}

func TestSyncBufferedLength(t *testing.T) {
	buf := make([]byte, 3)
	var dst strings.Builder
	if err := copyExact(&dst, strings.NewReader("123456"), 4, buf); err != nil || dst.String() != "1234" {
		t.Fatal(dst.String(), err)
	}
	if err := copyExact(io.Discard, strings.NewReader("abc"), 4, buf); err != io.ErrUnexpectedEOF {
		t.Fatalf("short input: %v", err)
	}
}

func TestNASRescueBlockTrial(t *testing.T) {
	tmp, err := os.CreateTemp(t.TempDir(), "trial")
	if err != nil {
		t.Fatal(err)
	}
	defer tmp.Close()
	h, expected := sha256.New(), sha256.New()
	w := trialWriter{ctx: t.Context(), tmp: tmp, digest: h}
	for i := range 19 {
		b := make([]byte, 1<<20)
		b[0] = byte(i)
		expected.Write(b)
		if _, err = w.Write(b); err != nil {
			t.Fatal(err)
		}
	}
	if err = w.verify(); err != nil {
		t.Fatal(err)
	}
	st, err := tmp.Stat()
	if err != nil || st.Size() > 16<<20 || string(expected.Sum(nil)) != string(h.Sum(nil)) {
		t.Fatal("scratch block reuse", err)
	}
}
