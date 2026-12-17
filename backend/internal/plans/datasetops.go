package plans

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"

	"oraos/internal/layout"
	"oraos/internal/store"
	"oraos/internal/sysexec"
	"oraos/internal/zfs"
)

// Plan-Arten für Ordner, Schnappschüsse und Apps.
const (
	ActionDatasetDestroy   = "dataset.destroy"
	ActionSnapshotRollback = "snapshot.rollback"
	ActionSnapshotDestroy  = "snapshot.destroy"
	ActionAppRemove        = "app.remove"
)

// Fehlercodes.
const (
	CodeDatasetNotFound  = "dataset_not_found"
	CodeSnapshotNotFound = "snapshot_not_found"
	CodeInvalidName      = "invalid_name"
	CodeAppNotFound      = "app_not_found"
)

// NameParams ist die Eingabe für Ordner- und Schnappschuss-Aktionen.
type NameParams struct {
	Name string `json:"name"`
}

// AppRemoveParams ist die Eingabe für app.remove.
type AppRemoveParams struct {
	ID         string `json:"id"`
	DeleteData bool   `json:"deleteData"`
}

// DatasetPlanParams wird im Plan gespeichert.
type DatasetPlanParams struct {
	Dataset  string `json:"dataset"`
	Snapshot string `json:"snapshot,omitempty"`
}

// AppRef beschreibt eine installierte App (vom App-Dienst geliefert).
type AppRef struct {
	ID      string
	Name    string
	Pool    string // leer = App ohne Daten-Dataset
	Dataset string // pool/appdata/<id> (vor 0.4: pool/apps/<id>)
	// DataDir ist der Datenordner einer App auf der Systemplatte (leer =
	// keiner vorhanden), DataBytes seine Größe.
	DataDir   string
	DataBytes uint64
	Project   sysexec.ComposeProject
}

// AppPlanParams wird im Plan gespeichert.
type AppPlanParams struct {
	ID         string `json:"id"`
	Name       string `json:"name"`
	Pool       string `json:"pool,omitempty"`
	Dataset    string `json:"dataset,omitempty"`
	DataDir    string `json:"dataDir,omitempty"`
	DeleteData bool   `json:"deleteData"`
}

func (s *Service) datasets(ctx context.Context) ([]zfs.Dataset, *Error) {
	res, err := s.Run.Run(ctx, sysexec.ZfsListAll())
	if err != nil {
		return nil, newErr(CodeZFSMissing, http.StatusServiceUnavailable, "Die Ordner konnten nicht gelesen werden.", err)
	}
	ds, err := zfs.ParseDatasets(res.Stdout)
	if err != nil {
		return nil, errInternal(err)
	}
	return ds, nil
}

func (s *Service) snapshots(ctx context.Context) ([]zfs.Snapshot, *Error) {
	res, err := s.Run.Run(ctx, sysexec.ZfsListSnapshots())
	if err != nil {
		return nil, newErr(CodeZFSMissing, http.StatusServiceUnavailable, "Die Schnappschüsse konnten nicht gelesen werden.", err)
	}
	ss, err := zfs.ParseSnapshots(res.Stdout)
	if err != nil {
		return nil, errInternal(err)
	}
	return ss, nil
}

func findDataset(all []zfs.Dataset, name string) *zfs.Dataset {
	for i := range all {
		if all[i].Name == name {
			return &all[i]
		}
	}
	return nil
}

// checkDataset: gültiger Name, kein Pool-Wurzelordner, existiert, liegt
// nicht auf einem System-Pool.
func (s *Service) checkDataset(ctx context.Context, name string) (sysexec.DatasetName, *zfs.Dataset, *Error) {
	ds, err := sysexec.ParseDatasetName(name)
	if err != nil || ds.IsPool() {
		return "", nil, newErr(CodeInvalidName, http.StatusBadRequest, "Dieser Ordnername ist ungültig.", err)
	}
	inv, e := s.inventory(ctx, true)
	if e != nil {
		return "", nil, e
	}
	if e := checkNotSystemPool(inv, string(ds.Pool())); e != nil {
		return "", nil, e
	}
	all, e := s.datasets(ctx)
	if e != nil {
		return "", nil, e
	}
	d := findDataset(all, string(ds))
	if d == nil {
		return "", nil, newErr(CodeDatasetNotFound, http.StatusNotFound,
			fmt.Sprintf("Den Ordner „%s“ gibt es nicht (mehr).", ds), nil)
	}
	return ds, d, nil
}

