package apps

import (
	"cmp"
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"oraos/internal/store"
	"oraos/internal/svc"
	"oraos/internal/sysexec"
)

// AppStorage teilt den Speicher einer App auf. Fehlt ein Wert, war er nicht
// messbar; 0 heißt wirklich leer.
type AppStorage struct {
	ID         string `json:"id"`
	Name       string `json:"name"`
	Pool       string `json:"pool"`
	DataBytes  *int64 `json:"dataBytes,omitempty"`
	ImageBytes *int64 `json:"imageBytes,omitempty"`
	LogBytes   *int64 `json:"logBytes,omitempty"`
	// ImagesShared: Mindestens ein Image nutzen auch andere Apps.
	ImagesShared bool          `json:"imagesShared"`
	Growth       *MemoryGrowth `json:"memoryGrowth,omitempty"`
}

type StorageOverview struct {
	At   int64        `json:"at"`
	Apps []AppStorage `json:"apps"`
	// ImageBytes zählt jedes Image nur einmal, auch unbenutzte.
	ImageBytes  *int64 `json:"imageBytes,omitempty"`
	UnusedBytes *int64 `json:"unusedImageBytes,omitempty"`
}

const storageTTL = 5 * time.Minute

// StorageUsage misst Daten, Images und Protokolle aller Apps. Das Ergebnis
// gilt fünf Minuten, damit die Ansicht den Datenträger kaum belastet.
func (s *Service) StorageUsage(ctx context.Context) (StorageOverview, error) {
	if err := s.ready(); err != nil {
		return StorageOverview{}, err
	}
	all, err := s.Store.ListApps(ctx)
	if err != nil {
		return StorageOverview{}, err
	}
	if !s.disk.mu.TryLock() {
		return StorageOverview{}, svc.Conflict("storage_busy", "Der Speicher wird gerade gemessen. Bitte gleich noch einmal versuchen.")
	}
	defer s.disk.mu.Unlock()
	out := StorageOverview{At: s.now().Unix(), Apps: make([]AppStorage, 0, len(all))}
	// Ohne Docker fehlen nur Images und Protokolle.
	images, dockerErr := s.imageUsage(ctx, &out)
	data, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	var scan diskScan
	for _, app := range all {
		row := AppStorage{ID: app.ID, Name: app.Name, Pool: app.Pool, DataBytes: s.measureData(data, app, &scan), Growth: s.mem.growth(app.ID)}
		if u := images[app.ID]; dockerErr == nil && u != nil {
			row.ImageBytes, row.LogBytes, row.ImagesShared = u.image, u.logs, u.shared
		}
		out.Apps = append(out.Apps, row)
	}
	if err := ctx.Err(); err != nil {
		return StorageOverview{}, err
	}
	slices.SortStableFunc(out.Apps, func(a, b AppStorage) int { return cmp.Compare(b.total(), a.total()) })
	return out, nil
}

func (a AppStorage) total() (n int64) {
	for _, v := range []*int64{a.DataBytes, a.ImageBytes, a.LogBytes} {
		if v != nil {
			n += *v
		}
	}
	return n
}

// diskScan teilt die ZFS-Einhängepunkte nur innerhalb einer Messung.
// Bei SSD-Apps und Cachetreffern entfällt die ZFS-Abfrage ganz.
type diskScan struct {
	cleaned, listed bool
	mounts          map[string]string
}

func (s *Service) dataSize(ctx context.Context, app store.App) *int64 {
	return s.measureData(ctx, app, &diskScan{})
}

