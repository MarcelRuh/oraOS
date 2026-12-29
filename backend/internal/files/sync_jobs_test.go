package files

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/unix"
	"oraos/internal/plans"
	"oraos/internal/storage"
)

func TestSyncDiskErrors(t *testing.T) {
	if _, err := syncDisk("@backup:offline"); code(err) != "sync_offline" || !strings.Contains(syncError(err), "erneut verbinden") {
		t.Fatalf("offline disk: %v", err)
	}
	for _, tc := range []struct {
		op   string
		err  error
		want string
	}{
		{"write", unix.EIO, "Schreibfehler am Ziel"},
		{"sync", unix.EIO, "Schreibfehler am Ziel"},
		{"read", unix.EREMOTEIO, "Lesefehler"},
		{"read", unix.EIO, "Lesefehler"},
		{"open", unix.EIO, "Ein-/Ausgabefehler"},
		{"open", unix.ENODEV, "erneut verbinden"},
		{"open", unix.ENXIO, "erneut verbinden"},
		{"stat", unix.ESTALE, "erneut verbinden"},
		{"open", unix.ENOMEDIUM, "erneut verbinden"},
		{"write", unix.EROFS, "schreibgeschützt"},
		{"write", unix.ENOSPC, "freier Speicherplatz"},
		{"open", unix.EACCES, "Zugriff wurde verweigert"},
	} {
		t.Run(tc.op+"/"+tc.err.Error(), func(t *testing.T) {
			err := fmt.Errorf("private: %w", &os.PathError{Op: tc.op, Path: "secret", Err: tc.err})
			got := syncError(err)
			if !strings.Contains(got, tc.want) || strings.Contains(got, "private") || strings.Contains(got, "secret") {
				t.Errorf("syncError = %q, want %q without internal details", got, tc.want)
			}
		})
	}
}

type syncTest struct {
	*env
	t    *testing.T
	a    plans.Actor
	j    *SyncJobs
	p    SyncPlan
	ctx  context.Context
	dest string
}

