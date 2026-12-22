package apps

import (
	"archive/tar"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"syscall"
	"time"

	"golang.org/x/sys/unix"

	"oraos/internal/backupdest"
	"oraos/internal/plans"
	"oraos/internal/store"
	"oraos/internal/svc"
)

// Phasen des Datentauschs im Journal.
const (
	phaseSwap = "swap" // alte Daten werden beiseitegelegt oder zurückgeholt
	phaseNew  = "new"  // alle alten liegen beiseite, neue werden eingesetzt
	phaseDone = "done" // fertig, die alten Daten können weg
)

// restoreState steht während einer Wiederherstellung im Datenordner. Nach
// einem Absturz entscheidet Recover damit, ob die alten Daten zurückkommen.
type restoreState struct {
	Phase   string    `json:"phase"` // phaseSwap, phaseNew oder phaseDone
	Backup  string    `json:"backup"`
	At      time.Time `json:"at"`
	Project bool      `json:"project,omitempty"`
}

// Compose und Zugangsdaten gehören ausschließlich in den geschützten
// Projektordner. Das Journal im Datenordner darf keine Dateinamen vorgeben.
const restoreProjectFile = ".oraos-restore-project.json"

type previousProject struct {
	ID       string
	At       time.Time
	Files    fileSnap
	RootMode fs.FileMode
	UID, GID int
	Ports    map[string]int
	Settings map[string]string
	Custom   bool
	Version  string
}

func (s *Service) saveProject(app store.App, at time.Time, dataDir string, installed bool) error {
	dir := filepath.Join(s.Dir, app.ID)
	if err := ensureDir(dir, 0o755); err != nil {
		return err
	}
	fi, err := os.Lstat(dataDir)
	if err != nil {
		return err
	}
	prev := previousProject{ID: app.ID, At: at, RootMode: fi.Mode(), UID: -1, GID: -1}
	if stat, ok := fi.Sys().(*syscall.Stat_t); ok {
		prev.UID, prev.GID = int(stat.Uid), int(stat.Gid)
	}
	if installed {
		prev.Ports, prev.Settings, prev.Custom, prev.Version = app.Ports, app.Settings, app.Custom, app.Version
		prev.Files = fileSnap{}
		for _, name := range backupProjectFiles {
			b, _, err := readProjectFile(filepath.Join(dir, name))
			if err != nil {
				return err
			}
			prev.Files[name] = b
		}
	}
	raw, err := json.Marshal(prev)
	if err != nil {
		return err
	}
	return writeFileAtomic(filepath.Join(dir, restoreProjectFile), raw, 0600)
}

func (s *Service) rollbackProject(ctx context.Context, id, dataDir string, at time.Time) error {
	dir := filepath.Join(s.Dir, id)
	raw, err := os.ReadFile(filepath.Join(dir, restoreProjectFile))
	if err != nil {
		return err
	}
	var prev previousProject
	if json.Unmarshal(raw, &prev) != nil || prev.ID != id || !prev.At.Equal(at) || !prev.RootMode.IsDir() {
		return errors.New("Projektstand passt nicht zur Wiederherstellung")
	}
	if os.Geteuid() == 0 {
		if err := os.Lchown(dataDir, prev.UID, prev.GID); err != nil {
			return err
		}
	}
	if err := os.Chmod(dataDir, prev.RootMode); err != nil {
		return err
	}
	if prev.Files == nil {
		return nil // Vor der Wiederherstellung war die App nicht installiert.
	}
	for _, name := range backupProjectFiles {
		if _, ok := prev.Files[name]; !ok {
			return errors.New("unvollständiger Projektstand")
		}
	}
	for _, name := range backupProjectFiles {
		p := filepath.Join(dir, name)
		if b := prev.Files[name]; b != nil {
			if err := writeFileAtomic(p, b, 0600); err != nil {
				return err
			}
		} else if err := os.Remove(p); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
	}
	if err := s.Store.UpdateAppSettings(ctx, id, prev.Ports, prev.Settings); err != nil {
		return err
	}
	return s.Store.SetAppCustom(ctx, id, prev.Custom, prev.Version)
}

func (s *Service) clearProjectCopy(id string) {
	if err := os.Remove(filepath.Join(s.Dir, id, restoreProjectFile)); err != nil && !errors.Is(err, fs.ErrNotExist) {
		s.log().Warn("Alter Projektstand nicht aufgeräumt", "app", id, "err", err)
	}
}