// measureData misst die Datenablage höchstens alle fünf Minuten. s.disk.mu ist gesperrt.
func (s *Service) measureData(ctx context.Context, app store.App, scan *diskScan) *int64 {
	now := s.now()
	if hit, ok := s.disk.items[app.ID]; ok && hit.created == app.CreatedAt && hit.pool == app.Pool &&
		hit.dataset == app.Dataset && now.Before(hit.until) {
		return hit.size
	}
	if ctx.Err() != nil {
		return nil
	}
	if !scan.cleaned {
		scan.cleaned = true
		if s.disk.items == nil {
			s.disk.items = map[string]diskSample{}
		}
		for key, hit := range s.disk.items {
			if !now.Before(hit.until) {
				delete(s.disk.items, key)
			}
		}
	}
	measureCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	var dir string
	if app.Pool == SystemDisk {
		p, exists, err := s.existingDataDir(measureCtx, app)
		if err != nil || !exists {
			return nil
		}
		dir = p
	} else {
		if app.Dataset == "" {
			return nil
		}
		if !scan.listed {
			scan.listed = true
			mounts, err := s.Storage.Mounts(measureCtx)
			if err != nil {
				return nil
			}
			scan.mounts = mounts
		}
		mp := scan.mounts[app.Dataset]
		if !filepath.IsAbs(mp) {
			return nil
		}
		dir = s.hostPath(mp)
	}
	var out *int64
	if size, err := allocatedBytes(measureCtx, dir); err == nil {
		out = &size
	}
	// Große Verzeichnisse nach dem Zeitlimit nicht bei jeder Abfrage erneut scannen.
	// Bei abgebrochener Gesamtanfrage hingegen keine Ergebnisse vormerken.
	if ctx.Err() == nil {
		s.disk.items[app.ID] = diskSample{created: app.CreatedAt, pool: app.Pool, dataset: app.Dataset, until: now.Add(storageTTL), size: out}
	}
	return out
}

type dockerUsage struct {
	image, logs *int64
	shared      bool
}

func (s *Service) imageUsage(ctx context.Context, total *StorageOverview) (map[string]*dockerUsage, error) {
	containers, details, err := s.dockerContainers(ctx)
	if err != nil {
		return nil, err
	}
	images, err := dockerList[struct{ ID, Repository, Tag, Size string }](ctx, s, sysexec.DockerImage)
	if err != nil {
		return nil, err
	}
	// Ein Image erscheint je Name einmal in der Liste.
	sizes, names := map[string]int64{}, map[string]string{}
	var all, unused int64
	for _, img := range images {
		n, ok := parseBytes(img.Size, counterRe, counterUnits)
		if !ok {
			continue
		}
		if _, known := sizes[img.ID]; !known {
			all += n
		}
		sizes[img.ID], names[img.Repository+":"+img.Tag] = n, img.ID
	}
	users, byApp := map[string]map[string]bool{}, map[string]map[string]bool{}
	out := map[string]*dockerUsage{}
	complete := map[string]bool{}
	for _, c := range containers {
		image := details[c.ID].Image
		if _, ok := sizes[image]; !ok {
			image = names[c.Image]
		}
		if users[image] == nil {
			users[image] = map[string]bool{}
		}
		id, ours := strings.CutPrefix(c.Project, "oraos-")
		if !ours {
			users[image]["\x00"+c.ID] = true
			continue
		}
		users[image][id] = true
		if out[id] == nil {
			out[id], byApp[id], complete[id] = &dockerUsage{}, map[string]bool{}, true
		}
		byApp[id][image] = true
		if image == "" {
			complete[id] = false
		}
		if n, ok := s.logSize(c.ID); ok {
			if out[id].logs == nil {
				out[id].logs = new(int64)
			}
			*out[id].logs += n
		}
	}
	for id, u := range out {
		var sum int64
		for image := range byApp[id] {
			sum += sizes[image]
			u.shared = u.shared || image != "" && len(users[image]) > 1
		}
		if complete[id] {
			u.image = &sum
		}
	}
	for id, n := range sizes {
		if len(users[id]) == 0 {
			unused += n
		}
	}
	total.ImageBytes, total.UnusedBytes = &all, &unused
	return out, nil
}

// logSize misst die Protokolldateien eines Containers (json-file und local).
func (s *Service) logSize(id string) (int64, bool) {
	if len(id) != 64 || strings.Trim(id, "0123456789abcdef") != "" {
		return 0, false
	}
	dir := filepath.Join(cmp.Or(s.DockerRoot, "/var/lib/docker"), "containers", id)
	var size int64
	found := false
	for _, sub := range []string{dir, filepath.Join(dir, "local-logs")} {
		entries, err := os.ReadDir(sub)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return 0, false
		}
		for _, e := range entries {
			if !e.Type().IsRegular() || !strings.HasPrefix(e.Name(), id+"-json.log") && !strings.HasPrefix(e.Name(), "container.log") {
				continue
			}
			if info, err := e.Info(); err == nil {
				size, found = size+info.Size(), true
			}
		}
	}
	return size, found
}