func newSync(t *testing.T, mode string) *syncTest {
	t.Helper()
	e, a := newLinkEnv(t)
	dest := filepath.Join(e.data, "copies")
	if err := os.Mkdir(dest, 0750); err != nil {
		t.Fatal(err)
	}
	j := &SyncJobs{Folders: &FolderJobs{Files: e.s, Context: t.Context()}}
	p := SyncPlan{Revision: "0", Source: "/tank", Targets: []string{"/DATA/copies"}, Time: "03:00", Mode: mode}
	st := &syncTest{e, t, a, j, p, t.Context(), dest}
	st.save()
	return st
}
func (s *syncTest) save() {
	s.t.Helper()
	if err := s.j.Save(s.ctx, s.a, s.p); err != nil {
		s.t.Fatal(err)
	}
	s.p = s.view().Plan
}
func (s *syncTest) view() SyncView {
	s.t.Helper()
	v, err := s.j.View(s.ctx)
	if err != nil {
		s.t.Fatal(err)
	}
	return v
}
func (s *syncTest) wait(want string) SyncStatus {
	s.t.Helper()
	end := time.Now().Add(20 * time.Second)
	for s.j.Running() && time.Now().Before(end) {
		time.Sleep(time.Millisecond)
	}
	st := s.view().Status
	if st.Phase != want {
		s.t.Fatalf("want %s, got %+v", want, st)
	}
	return st
}
func (s *syncTest) action(name, token string) {
	s.t.Helper()
	if err := s.j.Action(s.ctx, s.a, name, s.p.Revision, token); err != nil {
		s.t.Fatal(err)
	}
}
func (s *syncTest) preview() SyncStatus {
	s.t.Helper()
	s.action("preview", "")
	return s.wait("ready")
}
func (s *syncTest) run() SyncStatus {
	s.t.Helper()
	s.action("run", s.preview().Token)
	return s.wait("done")
}
func (s *syncTest) check(file, want string) {
	s.t.Helper()
	b, err := os.ReadFile(file)
	if err != nil || string(b) != want {
		s.t.Fatalf("%s = %q, %v; want %q", file, b, err, want)
	}
}
func TestSyncCopyMultipleAndPreview(t *testing.T) {
	s := newSync(t, "copy")
	second := filepath.Join(s.data, "second")
	if err := os.Mkdir(second, 0755); err != nil {
		t.Fatal(err)
	}
	s.p.Targets = append(s.p.Targets, "/DATA/second")
	s.save()
	write(t, filepath.Join(s.tank, "media", "movie"), "film")
	write(t, filepath.Join(s.dest, "old"), "bleibt")
	st := s.preview()
	if st.Token == "" || st.Copies != 4 || st.Total != 6 || st.Deletes != 0 {
		t.Fatal(st)
	}
	if _, err := os.Stat(filepath.Join(s.dest, "media")); !os.IsNotExist(err) {
		t.Fatal("preview mutated destination")
	}
	if code(s.j.Action(s.ctx, s.a, "run", s.p.Revision, "wrong")) != "sync_stale" {
		t.Fatal("missing preview guard")
	}
	s.action("run", st.Token)
	st = s.wait("done")
	if st.Transferred != st.Bytes || st.Done != st.Total {
		t.Fatal(st)
	}
	if err := s.j.Action(s.ctx, s.a, "run", s.p.Revision, st.Token); err == nil {
		t.Fatal("replay")
	}
	s.check(filepath.Join(s.dest, "old"), "bleibt")
	for _, dir := range []string{s.dest, second} {
		s.check(filepath.Join(dir, "media", "movie"), "film")
	}
	if st = s.run(); st.Total != 0 {
		t.Fatal(st)
	}
	// Same size and timestamp but different content.
	file := filepath.Join(s.dest, "bild.png")
	fi, _ := os.Stat(file)
	write(t, file, "INHALT")
	if err := os.Chtimes(file, fi.ModTime(), fi.ModTime()); err != nil {
		t.Fatal(err)
	}
	if st = s.run(); st.Copies != 1 {
		t.Fatal(st)
	}
	s.check(file, "Inhalt")
	j := &SyncJobs{Folders: s.j.Folders}
	v, err := j.View(t.Context())
	if err != nil || v.Plan.Revision != s.p.Revision || v.Status.Phase != "done" {
		t.Fatal(v, err)
	}
}

func TestSyncMirrorSafety(t *testing.T) {
	s := newSync(t, "mirror")
	extra := filepath.Join(s.dest, "extra")
	if err := os.Mkdir(extra, 0755); err != nil {
		t.Fatal(err)
	}
	keep := filepath.Join(extra, "keep")
	write(t, keep, "safe")
	st := s.preview()
	if st.Deletes != 2 {
		t.Fatal(st)
	}
	write(t, keep, "new")
	s.action("run", st.Token)
	s.wait("error")
	s.check(keep, "new")
	if err := os.Remove(filepath.Join(s.tank, "bild.png")); err != nil {
		t.Fatal(err)
	}
	s.action("preview", "")
	s.wait("error")
	s.check(keep, "new")
	write(t, filepath.Join(s.tank, "data"), "x")
	st = s.run()
	if st.Deletes != 2 {
		t.Fatal(st)
	}
	if _, err := os.Stat(extra); !os.IsNotExist(err) {
		t.Fatal(err)
	}
	write(t, filepath.Join(s.dest, "important"), "OK")
	st = s.preview()
	if err := os.Rename(s.tank, s.tank+".original"); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(s.tank, 0755); err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(s.tank, "data"), "x")
	s.action("run", st.Token)
	s.wait("error")
	s.check(filepath.Join(s.dest, "important"), "OK")
}

