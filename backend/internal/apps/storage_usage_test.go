package apps

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"oraos/internal/sysexec"
)

func TestStorageUsage(t *testing.T) {
	e := newMoveEnv(t)
	if err := os.WriteFile(filepath.Join(e.appData(t, SystemDisk, "nextcloud"), "gross"), make([]byte, 1<<20), 0o600); err != nil {
		t.Fatal(err)
	}
	got, err := e.s.StorageUsage(t.Context())
	if err != nil || len(got.Apps) != 1 || got.At == 0 {
		t.Fatalf("Speicher = %+v %v", got, err)
	}
	if a := got.Apps[0]; a.ID != "nextcloud" || a.Pool != SystemDisk || a.DataBytes == nil || *a.DataBytes < 1<<20 {
		t.Errorf("App = %+v", a)
	}
	// Eine zweite Messung gleichzeitig würde die Platte doppelt belasten.
	e.s.disk.mu.Lock()
	_, err = e.s.StorageUsage(t.Context())
	e.s.disk.mu.Unlock()
	if status(err) != 409 {
		t.Errorf("gleichzeitig: %v", err)
	}
}

type usageRunner struct {
	sysexec.Runner
	lists int
	full  int
	fail  bool
}

func (r *usageRunner) Run(ctx context.Context, c sysexec.Cmd) (sysexec.Result, error) {
	if c.Program() == sysexec.Zfs && len(c.Args()) > 0 && c.Args()[0] == "list" {
		r.lists++
		if !slices.Equal(c.Args(), sysexec.ZfsListFiles().Args()) {
			r.full++
		}
		if r.fail {
			return sysexec.Result{}, context.DeadlineExceeded
		}
	}
	return r.Runner.Run(ctx, c)
}

func TestStorageUsageSharedMounts(t *testing.T) {
	e := newEnv(t)
	for _, id := range []string{"sonarr", "sabnzbd"} {
		e.mustDone(t)(e.s.Install(t.Context(), admin, InstallInput{CatalogID: id, Pool: "tank"}))
		if err := os.MkdirAll(e.appData(t, "tank", id), 0o750); err != nil {
			t.Fatal(err)
		}
	}
	run := &usageRunner{Runner: e.stor.Run, fail: true}
	e.stor.Run = run
	for i, want := range []int{1, 2, 2} { // Fehler, erneuter Versuch, Cache
		got, err := e.s.StorageUsage(t.Context())
		if err != nil || len(got.Apps) != 2 {
			t.Fatalf("Speicher = %+v %v", got, err)
		}
		for _, app := range got.Apps {
			if (app.DataBytes == nil) != run.fail {
				t.Errorf("Messung %d: %+v", i, app)
			}
		}
		if run.lists != want || run.full != 0 {
			t.Errorf("Messung %d: %d Listen statt %d, davon %d umfangreiche Abfragen", i, run.lists, want, run.full)
		}
		run.fail = false
	}
}
