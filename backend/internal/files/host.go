package files

import (
	"context"
	"os"
	"path/filepath"
)

// HostDir liefert zu einem angezeigten Ordnerpfad (z. B. „/DATA/Media“) den
// tatsächlichen Pfad auf dem Rechner. Der Ordner muss existieren; symbolische
// Links werden nur innerhalb des Hauptordners aufgelöst.
func (s *Service) HostDir(ctx context.Context, p string) (string, error) {
	r, rel, err := s.resolve(ctx, p)
	if err != nil {
		return "", err
	}
	root, err := os.OpenRoot(r.host)
	if err != nil {
		return "", mapErr(err)
	}
	defer root.Close()
	d, err := openDir(root, rel)
	if err != nil {
		return "", err
	}
	defer d.Close()
	return filepath.Clean(realDir(d, filepath.Join(r.host, filepath.FromSlash(rel)))), nil
}

// HostRoots liefert die Pfade aller freigegebenen Hauptordner auf dem Rechner.
func (s *Service) HostRoots(ctx context.Context) []string {
	roots, _ := s.Roots(ctx)
	out := make([]string, 0, len(roots))
	for _, r := range roots {
		out = append(out, r.host)
	}
	return out
}