func TestSyncBothConflict(t *testing.T) {
	s := newSync(t, "both")
	a, b := filepath.Join(s.tank, "bild.png"), filepath.Join(s.dest, "bild.png")
	write(t, filepath.Join(s.dest, "new"), "back")
	s.run()
	s.check(filepath.Join(s.tank, "new"), "back")
	write(t, b, "right")
	s.j = &SyncJobs{Folders: s.j.Folders}
	s.run()
	s.check(a, "right")
	write(t, a, "left")
	s.run()
	s.check(b, "left")
	write(t, b, "right2")
	write(t, a, "left2")
	st := s.run()
	if st.Conflicts != 1 || st.Copies != 0 {
		t.Fatal(st)
	}
	s.check(a, "left2")
	s.check(b, "right2")
	if err := os.Remove(b); err != nil {
		t.Fatal(err)
	}
	s.run()
	s.check(b, "left2")
}

func TestSyncLinksOverlapAndOffline(t *testing.T) {
	s := newSync(t, "mirror")
	for _, dir := range []string{"/tank", "/tank/media", "/DATA/AppData", "/DATA", "/DATA/copies/..", "/DATA/.zfs", "@backup:offline"} {
		p := s.p
		p.Targets = []string{dir}
		if err := s.j.Save(s.ctx, s.a, p); err == nil {
			t.Fatalf("accepted %s", dir)
		}
	}
	if err := os.Symlink(s.outside, filepath.Join(s.dest, "media")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(s.outside, filepath.Join(s.tank, "private")); err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(s.tank, "media", "secret.txt"), "replacement")
	write(t, filepath.Join(s.dest, "private"), "save")
	st := s.run()
	if st.Conflicts != 2 {
		t.Fatal(st)
	}
	s.check(filepath.Join(s.dest, "private"), "save")
	s.check(filepath.Join(s.outside, "secret.txt"), "geheim")
}
func TestSyncDistribution(t *testing.T) {
	f := func(size int64) syncEntry { return syncEntry{fileRef: fileRef{size: size}, kind: "file", hash: "new"} }
	p := SyncPlan{Mode: "copy", Spread: true}
	trees := []syncTree{{"a": f(4), "b": f(6), "c": f(3)}, {"c": f(3)}, {}}
	b, err := planSync(p, trees, []int64{0, 4, 6}, nil)
	if err != nil || len(b.ops) != 2 || b.ops[0].to != 2 || b.ops[1].to != 1 {
		t.Fatal(b, err)
	}
	if _, err = planSync(p, trees, []int64{0, 5, 5}, nil); code(err) != "sync_full" {
		t.Fatal(err)
	}
}

func TestSyncHeldPlanDoesNotReconnect(t *testing.T) {
	s := newSync(t, "copy")
	s.j.Reconnect = func(context.Context, []string) {
		t.Fatal("reconnecting a suspended plan")
	}
	c := s.j.cfg
	c.Plan.Held = true
	c.Plan.OnConnect = true
	c.Plan.Targets = []string{"@backup:offline"}
	if err := s.j.tickPlan(s.ctx, time.Now(), c); err != nil {
		t.Fatal(err)
	}
}

func TestSyncIdleTick(t *testing.T) {
	s := newSync(t, "copy")
	j := s.j
	calls := 0
	j.Folders.Location = func(context.Context) *time.Location {
		calls++
		return time.UTC
	}
	now := time.Date(time.Now().Year()+1, 1, 1, 2, 59, 0, 0, time.UTC)
	tick := func(want int) {
		t.Helper()
		if err := j.tick(s.ctx, now); err != nil {
			t.Fatal(err)
		}
		if calls != want {
			t.Fatalf("time zone lookups = %d, want %d", calls, want)
		}
	}
	tick(0)
	if j.cleanupAfter.IsZero() {
		t.Fatal("idle tick skipped trash cleanup")
	}
	second := j.cfg
	second.Plan.Revision = "second"
	second.Plan.Daily = true
	second.Plan.Held = true
	j.others = []syncSettings{second}
	tick(0)
	j.others[0].Plan.Held = false
	tick(1)
	j.others[0].Review = true
	tick(1)
	j.cfg.Plan.WarnDays = 1
	tick(1)
	if !j.nextWatch.After(now) {
		t.Fatal("idle tick skipped disk reminder")
	}
}