// Vor jedem Vorgang, der Container starten kann, unter der App-Sperre
// prüfen. Ein fehlgeschlagenes Zurückholen darf nicht überschrieben werden.
func (s *Service) checkRestore(ctx context.Context, app store.App) error {
	dir, has, err := s.existingDataDir(ctx, app)
	if err != nil {
		return err
	}
	if !has {
		// Ohne Zugriff auf den Datenträger kann kein Journal gelesen werden.
		if _, err := os.Lstat(filepath.Join(s.Dir, app.ID, restoreProjectFile)); !errors.Is(err, fs.ErrNotExist) {
			return svc.Conflict("restore_pending", "Die Wiederherstellung ist noch offen. Bitte den Speicher prüfen und oraOS neu starten.")
		}
		return nil
	}
	return checkJournal(dir)
}

func checkJournal(dir string) error {
	st, err := readJournal(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return svc.Conflict("restore_pending", "Das Protokoll der Wiederherstellung ist nicht lesbar. Bitte den Speicher prüfen.")
	}
	if st.Phase != phaseDone {
		return svc.Conflict("restore_pending", "Im Datenordner liegt noch eine unterbrochene Wiederherstellung. Bitte oraOS neu starten und es erneut versuchen.")
	}
	return nil
}

func (s *Service) acquireChange(ctx context.Context, app store.App, op string) error {
	if err := s.acquire(app.ID, op); err != nil {
		return err
	}
	if op != "stop" {
		if err := s.checkRestore(ctx, app); err != nil {
			s.release(app.ID)
			return err
		}
	}
	return nil
}

// RestoreApp stellt eine App aus einer Sicherung wieder her (Auftrag im
// Hintergrund). Ist die App installiert, werden ihre Dateien und Daten durch
// den Stand der Sicherung ersetzt; sonst wird sie neu eingerichtet. Schlägt
// etwas fehl, kommt der vorherige Stand zurück.
func (s *Service) RestoreApp(ctx context.Context, a plans.Actor, dir, file string) (store.Job, error) {
	if !a.Admin {
		return store.Job{}, svc.Forbidden("forbidden", "Das darf nur ein Administrator.")
	}
	if err := s.ready(); err != nil {
		return store.Job{}, err
	}
	f, err := OpenBackupFile(dir, file)
	if err != nil {
		return store.Job{}, err
	}
	gz, _, man, err := openBackup(f)
	if gz != nil {
		_ = gz.Close()
	}
	_ = f.Close()
	if err != nil {
		return store.Job{}, err
	}
	if strings.HasSuffix(file, ".update.tar.gz") && len(man.Images) == 0 {
		return store.Job{}, badBackup("Image-Versionen fehlen")
	}
	if fid, _, _ := splitBackupFile(file); fid != man.App {
		return store.Job{}, badBackup("gehört zu einer anderen App")
	}
	id := man.App
	if !man.Custom {
		cat, err := s.catalog()
		if err != nil {
			return store.Job{}, err
		}
		if _, ok := cat.Get(man.CatalogID); !ok {
			return store.Job{}, svc.Conflict("app_not_in_catalog", "Diese App gibt es nicht mehr im Katalog – die Sicherung lässt sich nicht einspielen.")
		}
	}
	if err := s.acquire(id, "restore"); err != nil {
		return store.Job{}, err
	}
	app, err := s.Store.AppByID(ctx, id)
	installed := err == nil
	switch {
	case installed:
		if app.State == StateInstalling || app.State == StateRemoving {
			s.release(id)
			return store.Job{}, svc.Conflict("app_busy", "Mit dieser App passiert gerade schon etwas. Bitte warte, bis es fertig ist.")
		}
		if err := s.checkRestore(ctx, app); err != nil {
			s.release(id)
			return store.Job{}, err
		}
	case errors.Is(err, store.ErrNotFound):
		pool := man.Pool
		if s.checkPool(ctx, pool) != nil {
			pool = s.defaultPool(ctx)
		}
		if pool == "" {
			s.release(id)
			return store.Job{}, svc.Conflict("no_pool", "Es gibt keinen Speicherbereich für die App. Bitte zuerst einen Pool anlegen.")
		}
		app, err = s.Store.CreateApp(ctx, store.App{
			ID: id, CatalogID: man.CatalogID, Name: man.Name, Custom: man.Custom, Pool: pool,
			Dataset: appDataset(pool, id), Ports: man.Ports, Settings: man.Settings,
			Version: man.Version, State: StateInstalling,
		})
		if err != nil {
			s.release(id)
			if errors.Is(err, store.ErrExists) {
				return store.Job{}, svc.Conflict("app_installed", "Diese App wird gerade eingerichtet.")
			}
			return store.Job{}, err
		}
		s.publish(id)
	default:
		s.release(id)
		return store.Job{}, err
	}
	s.audit(ctx, a, JobRestore, "started", map[string]any{"id": id, "file": file, "installed": installed})
	return s.startJob(ctx, a, JobRestore, id, func(ctx context.Context, progress progressFn) (any, error) {
		return nil, s.runRestore(ctx, a, app, installed, dir, file, man, progress)
	}, "Die Wiederherstellung hat nicht geklappt. Details stehen im Systemprotokoll.")
}

