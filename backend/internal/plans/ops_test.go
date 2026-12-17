package plans

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"oraos/internal/store"
	"oraos/internal/sysexec"
	"oraos/internal/sysexec/sysexectest"
)

// zfsJSON baut eine `zfs list --json`-Ausgabe aus Name → Eigenschaften.
func zfsJSON(entries map[string]map[string]any) []byte {
	ds := map[string]any{}
	for name, props := range entries {
		p := map[string]any{}
		for k, v := range props {
			p[k] = map[string]any{"value": v, "source": map[string]any{"type": "NONE", "data": "-"}}
		}
		ds[name] = map[string]any{"name": name, "type": "FILESYSTEM", "properties": p}
	}
	b, _ := json.Marshal(map[string]any{
		"output_version": map[string]any{"command": "zfs list", "vers_major": 0, "vers_minor": 1},
		"datasets":       ds,
	})
	return b
}

// withDatasets legt tank, tank/media und zwei Schnappschüsse von tank/media an.
func (e *env) withDatasets() {
	e.w.On(sysexec.ZfsListAll(), sysexectest.Response{Stdout: zfsJSON(map[string]map[string]any{
		"tank":       {"used": 2_000_000_000, "available": 3_000_000_000_000, "referenced": 100, "mountpoint": "/mnt/tank"},
		"tank/media": {"used": 1_500_000_000, "available": 3_000_000_000_000, "referenced": 100, "mountpoint": "/mnt/tank/media", "org.oraos:managed": "yes"},
		"tank/apps/jellyfin": {"used": 10_000_000, "available": 3_000_000_000_000, "referenced": 100,
			"mountpoint": "/mnt/tank/apps/jellyfin", "org.oraos:managed": "yes", "org.oraos:kind": "app"},
	})})
	e.w.On(sysexec.ZfsListSnapshots(), sysexectest.Response{Stdout: zfsJSON(map[string]map[string]any{
		"tank/media@erster":  {"used": 1000, "creation": 1_700_000_000},
		"tank/media@zweiter": {"used": 2000, "creation": 1_700_100_000},
	})})
}

func summaryOf(t *testing.T, pv *Preview) OpSummary {
	t.Helper()
	var s OpSummary
	if err := json.Unmarshal(pv.Summary, &s); err != nil {
		t.Fatal(err)
	}
	return s
}

// run führt einen Plan mit der richtigen Bestätigung aus und wartet.
func (e *env) run(pv *Preview) store.Job {
	e.t.Helper()
	e.allow(pv.ID)
	j, err := e.execute(e.admin, pv.ID, pv.ConfirmText)
	if err != nil {
		e.t.Fatalf("Ausführen: %v", err)
	}
	return e.waitJob(j.ID)
}

