package apps

import (
	"archive/tar"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"

	"golang.org/x/sys/unix"

	"oraos/internal/plans"
	"oraos/internal/store"
	"oraos/internal/svc"
)

// JobMove verschiebt eine App samt Daten in einen anderen Speicherbereich.
const JobMove = "app.move"

const (
	moveMarker  = ".oraos-move.json"
	moveTimeout = 12 * time.Hour
	// Auf der Systemplatte bleibt mehr frei: Läuft sie voll, steht das Gerät.
	movePoolReserve   = 256 << 20
	moveSystemReserve = 1 << 30

	// Bis moveCopy gilt der alte Ort, ab moveStart der neue.
	moveCopy  = "copy"
	moveStart = "start"
)

// MoveTarget ist ein möglicher neuer Speicherbereich.
type MoveTarget struct {
	Pool      string  `json:"pool"`
	FreeBytes *uint64 `json:"freeBytes,omitempty"`
	// Problem: offline | space | occupied (leer: möglich).
	Problem string `json:"problem,omitempty"`
}

// MovePlan sagt, wohin eine App verschoben werden kann.
type MovePlan struct {
	Pool      string `json:"pool"`
	DataBytes *int64 `json:"dataBytes,omitempty"`
	// Blocked: own_folder | data_missing | app_files_missing (leer: möglich).
	Blocked string       `json:"blocked,omitempty"`
	Targets []MoveTarget `json:"targets"`
}

// MoveResult steht am fertigen Auftrag. Die alten Daten bleiben liegen.
type MoveResult struct {
	AppID   string `json:"appId"`
	Pool    string `json:"pool"`
	OldPool string `json:"oldPool"`
	OldPath string `json:"oldPath"`
}

type moveSpot struct {
	Pool    string `json:"pool"`
	Dataset string `json:"dataset,omitempty"`
	Dir     string `json:"dir"`
}

// moveMark liegt während des Umzugs im Projektordner der App. Damit führt
// oraOS ihn nach einem Absturz zu Ende oder nimmt ihn zurück.
type moveMark struct {
	Phase string   `json:"phase"`
	From  moveSpot `json:"from"`
	To    moveSpot `json:"to"`
	// Owned: Der Zielordner war leer, sein Inhalt stammt vom Umzug.
	Owned   bool              `json:"owned"`
	State   string            `json:"state"`
	Message string            `json:"message,omitempty"`
	Folders map[string]string `json:"folders,omitempty"`
}

func (s *Service) moveFile(id string) string { return filepath.Join(s.Dir, id, moveMarker) }

func (s *Service) writeMove(id string, m moveMark) error {
	raw, err := json.Marshal(m)
	if err != nil {
		return err
	}
	return writeFileAtomic(s.moveFile(id), raw, 0o600)
}

func (s *Service) readMove(id string) (*moveMark, error) {
	raw, err := os.ReadFile(s.moveFile(id))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	m := &moveMark{}
	if err := json.Unmarshal(raw, m); err != nil {
		return nil, err
	}
	if !filepath.IsAbs(m.From.Dir) || !filepath.IsAbs(m.To.Dir) || (m.Phase != moveCopy && m.Phase != moveStart) {
		return nil, errors.New("Umzugsnotiz ist ungültig")
	}
	return m, nil
}

// checkMove sperrt Änderungen, solange ein Umzug weder fertig noch zurückgenommen ist.
func (s *Service) checkMove(id string) error {
	if _, err := os.Lstat(s.moveFile(id)); errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	return svc.Conflict("move_pending", "Der Umzug dieser App wurde unterbrochen. Bitte prüfe, ob beide Speicherbereiche verfügbar sind, und starte oraOS neu.")
}

// movedApp ist die App am neuen Ort.
func movedApp(app store.App, pool string) store.App {
	app.Pool, app.Dataset = pool, ""
	if pool != SystemDisk {
		app.Dataset = appDataset(pool, app.ID)
	}
	return app
}

