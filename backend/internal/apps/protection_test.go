package apps

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"oraos/internal/backupcrypt"
	"oraos/internal/store"
	"oraos/internal/sysexec"
)

// Simuliert eine installierte App mit einer Image-ID je Dienst. Die
// bisherige Version muss vom Container stammen, nicht vom beweglichen Tag.
type protectionRunner struct {
	next      sysexec.Runner
	entries   []psEntry
	digests   map[string]string
	commands  []string
	overrides []map[string]string
	failPull  bool
}

func (r *protectionRunner) Run(ctx context.Context, c sysexec.Cmd) (sysexec.Result, error) {
	a := c.Args()
	if c.Program() != sysexec.Docker {
		return r.next.Run(ctx, c)
	}
	if err := sysexec.Authorize(ctx, c); err != nil {
		return sysexec.Result{}, err
	}
	switch {
	case len(a) == 5 && a[0] == "container" && a[1] == "inspect":
		return sysexec.Result{Stdout: []byte("sha256:" + a[4])}, nil
	case len(a) == 5 && a[0] == "image" && a[1] == "inspect" && r.digests[a[4]] != "":
		b, err := json.Marshal(localImage{RepoDigests: []string{r.digests[a[4]]}})
		return sysexec.Result{Stdout: b}, err
	case len(a) > 7 && a[0] == "compose":
		switch a[7] {
		case "ps":
			if !slices.Contains(a, "--no-trunc") {
				return sysexec.Result{}, fmt.Errorf("gekürzte Container-IDs")
			}
			b, err := json.Marshal(r.entries)
			return sysexec.Result{Stdout: b}, err
		case "stop", "start", "pull", "up":
			r.commands = append(r.commands, a[7])
		case "--file":
			b, err := os.ReadFile(a[8])
			if err != nil {
				return sysexec.Result{}, err
			}
			images, _, err := composeImages(b, "nextcloud")
			if err != nil {
				return sysexec.Result{}, err
			}
			r.overrides = append(r.overrides, images)
			if a[9] == "up" && !slices.Contains(a, "never") {
				return sysexec.Result{}, fmt.Errorf("ungewollter Pull beim Start")
			}
			if a[9] == "pull" && r.failPull {
				return sysexec.Result{}, fmt.Errorf("Registry nicht erreichbar")
			}
			if (len(r.overrides) == 1 && a[9] != "pull") || (len(r.overrides) == 2 && a[9] != "up") {
				return sysexec.Result{}, fmt.Errorf("unerwarteter Befehl %v", a)
			}
			return sysexec.Result{}, nil
		}
	}
	return r.next.Run(ctx, c)
}