// ---------------------------------------------------------------------------
// dataset.destroy

// PreviewDatasetDestroy plant das Löschen eines Ordners samt Schnappschüssen.
func (s *Service) PreviewDatasetDestroy(ctx context.Context, a Actor, in NameParams) (*Preview, error) {
	if !a.Admin {
		return nil, errForbidden()
	}
	ds, d, e := s.checkDataset(ctx, in.Name)
	if e != nil {
		return nil, e
	}
	if r := s.inUse(ctx, string(ds)); len(r) > 0 {
		return nil, inUseErr("Dieser Ordner", r)
	}
	cmd, err := sysexec.ZfsDestroy(ds)
	if err != nil {
		return nil, errInternal(err)
	}
	snaps, _ := s.snapshots(ctx)
	n := 0
	for _, sn := range snaps {
		if sn.Dataset == string(ds) || len(sn.Dataset) > len(ds) && sn.Dataset[:len(ds)+1] == string(ds)+"/" {
			n++
		}
	}
	sum := OpSummary{
		Pool: string(ds.Pool()), Target: string(ds),
		Text:     fmt.Sprintf("Der Ordner „%s“ wird mit allen Dateien gelöscht (%s).", ds, layout.Size(d.UsedBytes)),
		Warnings: []string{"Das lässt sich nicht rückgängig machen."},
	}
	if n > 0 {
		sum.Text += fmt.Sprintf(" Auch seine %d Schnappschüsse werden gelöscht.", n)
	}
	return s.savePlan(ctx, a, planSpec{
		action: ActionDatasetDestroy, confirm: string(ds),
		locks:  []string{poolLock(string(ds.Pool())), "dataset:" + string(ds)},
		params: DatasetPlanParams{Dataset: string(ds)}, summary: sum,
		cmds: []sysexec.Cmd{cmd}, audit: map[string]any{"dataset": ds},
	})
}

func (s *Service) recheckDatasetDestroy(ctx context.Context, p store.Plan) *Error {
	var params DatasetPlanParams
	if err := json.Unmarshal(p.Params, &params); err != nil {
		return errInternal(err)
	}
	ds, _, e := s.checkDataset(ctx, params.Dataset)
	if e != nil {
		return e
	}
	if r := s.inUse(ctx, string(ds)); len(r) > 0 {
		return inUseErr("Dieser Ordner", r)
	}
	return nil
}

// ---------------------------------------------------------------------------
// snapshot.rollback / snapshot.destroy

func (s *Service) checkSnapshot(ctx context.Context, name string) (sysexec.SnapshotName, []zfs.Snapshot, *Error) {
	sn, err := sysexec.ParseSnapshotName(name)
	if err != nil {
		return "", nil, newErr(CodeInvalidName, http.StatusBadRequest, "Dieser Schnappschuss-Name ist ungültig.", err)
	}
	inv, e := s.inventory(ctx, true)
	if e != nil {
		return "", nil, e
	}
	if e := checkNotSystemPool(inv, string(sn.Dataset().Pool())); e != nil {
		return "", nil, e
	}
	all, e := s.snapshots(ctx)
	if e != nil {
		return "", nil, e
	}
	var same []zfs.Snapshot
	found := false
	for _, x := range all {
		if x.Dataset == string(sn.Dataset()) {
			same = append(same, x)
			if x.Name == string(sn) {
				found = true
			}
		}
	}
	if !found {
		return "", nil, newErr(CodeSnapshotNotFound, http.StatusNotFound, "Diesen Schnappschuss gibt es nicht (mehr).", nil)
	}
	return sn, same, nil
}

// newerThan zählt die Schnappschüsse desselben Ordners, die jünger sind.
func newerThan(all []zfs.Snapshot, name string) []string {
	var created int64
	for _, x := range all {
		if x.Name == name {
			created = x.CreatedUnix
		}
	}
	var out []string
	for _, x := range all {
		if x.Name != name && x.CreatedUnix > created {
			out = append(out, x.Label)
		}
	}
	return out
}