// ownFolders nennt die Einstellungen, die auf den eigenen Ordner auf der
// Systemplatte zeigen. In einem Pool gibt es /DATA/AppData/<id> nicht: Der
// Standardordner eines Volumes liegt dort an derselben Stelle, die Einstellung
// entfällt. Anders benannte Ordner fände die App nicht wieder.
func (s *Service) ownFolders(app store.App) (map[string]string, error) {
	drop := map[string]string{}
	if app.Pool != SystemDisk {
		return drop, nil
	}
	other := svc.Conflict("move_own_folder", "Die App nutzt einen selbst gewählten Ordner in ihrem App-Ordner. Bitte stelle ihn in den Einstellungen der App zuerst auf den Standardordner oder einen Ordner aus „Dateien“ um.")
	for key, v := range app.Settings {
		volume, ok := strings.CutPrefix(key, FolderKey(""))
		if !ok || !strings.HasPrefix(v, "/") {
			continue
		}
		if rel, own := ownFolder(app.ID, v); own {
			if rel != volume {
				return nil, other
			}
			drop[key] = v
		}
	}
	ov, err := s.loadOverride(app.ID)
	if err != nil {
		return nil, err
	}
	for _, f := range ov.Folders {
		if _, own := ownFolder(app.ID, f.Folder); own {
			return nil, other
		}
	}
	return drop, nil
}

// moveFree ist der freie Platz am neuen Ort (nil: nicht messbar).
func (s *Service) moveFree(ctx context.Context, target store.App) (*uint64, error) {
	if target.Pool != SystemDisk {
		ds, err := s.Storage.Dataset(ctx, target.Pool)
		if err != nil {
			return nil, err
		}
		if !filepath.IsAbs(ds.Mountpoint) {
			return nil, svc.Conflict("pool_offline", "Der gewählte Speicher ist nicht verfügbar.")
		}
		return &ds.AvailableBytes, nil
	}
	dir, err := s.systemDataDir(target.ID)
	if err != nil {
		return nil, err
	}
	parent, err := writableParent(dir)
	if err != nil {
		return nil, svc.Conflict("app_access", "Kein Schreibzugriff auf den Datenordner. Bitte Speicher und Ordnerrechte prüfen.")
	}
	var st syscall.Statfs_t
	if err := syscall.Statfs(parent, &st); err != nil {
		return nil, nil
	}
	free := st.Bavail * uint64(st.Bsize)
	return &free, nil
}

func moveNeed(size uint64, pool string) uint64 {
	if pool == SystemDisk {
		return size + size/50 + moveSystemReserve
	}
	return size + size/50 + movePoolReserve
}

// moveKeep sind Einträge, die ein leeres Dateisystem selbst mitbringt.
func moveKeep(name string) bool { return name == ".zfs" || name == "lost+found" }

func emptyDir(dir string) (bool, error) {
	list, err := os.ReadDir(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return true, nil
	}
	if err != nil {
		return false, err
	}
	return !slices.ContainsFunc(list, func(e fs.DirEntry) bool { return !moveKeep(e.Name()) }), nil
}

var errMoveOccupied = svc.Conflict("move_target_not_empty", "Im neuen Speicherbereich liegen schon Daten dieser App, zum Beispiel von einem früheren Umzug. Bitte prüfe und lösche sie zuerst.")

func (s *Service) checkMoveTarget(ctx context.Context, target store.App) error {
	dir, exists, err := s.existingDataDir(ctx, target)
	if err != nil || !exists {
		return err
	}
	empty, err := emptyDir(dir)
	if err == nil && !empty {
		err = errMoveOccupied
	}
	return err
}

// MoveTargets nennt die Speicherbereiche, in die eine App ziehen kann.
func (s *Service) MoveTargets(ctx context.Context, a plans.Actor, id string) (MovePlan, error) {
	app, err := s.editable(ctx, a, id)
	if err != nil {
		return MovePlan{}, err
	}
	plan := MovePlan{Pool: app.Pool, Targets: []MoveTarget{}}
	if _, exists, err := s.existingDataDir(ctx, app); err != nil || !exists {
		plan.Blocked = "data_missing"
	} else if _, err := s.ownFolders(app); err != nil {
		plan.Blocked = "own_folder"
	} else if !s.hasProject(id) {
		plan.Blocked = "app_files_missing"
	}
	// Läuft gerade eine Messung aller Apps, fehlt die Größe hier.
	if s.disk.mu.TryLock() {
		plan.DataBytes = s.dataSize(ctx, app)
		s.disk.mu.Unlock()
	}

	sets, err := s.Storage.FileDatasets(ctx)
	if err != nil {
		return MovePlan{}, err
	}
	pools := []string{}
	for _, ds := range sets {
		if ds.Kind == "pool" {
			pools = append(pools, ds.Name)
		}
	}
	slices.Sort(pools)
	if filepath.IsAbs(s.SystemDir) {
		pools = append([]string{SystemDisk}, pools...)
	}
	for _, pool := range pools {
		if pool == app.Pool {
			continue
		}
		target := movedApp(app, pool)
		t := MoveTarget{Pool: pool}
		t.FreeBytes, err = s.moveFree(ctx, target)
		if err == nil {
			err = s.checkMoveTarget(ctx, target)
		}
		switch {
		case errors.Is(err, errMoveOccupied):
			t.Problem = "occupied"
		case err != nil:
			t.Problem = "offline"
		case t.FreeBytes != nil && plan.DataBytes != nil && *t.FreeBytes < moveNeed(uint64(max(*plan.DataBytes, 0)), pool):
			t.Problem = "space"
		}
		plan.Targets = append(plan.Targets, t)
	}
	return plan, nil
}

