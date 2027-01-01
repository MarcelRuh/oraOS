package apps

import (
	"archive/tar"
	"bufio"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"syscall"
	"time"

	"golang.org/x/sys/unix"

	"oraos/internal/backupcrypt"
	"oraos/internal/backupdest"
	"oraos/internal/plans"
	"oraos/internal/store"
	"oraos/internal/svc"
	"oraos/internal/version"
)

// Sicherung von Apps: Ein Archiv (tar.gz) enthält manifest.json (zuerst),
// die Projektdateien der App (project/…) und ihren Datenordner (data/…).
// Ordner, die eine App aus „Dateien“ einbindet, gehören nicht dazu.

const (
	JobBackup  = "app.backup"
	JobRestore = "app.restore"

	backupFormat     = 1
	backupManifest   = "manifest.json"
	backupStopMarker = ".oraos-backup-stopped"
	restoreJournal   = ".oraos-restore.json"
	restoreNew       = ".oraos-restore-new"
	restoreOld       = ".oraos-restore-old"

	maxManifestSize = 1 << 20
	maxProjectFile  = 4 << 20
	maxBackupList   = 500
	maxWarnings     = 30
)

var backupNameRe = regexp.MustCompile(`^(\d{8}-\d{6})(?:-\d+)?(?:\.update)?\.tar\.gz(?:\.age)?$`)

// isUpdateBackup erkennt Sicherungen aus dem Update-Schutz am Namen.
func isUpdateBackup(name string) bool {
	return strings.HasSuffix(strings.TrimSuffix(name, backupcrypt.Ext), ".update.tar.gz")
}

// backupProjectFiles sind die Dateien aus dem Projektordner, die in eine
// Sicherung kommen. Andere Namen werden beim Wiederherstellen abgelehnt.
var backupProjectFiles = []string{"compose.yaml", ".env", originalCompose, originalEnv, overrideFile}

// ProjectFiles nennt die Projektdateien einer App, die gesichert werden
// (auch für die Sicherung der Einstellungen im Paket system).
func ProjectFiles() []string { return append([]string{}, backupProjectFiles...) }

func noProgress(float64, string) {}

// BackupManifest beschreibt eine Sicherung.
type BackupManifest struct {
	// Digests der tatsächlich installierten Images je Compose-Dienst.
	Images    map[string]string `json:"images,omitempty"`
	Format    int               `json:"format"`
	App       string            `json:"app"`
	Name      string            `json:"name"`
	CatalogID string            `json:"catalogId,omitempty"`
	Custom    bool              `json:"custom"`
	Pool      string            `json:"pool"`
	Dataset   string            `json:"dataset,omitempty"`
	Version   string            `json:"version"`
	Ports     map[string]int    `json:"ports"`
	Settings  map[string]string `json:"settings"`
	State     string            `json:"state"`
	OraOS     string            `json:"oraos"`
	CreatedAt time.Time         `json:"createdAt"`
	HasData   bool              `json:"hasData"`
}

// BackupResult ist das Ergebnis einer Sicherung.
type BackupResult struct {
	// Bleibt im Prozess. Beim Aufräumen muss unter dem Namen noch
	// das gerade geschriebene Archiv liegen.
	verified fs.FileInfo
	digest   []byte
	App      string   `json:"app"`
	Name     string   `json:"name"`
	File     string   `json:"file"`
	Size     int64    `json:"size"`
	Warnings []string `json:"warnings"`
}

// BackupInfo ist eine Sicherung in der Liste.
type BackupInfo struct {
	UpdateProtection bool      `json:"updateProtection,omitempty"`
	File             string    `json:"file"`
	App              string    `json:"app"`
	Name             string    `json:"name"`
	Version          string    `json:"version"`
	Custom           bool      `json:"custom"`
	Pool             string    `json:"pool"`
	HasData          bool      `json:"hasData"`
	Size             int64     `json:"size"`
	CreatedAt        time.Time `json:"createdAt"`
	Installed        bool      `json:"installed"`
	Encrypted        bool      `json:"encrypted"`
	// Problem ist der Fehlercode, wenn sich die Sicherung nicht öffnen lässt
	// (z. B. backup_key_missing oder backup_invalid).
	Problem string `json:"problem,omitempty"`
}

type warnings struct {
	incomplete bool
	list       []string
	extra      int
}

func (w *warnings) add(format string, args ...any) {
	if len(w.list) >= maxWarnings {
		w.extra++
		return
	}
	w.list = append(w.list, fmt.Sprintf(format, args...))
}

func (w *warnings) result() []string {
	out := append([]string{}, w.list...)
	if w.extra > 0 {
		out = append(out, fmt.Sprintf("… und %d weitere Hinweise.", w.extra))
	}
	return out
}

func badBackup(detail string) error {
	return svc.Bad("backup_invalid", "Diese Datei ist keine gültige oraOS-Sicherung ("+detail+").")
}