func TestSyncSchedule(t *testing.T) {
	s := newSync(t, "copy")
	s.p.Daily = true
	s.save()
	now := time.Date(time.Now().Year()+1, 1, 1, 2, 59, 0, 0, time.UTC)
	if err := s.j.tick(s.ctx, now); err != nil || s.view().Status.Phase != "idle" {
		t.Fatal(err)
	}
	if err := s.j.tick(s.ctx, now.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	s.wait("done")
	file := filepath.Join(s.tank, "bild.png")
	write(t, file, "zweiter Lauf")
	s.j = &SyncJobs{Folders: s.j.Folders}
	if err := s.j.tick(s.ctx, now.Add(2*time.Minute)); err != nil {
		t.Fatal(err)
	}
	s.wait("done")
	s.check(filepath.Join(s.dest, "bild.png"), "Inhalt")
	if err := s.j.tick(s.ctx, now.Add(25*time.Hour)); err != nil {
		t.Fatal(err)
	}
	s.wait("done")
	s.check(filepath.Join(s.dest, "bild.png"), "zweiter Lauf")
}

func TestSyncPauseResumeCancel(t *testing.T) {
	s := newSync(t, "copy")
	// Start with the mutex held so the worker first observes a pause.
	s.j.mu.Lock()
	err := s.j.start(s.ctx, s.a, "preview", "")
	s.j.pause = make(chan struct{})
	s.j.status.Phase = "paused"
	s.j.mu.Unlock()
	if err != nil {
		t.Fatal(err)
	}
	if s.view().Status.Phase != "paused" || !s.j.Running() {
		t.Fatal("pause")
	}
	if err = s.j.Save(s.ctx, s.a, s.p); code(err) != "sync_busy" {
		t.Fatal(err)
	}
	s.action("resume", "")
	st := s.wait("ready")
	s.j.mu.Lock()
	err = s.j.start(s.ctx, s.a, "run", "")
	s.j.pause = make(chan struct{})
	s.j.status.Phase = "paused"
	s.j.mu.Unlock()
	if err != nil || st.Token == "" {
		t.Fatal(err)
	}
	s.action("cancel", "")
	s.wait("cancelled")
	if _, err = os.Stat(filepath.Join(s.dest, "bild.png")); !os.IsNotExist(err) {
		t.Fatal("cancel")
	}
	s.run()
}

func TestSyncBothMountedChild(t *testing.T) {
	s := newSync(t, "both")
	if err := os.Mkdir(filepath.Join(s.dest, "media"), 0750); err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(s.dest, "media", "movie"), "video")
	s.run()
	s.check(filepath.Join(s.tank, "media", "movie"), "video")
	st := s.preview()
	s.s.Datasets = func(context.Context) ([]storage.Dataset, error) {
		return []storage.Dataset{{Name: "tank", Mountpoint: "/tank"}, {Name: "tank/media", Offline: "/tank/media"}}, nil
	}
	s.action("run", st.Token)
	s.wait("error")
	s.check(filepath.Join(s.dest, "media", "movie"), "video")
}

