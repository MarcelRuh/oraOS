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
	"slices"
	"strings"
	"syscall"
	"time"

	"golang.org/x/sys/unix"

	"oraos/internal/plans"
	"oraos/internal/store"
	"oraos/internal/svc"
)

// restoreState steht während einer Wiederherstellung im Datenordner. Nach
// einem Absturz entscheidet Recover damit, ob die alten Daten zurückkommen.
type restoreState struct {
	Phase  string    `json:"phase"` // "swap" oder "done"
	Backup string    `json:"backup"`
	At     time.Time `json:"at"`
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
	snap := fileSnap{}
	if installed {
		snap = s.snapshot(id)
		if err := s.Store.SetAppState(ctx, id, StateUpdating, ""); err != nil {
			return err
		}
		s.publish(id)
	}
	dataDir := ""
	swapped := false
	fail := func(err error) error {
		if swapped {
			if rerr := rollbackData(dataDir); rerr != nil {
				s.log().Error("Alte Daten nach fehlgeschlagener Wiederherstellung nicht zurückgeholt", "app", id, "err", rerr)
			}
		} else if dataDir != "" {
			_ = os.RemoveAll(filepath.Join(dataDir, restoreNew))
			_ = os.Remove(filepath.Join(dataDir, restoreJournal))
		}
		if !installed {
			_ = s.composeDown(context.Background(), id)
			s.abortInstall(id)
			s.publish(id)
			return err
		}
		s.restore(id, snap)
		bctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
		defer cancel()
		_ = s.Store.UpdateAppSettings(bctx, id, app.Ports, app.Settings)
		_ = s.Store.SetAppCustom(bctx, id, app.Custom, app.Version)
		msg := "Die Wiederherstellung hat nicht geklappt: " + message(err, "Details stehen im Systemprotokoll.")
		if prev == StateRunning {
			if derr := s.deploy(bctx, id, JobRestore, noProgress); derr == nil {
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
	if _, err := os.Lstat(filepath.Join(dataDir, restoreOld)); err == nil {
		dataDir = ""
		return fail(svc.Conflict("restore_pending", "Im Datenordner liegt noch eine unterbrochene Wiederherstellung. Bitte oraOS neu starten und es erneut versuchen."))
	}

	progress(0.2, "Sicherung wird entpackt …")
	files, err := s.extractBackup(ctx, dir, file, dataDir)
	if err != nil {
		return fail(noSpace(err))
	}

	progress(0.45, "Daten werden eingesetzt …")
	if err := writeJournal(dataDir, restoreState{Phase: "swap", Backup: file, At: s.now().UTC()}); err != nil {
		return fail(err)
	}
	swapped = true
	if err := swapIn(dataDir); err != nil {
		return fail(err)
	}

	progress(0.55, "Einstellungen werden geschrieben …")
	if err := ensureDir(filepath.Join(s.Dir, id), 0o755); err != nil {
		return fail(err)
	}
	for _, n := range backupProjectFiles {
		p := filepath.Join(s.Dir, id, n)
		if b, ok := files[n]; ok {
			if err := writeFileAtomic(p, b, 0o600); err != nil {
				return fail(err)
			}
		} else if err := os.Remove(p); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return fail(err)
		}
	}
	settings := map[string]string{}
	if installed {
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
	version, err := s.rebuild(ctx, a, next, dataDir)
	if err != nil {
		return fail(err)
	}
	if err := s.deploy(ctx, id, JobRestore, progress); err != nil {
		return fail(err)
	}
	if err := s.Store.SetAppVersion(ctx, id, version); err != nil {
		return fail(err)
	}
	s.refreshLater(id)
	_ = writeJournal(dataDir, restoreState{Phase: "done", Backup: file, At: s.now().UTC()})
	finishData(dataDir)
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

// extractBackup entpackt die Daten nach <dataDir>/.oraos-restore-new und
// liefert die Projektdateien. Alles wird über os.Root geschrieben, damit kein
// Eintrag aus dem Ordner herausführt. Symbolische Links entstehen erst ganz
// am Ende, sodass beim Schreiben nie einem Link gefolgt wird.
func (s *Service) extractBackup(ctx context.Context, dir, file, dataDir string) (map[string][]byte, error) {
	f, err := OpenBackupFile(dir, file)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	gz, tr, _, err := openBackup(f)
	if err != nil {
		return nil, err
	}
	defer gz.Close()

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
	// Rechte der Ordner von innen nach außen setzen, danach die Links.
	for i := len(dirs) - 1; i >= 0; i-- {
		applyMeta(filepath.Join(newDir, dirs[i].rel), dirs[i].h, asRoot)
	}
	for _, l := range links {
		if err := makeLink(root, l.rel, l.h, asRoot); err != nil {
			return nil, err
		}
	}
	if top != nil {
		applyMeta(dataDir, top, asRoot)
	}
	return files, nil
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

func readJournal(dataDir string) (restoreState, bool) {
	var st restoreState
	raw, err := os.ReadFile(filepath.Join(dataDir, restoreJournal))
	if err != nil || json.Unmarshal(raw, &st) != nil {
		return st, err == nil
	}
	return st, true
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
// entpackten an ihre Stelle.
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

// rollbackData holt die alten Daten zurück.
func rollbackData(dataDir string) error {
	oldDir := filepath.Join(dataDir, restoreOld)
	if fi, err := os.Lstat(oldDir); err == nil && fi.IsDir() {
		cur, err := topEntries(dataDir)
		if err != nil {
			return err
		}
		for _, n := range cur {
			if err := os.RemoveAll(filepath.Join(dataDir, n)); err != nil {
				return err
			}
		}
		prev, err := topEntries(oldDir)
		if err != nil {
			return err
		}
		for _, n := range prev {
			if err := os.Rename(filepath.Join(oldDir, n), filepath.Join(dataDir, n)); err != nil {
				return err
			}
		}
		if err := os.Remove(oldDir); err != nil {
			return err
		}
	}
	_ = os.RemoveAll(filepath.Join(dataDir, restoreNew))
	return os.Remove(filepath.Join(dataDir, restoreJournal))
}

func finishData(dataDir string) {
	_ = os.RemoveAll(filepath.Join(dataDir, restoreOld))
	_ = os.RemoveAll(filepath.Join(dataDir, restoreNew))
	_ = os.Remove(filepath.Join(dataDir, restoreJournal))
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
		st, ok := readJournal(d)
		if !ok {
			_ = os.RemoveAll(filepath.Join(d, restoreNew))
			continue
		}
		if st.Phase == "done" {
			finishData(d)
			continue
		}
		if err := rollbackData(d); err != nil {
			s.log().Error("Unterbrochene Wiederherstellung nicht zurückgesetzt", "app", app.ID, "err", err)
			continue
		}
		s.log().Warn("Unterbrochene Wiederherstellung zurückgesetzt", "app", app.ID)
	}
}

// DeleteBackup löscht eine Sicherung „<app>/<datei>“ im Ordner dir.
func DeleteBackup(dir, file string) error {
	id, name, ok := splitBackupFile(file)
	if !ok {
		return svc.Bad("invalid_backup", "Diese Sicherung gibt es nicht.")
	}
	root, err := os.OpenRoot(dir)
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