func (s *Service) runRestore(ctx context.Context, a plans.Actor, app store.App, installed bool,
	dir, file string, man BackupManifest, progress progressFn) error {
	id := app.ID
	prev := app.State
	if installed {
		if err := s.saveRecovery(ctx, id); err != nil {
			return err
		}
		if err := s.Store.SetAppState(ctx, id, StateUpdating, ""); err != nil {
			return err
		}
		s.publish(id)
	}
	dataDir := ""
	journaled := false
	fail := func(err error) error {
		var rerr error
		if journaled {
			if rerr = s.rollbackStopped(context.Background(), id, dataDir); rerr != nil {
				s.log().Error("Alte Daten nach fehlgeschlagener Wiederherstellung nicht zurückgeholt", "app", id, "err", rerr)
			}
		} else if dataDir != "" {
			_ = os.RemoveAll(filepath.Join(dataDir, restoreNew))
			s.clearProjectCopy(id)
		}
		msg := "Die Wiederherstellung hat nicht geklappt: " + message(err, "Details stehen im Systemprotokoll.")
		if rerr != nil {
			msg += " Die bisherigen Daten liegen noch im Datenordner. Starte oraOS neu, damit es das Zurückholen erneut versucht."
			// Der Eintrag bleibt, damit recoverRestores die Daten zurückholt.
			s.failApp(id, msg)
			s.publish(id)
			return err
		}
		if !installed {
			_ = s.composeDown(context.Background(), id)
			s.abortInstall(id)
			s.publish(id)
			return err
		}
		bctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
		defer cancel()
		if prev == StateRunning {
			if derr := s.localUp(bctx, id); derr == nil {
				_ = s.Store.SetAppState(bctx, id, StateRunning, "")
				return err
			}
		} else if prev == StateStopped {
			_ = s.Store.SetAppState(bctx, id, StateStopped, "")
			return err
		}
		s.failApp(id, msg)
		return err
	}

	if installed {
		progress(0.05, "App wird angehalten …")
		if err := s.composeDown(ctx, id); err != nil {
			return fail(svc.Failed("Die App ließ sich nicht anhalten.", err))
		}
	}
	progress(0.1, "Speicherplatz wird vorbereitet …")
	d, err := s.dataDir(ctx, a, app)
	if err != nil {
		return fail(err)
	}
	if Overlaps(dir, []string{d}) {
		return fail(svc.Bad("invalid_target", "Die Sicherung liegt in den Daten der App selbst."))
	}
	dataDir = d
	if _, err := os.Lstat(filepath.Join(dataDir, restoreOld)); !errors.Is(err, fs.ErrNotExist) {
		dataDir = ""
		return fail(svc.Conflict("restore_pending", "Im Datenordner liegt noch eine unterbrochene Wiederherstellung. Bitte oraOS neu starten und es erneut versuchen."))
	}

	progress(0.2, "Sicherung wird entpackt …")
	archive, err := s.extractBackup(ctx, dir, file, dataDir, man)
	if err != nil {
		return fail(noSpace(err))
	}

	progress(0.45, "Daten werden eingesetzt …")
	if installed || man.HasData {
		st := restoreState{Phase: phaseSwap, Backup: file, At: s.now().UTC(), Project: true}
		if err := s.saveProject(app, st.At, dataDir, installed); err != nil {
			return fail(err)
		}
		if err := writeJournal(dataDir, st); err != nil {
			return fail(err)
		}
		journaled = true
	}
	if man.HasData {
		if err := swapIn(dataDir); err != nil {
			return fail(err)
		}
		// Eigentümer und Modus des Hauptordners erst nach dem Sichern
		// des bisherigen Zustands ändern.
		applyMeta(dataDir, archive.top, os.Geteuid() == 0)
	} else if err := os.RemoveAll(filepath.Join(dataDir, restoreNew)); err != nil {
		// Sicherung ohne Datenteil: vorhandene Daten bleiben, wie sie sind.
		return fail(err)
	}

	progress(0.55, "Einstellungen werden geschrieben …")
	if err := ensureDir(filepath.Join(s.Dir, id), 0o755); err != nil {
		return fail(err)
	}
	for _, n := range backupProjectFiles {
		p := filepath.Join(s.Dir, id, n)
		if b, ok := archive.files[n]; ok {
			if err := writeFileAtomic(p, b, 0o600); err != nil {
				return fail(err)
			}
		} else if err := os.Remove(p); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return fail(err)
		}
	}
	settings := map[string]string{}
	if installed && len(man.Images) == 0 {
		for k, v := range app.Settings {
			settings[k] = v
		}
	}
	for k, v := range man.Settings {
		settings[k] = v
	}
	ports := man.Ports
	if len(ports) == 0 {
		ports = app.Ports
	}
	if err := s.Store.UpdateAppSettings(ctx, id, ports, settings); err != nil {
		return fail(err)
	}
	if installed && (app.Custom != man.Custom || app.Version != man.Version) {
		if err := s.Store.SetAppCustom(ctx, id, man.Custom, man.Version); err != nil {
			return fail(err)
		}
	}
	next, err := s.Store.AppByID(ctx, id)
	if err != nil {
		return fail(err)
	}
	version, err := s.restoreProjectConfig(ctx, a, next, dataDir, man, archive.files)
	if err != nil {
		return fail(err)
	}
	if err := s.deployImages(ctx, id, JobRestore, progress, man.Images); err != nil {
		return fail(err)
	}
	if len(man.Images) > 0 {
		version = man.Version
		// Die nächste automatische Prüfung soll die Rückkehr nicht gleich aufheben.
		if _, auto := s.appUpdate(ctx, id); auto {
			if err := s.SetAutoUpdate(ctx, a, id, false); err != nil {
				return fail(err)
			}
		}
	}
	if err := s.Store.SetAppVersion(ctx, id, version); err != nil {
		return fail(err)
	}
	if journaled {
		// Ohne diesen Vermerk holt der nächste Start die alten Daten zurück –
		// dann dürfen sie nicht gelöscht sein.
		if err := setPhase(dataDir, phaseDone); err != nil {
			return fail(err)
		}
		s.clearProjectCopy(id)
		if err := finishData(dataDir); err != nil {
			s.log().Warn("Aufräumen der Wiederherstellung wird beim Start nachgeholt", "app", id, "err", err)
		}
	}
	_ = os.Remove(s.recoveryFile(id))
	s.refreshLater(id)
	next.State = StateRunning
	if man.State == StateStopped {
		if err := s.runSimple(ctx, next, "stop", noProgress); err != nil {
			s.log().Warn("App nach der Wiederherstellung nicht angehalten", "app", id, "err", err)
		}
		return nil
	}
	return s.Store.SetAppState(ctx, id, StateRunning, "")
}