func (s *Service) hasProject(id string) bool {
	p, err := s.project(id)
	if err != nil {
		return false
	}
	_, err = os.Stat(p.File())
	return err == nil
}

// MoveApp verschiebt eine App samt Einstellungen und Daten in einen anderen
// Speicherbereich (Auftrag im Hintergrund). Die App steht, solange kopiert
// wird. Schlägt etwas fehl, läuft sie am alten Ort weiter; die alten Daten
// löscht oraOS nie selbst.
func (s *Service) MoveApp(ctx context.Context, a plans.Actor, id, pool string) (store.Job, error) {
	app, err := s.editable(ctx, a, id)
	if err != nil {
		return store.Job{}, err
	}
	if err := s.checkPool(ctx, pool); err != nil {
		return store.Job{}, err
	}
	if pool == app.Pool {
		return store.Job{}, svc.Bad("same_pool", "Die App liegt schon in diesem Speicherbereich.")
	}
	if !s.hasProject(id) {
		return store.Job{}, svc.Conflict("app_files_missing", "Die Dateien der App fehlen. Bitte „Aktualisieren“ wählen.")
	}
	if _, err := s.ownFolders(app); err != nil {
		return store.Job{}, err
	}
	target := movedApp(app, pool)
	if _, err := s.moveFree(ctx, target); err != nil {
		return store.Job{}, err
	}
	if err := s.checkMoveTarget(ctx, target); err != nil {
		return store.Job{}, err
	}
	if err := s.acquireChange(ctx, app, "move"); err != nil {
		return store.Job{}, err
	}
	// Bis zur Sperre kann ein anderer Auftrag die App geändert haben.
	fresh, err := s.appByID(ctx, id)
	if err == nil && (fresh.Pool != app.Pool || fresh.State != app.State) {
		err = svc.Conflict("app_busy", "Die App wurde gerade geändert. Bitte versuche es noch einmal.")
	}
	if err != nil {
		s.release(id)
		return store.Job{}, err
	}
	s.audit(ctx, a, JobMove, "started", map[string]any{"id": id, "from": app.Pool, "to": pool})
	return s.startJob(ctx, a, JobMove, id, func(ctx context.Context, progress progressFn) (any, error) {
		// Große Datenmengen brauchen länger als die übliche Auftragsgrenze.
		ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), moveTimeout)
		defer cancel()
		return s.runMove(ctx, a, fresh, pool, progress)
	}, "Der Umzug hat nicht geklappt. Details stehen im Systemprotokoll.")
}