func TestPoolDestroy(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()

	if _, err := e.svc.PreviewPoolDestroy(ctx, e.admin, PoolTargetParams{Pool: "gibtsnicht"}); err == nil {
		t.Fatal("unbekannter Pool angenommen")
	} else {
		wantCode(t, err, CodePoolNotFound)
	}
	if _, err := e.svc.PreviewPoolDestroy(ctx, e.admin, PoolTargetParams{Pool: "-x"}); err == nil {
		t.Fatal("ungültiger Name angenommen")
	}
	user := e.user("robin", false)
	_, err := e.svc.PreviewPoolDestroy(ctx, user, PoolTargetParams{Pool: "tank"})
	wantCode(t, err, CodeForbidden)

	e.svc.InUse = func(_ context.Context, target string) []string {
		if target == "tank" {
			return []string{"App „Jellyfin“ läuft"}
		}
		return nil
	}
	_, err = e.svc.PreviewPoolDestroy(ctx, e.admin, PoolTargetParams{Pool: "tank"})
	pe := wantCode(t, err, CodePoolInUse)
	if !strings.Contains(pe.Message, "Jellyfin") {
		t.Errorf("Meldung nennt den Grund nicht: %q", pe.Message)
	}
	e.svc.InUse = nil

	pv, err := e.svc.PreviewPoolDestroy(ctx, e.admin, PoolTargetParams{Pool: "tank"})
	if err != nil {
		t.Fatal(err)
	}
	if pv.ConfirmKind != "pool" || pv.ConfirmText != "tank" {
		t.Errorf("Bestätigung %q/%q", pv.ConfirmKind, pv.ConfirmText)
	}
	if d := e.w.Destructive(); len(d) > 0 {
		t.Fatalf("Vorschau hat verändert: %v", d)
	}
	cmds := strs(e.planCmds(pv.ID), true)
	if len(cmds) != 1 || !strings.Contains(cmds[0], "zpool destroy tank") {
		t.Fatalf("Befehle %v", cmds)
	}
	sum := summaryOf(t, pv)
	if len(sum.Disks) != 1 || !strings.HasSuffix(sum.Disks[0].ByID, "EEE555") {
		t.Errorf("betroffene Platten %+v", sum.Disks)
	}

	_, err = e.execute(e.admin, pv.ID, "Tank")
	wantCode(t, err, CodeConfirmMismatch)

	// In der Zwischenzeit startet eine App: der Auftrag muss abbrechen.
	e.svc.InUse = func(context.Context, string) []string { return []string{"App läuft"} }
	e.allow(pv.ID)
	if _, err := e.execute(e.admin, pv.ID, "tank"); err == nil {
		t.Fatal("trotz Nutzung ausgeführt")
	}
	e.svc.InUse = nil
	if d := e.w.Destructive(); len(d) > 0 {
		t.Fatalf("trotz Fehler verändert: %v", d)
	}

	pv, err = e.svc.PreviewPoolDestroy(ctx, e.admin, PoolTargetParams{Pool: "tank"})
	if err != nil {
		t.Fatal(err)
	}
	var cleaned []string
	e.svc.AfterSuccess = func(_ context.Context, p store.Plan) error {
		cleaned = append(cleaned, p.Action)
		return nil
	}
	j := e.run(pv)
	if j.State != store.JobDone {
		t.Fatalf("Auftrag %s: %s", j.State, j.Error)
	}
	if !contains(e.w.Destructive(), "zpool destroy tank") {
		t.Error("zpool destroy lief nicht")
	}
	if len(cleaned) != 1 || cleaned[0] != ActionPoolDestroy {
		t.Errorf("AfterSuccess %v", cleaned)
	}
	ev := strings.Join(e.events(pv.ID), ",")
	if !strings.Contains(ev, "planned") || !strings.Contains(ev, "done") {
		t.Errorf("Audit %s", ev)
	}
}