// cleanRel prüft einen relativen Pfad aus dem Archiv.
func cleanRel(rel string) bool {
	if rel == "" || rel == "." || strings.ContainsRune(rel, 0) || strings.HasPrefix(rel, "/") {
		return false
	}
	if path.Clean(rel) != rel || rel == ".." || strings.HasPrefix(rel, "../") {
		return false
	}
	return true
}

type dirMeta struct {
	rel string
	h   *tar.Header
}

type extractedBackup struct {
	files map[string][]byte
	top   *tar.Header
}

// extractBackup entpackt die Daten nach <dataDir>/.oraos-restore-new und
// liefert die Projektdateien. Alles wird über os.Root geschrieben, damit kein
// Eintrag aus dem Ordner herausführt. Symbolische Links entstehen erst ganz
// am Ende, sodass beim Schreiben nie einem Link gefolgt wird.
func (s *Service) extractBackup(ctx context.Context, dir, file, dataDir string, expected BackupManifest) (*extractedBackup, error) {
	f, err := OpenBackupFile(dir, file)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	gz, tr, man, err := openBackup(f)
	if err != nil {
		return nil, err
	}
	defer gz.Close()
	if !reflect.DeepEqual(man, expected) {
		return nil, badBackup("Die Sicherung hat sich seit dem Start verändert.")
	}

	newDir := filepath.Join(dataDir, restoreNew)
	if err := os.RemoveAll(newDir); err != nil {
		return nil, err
	}
	if err := os.Mkdir(newDir, 0o700); err != nil {
		return nil, err
	}
	root, err := os.OpenRoot(newDir)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	asRoot := os.Geteuid() == 0
	files := map[string][]byte{}
	var dirs []dirMeta
	var links []dirMeta
	var top *tar.Header
	for {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		h, err := tr.Next()
		if errors.Is(err, io.EOF) {
			// gzip vergleicht die Prüfsumme erst am Ende des Stroms.
			if _, err := io.Copy(io.Discard, gz); err != nil {
				return nil, badBackup("Archiv beschädigt")
			}
			break
		}
		if err != nil {
			return nil, badBackup("Archiv beschädigt")
		}
		switch {
		case strings.HasPrefix(h.Name, "project/"):
			n := strings.TrimPrefix(h.Name, "project/")
			if !slices.Contains(backupProjectFiles, n) || h.Typeflag != tar.TypeReg || h.Size > maxProjectFile || h.Size < 0 {
				return nil, badBackup("unerwartete Projektdatei")
			}
			b, err := io.ReadAll(io.LimitReader(tr, maxProjectFile+1))
			if err != nil || int64(len(b)) != h.Size {
				return nil, badBackup("Projektdatei unvollständig")
			}
			files[n] = b
		case h.Name == "data/" || h.Name == "data":
			if h.Typeflag != tar.TypeDir {
				return nil, badBackup("ungültiger Datenordner")
			}
			top = h
		case strings.HasPrefix(h.Name, "data/"):
			rel := strings.TrimSuffix(strings.TrimPrefix(h.Name, "data/"), "/")
			if !cleanRel(rel) {
				return nil, badBackup("ungültiger Pfad")
			}
			first, _, _ := strings.Cut(rel, "/")
			if skipTop(first) {
				continue
			}
			if err := extractEntry(root, tr, h, rel, asRoot, &dirs, &links); err != nil {
				return nil, err
			}
		default:
			return nil, badBackup("unerwarteter Eintrag")
		}
	}
	if man.HasData != (top != nil) {
		return nil, badBackup("Datenordner und Beschreibung passen nicht zusammen")
	}
	// Rechte der Ordner von innen nach außen setzen, danach die Links.
	for i := len(dirs) - 1; i >= 0; i-- {
		applyMeta(filepath.Join(newDir, dirs[i].rel), dirs[i].h, asRoot)
	}
	for _, l := range links {
		if err := makeLink(root, l.rel, l.h, asRoot); err != nil {
			return nil, err
		}
	}
	return &extractedBackup{files: files, top: top}, nil
}