func (s *Service) runMove(ctx context.Context, a plans.Actor, app store.App, pool string, progress progressFn) (any, error) {
	id, target := app.ID, movedApp(app, pool)
	progress(0.02, "Speicherplatz wird geprüft …")
	src, exists, err := s.existingDataDir(ctx, app)
	if err != nil {
		return nil, err
	}
	if !exists {
		return nil, svc.Conflict("move_data_missing", "Der Datenordner der App fehlt. Bitte den Speicher prüfen.")
	}
	folders, err := s.ownFolders(app)
	if err != nil {
		return nil, err
	}
	size, err := treeSize(ctx, src)
	if err != nil {
		return nil, err
	}
	free, err := s.moveFree(ctx, target)
	if err != nil {
		return nil, err
	}
	if need := moveNeed(size, pool); free != nil && *free < need {
		return nil, svc.Conflict("no_space", fmt.Sprintf("Im neuen Speicherbereich ist zu wenig Platz: Gebraucht werden etwa %d MiB, frei sind %d MiB.", need>>20, *free>>20))
	}
	// Das Ziel anlegen, solange die App noch läuft: Ein Fehler hier stört sie nicht.
	dst, err := s.dataDir(ctx, a, target)
	if err != nil {
		return nil, err
	}
	if Overlaps(dst, []string{src}) {
		return nil, svc.Internal("", fmt.Errorf("Umzug von %s nach %s überschneidet sich", src, dst))
	}
	// Erst jetzt ist ein vorher ausgehängtes Dataset sicher sichtbar.
	if empty, err := emptyDir(dst); err != nil {
		return nil, err
	} else if !empty {
		return nil, errMoveOccupied
	}

	m := moveMark{
		Phase: moveCopy, Owned: true, State: app.State, Message: app.Message, Folders: folders,
		From: moveSpot{app.Pool, app.Dataset, src}, To: moveSpot{pool, target.Dataset, dst},
	}
	if err := s.saveRecovery(ctx, id); err != nil {
		return nil, err
	}
	if err := s.writeMove(id, m); err != nil {
		return nil, err
	}
	fail := func(err error) (any, error) {
		s.log().Error("Umzug der App fehlgeschlagen", "app", id, "err", err)
		bg, cancel := context.WithTimeout(context.Background(), time.Hour)
		defer cancel()
		m.Phase = moveCopy
		uerr := s.writeMove(id, m)
		if uerr == nil {
			uerr = s.undoMove(bg, id, m)
		}
		if uerr != nil {
			s.log().Error("Umzug nicht zurückgenommen", "app", id, "err", uerr)
			s.failApp(id, "Der Umzug hat nicht geklappt und ließ sich nicht ganz zurücknehmen. Die bisherigen Daten sind unverändert. Bitte starte oraOS neu, damit es das erneut versucht.")
			s.publish(id)
			return nil, err
		}
		s.settleMove(bg, id, m)
		return nil, moveError(err)
	}
	if err := s.Store.SetAppState(ctx, id, StateUpdating, ""); err != nil {
		return fail(err)
	}
	s.publish(id)

	progress(0.05, "App wird angehalten …")
	if err := s.composeDown(ctx, id); err != nil {
		return fail(svc.Failed("Die App ließ sich nicht anhalten.", err))
	}
	progress(0.1, "Daten werden kopiert …")
	last := time.Now()
	if err := copyTree(ctx, src, dst, func(done uint64) {
		if size > 0 && time.Since(last) > 2*time.Second {
			last = time.Now()
			progress(0.1+0.78*min(1, float64(done)/float64(size)), "Daten werden kopiert …")
		}
	}); err != nil {
		return fail(err)
	}
	progress(0.9, "Einstellungen werden übernommen …")
	if err := s.moveProject(ctx, id, src, dst); err != nil {
		return fail(err)
	}
	if err := s.setLocation(ctx, id, m.To, folders, false); err != nil {
		return fail(err)
	}
	m.Phase = moveStart
	if err := s.writeMove(id, m); err != nil {
		return fail(err)
	}
	progress(0.94, "App wird am neuen Ort eingerichtet …")
	if app.State == StateRunning {
		if err := s.localUp(ctx, id); err != nil {
			return fail(svc.Failed("Die App ließ sich am neuen Ort nicht starten.", err))
		}
	}
	s.settleMove(ctx, id, m)
	s.refreshLater(id)
	return MoveResult{AppID: id, Pool: pool, OldPool: app.Pool, OldPath: oldPath(id, m.From)}, nil
}

// oldPath nennt die alten Daten so, wie „Dateien“ und „Speicher“ sie zeigen.
func oldPath(id string, from moveSpot) string {
	if from.Pool == SystemDisk {
		return AppDataDir + "/" + id
	}
	return from.Dataset
}

func moveError(err error) error {
	if errors.Is(err, syscall.ENOSPC) || errors.Is(err, syscall.EDQUOT) {
		return svc.Conflict("no_space", "Im neuen Speicherbereich ist kein Platz mehr. Die App bleibt am alten Ort.")
	}
	return err
}