// PreviewSnapshotRollback plant das Zurücksetzen eines Ordners.
func (s *Service) PreviewSnapshotRollback(ctx context.Context, a Actor, in NameParams) (*Preview, error) {
	return s.previewSnapshot(ctx, a, in, ActionSnapshotRollback)
}

// PreviewSnapshotDestroy plant das Löschen eines Schnappschusses.
func (s *Service) PreviewSnapshotDestroy(ctx context.Context, a Actor, in NameParams) (*Preview, error) {
	return s.previewSnapshot(ctx, a, in, ActionSnapshotDestroy)
}

func (s *Service) previewSnapshot(ctx context.Context, a Actor, in NameParams, action string) (*Preview, error) {
	if !a.Admin {
		return nil, errForbidden()
	}
	sn, same, e := s.checkSnapshot(ctx, in.Name)
	if e != nil {
		return nil, e
	}
	ds := sn.Dataset()
	sum := OpSummary{Pool: string(ds.Pool()), Target: string(sn)}
	var cmd sysexec.Cmd
	var err error
	if action == ActionSnapshotRollback {
		cmd, err = sysexec.ZfsRollback(sn)
		sum.Text = fmt.Sprintf("Der Ordner „%s“ wird auf den Stand von „%s“ zurückgesetzt. Alle Änderungen danach gehen verloren.", ds, sn.Label())
		if newer := newerThan(same, string(sn)); len(newer) > 0 {
			sum.Warnings = append(sum.Warnings, newerWarning(newer))
		}
		sum.Warnings = append(sum.Warnings, "Tipp: Einzelne Dateien lassen sich auch ohne Zurücksetzen über den versteckten Ordner .zfs/snapshot holen.")
	} else {
		cmd, err = sysexec.ZfsDestroySnapshot(sn)
		sum.Text = fmt.Sprintf("Der Schnappschuss „%s“ des Ordners „%s“ wird gelöscht. Die aktuellen Dateien bleiben erhalten.", sn.Label(), ds)
	}
	if err != nil {
		return nil, errInternal(err)
	}
	return s.savePlan(ctx, a, planSpec{
		action: action, confirm: string(ds),
		locks:  []string{poolLock(string(ds.Pool())), "dataset:" + string(ds)},
		params: DatasetPlanParams{Dataset: string(ds), Snapshot: string(sn)}, summary: sum,
		cmds: []sysexec.Cmd{cmd}, audit: map[string]any{"snapshot": sn},
	})
}

func (s *Service) recheckSnapshot(ctx context.Context, p store.Plan) *Error {
	var params DatasetPlanParams
	if err := json.Unmarshal(p.Params, &params); err != nil {
		return errInternal(err)
	}
	_, _, e := s.checkSnapshot(ctx, params.Snapshot)
	return e
}

// ---------------------------------------------------------------------------
// app.remove

func (s *Service) appRef(ctx context.Context, id string) (AppRef, *Error) {
	if s.AppInfo == nil {
		return AppRef{}, newErr(CodeAppNotFound, http.StatusNotFound, "Diese App ist nicht installiert.", nil)
	}
	ref, err := s.AppInfo(ctx, id)
	if err != nil || ref.ID == "" {
		return AppRef{}, newErr(CodeAppNotFound, http.StatusNotFound, "Diese App ist nicht installiert.", err)
	}
	return ref, nil
}

// newerWarning nennt die Schnappschüsse, die ein Zurücksetzen löscht.
func newerWarning(newer []string) string {
	labels := make([]string, 0, len(newer))
	for _, n := range newer {
		l := n
		if _, after, ok := strings.Cut(n, "@"); ok {
			l = after
		}
		labels = append(labels, "„"+l+"“")
	}
	if len(labels) > 3 {
		labels = append(labels[:3], fmt.Sprintf("und %d weitere", len(newer)-3))
	}
	if len(newer) == 1 {
		return "Der neuere Schnappschuss " + labels[0] + " wird dabei gelöscht."
	}
	return fmt.Sprintf("%d neuere Schnappschüsse werden dabei gelöscht: %s.", len(newer), strings.Join(labels, ", "))
}