func extractEntry(root *os.Root, tr *tar.Reader, h *tar.Header, rel string, asRoot bool, dirs, links *[]dirMeta) error {
	switch h.Typeflag {
	case tar.TypeDir:
		if err := mkdirAll(root, rel); err != nil {
			return err
		}
		*dirs = append(*dirs, dirMeta{rel, h})
	case tar.TypeReg:
		if h.Size < 0 {
			return badBackup("ungültige Größe")
		}
		if parent := path.Dir(rel); parent != "." {
			if err := mkdirAll(root, parent); err != nil {
				return err
			}
		}
		out, err := root.OpenFile(rel, os.O_WRONLY|os.O_CREATE|os.O_EXCL|syscall.O_NOFOLLOW, 0o600)
		if err != nil {
			if errors.Is(err, fs.ErrExist) {
				return badBackup("doppelter Eintrag")
			}
			return err
		}
		n, err := io.CopyN(out, tr, h.Size)
		if err == nil && n != h.Size {
			err = io.ErrUnexpectedEOF
		}
		if err != nil {
			_ = out.Close()
			if errors.Is(err, io.ErrUnexpectedEOF) || errors.Is(err, io.EOF) {
				return badBackup("Archiv unvollständig")
			}
			return err
		}
		if asRoot {
			_ = out.Chown(h.Uid, h.Gid)
		}
		_ = out.Chmod(entryMode(h))
		if err := out.Sync(); err != nil {
			_ = out.Close()
			return err
		}
		if err := out.Close(); err != nil {
			return err
		}
		mt := h.ModTime
		_ = os.Chtimes(filepath.Join(rootName(root), rel), mt, mt)
	case tar.TypeSymlink:
		if h.Linkname == "" || strings.ContainsRune(h.Linkname, 0) {
			return badBackup("ungültiger Link")
		}
		*links = append(*links, dirMeta{rel, h})
	default:
		// Andere Typen (z. B. harte Links) schreibt oraOS nicht – überspringen.
	}
	return nil
}

