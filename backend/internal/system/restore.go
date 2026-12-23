package system

import (
	"bytes"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"time"

	"oraos/internal/backupcrypt"
	"oraos/internal/store"
)

// ApplyPendingRestore läuft vor dem Öffnen der Datenbank. Die Quelle bleibt
// vollständig, bis alle Änderungen gespeichert sind. Bei einem Abbruch
// wiederholt der nächste Start die Übernahme mit demselben Rückfallstand.
func ApplyPendingRestore(dataDir string) (bool, error) {
	src := filepath.Join(dataDir, RestoreDir)
	if info, err := os.Lstat(src); errors.Is(err, fs.ErrNotExist) {
		return false, nil
	} else if err != nil {
		return false, err
	} else if !info.IsDir() {
		return false, ErrBadBackup
	}
	for _, name := range []string{"manifest.json", store.FileName} {
		fi, err := os.Lstat(filepath.Join(src, name))
		if err != nil || !fi.Mode().IsRegular() || fi.Size() == 0 {
			return false, fmt.Errorf("unvollständige Wiederherstellung (%s): %w", name, ErrBadBackup)
		}
	}
	// Vor dem ersten Austausch sowie beim Wiederanlauf die vorbereiteten
	// Dateien prüfen. Ältere Versionen haben noch keine Prüfsumme abgelegt.
	sum, err := backupEntry(filepath.Join(src, ".sha256"), sha256.Size)
	if err == nil {
		got, err := restoreDigest(src)
		if err != nil {
			return false, err
		}
		if !bytes.Equal(sum, got) {
			return false, fmt.Errorf("vorbereitete Wiederherstellung verändert: %w", ErrBadBackup)
		}
	} else if !errors.Is(err, fs.ErrNotExist) {
		return false, err
	}
	// Auch von älteren Versionen bereitgelegte Sicherungen und zwischenzeitlich
	// ergänzte Schlüssel berücksichtigen.
	if err := mergeRestoreKeys(src, dataDir); err != nil {
		return false, err
	}
	names, err := restoreFiles(src, dataDir)
	if err != nil {
		return false, err
	}
	old, err := savePrevious(src, dataDir, names)
	if err != nil {
		return false, err
	}
	for _, name := range names {
		from := filepath.Join(src, name)
		if name == backupcrypt.FileName {
			from = filepath.Join(src, ".merged")
		}
		if err := installRestoreFile(src, from, filepath.Join(dataDir, name)); err != nil {
			return false, err
		}
	}
	// Den Auftrag mit einer Umbenennung abschließen. Beim Aufräumen darf
	// danach kein halb gelöschter Auftrag erneut sichtbar werden.
	done := filepath.Join(old, ".applied")
	if err := os.Rename(src, done); err != nil {
		return false, err
	}
	if err := syncRestorePath(dataDir); err != nil {
		return true, err
	}
	if err := syncRestorePath(old); err != nil {
		return true, err
	}
	if err := os.RemoveAll(done); err != nil {
		slog.Warn("Sicherung übernommen, temporäre Dateien nicht vollständig entfernt", "err", err)
	}
	return true, nil
}

// Ein fehlerhafter Import (z. B. zu viele Schlüssel) darf niemals die gültigen
// Schlüssel des Geräts verdrängen. Die Zusammenführung erfolgt separat.
func mergeRestoreKeys(src, dataDir string) error {
	in, err := backupEntry(filepath.Join(src, backupcrypt.FileName), backupcrypt.MaxKeyFile)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	current, err := backupEntry(filepath.Join(dataDir, backupcrypt.FileName), backupcrypt.MaxKeyFile)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	tmp := filepath.Join(src, ".merged")
	// Nach einem Abbruch kann die Datei bereits mit dem Ziel verlinkt sein.
	if err := os.Remove(tmp); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	if backupcrypt.Valid(current) {
		if err := os.WriteFile(tmp, current, 0o600); err != nil {
			return err
		}
	}
	if err := backupcrypt.Merge(tmp, in); err != nil {
		return err
	}
	return syncRestorePath(tmp)
}

func restoreFiles(src, dataDir string) ([]string, error) {
	names := []string{store.FileName + "-wal", store.FileName + "-shm", store.FileName + "-journal", store.FileName, "secret.key"}
	if _, err := os.Lstat(filepath.Join(src, backupcrypt.FileName)); err == nil {
		names = append(names, backupcrypt.FileName)
	} else if !errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}
	apps, err := os.ReadDir(filepath.Join(src, "apps"))
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}
	for _, e := range apps {
		if !e.IsDir() || !appIDRe.MatchString(e.Name()) {
			return nil, ErrBadBackup
		}
		for _, path := range []string{filepath.Join(dataDir, "apps"), filepath.Join(dataDir, "apps", e.Name())} {
			if err := os.Mkdir(path, 0o700); err != nil && !errors.Is(err, fs.ErrExist) {
				return nil, err
			}
			if st, err := os.Lstat(path); err != nil || !st.IsDir() {
				return nil, fmt.Errorf("ungültiges App-Verzeichnis %q", path)
			}
			if err := syncRestorePath(filepath.Dir(path)); err != nil {
				return nil, err
			}
		}
		// Auch Dateien, die im alten Export fehlten, müssen beiseitegelegt werden.
		for _, fn := range appFiles {
			names = append(names, filepath.Join("apps", e.Name(), fn))
		}
	}
	return names, nil
}

