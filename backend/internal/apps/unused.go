package apps

import (
	"bytes"
	"cmp"
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"oraos/internal/plans"
	"oraos/internal/store"
	"oraos/internal/svc"
)

const (
	maxUnused       = 500
	unusedDirTime   = 2 * time.Second
	unusedTotalTime = 10 * time.Second
)

// UnusedImage ist ein Image, das kein Container und keine installierte App
// braucht.
type UnusedImage struct {
	ID   string   `json:"id"`
	Name string   `json:"name"`
	Tags []string `json:"tags"`
	// Bytes ist nil, wenn Docker keine lesbare Größe nennt.
	Bytes   *int64 `json:"bytes"`
	Created int64  `json:"created"`
}

// UnusedVolume ist ein Docker-Volume ohne Container. Die Größe kennt Docker
// nur nach einer langen Messung, deshalb fehlt sie.
type UnusedVolume struct {
	Name    string `json:"name"`
	Driver  string `json:"driver"`
	Project string `json:"project"`
	App     string `json:"app"`
	AppName string `json:"appName"`
}

// UnusedData sind App-Daten, zu denen keine installierte App gehört.
type UnusedData struct {
	ID   string `json:"id"`
	Path string `json:"path"`
	Pool string `json:"pool"`
	// Bytes ist nil, wenn die Größe nicht schnell genug zu ermitteln war.
	Bytes *int64 `json:"bytes"`
	// Changed ist die letzte Änderung am Ordner selbst (0 = unbekannt).
	Changed int64 `json:"changed"`
}

// Unused ist die Übersicht. Sie löscht nie etwas.
type Unused struct {
	// DockerAvailable ist false, wenn Docker nicht antwortet. Dann sind nur die
	// App-Daten geprüft.
	DockerAvailable bool           `json:"dockerAvailable"`
	Images          []UnusedImage  `json:"images"`
	Volumes         []UnusedVolume `json:"volumes"`
	Data            []UnusedData   `json:"data"`
	// ImageBytes ist eine Obergrenze: Images teilen sich Schichten.
	ImageBytes int64 `json:"imageBytes"`
	DataBytes  int64 `json:"dataBytes"`
	// Limited: nicht alles gezeigt oder gemessen.
	Limited bool `json:"limited"`
}

// Unused sucht Images, Volumes und App-Daten, die niemand mehr nutzt.
func (s *Service) Unused(ctx context.Context, a plans.Actor) (Unused, error) {
	out := Unused{Images: []UnusedImage{}, Volumes: []UnusedVolume{}, Data: []UnusedData{}}
	if !a.Admin {
		return out, svc.Forbidden("forbidden", "Das darf nur ein Administrator.")
	}
	installed, err := s.Store.ListApps(ctx)
	if err != nil {
		return out, err
	}
	// Was in einer Compose-Datei steht, gilt als genutzt, auch ohne Container.
	texts := [][]byte{}
	for _, app := range installed {
		p, err := s.project(app.ID)
		if err != nil {
			continue
		}
		for _, name := range []string{p.File(), filepath.Join(filepath.Dir(p.File()), ".env")} {
			if b, err := os.ReadFile(name); err == nil {
				texts = append(texts, b)
			}
		}
	}
	mentioned := func(v string) bool {
		return v != "" && slices.ContainsFunc(texts, func(b []byte) bool { return bytes.Contains(b, []byte(v)) })
	}

	mounts := []string{}
	if docker, err := s.dockerOverview(ctx); err != nil {
		if ctx.Err() != nil {
			return out, ctx.Err()
		}
		s.log().Info("Ungenutzte Images nicht geprüft", "err", err)
	} else {
		out.DockerAvailable = true
		for _, i := range docker.Images {
			if len(i.UsedBy) > 0 || slices.ContainsFunc(i.Tags, func(t string) bool { return mentioned(shortImage(t)) }) {
				continue
			}
			v := UnusedImage{ID: i.ID, Name: i.Name, Tags: i.Tags, Created: i.Created}
			if n, ok := parseBytes(i.Size, counterRe, counterUnits); ok {
				v.Bytes = &n
				out.ImageBytes += n
			}
			out.Images = append(out.Images, v)
		}
		for _, v := range docker.Volumes {
			if len(v.UsedBy) == 0 {
				out.Volumes = append(out.Volumes, UnusedVolume{Name: v.Name, Driver: v.Driver, Project: v.Project, App: v.App, AppName: v.AppName})
			}
		}
		if list, _, err := s.dockerContainers(ctx); err == nil {
			for _, c := range list {
				mounts = append(mounts, strings.Split(c.Mounts, ",")...)
			}
		}
	}
	if err := s.unusedData(ctx, &out, installed, func(path string) bool {
		return mentioned(path) || slices.ContainsFunc(mounts, func(m string) bool { return m == path || strings.HasPrefix(m, path+"/") })
	}); err != nil {
		return out, err
	}

	size := func(p *int64) int64 {
		if p == nil {
			return -1
		}
		return *p
	}
	slices.SortStableFunc(out.Images, func(x, y UnusedImage) int { return cmp.Compare(size(y.Bytes), size(x.Bytes)) })
	slices.SortStableFunc(out.Data, func(x, y UnusedData) int { return cmp.Compare(size(y.Bytes), size(x.Bytes)) })
	if len(out.Images) > maxUnused {
		out.Images, out.Limited = out.Images[:maxUnused], true
	}
	if len(out.Volumes) > maxUnused {
		out.Volumes, out.Limited = out.Volumes[:maxUnused], true
	}
	return out, nil
}