func TestPoolReplace(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()

	_, err := e.svc.PreviewPoolReplace(ctx, e.admin, PoolReplaceParams{Pool: "tank", Old: "999", New: linkB})
	wantCode(t, err, CodeVdevNotFound)
	_, err = e.svc.PreviewPoolReplace(ctx, e.admin, PoolReplaceParams{Pool: "tank", Old: leafGUID, New: linkSys})
	if err == nil {
		t.Fatal("Systemplatte als Ersatz angenommen")
	}
	_, err = e.svc.PreviewPoolReplace(ctx, e.admin, PoolReplaceParams{Pool: "tank", Old: leafGUID, New: linkE})
	if err == nil {
		t.Fatal("Pool-Mitglied als Ersatz angenommen")
	}

	pv, err := e.svc.PreviewPoolReplace(ctx, e.admin, PoolReplaceParams{Pool: "tank", Old: leafGUID, New: linkB})
	if err != nil {
		t.Fatal(err)
	}
	if pv.ConfirmKind != "serial" || pv.ConfirmText != "WD-BBB222" {
		t.Errorf("Bestätigung %q/%q", pv.ConfirmKind, pv.ConfirmText)
	}
	cmds := strs(e.planCmds(pv.ID), true)
	want := "zpool replace tank " + leafGUID + " " + linkB
	if len(cmds) != 1 || !strings.Contains(cmds[0], want) {
		t.Fatalf("Befehle %v, erwartet %q", cmds, want)
	}

	// Platte mit Daten: wird vorher gelöscht und angezeigt.
	pvD, err := e.svc.PreviewPoolReplace(ctx, e.admin, PoolReplaceParams{Pool: "tank", Old: leafGUID, New: linkD})
	if err != nil {
		t.Fatal(err)
	}
	sum := summaryOf(t, pvD)
	if len(sum.Wipe) != 1 || len(sum.Warnings) == 0 {
		t.Errorf("Löschhinweis fehlt: %+v", sum)
	}
	if !contains(strs(e.planCmds(pvD.ID), true), "wipefs") {
		t.Error("wipefs fehlt")
	}

	// Platte wird nach der Vorschau getauscht: Ausführung bricht ab.
	e.w.swapAt(e.w.nLsblk + 1)
	e.allow(pv.ID)
	_, err = e.execute(e.admin, pv.ID, "WD-BBB222")
	if err == nil {
		t.Fatal("getauschte Platte nicht bemerkt")
	}
	if d := e.w.Destructive(); len(d) > 0 {
		t.Fatalf("trotz Tausch verändert: %v", d)
	}
}

func TestPoolReplaceRuns(t *testing.T) {
	e := newEnv(t)
	pv, err := e.svc.PreviewPoolReplace(context.Background(), e.admin, PoolReplaceParams{Pool: "tank", Old: leafGUID, New: linkC})
	if err != nil {
		t.Fatal(err)
	}
	if j := e.run(pv); j.State != store.JobDone {
		t.Fatalf("Auftrag %s: %s", j.State, j.Error)
	}
}

func TestPoolExpand(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()

	// Einzelne Platte + 1 = Spiegel.
	pv, err := e.svc.PreviewPoolExpand(ctx, e.admin, PoolExpandParams{Pool: "tank", Disks: []string{linkB}})
	if err != nil {
		t.Fatal(err)
	}
	sum := summaryOf(t, pv)
	if sum.Mode != "attach-mirror" {
		t.Errorf("Modus %q", sum.Mode)
	}
	cmds := strs(e.planCmds(pv.ID), true)
	want := "zpool attach tank " + leafGUID + " " + linkB
	if len(cmds) != 1 || !strings.Contains(cmds[0], want) {
		t.Fatalf("Befehle %v, erwartet %q", cmds, want)
	}
	if pv.ConfirmKind != "pool" || pv.ConfirmText != "tank" {
		t.Errorf("Bestätigung %q/%q", pv.ConfirmKind, pv.ConfirmText)
	}

	// Einzelne Platte + 2 geht nicht (würde Redundanz vortäuschen).
	_, err = e.svc.PreviewPoolExpand(ctx, e.admin, PoolExpandParams{Pool: "tank", Disks: []string{linkB, linkC}})
	wantCode(t, err, CodeInvalidLayout)
	_, err = e.svc.PreviewPoolExpand(ctx, e.admin, PoolExpandParams{Pool: "tank", Disks: []string{linkSys}})
	if err == nil {
		t.Fatal("Systemplatte angenommen")
	}
	_, err = e.svc.PreviewPoolExpand(ctx, e.admin, PoolExpandParams{Pool: "tank", Disks: []string{linkB, linkB}})
	if err == nil {
		t.Fatal("doppelte Platte angenommen")
	}
	_, err = e.svc.PreviewPoolExpand(ctx, e.admin, PoolExpandParams{Pool: "tank"})
	if err == nil {
		t.Fatal("ohne Platten angenommen")
	}

	if j := e.run(pv); j.State != store.JobDone {
		t.Fatalf("Auftrag %s: %s", j.State, j.Error)
	}
}