// Es wird nie in eine bestehende Datei geschrieben. Deshalb genügen hier
// Hardlinks auf demselben Dateisystem. Erst nach dem dauerhaften Speichern
// des Verweises darf die erste bestehende Datei ersetzt werden.
func savePrevious(src, dataDir string, names []string) (string, error) {
	marker := filepath.Join(src, ".previous")
	if ref, err := os.ReadFile(marker); err == nil {
		name := string(ref)
		old := filepath.Join(dataDir, name)
		if !strings.HasPrefix(name, "before-restore-") || filepath.Base(name) != name {
			return "", ErrBadBackup
		}
		if fi, err := os.Lstat(old); err != nil || !fi.IsDir() {
			return "", errors.New("Rückfallstand für die Wiederherstellung fehlt")
		}
		return old, nil
	} else if !errors.Is(err, fs.ErrNotExist) {
		return "", err
	}
	old, err := os.MkdirTemp(dataDir, "before-restore-"+time.Now().UTC().Format("20060102-150405")+"-")
	if err != nil {
		return "", err
	}
	saved := false
	defer func() {
		if !saved {
			os.RemoveAll(old)
		}
	}()
	for _, name := range names {
		from, to := filepath.Join(dataDir, name), filepath.Join(old, name)
		fi, err := os.Lstat(from)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return "", err
		}
		if !fi.Mode().IsRegular() {
			return "", fmt.Errorf("keine reguläre Datei: %s", name)
		}
		if err := os.MkdirAll(filepath.Dir(to), 0o700); err != nil {
			return "", err
		}
		if err := os.Link(from, to); err != nil {
			return "", err
		}
	}
	if err := syncRestoreTree(old); err != nil {
		return "", err
	}
	if err := syncRestorePath(dataDir); err != nil {
		return "", err
	}
	if err := os.WriteFile(marker+".tmp", []byte(filepath.Base(old)), 0o600); err != nil {
		return "", err
	}
	if err := syncRestorePath(marker + ".tmp"); err != nil {
		return "", err
	}
	if err := os.Rename(marker+".tmp", marker); err != nil {
		return "", err
	}
	saved = true
	return old, syncRestorePath(src)
}

func installRestoreFile(src, from, to string) error {
	tmp := filepath.Join(src, ".install")
	if err := os.Remove(tmp); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	fi, err := os.Lstat(from)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		if err := os.Remove(to); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
	case err != nil:
		return err
	case !fi.Mode().IsRegular():
		return ErrBadBackup
	default:
		if err := os.Link(from, tmp); err != nil {
			return err
		}
		if err := os.Rename(tmp, to); err != nil {
			return err
		}
	}
	return syncRestorePath(filepath.Dir(to))
}

// Der Prüfumfang umfasst alle Eingabedateien in fester Reihenfolge, auch
// optionale App-Dateien. Die internen Arbeitsdateien liegen separat an der
// Wurzel und ändern sich bei einer Wiederholung.
func restoreDigest(root string) ([]byte, error) {
	h := sha256.New()
	err := fs.WalkDir(os.DirFS(root), ".", func(name string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.IsDir() {
			if name == "." || name == "apps" || (filepath.Dir(name) == "apps" && appIDRe.MatchString(entry.Name())) {
				fmt.Fprintf(h, "%s/\n", name)
				return nil
			}
			return ErrBadBackup
		}
		if !entry.Type().IsRegular() {
			return ErrBadBackup
		}
		switch name {
		case ".sha256", ".merged", ".previous", ".previous.tmp", ".install":
			return nil
		}
		if !allowedEntry(name) {
			return ErrBadBackup
		}
		fi, err := entry.Info()
		if err != nil {
			return err
		}
		f, err := os.Open(filepath.Join(root, name))
		if err != nil {
			return err
		}
		defer f.Close()
		fmt.Fprintf(h, "%s %d\n", name, fi.Size())
		if n, err := io.Copy(h, f); err != nil || n != fi.Size() {
			return ErrBadBackup
		}
		return nil
	})
	return h.Sum(nil), err
}

func syncRestoreTree(root string) error {
	return filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !entry.IsDir() && !entry.Type().IsRegular() {
			return ErrBadBackup
		}
		return syncRestorePath(path)
	})
}

func syncRestorePath(path string) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	return f.Sync()
}