func rootName(r *os.Root) string { return r.Name() }

func entryMode(h *tar.Header) fs.FileMode {
	return h.FileInfo().Mode() & (fs.ModePerm | fs.ModeSetuid | fs.ModeSetgid | fs.ModeSticky)
}

func applyMeta(p string, h *tar.Header, asRoot bool) {
	if asRoot {
		_ = os.Lchown(p, h.Uid, h.Gid)
	}
	_ = os.Chmod(p, entryMode(h))
	_ = os.Chtimes(p, h.ModTime, h.ModTime)
}

// mkdirAll legt Ordner innerhalb von root an.
func mkdirAll(root *os.Root, rel string) error {
	cur := ""
	for _, part := range strings.Split(rel, "/") {
		if cur == "" {
			cur = part
		} else {
			cur += "/" + part
		}
		err := root.Mkdir(cur, 0o700)
		if err == nil {
			continue
		}
		if !errors.Is(err, fs.ErrExist) {
			return err
		}
		fi, lerr := root.Lstat(cur)
		if lerr != nil || !fi.IsDir() {
			return badBackup("Ordner und Datei mit gleichem Namen")
		}
	}
	return nil
}

// makeLink legt einen symbolischen Link an. Der Elternordner wird über root
// geöffnet und bleibt damit sicher innerhalb des Ordners.
func makeLink(root *os.Root, rel string, h *tar.Header, asRoot bool) error {
	parent, base := path.Dir(rel), path.Base(rel)
	if parent != "." {
		if err := mkdirAll(root, parent); err != nil {
			return err
		}
	}
	pd, err := root.Open(parent)
	if err != nil {
		return err
	}
	defer pd.Close()
	fd := int(pd.Fd())
	if err := unix.Symlinkat(h.Linkname, fd, base); err != nil {
		if errors.Is(err, unix.EEXIST) {
			return badBackup("doppelter Eintrag")
		}
		return err
	}
	if asRoot {
		_ = unix.Fchownat(fd, base, h.Uid, h.Gid, unix.AT_SYMLINK_NOFOLLOW)
	}
	ts := []unix.Timespec{unix.NsecToTimespec(h.ModTime.UnixNano()), unix.NsecToTimespec(h.ModTime.UnixNano())}
	_ = unix.UtimesNanoAt(fd, base, ts, unix.AT_SYMLINK_NOFOLLOW)
	return nil
}

func writeJournal(dataDir string, st restoreState) error {
	raw, err := json.Marshal(st)
	if err != nil {
		return err
	}
	return writeFileAtomic(filepath.Join(dataDir, restoreJournal), raw, 0o600)
}