func TestDatasetDestroy(t *testing.T) {
	e := newEnv(t)
	e.withDatasets()
	ctx := context.Background()

	_, err := e.svc.PreviewDatasetDestroy(ctx, e.admin, NameParams{Name: "tank"})
	wantCode(t, err, CodeInvalidName)
	_, err = e.svc.PreviewDatasetDestroy(ctx, e.admin, NameParams{Name: "tank/fehlt"})
	wantCode(t, err, CodeDatasetNotFound)
	_, err = e.svc.PreviewDatasetDestroy(ctx, e.admin, NameParams{Name: "tank/../etc"})
	if err == nil {
		t.Fatal("Pfad-Trick angenommen")
	}

	pv, err := e.svc.PreviewDatasetDestroy(ctx, e.admin, NameParams{Name: "tank/media"})
	if err != nil {
		t.Fatal(err)
	}
	if pv.ConfirmKind != "name" || pv.ConfirmText != "tank/media" {
		t.Errorf("Bestätigung %q/%q", pv.ConfirmKind, pv.ConfirmText)
	}
	sum := summaryOf(t, pv)
	if !strings.Contains(sum.Text, "2") { // zwei Schnappschüsse
		t.Errorf("Text nennt die Schnappschüsse nicht: %q", sum.Text)
	}
	cmds := strs(e.planCmds(pv.ID), true)
	if len(cmds) != 1 || !strings.Contains(cmds[0], "zfs destroy") || !strings.Contains(cmds[0], "tank/media") {
		t.Fatalf("Befehle %v", cmds)
	}
	if j := e.run(pv); j.State != store.JobDone {
		t.Fatalf("Auftrag %s: %s", j.State, j.Error)
	}
}

func TestSnapshotRollbackAndDestroy(t *testing.T) {
	e := newEnv(t)
	e.withDatasets()
	ctx := context.Background()

	_, err := e.svc.PreviewSnapshotRollback(ctx, e.admin, NameParams{Name: "tank/media@fehlt"})
	wantCode(t, err, CodeSnapshotNotFound)

	pv, err := e.svc.PreviewSnapshotRollback(ctx, e.admin, NameParams{Name: "tank/media@erster"})
	if err != nil {
		t.Fatal(err)
	}
	sum := summaryOf(t, pv)
	if len(sum.Warnings) == 0 || !strings.Contains(strings.Join(sum.Warnings, " "), "zweiter") {
		t.Errorf("Warnung über neuere Schnappschüsse fehlt: %+v", sum.Warnings)
	}
	if pv.ConfirmText != "tank/media" {
		t.Errorf("Bestätigung %q", pv.ConfirmText)
	}
	if !contains(strs(e.planCmds(pv.ID), true), "rollback") {
		t.Error("rollback fehlt")
	}
	if j := e.run(pv); j.State != store.JobDone {
		t.Fatalf("Auftrag %s: %s", j.State, j.Error)
	}

	pv, err = e.svc.PreviewSnapshotDestroy(ctx, e.admin, NameParams{Name: "tank/media@zweiter"})
	if err != nil {
		t.Fatal(err)
	}
	if !contains(strs(e.planCmds(pv.ID), true), "tank/media@zweiter") {
		t.Error("destroy fehlt")
	}
}