func noSpace(err error) error {
	if errors.Is(err, syscall.ENOSPC) || errors.Is(err, syscall.EDQUOT) {
		return svc.Conflict("backup_no_space", "Im Zielordner ist nicht genug Platz für die Sicherung.")
	}
	return err
}

// BackupFolder prüft einen Zielordner aus „Dateien“ und liefert ihn als
// Pfad auf dem Rechner. Ordner mit Daten von Apps sind nie erlaubt.
func (s *Service) BackupFolder(ctx context.Context, sel string, create bool) (string, error) {
	if err := s.ready(); err != nil {
		return "", err
	}
	if backupdest.External(sel) {
		return backupdest.Check(sel, create)
	}
	if strings.TrimSpace(sel) == "" || !strings.HasPrefix(sel, "/") {
		return "", svc.Bad("invalid_target", "Bitte einen Ordner aus „Dateien“ wählen.")
	}
	host, err := s.folderPath(ctx, sel, create)
	if err != nil {
		return "", userErr(err)
	}
	if !filepath.IsAbs(host) || Overlaps(host, []string{s.Dir}) {
		return "", svc.Bad("invalid_target", "In diesem Ordner kann oraOS keine Sicherungen ablegen. Bitte einen anderen wählen.")
	}
	return host, nil
}

// existingDataDir sucht den Datenordner einer App, ohne ihn anzulegen.
func (s *Service) existingDataDir(ctx context.Context, app store.App) (string, bool, error) {
	if app.Pool == SystemDisk {
		dir, err := s.systemDataDir(app.ID)
		if err != nil {
			return "", false, err
		}
		return statDir(dir)
	}
	if app.Dataset == "" {
		return "", false, nil
	}
	ds, err := s.Storage.Dataset(ctx, app.Dataset)
	if err != nil {
		var se *svc.Error
		if errors.As(err, &se) && se.Status == http.StatusNotFound {
			return "", false, nil
		}
		return "", false, err
	}
	if !filepath.IsAbs(ds.Mountpoint) {
		return "", false, svc.Internal("", fmt.Errorf("Dataset %s ohne Einhängepunkt", app.Dataset))
	}
	return statDir(s.hostPath(ds.Mountpoint))
}

func statDir(dir string) (string, bool, error) {
	fi, err := os.Lstat(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return dir, false, nil
	}
	if err != nil {
		return "", false, err
	}
	if !fi.IsDir() {
		return "", false, svc.Internal("", fmt.Errorf("%s ist kein Ordner", dir))
	}
	return dir, true, nil
}

// BackupApp sichert eine App in den Ordner dest (Pfad auf dem Rechner, siehe
// BackupFolder). Mit stop wird eine laufende App für die Sicherung kurz
// angehalten, damit Datenbanken in einem sauberen Zustand gesichert werden.
func (s *Service) BackupApp(ctx context.Context, a plans.Actor, id, dest string, stop bool) (BackupResult, error) {
	var res BackupResult
	if !a.Admin {
		return res, svc.Forbidden("forbidden", "Das darf nur ein Administrator.")
	}
	if err := s.ready(); err != nil {
		return res, err
	}
	if !validID(id) {
		return res, svc.NotFound("app_not_found", "Diese App ist nicht installiert.")
	}
	if !backupdest.External(dest) && !filepath.IsAbs(dest) {
		return res, svc.Bad("invalid_target", "Bitte einen Zielordner wählen.")
	}
	app, err := s.appByID(ctx, id)
	if err != nil {
		return res, err
	}
	if app.State == StateInstalling || app.State == StateRemoving {
		return res, svc.Conflict("app_busy", "Mit dieser App passiert gerade schon etwas. Bitte warte, bis es fertig ist.")
	}
	if err := s.acquire(id, "backup"); err != nil {
		return res, err
	}
	s.mu.Lock()
	s.wg.Add(1)
	s.mu.Unlock()
	defer s.wg.Done()
	defer s.release(id)

	s.audit(ctx, a, JobBackup, "started", map[string]any{"id": id, "stop": stop})
	res, err = s.backupLocked(ctx, app, dest, stop, nil)
	if err != nil {
		s.audit(ctx, a, JobBackup, "failed", map[string]any{"id": id, "error": err.Error()})
		return res, err
	}
	s.audit(ctx, a, JobBackup, "done", map[string]any{"id": id, "file": res.File, "size": res.Size})
	return res, nil
}