func readJournal(dataDir string) (restoreState, error) {
	var st restoreState
	f, err := os.OpenFile(filepath.Join(dataDir, restoreJournal), os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if errors.Is(err, fs.ErrNotExist) {
		// Fehlt nur das Protokoll, die beiseitegelegten Originale aber
		// nicht, darf der aktuelle Stand nicht verwendet werden.
		if _, oldErr := os.Lstat(filepath.Join(dataDir, restoreOld)); !errors.Is(oldErr, fs.ErrNotExist) {
			return st, errors.New("Protokoll der Wiederherstellung fehlt")
		}
	}
	if err != nil {
		return st, err
	}
	defer f.Close()
	raw, err := io.ReadAll(io.LimitReader(f, 4097))
	if err != nil {
		return st, err
	}
	if len(raw) > 4096 || json.Unmarshal(raw, &st) != nil ||
		(st.Phase != phaseSwap && st.Phase != phaseNew && st.Phase != phaseDone) {
		return st, errors.New("ungültiges Protokoll der Wiederherstellung")
	}
	return st, nil
}

// topEntries liefert die Einträge eines Ordners ohne die eigenen Hilfsdateien.
func topEntries(dir string) ([]string, error) {
	des, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	var out []string
	for _, de := range des {
		if !skipTop(de.Name()) {
			out = append(out, de.Name())
		}
	}
	return out, nil
}

// swapIn schiebt die bisherigen Daten nach .oraos-restore-old und die
// entpackten an ihre Stelle. Erst wenn alle alten beiseiteliegen, wechselt
// das Journal auf phaseNew.
func swapIn(dataDir string) error {
	oldDir := filepath.Join(dataDir, restoreOld)
	newDir := filepath.Join(dataDir, restoreNew)
	if err := os.Mkdir(oldDir, 0o700); err != nil {
		return err
	}
	cur, err := topEntries(dataDir)
	if err != nil {
		return err
	}
	for _, n := range cur {
		if err := os.Rename(filepath.Join(dataDir, n), filepath.Join(oldDir, n)); err != nil {
			return err
		}
	}
	if err := setPhase(dataDir, phaseNew); err != nil {
		return err
	}
	next, err := topEntries(newDir)
	if err != nil {
		return err
	}
	for _, n := range next {
		if err := os.Rename(filepath.Join(newDir, n), filepath.Join(dataDir, n)); err != nil {
			return err
		}
	}
	return os.Remove(newDir)
}

// setPhase ändert nur die Phase im Journal.
func setPhase(dataDir, phase string) error {
	st, err := readJournal(dataDir)
	if err != nil {
		return err
	}
	st.Phase = phase
	return writeJournal(dataDir, st)
}

// rollbackData holt die alten Daten zurück und lässt sich nach einem Fehler
// wiederholen. Nur in phaseNew ist sicher, dass außerhalb von
// .oraos-restore-old keine alten Daten mehr liegen; sonst wird nur ersetzt,
// wovon dort das Original liegt.
func rollbackData(dataDir string) error {
	oldDir := filepath.Join(dataDir, restoreOld)
	st, err := readJournal(dataDir)
	if err != nil {
		return err
	}
	if st.Phase == phaseDone {
		return errors.New("Wiederherstellung bereits abgeschlossen")
	}
	fi, err := os.Lstat(oldDir)
	if err != nil && (st.Phase == phaseNew || !errors.Is(err, fs.ErrNotExist)) {
		return err
	}
	if err == nil {
		if !fi.IsDir() {
			return errors.New("Ordner mit den bisherigen Daten ist ungültig")
		}
		if st.Phase == phaseNew {
			cur, err := topEntries(dataDir)
			if err != nil {
				return err
			}
			for _, n := range cur {
				if err := os.RemoveAll(filepath.Join(dataDir, n)); err != nil {
					return err
				}
			}
			if err := setPhase(dataDir, phaseSwap); err != nil {
				return err
			}
		}
		prev, err := topEntries(oldDir)
		if err != nil {
			return err
		}
		for _, n := range prev {
			if err := os.RemoveAll(filepath.Join(dataDir, n)); err != nil {
				return err
			}
			if err := os.Rename(filepath.Join(oldDir, n), filepath.Join(dataDir, n)); err != nil {
				return err
			}
		}
		if err := os.Remove(oldDir); err != nil {
			return err
		}
	}
	if err := os.RemoveAll(filepath.Join(dataDir, restoreNew)); err != nil {
		return err
	}
	return os.Remove(filepath.Join(dataDir, restoreJournal))
}

func finishData(dataDir string) error {
	for _, name := range []string{restoreOld, restoreNew} {
		if err := os.RemoveAll(filepath.Join(dataDir, name)); err != nil {
			return err
		}
	}
	return os.Remove(filepath.Join(dataDir, restoreJournal))
}

// Auch nach einem Neustart können Container schon wieder schreiben.
// Bei unbekanntem Zustand bleiben Journal und Originale für den nächsten Versuch erhalten.
func (s *Service) rollbackStopped(ctx context.Context, id, dir string) error {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Minute)
	defer cancel()
	if err := s.composeDown(ctx, id); err != nil {
		return fmt.Errorf("App vor dem Zurückholen der Daten nicht gestoppt: %w", err)
	}
	st, err := readJournal(dir)
	if err != nil {
		return err
	}
	if st.Phase == phaseDone {
		return errors.New("Wiederherstellung bereits abgeschlossen")
	}
	if st.Project {
		if err := s.rollbackProject(ctx, id, dir, st.At); err != nil {
			return err
		}
	}
	if err := rollbackData(dir); err != nil {
		return err
	}
	s.clearProjectCopy(id)
	return nil
}