// shortImage kürzt Docker-Hub-Namen so, wie sie in Compose-Dateien stehen
// können. „:latest“ lässt man dort oft weg.
func shortImage(tag string) string {
	tag = strings.TrimSuffix(tag, ":latest")
	tag = strings.TrimPrefix(tag, "docker.io/")
	return strings.TrimPrefix(tag, "library/")
}

// unusedData sucht Datenordner ohne App auf den Speicherbereichen und der
// Systemplatte.
func (s *Service) unusedData(ctx context.Context, out *Unused, installed []store.App, used func(path string) bool) error {
	add := func(v UnusedData) {
		if len(out.Data) >= maxUnused {
			out.Limited = true
			return
		}
		if v.Bytes != nil {
			out.DataBytes += *v.Bytes
		}
		out.Data = append(out.Data, v)
	}
	if s.Storage != nil {
		sets, err := s.Storage.Datasets(ctx)
		if err != nil {
			return err
		}
		for _, d := range sets {
			parts := strings.Split(d.Name, "/")
			if len(parts) != 3 || parts[1] != "appdata" || !validID(parts[2]) ||
				slices.ContainsFunc(installed, func(a store.App) bool { return a.Dataset == d.Name || a.ID == parts[2] && a.Pool == parts[0] }) ||
				d.Mountpoint != "" && used(d.Mountpoint) {
				continue
			}
			v := UnusedData{ID: parts[2], Path: d.Mountpoint, Pool: parts[0]}
			if d.Offline == "" {
				n := int64(d.UsedBytes)
				v.Bytes = &n
				if fi, err := os.Lstat(s.hostPath(d.Mountpoint)); err == nil && d.Mountpoint != "" {
					v.Changed = fi.ModTime().Unix()
				}
			}
			add(v)
		}
	}

	total, cancel := context.WithTimeout(ctx, unusedTotalTime)
	defer cancel()
	for _, root := range []string{s.SystemDir, s.LegacySystemDir} {
		if root == "" {
			continue
		}
		entries, err := os.ReadDir(root)
		if err != nil {
			if !os.IsNotExist(err) {
				s.log().Warn("App-Ordner nicht lesbar", "path", root, "err", err)
				out.Limited = true
			}
			continue
		}
		for _, entry := range entries {
			id := entry.Name()
			path := filepath.Join(root, id)
			// ReadDir folgt keinen Links; ein Link ist hier kein Ordner.
			if !entry.IsDir() || !validID(id) || used(path) ||
				slices.ContainsFunc(installed, func(a store.App) bool { return a.ID == id && a.Pool == SystemDisk }) {
				continue
			}
			v := UnusedData{ID: id, Path: path, Pool: SystemDisk}
			if fi, err := entry.Info(); err == nil {
				v.Changed = fi.ModTime().Unix()
			}
			one, stop := context.WithTimeout(total, unusedDirTime)
			n, err := allocatedBytes(one, path)
			stop()
			if err == nil {
				v.Bytes = &n
			} else if ctx.Err() != nil {
				return ctx.Err()
			} else {
				out.Limited = true
			}
			add(v)
		}
	}
	return nil
}