func (s *Service) backupLocked(ctx context.Context, app store.App, dest string, stop bool, images map[string]string) (BackupResult, error) {
	dir, hasData, err := s.existingDataDir(ctx, app)
	if err != nil {
		return BackupResult{}, err
	}
	// Eine unvollständige Sicherung würde gelten und ältere verdrängen.
	if !hasData && (app.Dataset != "" || app.Pool == SystemDisk) {
		return BackupResult{}, svc.Conflict("app_data_missing", "Der Datenordner der App fehlt oder sein Speicher ist nicht eingebunden. Es wurde nichts gesichert.")
	}
	if hasData {
		if err := checkJournal(dir); err != nil {
			return BackupResult{}, err
		}
	}
	if Overlaps(dest, []string{s.Dir}) || (hasData && Overlaps(dest, []string{dir})) || Overlaps(dest, s.denyDirs(ctx)) {
		return BackupResult{}, svc.Bad("invalid_target", "Der Zielordner liegt in den Daten einer App. Bitte einen anderen Ordner wählen.")
	}
	// Fehlt der Schlüssel, soll die App dafür nicht erst anhalten.
	plan, err := s.Crypt.Plan(ctx)
	if err != nil {
		return BackupResult{}, err
	}
	restart := func() {}
	if stop && app.State == StateRunning {
		marker := filepath.Join(s.Dir, app.ID, backupStopMarker)
		if err := writeFileAtomic(marker, []byte(s.now().UTC().Format(time.RFC3339)), 0o600); err != nil {
			return BackupResult{}, err
		}
		restart = sync.OnceFunc(func() { s.restartAfterBackup(app) })
		defer restart()
		s.publish(app.ID)
		if err := s.runSimple(ctx, app, "stop", noProgress); err != nil {
			return BackupResult{}, svc.Failed("Die App ließ sich für die Sicherung nicht anhalten.", err)
		}
	}
	return s.writeBackup(ctx, app, dir, hasData, dest, images, plan, restart)
}

// restartAfterBackup startet eine für die Sicherung angehaltene App wieder.
func (s *Service) restartAfterBackup(app store.App) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()
	next := app
	next.State = StateStopped
	if err := s.runSimple(ctx, next, "start", noProgress); err != nil {
		s.log().Warn("App nach der Sicherung nicht gestartet", "app", app.ID, "err", err)
		s.failApp(app.ID, "Die App wurde für eine Sicherung angehalten und konnte nicht wieder gestartet werden. Bitte „Starten“ wählen.")
	}
	_ = os.Remove(filepath.Join(s.Dir, app.ID, backupStopMarker))
	s.publish(app.ID)
}

// recoverBackupStops startet Apps, die beim Herunterfahren gerade für eine
// Sicherung angehalten waren.
func (s *Service) recoverBackupStops(ctx context.Context) {
	list, err := s.Store.ListApps(ctx)
	if err != nil {
		return
	}
	for _, app := range list {
		if !validID(app.ID) {
			continue
		}
		if _, err := os.Lstat(filepath.Join(s.Dir, app.ID, backupStopMarker)); err != nil {
			continue
		}
		s.mu.Lock()
		s.wg.Add(1)
		s.mu.Unlock()
		go func(app store.App) {
			defer s.wg.Done()
			if err := s.acquire(app.ID, "backup"); err != nil {
				return
			}
			defer s.release(app.ID)
			if err := s.checkRestore(ctx, app); err != nil {
				s.log().Warn("App nach unterbrochener Sicherung nicht gestartet", "app", app.ID, "err", err)
				s.failApp(app.ID, "Nach der Sicherung ließ sich der Datenordner nicht prüfen. Bitte den Speicher prüfen und „Starten“ wählen.")
				_ = os.Remove(filepath.Join(s.Dir, app.ID, backupStopMarker))
				s.publish(app.ID)
				return
			}
			s.restartAfterBackup(app)
		}(app)
	}
}

func backupName(id string, t time.Time, n int) string {
	if n <= 1 {
		return fmt.Sprintf("%s-%s.tar.gz", id, t.Format("20060102-150405"))
	}
	return fmt.Sprintf("%s-%s-%d.tar.gz", id, t.Format("20060102-150405"), n)
}

func (s *Service) location(ctx context.Context) *time.Location {
	if loc, err := time.LoadLocation(s.timezone(ctx)); err == nil {
		return loc
	}
	return time.UTC
}