func TestAppRemove(t *testing.T) {
	e := newEnv(t)
	e.withDatasets()
	ctx := context.Background()

	proj, err := sysexec.ParseComposeProject("oraos-jellyfin", "/var/lib/oraos/apps/jellyfin")
	if err != nil {
		t.Fatal(err)
	}
	e.svc.AppInfo = func(_ context.Context, id string) (AppRef, error) {
		if id != "jellyfin" {
			return AppRef{}, nil
		}
		return AppRef{ID: id, Name: "Jellyfin", Pool: "tank", Dataset: "tank/apps/jellyfin", Project: proj}, nil
	}
	_, err = e.svc.PreviewAppRemove(ctx, e.admin, AppRemoveParams{ID: "fehlt"})
	wantCode(t, err, CodeAppNotFound)

	pv, err := e.svc.PreviewAppRemove(ctx, e.admin, AppRemoveParams{ID: "jellyfin"})
	if err != nil {
		t.Fatal(err)
	}
	cmds := strs(e.planCmds(pv.ID), true)
	if contains(cmds, "zfs destroy") {
		t.Errorf("Daten sollen bleiben: %v", cmds)
	}
	if pv.ConfirmText != "Jellyfin" {
		t.Errorf("Bestätigung %q", pv.ConfirmText)
	}

	pv, err = e.svc.PreviewAppRemove(ctx, e.admin, AppRemoveParams{ID: "jellyfin", DeleteData: true})
	if err != nil {
		t.Fatal(err)
	}
	cmds = strs(e.planCmds(pv.ID), false)
	if !contains(cmds, "down") || !contains(cmds, "tank/apps/jellyfin") {
		t.Errorf("Befehle %v", cmds)
	}
	if j := e.run(pv); j.State != store.JobDone {
		t.Fatalf("Auftrag %s: %s", j.State, j.Error)
	}
}

func TestAppRemoveSystemDisk(t *testing.T) {
	e := newEnv(t)
	e.withDatasets()
	ctx := context.Background()

	proj, err := sysexec.ParseComposeProject("oraos-jellyfin", "/var/lib/oraos/apps/jellyfin")
	if err != nil {
		t.Fatal(err)
	}
	dir := "/var/lib/oraos/appdata/jellyfin"
	e.svc.AppInfo = func(_ context.Context, id string) (AppRef, error) {
		return AppRef{ID: id, Name: "Jellyfin", DataDir: dir, DataBytes: 2048, Project: proj}, nil
	}
	pv, err := e.svc.PreviewAppRemove(ctx, e.admin, AppRemoveParams{ID: "jellyfin", DeleteData: true})
	if err != nil {
		t.Fatal(err)
	}
	cmds := strs(e.planCmds(pv.ID), false)
	if !contains(cmds, "down") || contains(cmds, "destroy") {
		t.Errorf("Befehle %v", cmds)
	}
	var params AppPlanParams
	if err := json.Unmarshal(e.plan(pv.ID).Params, &params); err != nil {
		t.Fatal(err)
	}
	if !params.DeleteData || params.DataDir != dir || params.Dataset != "" {
		t.Errorf("Parameter %+v", params)
	}
	if !strings.Contains(string(pv.Summary), "Systemplatte") {
		t.Errorf("Zusammenfassung %s", pv.Summary)
	}

	// Der Ordner hat sich seit der Vorschau geändert: neu planen.
	dir = "/var/lib/oraos/appdata/anders"
	if rerr := e.svc.recheckAppRemove(ctx, e.plan(pv.ID)); rerr == nil {
		t.Error("geänderter Datenordner wurde nicht bemerkt")
	}
	dir = "/var/lib/oraos/appdata/jellyfin"
	if j := e.run(pv); j.State != store.JobDone {
		t.Fatalf("Auftrag %s: %s", j.State, j.Error)
	}

	// Ohne Daten-Ordner gibt es nichts zu löschen.
	dir = ""
	pv, err = e.svc.PreviewAppRemove(ctx, e.admin, AppRemoveParams{ID: "jellyfin", DeleteData: true})
	if err != nil {
		t.Fatal(err)
	}
	params = AppPlanParams{}
	if err := json.Unmarshal(e.plan(pv.ID).Params, &params); err != nil {
		t.Fatal(err)
	}
	if params.DeleteData || params.DataDir != "" {
		t.Errorf("Parameter ohne Ordner %+v", params)
	}
}
