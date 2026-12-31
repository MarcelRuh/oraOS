package apps

import (
	"context"
	"path/filepath"
)

// DataDirs liefert die Datenordner der Apps als Pfad auf dem Rechner mit
// einer kurzen Begründung. Das Dateien-Modul schützt sie vor Umbenennen und
// Löschen – entfernt werden sie nur zusammen mit der App.
func (s *Service) DataDirs(ctx context.Context) map[string]string {
	m := map[string]string{}
	const root = "Hier liegen die Daten der Apps. Der Ordner wird von oraOS verwaltet."
	if filepath.IsAbs(s.SystemDir) {
		m[s.SystemDir] = root
	}
	if filepath.IsAbs(s.LegacySystemDir) {
		m[s.LegacySystemDir] = root
	}
	if filepath.IsAbs(s.Dir) {
		m[s.Dir] = "Hier liegen die Compose-Projekte der Apps. Der Ordner wird von oraOS verwaltet."
	}
	all, err := s.Store.ListApps(ctx)
	if err != nil {
		s.log().Warn("Datenordner der Apps nicht lesbar", "err", err)
		return m
	}
	var mounts map[string]string
	for _, app := range all {
		reason := "Datenordner der App „" + app.Name + "“. Entferne die App im App-Store, um ihn zu löschen."
		if app.Pool == SystemDisk {
			if dir, err := s.systemDataDir(app.ID); err == nil {
				m[dir] = reason
			}
			continue
		}
		if app.Dataset == "" || s.Storage == nil {
			continue
		}
		if mounts == nil {
			mounts = map[string]string{}
			if ds, err := s.Storage.FileDatasets(ctx); err == nil {
				for _, d := range ds {
					mounts[d.Name] = d.Mountpoint
					if d.Mountpoint == "" {
						mounts[d.Name] = d.Offline // bleibt auch dann geschützt
					}
				}
			}
		}
		if mp := mounts[app.Dataset]; filepath.IsAbs(mp) {
			m[s.hostPath(mp)] = reason
		}
	}
	return m
}
