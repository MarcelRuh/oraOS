package files

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"golang.org/x/sys/unix"

	"oraos/internal/svc"
)

// Favorite ist ein Ordner in der Seitenleiste „Favorisiert“. Key ist nur bei
// den Standardordnern auf der Systemplatte gesetzt (Dokumente, Downloads …,
// AppData).
type Favorite struct {
	Key  string `json:"key,omitempty"`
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

// AppDataFolder ist der Ordner der App-Daten auf der Systemplatte
// (/DATA/AppData). Er ist von Haus aus ein Favorit, wird aber nicht von
// EnsureDefaults angelegt, sondern beim Start (siehe main).
const AppDataFolder = "AppData"

// appDataKey ist der Schlüssel des AppData-Favoriten.
const appDataKey = "appdata"

// MaxFavorites begrenzt die Favoriten je Benutzer.
const MaxFavorites = 50

const (
	defaultFoldersKey = "files.default_folders"
	favoritesKey      = "files.favorites."
	// favAppDataKey merkt sich je Benutzer, dass AppData einmal zu seinen
	// gespeicherten Favoriten dazugekommen ist. Wer ihn danach entfernt,
	// bekommt ihn nicht ungefragt zurück.
	favAppDataKey = "files.favorites_appdata."
)

// Favorites liefert die Favoriten eines Benutzers, die es als Ordner gibt.
// Solange er nichts geändert hat, sind das die Standardordner auf der
// Systemplatte. roots sind die Hauptordner aus Roots.
func (s *Service) Favorites(ctx context.Context, userID int64, roots []Root) []Favorite {
	out := []Favorite{}
	s.favMu.Lock()
	paths, err := s.favoritePaths(ctx, userID)
	s.favMu.Unlock()
	if err != nil {
		s.log().Warn("Favoriten nicht lesbar", "err", err)
	}
	for _, p := range paths {
		r, rel, err := pick(roots, p)
		if err != nil || dirAt(r, rel) != nil {
			continue
		}
		out = append(out, favoriteOf(r, rel))
	}
	return out
}

// AddFavorite hängt einen Ordner an die Favoriten des Benutzers an.
func (s *Service) AddFavorite(ctx context.Context, userID int64, p string) error {
	if s.Store == nil {
		return svc.Unavailable("favorites_unavailable", "Favoriten können hier nicht gespeichert werden.", nil)
	}
	r, rel, err := s.resolve(ctx, p)
	if err != nil {
		return err
	}
	if err := dirAt(r, rel); err != nil {
		return err
	}
	disp := display(r, rel)
	s.favMu.Lock()
	defer s.favMu.Unlock()
	paths, err := s.favoritePaths(ctx, userID)
	if err != nil {
		return err
	}
	if slices.Contains(paths, disp) {
		return nil
	}
	if len(paths) >= MaxFavorites {
		return svc.Conflict("too_many_favorites", fmt.Sprintf("Mehr als %d Favoriten gehen nicht.", MaxFavorites))
	}
	return s.saveFavorites(ctx, userID, append(paths, disp))
}

// RemoveFavorite nimmt einen Pfad aus den Favoriten des Benutzers. Den Ordner
// muss es dafür nicht mehr geben.
func (s *Service) RemoveFavorite(ctx context.Context, userID int64, p string) error {
	if !validPath(p) {
		return svc.Bad("bad_path", "Ungültiger Pfad.")
	}
	if s.Store == nil {
		return svc.Unavailable("favorites_unavailable", "Favoriten können hier nicht gespeichert werden.", nil)
	}
	p = path.Clean(p)
	s.favMu.Lock()
	defer s.favMu.Unlock()
	paths, err := s.favoritePaths(ctx, userID)
	if err != nil {
		return err
	}
	kept := slices.DeleteFunc(slices.Clone(paths), func(q string) bool { return q == p })
	if len(kept) == len(paths) {
		return nil
	}
	return s.saveFavorites(ctx, userID, kept)
}

// MoveFavorites zieht die Favoriten eines Benutzers nach, der den Ordner from
// in to umbenannt hat – auch Favoriten darunter. Fehler werden nur
// protokolliert: die Umbenennung selbst ist da schon geschehen.
func (s *Service) MoveFavorites(ctx context.Context, userID int64, from, to string) {
	if s.Store == nil || !validPath(from) || !validPath(to) {
		return
	}
	from, to = path.Clean(from), path.Clean(to)
	if from == to || from == "/" {
		return
	}
	s.favMu.Lock()
	defer s.favMu.Unlock()
	paths, err := s.favoritePaths(ctx, userID)
	if err == nil {
		out, changed := make([]string, 0, len(paths)), false
		for _, q := range paths {
			if q == from {
				q, changed = to, true
			} else if rest, ok := strings.CutPrefix(q, from+"/"); ok {
				q, changed = path.Join(to, rest), true
			}
			if !slices.Contains(out, q) {
				out = append(out, q)
			}
		}
		if !changed {
			return
		}
		err = s.saveFavorites(ctx, userID, out)
	}
	if err != nil {
		s.log().Warn("Favoriten nach Umbenennen nicht angepasst", "err", err)
	}
}

// favoritePaths liefert die gespeicherten Favoriten (angezeigte Pfade) oder,
// wenn noch nichts gespeichert ist, die Standardordner samt AppData. Wer
// schon Favoriten gespeichert hat, bekommt AppData einmalig dazu. Aufrufer
// halten favMu.
func (s *Service) favoritePaths(ctx context.Context, userID int64) ([]string, error) {
	appData := ""
	if filepath.IsAbs(s.SystemRoot) {
		appData = path.Join(SystemPath, AppDataFolder)
	}
	if s.Store != nil {
		uid := strconv.FormatInt(userID, 10)
		v, ok, err := s.Store.Setting(ctx, favoritesKey+uid)
		if err != nil {
			return nil, err
		}
		if ok {
			var paths []string
			if err := json.Unmarshal([]byte(v), &paths); err != nil {
				return nil, err
			}
			if appData == "" {
				return paths, nil
			}
			if _, done, err := s.Store.Setting(ctx, favAppDataKey+uid); err != nil || done {
				return paths, err
			}
			if !slices.Contains(paths, appData) && len(paths) < MaxFavorites {
				paths = append(paths, appData)
			}
			if err := s.saveFavorites(ctx, userID, paths); err != nil {
				s.log().Warn("AppData nicht zu den Favoriten hinzugefügt", "err", err)
			}
			return paths, nil
		}
	}
	var paths []string
	if appData != "" {
		for _, f := range DefaultFolders {
			paths = append(paths, path.Join(SystemPath, f.Dir))
		}
		paths = append(paths, appData)
	}
	return paths, nil
}

// saveFavorites speichert die Favoriten und merkt sich, dass AppData darin
// schon berücksichtigt ist.
func (s *Service) saveFavorites(ctx context.Context, userID int64, paths []string) error {
	if paths == nil {
		paths = []string{}
	}
	b, err := json.Marshal(paths)
	if err != nil {
		return err
	}
	uid := strconv.FormatInt(userID, 10)
	if err := s.Store.SetSetting(ctx, favoritesKey+uid, string(b)); err != nil {
		return err
	}
	return s.Store.SetSetting(ctx, favAppDataKey+uid, "1")
}

// dirAt prüft, dass rel im Hauptordner ein Ordner ist (kein Link).
func dirAt(r Root, rel string) error {
	root, err := os.OpenRoot(r.host)
	if err != nil {
		return mapErr(err)
	}
	defer root.Close()
	fi, err := root.Lstat(rel)
	if err != nil {
		return mapErr(err)
	}
	if !fi.IsDir() {
		return svc.Bad("not_a_folder", "Nur Ordner können Favoriten sein.")
	}
	if r.Kind == RootUSB {
		d, err := openDir(r, root, rel)
		if err != nil {
			return err
		}
		d.Close()
	}
	return nil
}

func favoriteOf(r Root, rel string) Favorite {
	f := Favorite{Name: path.Base(rel), Path: display(r, rel)}
	if rel == "." {
		f.Name = r.Name
	}
	if r.Kind == RootSystem && r.Path == SystemPath {
		for _, d := range DefaultFolders {
			if rel == d.Dir {
				f.Key = d.Key
			}
		}
		if rel == AppDataFolder {
			f.Key = appDataKey
		}
	}
	return f
}

// EnsureDefaults prüft beim Start die Systemablage. Die Standardordner
// unter /DATA werden nur einmal angelegt, damit gelöschte Ordner wegbleiben.
func (s *Service) EnsureDefaults(ctx context.Context) error {
	if !filepath.IsAbs(s.SystemRoot) {
		return nil
	}
	if err := s.prepareSystemFiles(); err != nil {
		s.log().Warn("Eigene Ablage auf der Systemplatte nicht verfügbar", "err", err)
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