// writeBackup schreibt das Archiv zuerst als versteckte .part-Datei und
// benennt es erst fertig um – halbe Sicherungen tauchen nie in der Liste auf.
// written läuft, sobald alle Daten gelesen sind: Die App muss nicht warten, bis
// die fertige Sicherung zur Kontrolle zurückgelesen ist.
func (s *Service) writeBackup(ctx context.Context, app store.App, dataDir string, hasData bool, dest string, images map[string]string, plan backupcrypt.Plan, written func()) (BackupResult, error) {
	now := s.now()
	man := BackupManifest{
		Images: images, Format: backupFormat, App: app.ID, Name: app.Name, CatalogID: app.CatalogID, Custom: app.Custom,
		Pool: app.Pool, Dataset: app.Dataset, Version: app.Version, Ports: app.Ports, Settings: app.Settings,
		State: app.State, OraOS: version.Version, CreatedAt: now.UTC(), HasData: hasData,
	}
	if man.Ports == nil {
		man.Ports = map[string]int{}
	}
	if man.Settings == nil {
		man.Settings = map[string]string{}
	}
	var warn warnings
	if !hasData {
		warn.incomplete = true
		warn.add("Die App hat keinen Datenordner – gesichert wurden nur die Einstellungen.")
	}

	root, err := backupdest.Open(dest, true)
	if err != nil {
		return BackupResult{}, svc.Bad("invalid_target", "Den Zielordner gibt es nicht (mehr).")
	}
	defer root.Close()
	if err := root.Mkdir(app.ID, 0o700); err != nil && !errors.Is(err, fs.ErrExist) {
		return BackupResult{}, noSpace(err)
	}
	if fi, err := root.Lstat(app.ID); err != nil || !fi.IsDir() {
		return BackupResult{}, svc.Bad("invalid_target", "Der Sicherungsordner der App ist ungültig.")
	}
	sub, err := root.OpenRoot(app.ID)
	if err != nil {
		return BackupResult{}, err
	}
	defer sub.Close()
	d, err := sub.Open(".")
	if err != nil {
		return BackupResult{}, err
	}
	defer d.Close()
	if fi, err := d.Stat(); err != nil || !fi.IsDir() {
		return BackupResult{}, svc.Bad("invalid_target", "Im Zielordner liegt eine Datei mit dem Namen der App.")
	}

	stamp := now.In(s.location(ctx))
	makeName := func(n int) string {
		name := backupName(app.ID, stamp, n)
		if len(images) > 0 {
			name = strings.TrimSuffix(name, ".tar.gz") + ".update.tar.gz"
		}
		return name + plan.Ext()
	}
	name := makeName(1)
	part := "." + name + ".part"
	f, err := sub.OpenFile(part, os.O_RDWR|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return BackupResult{}, noSpace(err)
	}
	ok := false
	defer func() {
		if !ok {
			_ = f.Close()
			_ = sub.Remove(part)
		}
	}()
	sink, err := backupdest.ArchiveWriter(dest, f)
	if err != nil {
		return BackupResult{}, err
	}
	sum := sha256.New()
	var output io.Writer = sink
	if len(images) > 0 {
		output = io.MultiWriter(sink, sum)
	}
	bw := bufio.NewWriterSize(output, 1<<20)
	enc, err := plan.Writer(bw)
	if err != nil {
		return BackupResult{}, noSpace(err)
	}
	gz, _ := gzip.NewWriterLevel(enc, gzip.BestSpeed)
	tw := tar.NewWriter(gz)

	raw, err := json.MarshalIndent(man, "", "  ")
	if err != nil {
		return BackupResult{}, err
	}
	if err := writeTarFile(tw, backupManifest, raw, now); err != nil {
		return BackupResult{}, noSpace(err)
	}
	project := fileSnap{}
	for _, n := range backupProjectFiles {
		p := filepath.Join(s.Dir, app.ID, n)
		data, mod, err := readProjectFile(p)
		if err != nil {
			return BackupResult{}, err
		}
		if data == nil {
			continue
		}
		project[n] = data
		if err := writeTarFile(tw, "project/"+n, data, mod); err != nil {
			return BackupResult{}, noSpace(err)
		}
	}
	if len(images) > 0 && !app.Custom {
		if err := s.Store.SetSetting(ctx, projectKey(man, dataDir, project), "1"); err != nil {
			return BackupResult{}, err
		}
	}
	if hasData {
		if err := writeDataTree(ctx, tw, dataDir, &warn); err != nil {
			return BackupResult{}, noSpace(err)
		}
	}
	if warn.incomplete && (hasData || len(images) > 0) {
		return BackupResult{}, svc.Conflict("incomplete_backup", "Die Sicherung wäre unvollständig. "+warn.list[0])
	}
	if err := tw.Close(); err != nil {
		return BackupResult{}, noSpace(err)
	}
	if err := gz.Close(); err != nil {
		return BackupResult{}, noSpace(err)
	}
	if err := enc.Close(); err != nil {
		return BackupResult{}, noSpace(err)
	}
	if err := bw.Flush(); err != nil {
		return BackupResult{}, noSpace(err)
	}
	if err := f.Sync(); err != nil {
		return BackupResult{}, noSpace(err)
	}
	written()
	f, err = backupdest.Readback(sub, part, f)
	if err != nil {
		return BackupResult{}, err
	}
	if err := s.verifyPart(ctx, f, app.ID); err != nil {
		return BackupResult{}, err
	}
	verified, err := f.Stat()
	if err != nil {
		return BackupResult{}, err
	}
	if err := f.Close(); err != nil {
		return BackupResult{}, noSpace(err)
	}

	dfd := int(d.Fd())
	final := ""
	for n := 1; n <= 100; n++ {
		cand := makeName(n)
		err := unix.Renameat2(dfd, part, dfd, cand, unix.RENAME_NOREPLACE)
		if errors.Is(err, unix.EINVAL) || errors.Is(err, unix.ENOSYS) || errors.Is(err, unix.EOPNOTSUPP) {
			if _, lerr := sub.Lstat(cand); lerr == nil {
				continue
			} else if !errors.Is(lerr, os.ErrNotExist) {
				return BackupResult{}, lerr
			}
			err = unix.Renameat(dfd, part, dfd, cand)
		}
		if errors.Is(err, unix.EEXIST) {
			continue
		}
		if err != nil {
			return BackupResult{}, err
		}
		final = cand
		break
	}
	if final == "" {
		return BackupResult{}, svc.Conflict("backup_exists", "Für diese Sekunde gibt es schon zu viele Sicherungen. Bitte gleich noch einmal versuchen.")
	}
	ok = true
	_ = unix.Fsync(dfd)
	// Ein externes Laufwerk kann beim Umbenennen eine neue Dateikennung
	// vergeben. Ab jetzt vergleichen wir mit der endgültigen Datei.
	fi, err := sub.Lstat(final)
	if err != nil || !fi.Mode().IsRegular() || fi.Size() != verified.Size() ||
		(!backupdest.External(dest) && !sameBackup(verified, fi)) {
		return BackupResult{}, ErrBackupChanged
	}
	return BackupResult{App: app.ID, Name: app.Name, File: app.ID + "/" + final,
		Size: fi.Size(), verified: fi, digest: sum.Sum(nil), Warnings: warn.result()}, nil
}