// PreviewAppRemove plant das Entfernen einer App (optional mit Daten).
func (s *Service) PreviewAppRemove(ctx context.Context, a Actor, in AppRemoveParams) (*Preview, error) {
	if !a.Admin {
		return nil, errForbidden()
	}
	ref, e := s.appRef(ctx, in.ID)
	if e != nil {
		return nil, e
	}
	down, err := sysexec.ComposeDown(ref.Project)
	if err != nil {
		return nil, errInternal(err)
	}
	cmds := []sysexec.Cmd{down}
	locks := []string{"app:" + ref.ID}
	sum := OpSummary{Target: ref.Name}
	params := AppPlanParams{ID: ref.ID, Name: ref.Name, DeleteData: in.DeleteData && (ref.Dataset != "" || ref.DataDir != "")}
	if params.DeleteData && ref.Dataset == "" {
		// Daten auf der Systemplatte: Der App-Dienst löscht den Ordner nach
		// dem erfolgreichen Plan (AfterSuccess).
		params.DataDir = ref.DataDir
		sum.Text = fmt.Sprintf("Die App „%s“ wird gestoppt und entfernt. Ihre Daten auf der Systemplatte (%s) werden unwiderruflich gelöscht.", ref.Name, layout.Size(ref.DataBytes))
		sum.Warnings = []string{"Das lässt sich nicht rückgängig machen."}
	} else if params.DeleteData {
		ds, err := sysexec.ParseDatasetName(ref.Dataset)
		if err != nil || ds.IsPool() {
			return nil, errInternal(fmt.Errorf("App-Dataset %q ungültig", ref.Dataset))
		}
		inv, e := s.inventory(ctx, true)
		if e != nil {
			return nil, e
		}
		if e := checkNotSystemPool(inv, string(ds.Pool())); e != nil {
			return nil, e
		}
		all, e := s.datasets(ctx)
		if e != nil {
			return nil, e
		}
		if d := findDataset(all, string(ds)); d != nil {
			c, err := sysexec.ZfsDestroy(ds)
			if err != nil {
				return nil, errInternal(err)
			}
			cmds = append(cmds, c)
			params.Pool, params.Dataset = string(ds.Pool()), string(ds)
			sum.Pool = params.Pool
			locks = append(locks, poolLock(params.Pool))
			sum.Text = fmt.Sprintf("Die App „%s“ wird gestoppt und entfernt. Ihre Daten (%s) werden unwiderruflich gelöscht.", ref.Name, layout.Size(d.UsedBytes))
			sum.Warnings = []string{"Das lässt sich nicht rückgängig machen."}
		} else {
			params.DeleteData = false
		}
	}
	if sum.Text == "" {
		sum.Text = fmt.Sprintf("Die App „%s“ wird gestoppt und entfernt. Ihre Daten bleiben erhalten; bei einer neuen Installation werden sie wieder verwendet.", ref.Name)
	}
	return s.savePlan(ctx, a, planSpec{
		action: ActionAppRemove, confirm: ref.Name, locks: locks,
		params: params, summary: sum, cmds: cmds,
		audit: map[string]any{"app": ref.ID, "deleteData": params.DeleteData},
	})
}

func (s *Service) recheckAppRemove(ctx context.Context, p store.Plan) *Error {
	var params AppPlanParams
	if err := json.Unmarshal(p.Params, &params); err != nil {
		return errInternal(err)
	}
	ref, e := s.appRef(ctx, params.ID)
	if e != nil {
		return e
	}
	if params.DeleteData && params.DataDir != "" {
		if ref.DataDir != params.DataDir {
			return newErr(CodeAppNotFound, http.StatusConflict, "Die App hat sich seit der Vorschau verändert. Bitte neu planen.", nil)
		}
	} else if params.DeleteData {
		if ref.Dataset != params.Dataset {
			return newErr(CodeAppNotFound, http.StatusConflict, "Die App hat sich seit der Vorschau verändert. Bitte neu planen.", nil)
		}
		inv, e := s.inventory(ctx, true)
		if e != nil {
			return e
		}
		if e := checkNotSystemPool(inv, params.Pool); e != nil {
			return e
		}
	}
	return nil
}