// settleMove stellt nach dem Umzug (oder seiner Rücknahme) den vorherigen
// Zustand her. Der Ort steht dann fest, die Notiz entfällt. Lief die App,
// startet localUp sie; ein zweiter Aufruf bei laufender App ändert nichts.
func (s *Service) settleMove(ctx context.Context, id string, m moveMark) {
	state, msg := endState(m.State), m.Message
	if m.State == StateRunning {
		msg = ""
		if err := s.localUp(ctx, id); err != nil {
			s.log().Error("App nach dem Umzug nicht gestartet", "app", id, "err", err)
			state, msg = StateError, "Die App ließ sich nach dem Umzug nicht starten. Bitte „Starten“ oder „Aktualisieren“ wählen."
		}
	} else if err := s.localCreate(ctx, id); err != nil {
		// „Starten“ legt fehlende Container selbst an.
		s.log().Warn("Container nach dem Umzug nicht angelegt", "app", id, "err", err)
	} else {
		_ = os.Remove(s.recoveryFile(id))
	}
	if err := os.Remove(s.moveFile(id)); err != nil && !errors.Is(err, fs.ErrNotExist) {
		s.log().Error("Umzugsnotiz nicht entfernt", "app", id, "err", err)
	}
	if err := s.Store.SetAppState(ctx, id, state, msg); err != nil {
		s.log().Error("App-Zustand konnte nicht gesetzt werden", "app", id, "err", err)
	}
	s.publish(id)
}

// undoMove setzt Dateien und Eintrag der App auf den alten Ort zurück und
// räumt die halbe Kopie weg. Mehrfaches Ausführen schadet nicht.
func (s *Service) undoMove(ctx context.Context, id string, m moveMark) error {
	// Ein Container am neuen Ort darf nicht in die Rücknahme schreiben.
	down := s.composeDown(ctx, id)
	if err := s.rewriteProject(id, m.To.Dir, m.From.Dir); err != nil {
		return err
	}
	if err := s.setLocation(ctx, id, m.From, m.Folders, true); err != nil {
		return err
	}
	if down != nil {
		s.log().Warn("Halbe Kopie bleibt liegen: App ließ sich nicht anhalten", "app", id, "err", down)
		return nil
	}
	if err := s.clearCopy(ctx, id, m); err != nil {
		s.log().Warn("Halbe Kopie nicht vollständig entfernt", "app", id, "dir", m.To.Dir, "err", err)
	}
	return nil
}

// clearCopy löscht nur, was der Umzug selbst in den vorher leeren Ordner
// geschrieben hat – und nur, wenn der Ordner noch derselbe ist.
func (s *Service) clearCopy(ctx context.Context, id string, m moveMark) error {
	if !m.Owned {
		return nil
	}
	dir, exists, err := s.existingDataDir(ctx, store.App{ID: id, Pool: m.To.Pool, Dataset: m.To.Dataset})
	if err != nil || !exists {
		return err
	}
	if dir != m.To.Dir || Overlaps(dir, []string{m.From.Dir}) {
		return fmt.Errorf("unerwarteter Zielordner %s", dir)
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return err
	}
	defer root.Close()
	list, err := os.ReadDir(dir)
	if err != nil {
		return err
	}
	for _, e := range list {
		if !moveKeep(e.Name()) {
			if err := root.RemoveAll(e.Name()); err != nil {
				return err
			}
		}
	}
	if m.To.Pool == SystemDisk {
		return os.Remove(dir)
	}
	return nil
}

// setLocation trägt den Speicherbereich ein; Ordner im eigenen App-Ordner
// entfallen dabei (back: kommen zurück).
func (s *Service) setLocation(ctx context.Context, id string, to moveSpot, folders map[string]string, back bool) error {
	if len(folders) > 0 {
		app, err := s.Store.AppByID(ctx, id)
		if err != nil {
			return err
		}
		settings := maps.Clone(app.Settings)
		for k, v := range folders {
			if back {
				settings[k] = v
			} else {
				delete(settings, k)
			}
		}
		if err := s.Store.UpdateAppSettings(ctx, id, app.Ports, settings); err != nil {
			return err
		}
	}
	res, err := s.Store.DB().ExecContext(ctx,
		"UPDATE apps SET pool = ?, dataset = ?, updated_at = unixepoch() WHERE id = ?", to.Pool, to.Dataset, id)
	if err != nil {
		return err
	}
	if n, err := res.RowsAffected(); err != nil || n != 1 {
		return errors.Join(err, fmt.Errorf("App %s nicht gefunden", id))
	}
	return nil
}