func TestUpdateProtection(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	const id = "nextcloud"
	e.mustDone(t)(e.s.Install(ctx, admin, InstallInput{CatalogID: id, Pool: "tank", Settings: settingsFor[id]}))
	ds, err := e.stor.Dataset(ctx, "tank/appdata/"+id)
	if err != nil {
		t.Fatal(err)
	}
	data := e.s.hostPath(ds.Mountpoint)
	putLive(t, data, "alt")
	raw, err := e.s.composeConfig(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	images, _, err := composeImages(raw, id)
	if err != nil || len(images) < 2 {
		t.Fatalf("Dienste: %v, %v", images, err)
	}
	r := &protectionRunner{next: e.s.Run, digests: map[string]string{}}
	pins := map[string]string{}
	for name, ref := range images {
		cid := fmt.Sprintf("%064x", len(r.entries)+1)
		r.entries = append(r.entries, psEntry{ID: cid, Service: name, State: "running", Image: ref})
		repo, _, _ := strings.Cut(ref, ":")
		pins[name] = repo + "@sha256:" + cid
		r.digests["sha256:"+cid] = pins[name]
	}
	e.s.Run = r
	folder := "@backup:fehlt"
	dest := t.TempDir()
	e.s.UpdateFolder = func(context.Context) (string, error) { return folder, nil }
	e.s.EnsureFolder = func(context.Context, string, bool) (string, error) { return dest, nil }

	// Unverfügbares Ziel: auch der automatische Auftrag darf nichts ändern.
	job := e.finish(t)(e.s.Action(ctx, SystemActor, id, "update"))
	if job.State != store.JobFailed || len(r.commands) > 0 {
		t.Fatalf("Ziel fehlt: %+v, %v", job, r.commands)
	}
	folder = "/tank/sicherungen"
	// Ein einzelner fehlender Dienst darf kein unvollständiges Archiv ergeben.
	all := r.entries
	r.entries = all[1:]
	job = e.finish(t)(e.s.Action(ctx, admin, id, "update"))
	if job.State != store.JobFailed || len(r.commands) > 0 {
		t.Fatalf("fehlendes Image: %+v, %v", job, r.commands)
	}
	r.entries = all
	blocker := filepath.Join(dest, id)
	if err := os.WriteFile(blocker, nil, 0600); err != nil {
		t.Fatal(err)
	}
	job = e.finish(t)(e.s.Action(ctx, admin, id, "update"))
	if job.State != store.JobFailed || slices.Contains(r.commands, "pull") || slices.Contains(r.commands, "up") || e.app(t, id).State != StateRunning {
		t.Fatalf("Schreibfehler: %+v, %v", job, r.commands)
	}
	if err := os.Remove(blocker); err != nil {
		t.Fatal(err)
	}
	r.commands = nil
	e.mustDone(t)(e.s.Action(ctx, admin, id, "update"))
	if !slices.Equal(r.commands, []string{"stop", "start", "pull", "up"}) {
		t.Fatalf("Reihenfolge: %v", r.commands)
	}
	list, err := e.s.ListBackups(ctx, dest)
	if err != nil || len(list) != 1 || !list[0].UpdateProtection || !list[0].HasData {
		t.Fatalf("Schutzsicherung: %+v, %v", list, err)
	}
	putLive(t, data, "neu")
	if err := e.s.SetAutoUpdate(ctx, admin, id, true); err != nil {
		t.Fatal(err)
	}
	// Fehlt der alte Digest in der Registry, den bisherigen Stand lokal starten.
	r.failPull = true
	job = e.finish(t)(e.s.RestoreApp(ctx, admin, dest, list[0].File))
	if job.State != store.JobFailed || len(r.overrides) != 2 || !maps.Equal(r.overrides[1], pins) {
		t.Fatalf("Rückkehr nach Fehler: %+v, %v", job, r.overrides)
	}
	wantFiles(t, data, "neu", liveFiles...)
	r.overrides = nil
	r.failPull = false
	// Die zwischenzeitlich geänderte Store-Vorlage darf die geprüfte
	// Konfiguration des alten Stands nicht ersetzen.
	cat, err := e.s.catalog()
	if err != nil {
		t.Fatal(err)
	}
	altered := *cat
	altered.byID = maps.Clone(cat.byID)
	m := *cat.byID[id]
	m.Compose = []byte("services: {}")
	altered.byID[id] = &m
	e.s.Cat = &altered
	e.mustDone(t)(e.s.RestoreApp(ctx, admin, dest, list[0].File))
	e.s.Cat = cat
	wantFiles(t, data, "alt", liveFiles...)
	if e.app(t, id).AutoUpdate {
		t.Fatal("automatische Updates nach dem Zurücksetzen noch aktiv")
	}
	if len(r.overrides) != 2 || !maps.Equal(r.overrides[0], pins) || !maps.Equal(r.overrides[1], pins) {
		t.Fatalf("falsche Images: %v, erwartet %v", r.overrides, pins)
	}
	// Der Tageslauf hat die App bereits vor der Wiederherstellung eingeplant.
	r.commands = nil
	(&UpdateChecker{S: e.s}).runAuto(ctx, []string{id})
	e.s.wg.Wait()
	if len(r.commands) != 0 {
		t.Fatalf("erneutes Update nach Rücksetzung: %v", r.commands)
	}
	p, err := e.s.project(id)
	if err != nil {
		t.Fatal(err)
	}
	raw, err = e.s.composeConfig(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	if after, _, err := composeImages(raw, id); err != nil || !maps.Equal(after, images) {
		t.Fatalf("Tags geändert: %v, %v", after, err)
	}
	if _, err := os.Stat(p.PinFile()); !os.IsNotExist(err) {
		t.Fatalf("temporäre Datei: %v", err)
	}
	for k := range pins {
		pins[k] = "fremd/beispiel@sha256:" + strings.Repeat("a", 64)
		break
	}
	if err := e.s.pinImages(ctx, id, p, pins); err == nil {
		t.Fatal("fremdes Repository zugelassen")
	}
}

func TestProtectionKeepsPreviousImage(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	src, dest := t.TempDir(), t.TempDir()
	app := store.App{ID: "testapp", Custom: true}
	var first string
	var latest BackupResult
	for i := 0; i < 5; i++ {
		ref := "neu"
		if i == 0 {
			ref = "alt"
		}
		b, err := e.s.writeBackup(ctx, app, src, true, dest, map[string]string{"app": ref}, backupcrypt.Plan{}, func() {})
		if err != nil {
			t.Fatal(err)
		}
		if i == 0 {
			first = b.File
		}
		latest = b
		if i == 4 {
			continue
		}
		stamp := time.Unix(int64(i)+1, 0)
		if err := os.Chtimes(filepath.Join(dest, b.File), stamp, stamp); err != nil {
			t.Fatal(err)
		}
	}
	if n, err := pruneBackups(nil, dest, latest, 3, time.Now(), nil); err != nil || n != 2 {
		t.Fatalf("entfernt: %d %v", n, err)
	}
	if _, err := os.Stat(filepath.Join(dest, first)); err != nil {
		t.Fatal("letzte andere Version verloren", err)
	}
}

func TestProtectionRetention(t *testing.T) {
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, "app"), 0700); err != nil {
		t.Fatal(err)
	}
	for i := 1; i <= 5; i++ {
		for _, suffix := range []string{"", ".update"} {
			path := filepath.Join(dir, fmt.Sprintf("app/app-20261222-00000%d%s.tar.gz", i, suffix))
			if err := os.WriteFile(path, []byte("x"), 0600); err != nil {
				t.Fatal(err)
			}
		}
	}
	const latest = "app/app-20261222-000001.update.tar.gz"
	if n, err := pruneBackups(nil, dir, BackupResult{App: "app", File: latest, Size: 1}, 3, time.Now(), nil); err != nil || n != 2 {
		t.Fatalf("Schutz: %d %v", n, err)
	}
	if n, err := PruneBackups(dir, BackupResult{App: "app", File: "app/app-20261222-000005.tar.gz", Size: 1}, 1, time.Now(), nil); err != nil || n != 4 {
		t.Fatalf("Zeitplan: %d %v", n, err)
	}
	if _, err := os.Stat(filepath.Join(dir, latest)); err != nil {
		t.Fatal(err)
	}
}
func TestProtectionPreservesFailedCheck(t *testing.T) {
	e := newEnv(t)
	dest := t.TempDir()
	const folder = "/tank/sicherungen"
	const failed = "app/app-20261222-000001.update.tar.gz"
	if err := os.Mkdir(filepath.Join(dest, "app"), 0700); err != nil {
		t.Fatal(err)
	}
	var latest BackupResult
	for i := 1; i <= 4; i++ {
		name := fmt.Sprintf("app/app-20261222-00000%d.update.tar.gz", i)
		if err := os.WriteFile(filepath.Join(dest, name), []byte("x"), 0600); err != nil {
			t.Fatal(err)
		}
		latest = BackupResult{App: "app", File: name, Size: 1}
	}
	e.s.FailedBackups = func(_ context.Context, selected string) func(string) bool {
		if selected != folder {
			t.Fatalf("falscher Sicherungsort: %q", selected)
		}
		return func(file string) bool { return file == failed }
	}
	g := updateGuard{dest: dest, folder: folder, backup: latest}
	g.completed(t.Context(), e.s)
	entries, err := os.ReadDir(filepath.Join(dest, "app"))
	if err != nil || len(entries) != 4 {
		t.Fatalf("beschädigtes Archiv mitgezählt: %v %v", entries, err)
	}
}