func TestSyncMirrorBlockedChild(t *testing.T) {
	s := newSync(t, "mirror")
	extra := filepath.Join(s.dest, "extra")
	if err := os.Mkdir(extra, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(s.outside, filepath.Join(extra, "stay")); err != nil {
		t.Fatal(err)
	}
	p := s.preview()
	if p.Deletes != 0 || p.Conflicts != 1 {
		t.Fatal(p)
	}
	s.action("run", p.Token)
	s.wait("done")
	if _, err := os.Lstat(filepath.Join(extra, "stay")); err != nil {
		t.Fatal(err)
	}
}

func TestSyncNoImmediateDaily(t *testing.T) {
	s := newSync(t, "mirror")
	s.p.Daily = true
	s.p.Time = "00:00"
	s.save()
	if err := s.j.tick(s.ctx, time.Now()); err != nil {
		t.Fatal(err)
	}
	if st := s.wait("idle"); st.Done != 0 {
		t.Fatal(st)
	}
}

func TestSyncDestinationChangedDuringTransfer(t *testing.T) {
	for _, mode := range []string{"copy", "mirror"} {
		t.Run(mode, func(t *testing.T) {
			s := newSync(t, mode)
			name := "bild.png"
			if mode == "mirror" {
				name = "extra"
			}
			file := filepath.Join(s.dest, name)
			write(t, file, "alt")
			old, err := os.Stat(file)
			if err != nil {
				t.Fatal(err)
			}
			roots, err := s.s.syncRoots(s.ctx, s.p)
			if err != nil {
				t.Fatal(err)
			}
			defer roots.close()
			x := syncRun{ctx: s.ctx, jobs: s.j, roots: roots}
			for i := range roots {
				tree, err := x.scan(i)
				if err != nil {
					t.Fatal(err)
				}
				x.trees = append(x.trees, tree)
			}
			b, err := planSync(s.p, x.trees, []int64{0, 100}, nil)
			if err != nil {
				t.Fatal(err)
			}
			// Another writer may preserve both size and modification time.
			time.Sleep(10 * time.Millisecond)
			write(t, file, "neu")
			if err = os.Chtimes(file, old.ModTime(), old.ModTime()); err != nil {
				t.Fatal(err)
			}
			if err = x.apply(s.p, b); err == nil {
				t.Error("changed destination must stop the operation")
			}
			s.check(file, "neu")
		})
	}
}

func TestSyncPausedTimeExcluded(t *testing.T) {
	ctx := t.Context()
	s := newSync(t, "copy")
	j := s.j
	j.phase = "copying"
	j.status = SyncStatus{Phase: "copying", Bytes: 100}
	j.copying = time.Now().Add(-time.Hour)
	_, j.cancel = context.WithCancel(ctx)
	defer j.cancel()
	s.action("pause", "")
	// Move the beginning of the pause back without sleeping in the test.
	j.pausedAt = time.Now().Add(-time.Hour + time.Second)
	s.action("resume", "")
	j.advance(50)
	if eta := s.view().Status.ETA; eta > 5 {
		t.Fatalf("pause counted towards remaining time: %ds", eta)
	}
}

func TestSyncRecheckAfterPause(t *testing.T) {
	s := newSync(t, "mirror")
	roots, err := s.s.syncRoots(s.ctx, s.p)
	if err != nil {
		t.Fatal(err)
	}
	defer roots.close()
	x := syncRun{ctx: s.ctx, jobs: s.j, roots: roots}
	tree, err := x.scan(0)
	if err != nil {
		t.Fatal(err)
	}
	x.trees = []syncTree{tree}
	var verified time.Time
	if err := x.beforeRemoval(s.p, &verified); err != nil {
		t.Fatal(err)
	}
	_, s.j.cancel = context.WithCancel(s.ctx)
	defer s.j.cancel()
	s.action("pause", "")
	if err := os.Remove(filepath.Join(s.tank, "bild.png")); err != nil {
		t.Fatal(err)
	}
	s.action("resume", "")
	if err := x.beforeRemoval(s.p, &verified); err == nil {
		t.Fatal("missing source after pause")
	}
}

func TestSyncMirrorPreviewPrioritizesDeletes(t *testing.T) {
	b := syncBatch{}
	for range 201 {
		b.ops = append(b.ops, syncOp{"copy", "new", 0, 1})
	}
	b.ops = append(b.ops, syncOp{"delete", "extra", 1, 1})
	var st SyncStatus
	b.describe(SyncPlan{Source: "/tank", Targets: []string{"/copies"}}, []syncTree{{}, {}}, &st)
	if !st.Truncated || len(st.Items) != 200 || st.Items[0].Action != "delete" || st.Items[0].Path != "extra" || st.Total != 202 || st.Deletes != 1 || st.Copies != 201 {
		t.Fatal("preview must show planned deletions and count all operations")
	}
	if b.ops[201].action != "delete" {
		t.Fatal("preview changed execution order")
	}
}