// moveProject stellt die Dateien der App auf den neuen Ort um und prüft, dass
// Docker keinen Ordner mehr vom alten Ort einbindet. Sonst schriebe die App
// dorthin weiter, und beim Aufräumen gingen Daten verloren.
func (s *Service) moveProject(ctx context.Context, id, from, to string) error {
	if err := s.rewriteProject(id, from, to); err != nil {
		return err
	}
	raw, err := s.composeConfig(ctx, id)
	if err != nil {
		return svc.Failed("Die Einstellungen der App ließen sich nicht auf den neuen Ort umstellen.", err)
	}
	var doc struct {
		Services map[string]struct{ Volumes []any }
	}
	if err := json.Unmarshal(raw, &doc); err != nil {
		return svc.Internal("", err)
	}
	for name, sv := range doc.Services {
		for _, v := range sv.Volumes {
			var source string
			switch v := v.(type) {
			case string:
				source, _, _ = strings.Cut(v, ":")
			case map[string]any:
				source, _ = v["source"].(string)
			}
			if filepath.IsAbs(source) && within(filepath.Clean(source), from) {
				return svc.Failed("Die Einstellungen der App ließen sich nicht auf den neuen Ort umstellen.",
					fmt.Errorf("Dienst %s bindet weiter %s ein", name, source))
			}
		}
	}
	return nil
}

// rewriteProject ersetzt in den Dateien der App einen Datenordner durch einen
// anderen. Alles übrige (Image-Versionen, Grenzen, Kennwörter) bleibt.
func (s *Service) rewriteProject(id, from, to string) error {
	for _, n := range []string{"compose.yaml", ".env", originalCompose, originalEnv} {
		p := filepath.Join(s.Dir, id, n)
		raw, err := os.ReadFile(p)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return err
		}
		if next := movePaths(raw, from, to); !bytes.Equal(raw, next) {
			if err := writeFileAtomic(p, next, 0o600); err != nil {
				return err
			}
		}
	}
	return nil
}

// movePaths ersetzt den Pfad from nur als Ganzes: nicht in längeren Namen
// (/a/db in /a/db2 oder /mnt/a/db) und nicht im Ziel einer Einbindung
// („target:“ oder hinter einem Doppelpunkt), denn das ist ein Pfad im Container.
func movePaths(raw []byte, from, to string) []byte {
	part := func(c byte) bool {
		return c == '.' || c == '_' || c == '-' || c >= 0x80 ||
			'0' <= c && c <= '9' || 'a' <= c && c <= 'z' || 'A' <= c && c <= 'Z'
	}
	var out bytes.Buffer
	for line := range bytes.Lines(raw) {
		if bytes.HasPrefix(bytes.TrimLeft(line, " \t-"), []byte("target:")) {
			out.Write(line)
			continue
		}
		for at := 0; ; {
			i := bytes.Index(line[at:], []byte(from))
			if i < 0 {
				out.Write(line[at:])
				break
			}
			start, end := at+i, at+i+len(from)
			out.Write(line[at:start])
			if start > 0 && (part(line[start-1]) || line[start-1] == '/' || line[start-1] == ':') || end < len(line) && part(line[end]) {
				out.WriteString(from)
			} else {
				out.WriteString(to)
			}
			at = end
		}
	}
	return out.Bytes()
}

// treeSize ist der Platz, den eine Kopie höchstens braucht. Anders als
// dirSize meldet es Lesefehler: Eine unvollständige Kopie wäre Datenverlust.
func treeSize(ctx context.Context, dir string) (uint64, error) {
	var n uint64
	err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err == nil {
			err = ctx.Err()
		}
		if err != nil {
			// Die laufende App darf Dateien entfernen.
			if p != dir && errors.Is(err, fs.ErrNotExist) {
				return nil
			}
			return err
		}
		if d.IsDir() && p != dir && filepath.Dir(p) == dir && skipTop(d.Name()) {
			return fs.SkipDir
		}
		n += 4096
		if d.Type().IsRegular() {
			if fi, err := d.Info(); err == nil {
				n += uint64(fi.Size()+4095) &^ 4095
			}
		}
		return nil
	})
	return n, err
}

type countingWriter struct {
	w    io.Writer
	n    uint64
	tell func(uint64)
}

func (c *countingWriter) Write(b []byte) (int, error) {
	n, err := c.w.Write(b)
	c.n += uint64(n)
	c.tell(c.n)
	return n, err
}