// recoverRestores räumt nach einem Neustart unterbrochene
// Wiederherstellungen auf: fertige werden abgeschlossen, alle anderen auf den
// alten Stand zurückgesetzt.
func (s *Service) recoverRestores(ctx context.Context) {
	list, err := s.Store.ListApps(ctx)
	if err != nil {
		return
	}
	for _, app := range list {
		if !validID(app.ID) {
			continue
		}
		d, has, err := s.existingDataDir(ctx, app)
		if err != nil || !has {
			continue
		}
		st, err := readJournal(d)
		if errors.Is(err, fs.ErrNotExist) {
			_ = os.RemoveAll(filepath.Join(d, restoreNew))
			s.clearProjectCopy(app.ID)
			continue
		}
		if err != nil {
			s.log().Error("Wiederherstellungsprotokoll nicht lesbar", "app", app.ID, "err", err)
			s.failApp(app.ID, "Das Protokoll der Wiederherstellung ist nicht lesbar. Bitte den Speicher prüfen.")
			continue
		}
		// Docker und das Löschen großer Ordner dürfen den Webserver nicht
		// aufhalten. Die Sperre gilt bereits, wenn Recover zurückkehrt.
		if err := s.acquire(app.ID, "restore"); err != nil {
			continue
		}
		s.wg.Add(1)
		go func() {
			defer s.wg.Done()
			defer s.publish(app.ID)
			defer s.release(app.ID)
			if st.Phase == phaseDone {
				_ = os.Remove(s.recoveryFile(app.ID))
				s.clearProjectCopy(app.ID)
				if err := finishData(d); err != nil {
					s.log().Warn("Wiederherstellung nicht aufgeräumt", "app", app.ID, "err", err)
				}
				return
			}
			if err := s.rollbackStopped(ctx, app.ID, d); err != nil {
				s.log().Error("Unterbrochene Wiederherstellung nicht zurückgesetzt", "app", app.ID, "err", err)
				s.failApp(app.ID, "Die bisherigen Daten konnten nicht zurückgeholt werden. Bitte den Speicher prüfen und oraOS neu starten.")
				return
			}
			s.log().Warn("Unterbrochene Wiederherstellung zurückgesetzt", "app", app.ID)
			if err := s.Store.SetAppState(ctx, app.ID, StateStopped, "Die bisherigen Daten wurden zurückgeholt. Bitte „Starten“ wählen."); err != nil {
				s.log().Error("App-Zustand konnte nicht gesetzt werden", "app", app.ID, "err", err)
			}
		}()
	}
}

// DeleteBackup löscht eine Sicherung „<app>/<datei>“ im Ordner dir.
func DeleteBackup(dir, file string) error {
	id, name, ok := splitBackupFile(file)
	if !ok {
		return svc.Bad("invalid_backup", "Diese Sicherung gibt es nicht.")
	}
	root, err := backupdest.Open(dir, false)
	if err != nil {
		return svc.NotFound("backup_not_found", "Den Ordner mit den Sicherungen gibt es nicht (mehr).")
	}
	defer root.Close()
	if fi, err := root.Lstat(id); err != nil || !fi.IsDir() {
		return svc.NotFound("backup_not_found", "Diese Sicherung gibt es nicht (mehr).")
	}
	fi, err := root.Lstat(id + "/" + name)
	if err != nil || !fi.Mode().IsRegular() {
		return svc.NotFound("backup_not_found", "Diese Sicherung gibt es nicht (mehr).")
	}
	if err := root.Remove(id + "/" + name); err != nil {
		return fmt.Errorf("Sicherung löschen: %w", err)
	}
	return nil
}
