package apps

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"syscall"

	"golang.org/x/sys/unix"

	"oraos/internal/backupcrypt"
	"oraos/internal/svc"
)

// restoreTest ist der versteckte Ordner für Testwiederherstellungen. Er liegt
// auf demselben Speicher wie die Daten der App, aber nie in ihnen.
const restoreTest = ".oraos-restore-test"

// restoreTestMargin bleibt bei einer Testwiederherstellung immer frei.
const restoreTestMargin = 1 << 30

// archive ist eine geöffnete Sicherung, verschlüsselt oder nicht.
type archive struct {
	src *backupcrypt.Reader
	gz  *gzip.Reader
	tr  *tar.Reader
	man BackupManifest
}

func (a *archive) Close() { _ = a.gz.Close() }

// ctxReader bricht langes Lesen ab, sobald der Vorgang endet.
type ctxReader struct {
	ctx context.Context
	r   io.Reader
}

func (r ctxReader) Read(p []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	return r.r.Read(p)
}

// damaged unterscheidet eine beschädigte Sicherung von einem Lesefehler des
// Laufwerks, einem Abbruch oder einem fehlenden Schlüssel.
func damaged(err error, detail string) error {
	var se *svc.Error
	var pe *fs.PathError
	if errors.As(err, &se) || errors.As(err, &pe) || errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return err
	}
	return badBackup(detail)
}

// openArchive öffnet eine Sicherung und liest das Manifest (immer der erste
// Eintrag). r bleibt zum Weiterlesen offen.
func openArchive(ctx context.Context, crypt *backupcrypt.Service, r io.Reader) (*archive, error) {
	src, err := crypt.Open(ctxReader{ctx, r})
	if err != nil {
		return nil, damaged(err, "Verschlüsselung beschädigt")
	}
	gz, err := gzip.NewReader(src.Reader)
	if err != nil {
		return nil, damaged(err, "kein gzip-Archiv")
	}
	gz.Multistream(false)
	a := &archive{src: src, gz: gz, tr: tar.NewReader(gz)}
	if err := a.readManifest(); err != nil {
		a.Close()
		return nil, err
	}
	return a, nil
}

func (a *archive) readManifest() error {
	h, err := a.tr.Next()
	if err != nil {
		return damaged(err, "Beschreibung fehlt")
	}
	if h.Name != backupManifest || h.Typeflag != tar.TypeReg || h.Size > maxManifestSize {
		return badBackup("Beschreibung fehlt")
	}
	raw, err := io.ReadAll(io.LimitReader(a.tr, maxManifestSize+1))
	if err != nil {
		return damaged(err, "Beschreibung unlesbar")
	}
	if len(raw) > maxManifestSize || json.Unmarshal(raw, &a.man) != nil {
		return badBackup("Beschreibung unlesbar")
	}
	if a.man.Format != backupFormat {
		return svc.Bad("backup_version", "Diese Sicherung stammt aus einer neueren oraOS-Fassung. Bitte oraOS zuerst aktualisieren.")
	}
	if !validID(a.man.App) {
		return badBackup("ungültige App")
	}
	if a.man.Ports == nil {
		a.man.Ports = map[string]int{}
	}
	if a.man.Settings == nil {
		a.man.Settings = map[string]string{}
	}
	return nil
}