// copyTree kopiert den Datenordner einer angehaltenen App mit Besitzern,
// Rechten und Zeiten – auf demselben Weg wie Sicherung und Wiederherstellung.
func copyTree(ctx context.Context, src, dst string, tell func(uint64)) error {
	root, err := os.OpenRoot(dst)
	if err != nil {
		return err
	}
	defer root.Close()
	pr, pw := io.Pipe()
	warn := &warnings{}
	wrote := make(chan error, 1)
	go func() {
		tw := tar.NewWriter(&countingWriter{w: pw, tell: tell})
		err := writeDataTree(ctx, tw, src, warn)
		if err == nil {
			err = tw.Close()
		}
		_ = pw.CloseWithError(err)
		wrote <- err
	}()
	err = readTree(root, dst, pr)
	_ = pr.CloseWithError(errors.Join(err, io.ErrClosedPipe))
	werr := <-wrote
	if err == nil {
		err = werr
	}
	if err != nil {
		return err
	}
	if warn.incomplete {
		return svc.Failed("Einige Daten der App ließen sich nicht kopieren.", errors.New(strings.Join(warn.result(), " ")))
	}
	f, err := os.Open(dst)
	if err != nil {
		return err
	}
	defer f.Close()
	return unix.Syncfs(int(f.Fd()))
}

func readTree(root *os.Root, dst string, r io.Reader) error {
	asRoot := os.Geteuid() == 0
	var top *tar.Header
	var dirs, links []dirMeta
	tr := tar.NewReader(r)
	for {
		h, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return err
		}
		rel := strings.TrimSuffix(strings.TrimPrefix(h.Name, "data/"), "/")
		if rel == "" {
			top = h
			continue
		}
		if !cleanRel(rel) {
			return fmt.Errorf("ungültiger Pfad %q", h.Name)
		}
		if err := extractEntry(root, tr, h, rel, asRoot, &dirs, &links); err != nil {
			return err
		}
	}
	// Den Rest lesen, damit der Schreiber sauber endet.
	if _, err := io.Copy(io.Discard, r); err != nil {
		return err
	}
	// Rechte der Ordner von innen nach außen setzen, danach die Links.
	for _, d := range slices.Backward(dirs) {
		if err := applyMeta(filepath.Join(dst, d.rel), d.h, asRoot); err != nil {
			return err
		}
	}
	for _, l := range links {
		if err := makeLink(root, l.rel, l.h, asRoot); err != nil {
			return err
		}
	}
	if top == nil {
		return errors.New("Datenordner nicht gelesen")
	}
	return applyMeta(dst, top, asRoot)
}

// recoverMoves führt Umzüge nach einem Absturz zu Ende: Vor dem Umschalten
// geht es zurück an den alten Ort, danach startet die App am neuen.
func (s *Service) recoverMoves(ctx context.Context) {
	list, err := s.Store.ListApps(ctx)
	if err != nil {
		return
	}
	for _, app := range list {
		if !validID(app.ID) || s.checkMove(app.ID) == nil {
			continue
		}
		m, err := s.readMove(app.ID)
		if err != nil || m == nil {
			s.log().Error("Umzugsnotiz nicht lesbar", "app", app.ID, "err", err)
			continue
		}
		if s.acquire(app.ID, "move") != nil {
			continue
		}
		_ = s.Store.SetAppState(ctx, app.ID, StateUpdating, "")
		s.mu.Lock()
		s.wg.Add(1)
		s.mu.Unlock()
		go func() {
			defer s.wg.Done()
			defer s.release(app.ID)
			// Aufräumen und Starten dauern länger als der Start von oraOS.
			bg, cancel := context.WithTimeout(context.WithoutCancel(ctx), time.Hour)
			defer cancel()
			s.log().Warn("Unterbrochener Umzug wird abgeschlossen", "app", app.ID, "phase", m.Phase)
			if m.Phase == moveCopy {
				if err := s.undoMove(bg, app.ID, *m); err != nil {
					s.log().Error("Umzug nicht zurückgenommen", "app", app.ID, "err", err)
					s.failApp(app.ID, "Ein unterbrochener Umzug ließ sich nicht zurücknehmen. Die bisherigen Daten sind unverändert. Bitte prüfe den Speicher und starte oraOS neu.")
					s.publish(app.ID)
					return
				}
			}
			s.settleMove(bg, app.ID, *m)
		}()
	}
}