// Nur tatsächlich fehlende, optionale Projektdateien dürfen fehlen.
// Eine nicht lesbare Datei als fehlend zu merken würde sie beim Zurückholen löschen.
func readProjectFile(p string) ([]byte, time.Time, error) {
	f, err := os.OpenFile(p, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, time.Time{}, nil
	}
	if err != nil {
		return nil, time.Time{}, err
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil {
		return nil, time.Time{}, err
	}
	if !fi.Mode().IsRegular() || fi.Size() > maxProjectFile {
		return nil, time.Time{}, fmt.Errorf("ungültige Projektdatei %s", filepath.Base(p))
	}
	b, err := io.ReadAll(io.LimitReader(f, maxProjectFile+1))
	if err == nil && int64(len(b)) != fi.Size() {
		err = fmt.Errorf("Projektdatei %s hat sich beim Lesen geändert", filepath.Base(p))
	}
	return b, fi.ModTime(), err
}

func writeTarFile(tw *tar.Writer, name string, data []byte, mod time.Time) error {
	h := &tar.Header{Typeflag: tar.TypeReg, Name: name, Mode: 0o600, Size: int64(len(data)), ModTime: mod, Format: tar.FormatPAX}
	if err := tw.WriteHeader(h); err != nil {
		return err
	}
	_, err := tw.Write(data)
	return err
}

// tarMode übernimmt Rechte und Sonderbits einer Datei.
func tarMode(m fs.FileMode) int64 {
	out := int64(m.Perm())
	if m&fs.ModeSetuid != 0 {
		out |= 0o4000
	}
	if m&fs.ModeSetgid != 0 {
		out |= 0o2000
	}
	if m&fs.ModeSticky != 0 {
		out |= 0o1000
	}
	return out
}

func dataHeader(name string, fi fs.FileInfo) *tar.Header {
	h := &tar.Header{Name: name, Mode: tarMode(fi.Mode()), ModTime: fi.ModTime(), Format: tar.FormatPAX}
	if st, ok := fi.Sys().(*syscall.Stat_t); ok {
		h.Uid, h.Gid = int(st.Uid), int(st.Gid)
	}
	return h
}

// skipTop sind Einträge direkt im Datenordner, die nie gesichert werden.
func skipTop(name string) bool {
	switch name {
	case ".zfs", backupStopMarker, restoreJournal, restoreNew, restoreOld:
		return true
	}
	return false
}

// writeDataTree sichert den Datenordner. Symbolische Links werden als Links
// gesichert, nie verfolgt; harte Links als normale Dateien.
func writeDataTree(ctx context.Context, tw *tar.Writer, dir string, warn *warnings) error {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return err
	}
	defer root.Close()
	// Bei laufenden Apps können temporäre Dateien zwischen dem Auflisten
	// und dem Öffnen verschwinden. Lese- und Schreibfehler bleiben fatal.
	missing := func(p string, err error) error {
		if p != "." && errors.Is(err, fs.ErrNotExist) {
			warn.incomplete = true
			warn.add("„%s“ wurde während der Sicherung entfernt und übersprungen.", p)
			return nil
		}
		return err
	}
	// Ein gemeinsamer Puffer für alle Dateien dieses Durchlaufs.
	var buf []byte
	return fs.WalkDir(root.FS(), ".", func(p string, d fs.DirEntry, werr error) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		if werr != nil {
			return missing(p, werr)
		}
		if p != "." && !strings.Contains(p, "/") && skipTop(p) {
			if d.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		fi, err := root.Lstat(p)
		if err != nil {
			return missing(p, err)
		}
		name := "data/" + p
		if p == "." {
			name = "data"
		}
		switch {
		case fi.IsDir():
			h := dataHeader(name+"/", fi)
			h.Typeflag = tar.TypeDir
			return tw.WriteHeader(h)
		case fi.Mode()&fs.ModeSymlink != 0:
			target, err := root.Readlink(p)
			if err != nil {
				return missing(p, err)
			}
			h := dataHeader(name, fi)
			h.Typeflag, h.Linkname = tar.TypeSymlink, target
			return tw.WriteHeader(h)
		case fi.Mode().IsRegular():
			f, err := root.OpenFile(p, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
			if err != nil {
				return missing(p, err)
			}
			defer f.Close()
			if buf == nil {
				buf = make([]byte, 32<<10)
			}
			return writeDataFile(ctx, tw, root, p, f, buf)
		default:
			if fi.Mode()&(fs.ModeSocket|fs.ModeNamedPipe) == 0 {
				warn.incomplete = true
			}
			warn.add("„%s“ ist keine normale Datei (z. B. ein Socket) und wurde übersprungen.", p)
			return nil
		}
	})
}

func writeDataFile(ctx context.Context, tw *tar.Writer, root *os.Root, p string, f *os.File, buf []byte) error {
	name := "data/" + p
	fi, err := f.Stat()
	if err != nil {
		return err
	}
	if !fi.Mode().IsRegular() {
		return fmt.Errorf("Dateityp während der Sicherung verändert: %s", name)
	}
	h := dataHeader(name, fi)
	h.Typeflag, h.Size = tar.TypeReg, fi.Size()
	if err := tw.WriteHeader(h); err != nil {
		return err
	}
	// Ein Abbruch verwirft die .part-Datei. Niemals fehlende Daten mit
	// Nullen auffüllen und damit eine vollständige Sicherung verdrängen.
	n, err := io.CopyBuffer(tw, io.LimitReader(svc.ContextReader(ctx, f), fi.Size()), buf)
	if err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if n != fi.Size() {
		return svc.Conflict("app_data_changed", "Eine Datei ist während der Sicherung geschrumpft. Bitte die App zum Sichern anhalten.")
	}
	// Ein atomarer Austausch lässt den geöffneten Deskriptor unverändert.
	// Darum auch den Namen im ursprünglichen Datenordner prüfen.
	after, err := root.Lstat(p)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	if err != nil || !os.SameFile(fi, after) || after.Size() != fi.Size() || !after.ModTime().Equal(fi.ModTime()) {
		return svc.Conflict("app_data_changed", "Eine Datei hat sich während der Sicherung geändert. Bitte die App zum Sichern anhalten.")
	}
	return nil
}

// splitBackupFile prüft eine Angabe „<app>/<datei>“.
func splitBackupFile(file string) (string, string, bool) {
	id, name, ok := strings.Cut(file, "/")
	suffix, matches := strings.CutPrefix(name, id+"-")
	if !ok || !validID(id) || !matches || !backupNameRe.MatchString(suffix) {
		return "", "", false
	}
	return id, name, true
}

// OpenBackupFile öffnet eine Sicherung „<app>/<datei>“ im Ordner dir.
func OpenBackupFile(dir, file string) (*os.File, error) {
	id, name, ok := splitBackupFile(file)
	if !ok {
		return nil, svc.Bad("invalid_backup", "Diese Sicherung gibt es nicht.")
	}
	root, err := backupdest.Open(dir, false)
	if err != nil {
		return nil, svc.NotFound("backup_not_found", "Den Ordner mit den Sicherungen gibt es nicht (mehr).")
	}
	defer root.Close()
	if fi, err := root.Lstat(id); err != nil || !fi.IsDir() {
		return nil, svc.NotFound("backup_not_found", "Diese Sicherung gibt es nicht (mehr).")
	}
	f, err := root.OpenFile(id+"/"+name, os.O_RDONLY|syscall.O_NOFOLLOW, 0)
	if err != nil {
		return nil, svc.NotFound("backup_not_found", "Diese Sicherung gibt es nicht (mehr).")
	}
	if fi, err := f.Stat(); err != nil || !fi.Mode().IsRegular() {
		_ = f.Close()
		return nil, svc.NotFound("backup_not_found", "Diese Sicherung gibt es nicht (mehr).")
	}
	return f, nil
}

// ListBackups liefert die Sicherungen im Ordner dir, neueste zuerst.
func (s *Service) ListBackups(ctx context.Context, dir string) ([]BackupInfo, error) {
	out := []BackupInfo{}
	root, err := backupdest.Open(dir, false)
	if errors.Is(err, fs.ErrNotExist) {
		return out, nil
	}
	if err != nil {
		return nil, err
	}
	defer root.Close()
	installed := map[string]string{}
	if s.Store != nil {
		if list, err := s.Store.ListApps(ctx); err == nil {
			for _, a := range list {
				installed[a.ID] = a.Name
			}
		}
	}
	loc := s.location(ctx)
	dirs, err := fs.ReadDir(root.FS(), ".")
	if err != nil {
		return nil, err
	}
	for _, de := range dirs {
		if !de.IsDir() || !validID(de.Name()) {
			continue
		}
		files, err := fs.ReadDir(root.FS(), de.Name())
		if err != nil {
			continue
		}
		for _, fe := range files {
			file := de.Name() + "/" + fe.Name()
			if !fe.Type().IsRegular() {
				continue
			}
			if _, _, ok := splitBackupFile(file); !ok {
				continue
			}
			info, err := s.readBackupInfo(ctx, root, file)
			if cerr := ctx.Err(); cerr != nil {
				return nil, cerr
			}
			if errors.Is(err, fs.ErrNotExist) {
				continue
			}
			if err != nil {
				info = unreadableBackup(file, info.Size, err, loc)
				if name := installed[info.App]; name != "" {
					info.Name = name
				}
			}
			_, info.Installed = installed[info.App]
			out = append(out, info)
			if len(out) >= 5*maxBackupList {
				break
			}
		}
		if err := ctx.Err(); err != nil {
			return nil, err
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if !out[i].CreatedAt.Equal(out[j].CreatedAt) {
			return out[i].CreatedAt.After(out[j].CreatedAt)
		}
		return out[i].File > out[j].File
	})
	if len(out) > maxBackupList {
		out = out[:maxBackupList]
	}
	return out, nil
}

func (s *Service) readBackupInfo(ctx context.Context, root *os.Root, file string) (BackupInfo, error) {
	f, err := root.OpenFile(file, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return BackupInfo{}, err
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil {
		return BackupInfo{}, err
	}
	if !fi.Mode().IsRegular() {
		return BackupInfo{}, fs.ErrNotExist
	}
	a, err := openArchive(ctx, s.Crypt, f)
	if err != nil {
		return BackupInfo{Size: fi.Size()}, err
	}
	defer a.Close()
	if err := a.man.matches(file); err != nil {
		return BackupInfo{Size: fi.Size()}, err
	}
	return BackupInfo{
		UpdateProtection: len(a.man.Images) > 0, File: file, App: a.man.App, Name: a.man.Name, Version: a.man.Version, Custom: a.man.Custom,
		Pool: a.man.Pool, HasData: a.man.HasData, Size: fi.Size(), CreatedAt: a.man.CreatedAt, Encrypted: a.src.Encrypted,
	}, nil
}

// unreadableBackup beschreibt eine Sicherung, die sich nicht öffnen lässt, nur
// aus ihrem Namen. Sie bleibt sichtbar, statt unbemerkt zu fehlen.
func unreadableBackup(file string, size int64, err error, loc *time.Location) BackupInfo {
	id, name, _ := splitBackupFile(file)
	info := BackupInfo{File: file, App: id, Name: id, Size: size, UpdateProtection: isUpdateBackup(name),
		Encrypted: strings.HasSuffix(name, backupcrypt.Ext), Problem: "backup_unreadable"}
	if m := backupNameRe.FindStringSubmatch(strings.TrimPrefix(name, id+"-")); m != nil {
		if t, err := time.ParseInLocation("20060102-150405", m[1], loc); err == nil {
			info.CreatedAt = t.UTC()
		}
	}
	var se *svc.Error
	if errors.As(err, &se) {
		info.Problem = se.Code
		info.Encrypted = info.Encrypted || errors.Is(err, backupcrypt.ErrKeyMissing)
	}
	return info
}

// ErrBackupChanged verhindert eine Erfolgsmeldung, wenn das geprüfte Archiv
// beim Aufräumen schon wieder fehlt oder sich seine Größe geändert hat.
var ErrBackupChanged = errors.New("Die gerade geprüfte App-Sicherung ist nicht mehr verfügbar oder hat sich geändert. Das Aufräumen wurde gestoppt.")

func sameBackup(before, after fs.FileInfo) bool {
	return os.SameFile(before, after) && before.Size() == after.Size() && before.ModTime().Equal(after.ModTime())
}

// PruneBackups zählt ab dem gerade geprüften Archiv. Gemeldete Schäden
// zählen nicht mit und bleiben erhalten.
func PruneBackups(dir string, latest BackupResult, keep int, now time.Time, skip func(file string) bool) (int, error) {
	return pruneBackups(nil, dir, latest, keep, now, skip)
}

func pruneBackups(crypt *backupcrypt.Service, dir string, latest BackupResult, keep int, now time.Time, skip func(file string) bool) (int, error) {
	id, name, valid := splitBackupFile(latest.File)
	if !valid || id != latest.App || latest.Size <= 0 || keep < 1 {
		return 0, ErrBackupChanged
	}
	root, err := backupdest.Open(dir, false)
	if err != nil {
		return 0, fmt.Errorf("%w: %w", ErrBackupChanged, err)
	}
	defer root.Close()
	if fi, err := root.Lstat(id); err != nil || !fi.IsDir() {
		return 0, ErrBackupChanged
	}
	sub, err := root.OpenRoot(id)
	if err != nil {
		return 0, fmt.Errorf("%w: %w", ErrBackupChanged, err)
	}
	defer sub.Close()
	current, err := sub.Lstat(name)
	if err != nil || !current.Mode().IsRegular() || current.Size() != latest.Size ||
		(latest.verified != nil && !sameBackup(latest.verified, current)) {
		return 0, ErrBackupChanged
	}
	if skip != nil && skip(latest.File) {
		return 0, nil
	}
	entries, err := fs.ReadDir(sub.FS(), ".")
	if err != nil {
		return 0, err
	}
	update := isUpdateBackup(name)
	type item struct {
		name string
		info fs.FileInfo
	}
	items := []item{{name, current}}
	var remove []item
	for _, e := range entries {
		n := e.Name()
		if n == name || !e.Type().IsRegular() {
			continue
		}
		fi, err := e.Info()
		if err != nil || !fi.Mode().IsRegular() {
			continue
		}
		if strings.HasPrefix(n, ".") && strings.HasSuffix(n, ".part") {
			base := strings.TrimSuffix(n[1:], ".part")
			if _, _, valid := splitBackupFile(id + "/" + base); valid && now.Sub(fi.ModTime()) > 24*time.Hour {
				remove = append(remove, item{n, fi})
			}
			continue
		}
		// Nach einer Uhrkorrektur kann ein reguläres Archiv aus der Zukunft
		// stammen. Es darf das gerade geschriebene Archiv nicht verdrängen.
		if isUpdateBackup(n) != update || (!update && fi.ModTime().After(current.ModTime())) || fi.Size() == 0 {
			continue
		}
		if _, _, ok := splitBackupFile(id + "/" + n); ok && (skip == nil || !skip(id+"/"+n)) {
			items = append(items, item{n, fi})
		}
	}
	older := items[1:]
	sort.Slice(older, func(i, j int) bool {
		a, b := older[i].info.ModTime(), older[j].info.ModTime()
		if !a.Equal(b) {
			return a.After(b)
		}
		return older[i].name > older[j].name
	})
	// Wiederholte Aktualisierungen derselben Version dürfen die letzte
	// Rückkehrmöglichkeit zu einer anderen Version nicht verdrängen.
	if update && keep > 1 && len(items) > keep {
		if current := protectedImages(crypt, sub, name); len(current) > 0 {
			for i := 1; i < len(items); i++ {
				other := protectedImages(crypt, sub, items[i].name)
				if len(other) > 0 && !maps.Equal(current, other) {
					if i >= keep {
						items[i], items[keep-1] = items[keep-1], items[i]
					}
					break
				}
			}
		}
	}
	remove = append(remove, items[min(keep, len(items)):]...)
	var firstErr error
	removed := 0
	for _, old := range remove {
		// Nach dem Einlesen der Liste können Dateien verschoben oder
		// ersetzt worden sein. Dann die neue Datei in Ruhe lassen.
		if fi, err := sub.Lstat(old.name); err != nil || !sameBackup(old.info, fi) {
			continue
		}
		if fi, err := sub.Lstat(name); err != nil || !sameBackup(current, fi) {
			return removed, ErrBackupChanged
		}
		if err := sub.Remove(old.name); err != nil {
			if firstErr == nil {
				firstErr = err
			}
			continue
		}
		removed++
	}
	return removed, firstErr
}

func protectedImages(crypt *backupcrypt.Service, root *os.Root, file string) map[string]string {
	f, err := root.OpenFile(file, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil
	}
	defer f.Close()
	a, err := openArchive(context.Background(), crypt, f)
	if err != nil {
		return nil
	}
	defer a.Close()
	return a.man.Images
}

// Location ist die Zeitzone von oraOS (für den Sicherungsplan).
func (s *Service) Location(ctx context.Context) *time.Location { return s.location(ctx) }

// ValidAppID meldet, ob id eine gültige Kennung einer App ist.
func ValidAppID(id string) bool { return validID(id) }