// walk liest das Archiv vollständig. entry bekommt jeden Eintrag aus dem
// Datenordner. Erst wenn walk ohne Fehler endet, sind die Prüfsumme und bei
// verschlüsselten Sicherungen auch die Echtheit des Endes geprüft.
func (a *archive) walk(ctx context.Context, entry func(h *tar.Header, rel string) error) (*extractedBackup, error) {
	files := map[string][]byte{}
	var top *tar.Header
	for {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		h, err := a.tr.Next()
		if errors.Is(err, io.EOF) {
			// gzip vergleicht die Prüfsumme erst am Ende des Stroms.
			if _, err := io.Copy(io.Discard, a.gz); err != nil {
				return nil, damaged(err, "Archiv beschädigt")
			}
			if err := a.src.Finish(); err != nil {
				return nil, damaged(err, "Archiv beschädigt")
			}
			break
		}
		if err != nil {
			return nil, damaged(err, "Archiv beschädigt")
		}
		switch {
		case strings.HasPrefix(h.Name, "project/"):
			n := strings.TrimPrefix(h.Name, "project/")
			if !slices.Contains(backupProjectFiles, n) || h.Typeflag != tar.TypeReg || h.Size > maxProjectFile || h.Size < 0 {
				return nil, badBackup("unerwartete Projektdatei")
			}
			b, err := io.ReadAll(io.LimitReader(a.tr, maxProjectFile+1))
			if err != nil {
				return nil, damaged(err, "Projektdatei unvollständig")
			}
			if int64(len(b)) != h.Size {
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
			if err := entry(h, rel); err != nil {
				return nil, err
			}
		default:
			return nil, badBackup("unerwarteter Eintrag")
		}
	}
	if a.man.HasData != (top != nil) {
		return nil, badBackup("Datenordner und Beschreibung passen nicht zusammen")
	}
	return &extractedBackup{files: files, top: top}, nil
}

// unpack schreibt die Daten in den neuen Ordner dir. Alles läuft über os.Root,
// damit kein Eintrag aus dem Ordner herausführt. Symbolische Links entstehen
// erst ganz am Ende, sodass beim Schreiben nie einem Link gefolgt wird.
func (a *archive) unpack(ctx context.Context, dir string) (*extractedBackup, error) {
	if err := os.Mkdir(dir, 0o700); err != nil {
		return nil, err
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	asRoot := os.Geteuid() == 0
	var dirs, links []dirMeta
	out, err := a.walk(ctx, func(h *tar.Header, rel string) error {
		return extractEntry(root, a.tr, h, rel, asRoot, &dirs, &links)
	})
	if err != nil {
		return nil, err
	}
	// Rechte der Ordner von innen nach außen setzen, danach die Links.
	for i := len(dirs) - 1; i >= 0; i-- {
		if err := applyMeta(filepath.Join(dir, dirs[i].rel), dirs[i].h, asRoot); err != nil {
			return nil, err
		}
	}
	for _, l := range links {
		if err := makeLink(root, l.rel, l.h, asRoot); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// checkedBackup ist das Ergebnis einer vollständigen Prüfung.
type checkedBackup struct {
	man  BackupManifest
	app  bool   // Compose-Datei vorhanden
	need uint64 // Platz, den die ausgepackten Daten mindestens brauchen
}

// check liest das Archiv vollständig, ohne etwas zu schreiben.
func (a *archive) check(ctx context.Context) (checkedBackup, error) {
	out := checkedBackup{man: a.man}
	content, err := a.walk(ctx, func(h *tar.Header, _ string) error {
		out.need += 4096
		if h.Typeflag != tar.TypeReg {
			return nil
		}
		if h.Size < 0 {
			return badBackup("ungültige Größe")
		}
		n, err := io.Copy(io.Discard, a.tr)
		if err != nil {
			return damaged(err, "Archiv unvollständig")
		}
		if n != h.Size {
			return badBackup("Archiv unvollständig")
		}
		out.need += uint64(n+4095) &^ 4095
		return nil
	})
	if err != nil {
		return out, err
	}
	out.app = len(content.files["compose.yaml"]) > 0
	return out, nil
}

// matches prüft, ob Dateiname und Beschreibung zusammenpassen.
func (m BackupManifest) matches(file string) error {
	if isUpdateBackup(file) && len(m.Images) == 0 {
		return badBackup("Image-Versionen fehlen")
	}
	if id, _, _ := splitBackupFile(file); id != m.App {
		return badBackup("gehört zu einer anderen App")
	}
	return nil
}

func (s *Service) inspect(ctx context.Context, dir, file string) (checkedBackup, error) {
	f, err := OpenBackupFile(dir, file)
	if err != nil {
		return checkedBackup{}, err
	}
	defer f.Close()
	a, err := openArchive(ctx, s.Crypt, f)
	if err != nil {
		return checkedBackup{}, err
	}
	defer a.Close()
	if err := a.man.matches(file); err != nil {
		return checkedBackup{}, err
	}
	out, err := a.check(ctx)
	if err == nil && out.man.Custom && !out.app {
		// Eigene Apps lassen sich nicht aus dem Katalog neu aufbauen.
		err = badBackup("Einstellungen der App fehlen")
	}
	return out, err
}

// verifyPart liest eine gerade geschriebene Sicherung vom Ziel zurück, bevor
// sie in der Liste erscheint.
func (s *Service) verifyPart(ctx context.Context, f *os.File, app string) error {
	// Aus dem Zwischenspeicher gelesen wäre die Prüfung wertlos.
	_ = unix.Fadvise(int(f.Fd()), 0, 0, unix.FADV_DONTNEED)
	_, err := f.Seek(0, io.SeekStart)
	if err == nil {
		var a *archive
		if a, err = openArchive(ctx, s.Crypt, f); err == nil {
			defer a.Close()
			if a.man.App != app {
				err = badBackup("gehört zu einer anderen App")
			} else {
				_, err = a.check(ctx)
			}
		}
	}
	if err == nil || errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return err
	}
	return &svc.Error{Code: "backup_verify_failed", Status: 500, Err: err,
		Message: "Die Sicherung ließ sich nach dem Schreiben nicht fehlerfrei zurücklesen und wurde nicht übernommen. Bitte den Zielspeicher prüfen."}
}

// CheckBackup liest eine Sicherung vollständig und prüft, ob sie unbeschädigt
// ist. Es wird nichts verändert oder gelöscht.
func (s *Service) CheckBackup(ctx context.Context, dir, file string) error {
	_, err := s.inspect(ctx, dir, file)
	return err
}

// TestRestore spielt eine Sicherung zur Probe in einen eigenen Ordner ein und
// entfernt ihn danach. Die App und ihre Daten bleiben unberührt; die App wird
// dabei nicht gestartet.
func (s *Service) TestRestore(ctx context.Context, dir, file string) error {
	return s.testRestore(ctx, dir, file, false)
}
func (s *Service) testRestore(ctx context.Context, dir, file string, boot bool) error {
	if err := s.ready(); err != nil {
		return err
	}
	info, err := s.inspect(ctx, dir, file)
	if err != nil {
		return err
	}
	if !info.man.Custom {
		cat, err := s.catalog()
		if err != nil {
			return err
		}
		if _, ok := cat.Get(info.man.CatalogID); !ok {
			return svc.Conflict("app_not_in_catalog", "Diese App gibt es nicht mehr im Katalog – die Sicherung lässt sich nicht einspielen.")
		}
	}
	base, err := s.restoreTestBase(ctx, info.man.Pool)
	if err != nil {
		return err
	}
	// Sicherungen dürfen nie im Arbeitsordner der Testwiederherstellung liegen.
	if within(resolveExisting(dir), resolveExisting(filepath.Join(base, restoreTest))) {
		return svc.Bad("invalid_target", "Der Ordner mit den Sicherungen eignet sich nicht für eine Testwiederherstellung.")
	}

	s.testMu.Lock()
	defer s.testMu.Unlock()
	stage := filepath.Join(base, restoreTest)
	if err := cleanTestFolder(stage); err != nil {
		return err
	}
	var st unix.Statfs_t
	if err := unix.Statfs(base, &st); err != nil {
		return &fs.PathError{Op: "statfs", Path: base, Err: err}
	}
	if free := st.Bavail * uint64(st.Bsize); free < info.need || free-info.need < restoreTestMargin {
		return noTestSpace()
	}
	if err := newTestFolder(stage); err != nil {
		return err
	}
	defer func() {
		if err := cleanTestFolder(stage); err != nil {
			s.log().Warn("Testwiederherstellung nicht aufgeräumt", "err", err)
		}
	}()

	f, err := OpenBackupFile(dir, file)
	if err != nil {
		return err
	}
	defer f.Close()
	a, err := openArchive(ctx, s.Crypt, f)
	if err != nil {
		return err
	}
	defer a.Close()
	if !reflect.DeepEqual(a.man, info.man) {
		return badBackup("Die Sicherung hat sich seit dem Start verändert.")
	}
	_, err = a.unpack(ctx, filepath.Join(stage, "data"))
	if errors.Is(err, unix.ENOSPC) || errors.Is(err, unix.EDQUOT) {
		return noTestSpace()
	}
	if boot && err == nil {
		return s.trial(ctx, stage, info.man)
	}
	return err
}

func noTestSpace() error {
	return svc.Conflict("restore_test_no_space", "Für die Testwiederherstellung ist auf dem Speicher der App nicht genug Platz frei. Die Sicherung selbst ist unbeschädigt.")
}

// restoreTestBase liefert den Speicher, auf dem eine Wiederherstellung landen
// würde: den Speicherbereich der App oder ersatzweise den üblichen.
func (s *Service) restoreTestBase(ctx context.Context, pool string) (string, error) {
	if s.checkPool(ctx, pool) != nil {
		pool = s.defaultPool(ctx)
	}
	if pool == "" {
		return "", svc.Conflict("no_pool", "Es gibt keinen Speicherbereich für die App. Bitte zuerst einen Pool anlegen.")
	}
	if pool == SystemDisk {
		return s.SystemDir, os.MkdirAll(s.SystemDir, 0o755)
	}
	ds, err := s.Storage.Dataset(ctx, pool)
	if err != nil {
		return "", err
	}
	if !filepath.IsAbs(ds.Mountpoint) {
		return "", svc.Conflict("pool_offline", "Der Speicherbereich der App ist gerade nicht eingebunden.")
	}
	dir, ok, err := statDir(s.hostPath(ds.Mountpoint))
	if err == nil && !ok {
		err = fmt.Errorf("%s: %w", dir, fs.ErrNotExist)
	}
	return dir, err
}

// Auch ein importierter Pool kann bereits einen Ordner mit diesem Namen
// enthalten. Ausschließlich ein frisch angelegter Ordner bekommt die Markierung.
const testMarker = ".oraos-app-restore-v1"

func newTestFolder(stage string) error {
	if err := os.Mkdir(stage, 0700); err != nil {
		if errors.Is(err, os.ErrExist) {
			return svc.Conflict("restore_test_busy", "Der Arbeitsordner für die Testwiederherstellung ist bereits belegt.")
		}
		return err
	}
	if err := os.Mkdir(filepath.Join(stage, testMarker), 0700); err != nil {
		_ = unix.Rmdir(stage)
		return err
	}
	return nil
}

// Keine fremden Dateien, Verknüpfungen oder Ordner neben dem Testinhalt löschen.
func cleanTestFolder(stage string) error {
	fi, err := os.Lstat(stage)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	owned := func(info fs.FileInfo) bool {
		return info.IsDir() && info.Mode().Perm() == 0700 && info.Sys().(*syscall.Stat_t).Uid == uint32(os.Geteuid())
	}
	if !owned(fi) {
		return nil
	}
	root, err := os.OpenRoot(stage)
	if err != nil {
		return err
	}
	defer root.Close()
	if cur, err := root.Stat("."); err != nil || !os.SameFile(fi, cur) {
		return err
	}
	marker, err := root.Lstat(testMarker)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil || !owned(marker) {
		return err
	}
	if err := root.RemoveAll("data"); err != nil {
		return err
	}
	if err := root.Remove(testMarker); err != nil {
		return err
	}
	return unix.Rmdir(stage)
}

// removeRestoreTests räumt Reste auf, wenn oraOS während einer
// Testwiederherstellung beendet wurde.
func (s *Service) removeRestoreTests(ctx context.Context) {
	var bases []string
	if filepath.IsAbs(s.SystemDir) {
		bases = append(bases, s.SystemDir)
	}
	if s.Storage != nil {
		if all, err := s.Storage.FileDatasets(ctx); err == nil {
			for _, d := range all {
				if d.Kind == "pool" && filepath.IsAbs(d.Mountpoint) {
					bases = append(bases, s.hostPath(d.Mountpoint))
				}
			}
		}
	}
	for _, b := range bases {
		stage := filepath.Join(b, restoreTest)
		if _, err := os.Lstat(stage); err != nil {
			continue
		}
		s.mu.Lock()
		s.wg.Add(1)
		s.mu.Unlock()
		go func() {
			defer s.wg.Done()
			s.testMu.Lock()
			defer s.testMu.Unlock()
			if err := cleanTestFolder(stage); err != nil {
				s.log().Warn("Testwiederherstellung nicht aufgeräumt", "err", err)
			}
		}()
	}
}
