package files

import (
	"context"
	"errors"
	"os"
	"path"
	"path/filepath"

	"golang.org/x/sys/unix"
)

// Favorite ist ein Standardordner auf der Systemplatte (Dokumente, Downloads …).
type Favorite struct {
	Key  string `json:"key"`
	Name string `json:"name"`
	Path string `json:"path"`
}

// DefaultFolders sind die Standardordner unter /DATA (Schlüssel, Ordnername).
var DefaultFolders = []struct{ Key, Dir string }{
	{"documents", "Documents"},
	{"downloads", "Downloads"},
	{"gallery", "Gallery"},
	{"media", "Media"},
	{"backup", "Backup"},
}

const defaultFoldersKey = "files.default_folders"

// Favorites liefert die vorhandenen Standardordner auf der Systemplatte.
func (s *Service) Favorites(ctx context.Context) []Favorite {
	out := []Favorite{}
	if !filepath.IsAbs(s.SystemRoot) {
		return out
	}
	for _, f := range DefaultFolders {
		var st unix.Stat_t
		if err := unix.Lstat(filepath.Join(s.SystemRoot, f.Dir), &st); err != nil || st.Mode&unix.S_IFMT != unix.S_IFDIR {
			continue
		}
		out = append(out, Favorite{Key: f.Key, Name: f.Dir, Path: path.Join(SystemPath, f.Dir)})
	}
	return out
}

// EnsureDefaults legt beim ersten Start die Systemplatte und die
// Standardordner an. Danach nie wieder – wer einen Ordner löscht, bekommt
// ihn nicht ungefragt zurück.
func (s *Service) EnsureDefaults(ctx context.Context) error {
	if !filepath.IsAbs(s.SystemRoot) {
		return nil
	}
	if s.Store != nil {
		if _, ok, err := s.Store.Setting(ctx, defaultFoldersKey); err != nil || ok {
			return err
		}
	}
	if err := os.MkdirAll(s.SystemRoot, 0o755); err != nil {
		return err
	}
	root, err := os.Open(s.SystemRoot)
	if err != nil {
		return err
	}
	defer root.Close()
	dfd := int(root.Fd())
	var pst unix.Stat_t
	if err := unix.Fstat(dfd, &pst); err != nil {
		return err
	}
	var first error
	for _, f := range DefaultFolders {
		err := unix.Mkdirat(dfd, f.Dir, 0o755)
		if err == nil {
			err = s.adoptDir(dfd, f.Dir, &pst)
		}
		if err != nil && !errors.Is(err, unix.EEXIST) && first == nil {
			first = err
		}
	}
	if first != nil {
		return first
	}
	if s.Store != nil {
		return s.Store.SetSetting(ctx, defaultFoldersKey, "1")
	}
	return nil
}
