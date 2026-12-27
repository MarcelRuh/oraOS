package apps

import (
	"context"
	"io"
	"os"
	"slices"
	"sync"
	"time"

	"golang.org/x/sys/unix"
	"oraos/internal/safeopen"
)

type Metrics struct {
	Disk *int64   `json:"diskBytes,omitempty"`
	Rx   *float64 `json:"rxBps,omitempty"`
	Tx   *float64 `json:"txBps,omitempty"`
}

func (s *Service) Metrics(ctx context.Context, id string) (Metrics, error) {
	if err := s.ready(); err != nil {
		return Metrics{}, err
	}
	app, err := s.appByID(ctx, id)
	if err != nil {
		return Metrics{}, err
	}
	snap, err := s.usage.get(ctx, s.now, s.measure)
	if err != nil {
		return Metrics{}, err
	}
	m := snap[id]
	out := Metrics{Rx: m.rxRate, Tx: m.txRate}
	// Eine unlesbare oder zu große Datenablage kostet nur diesen Messwert.
	if !s.disk.mu.TryLock() {
		return out, nil
	}
	defer s.disk.mu.Unlock()
	now := s.now()
	if hit, ok := s.disk.items[id]; ok && hit.created == app.CreatedAt && now.Before(hit.until) {
		out.Disk = hit.size
		return out, nil
	}
	if s.disk.items == nil {
		s.disk.items = map[string]diskSample{}
	}
	for key, hit := range s.disk.items {
		if !now.Before(hit.until) {
			delete(s.disk.items, key)
		}
	}
	scan, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	if dir, exists, err := s.existingDataDir(scan, app); err == nil && exists {
		if size, e := allocatedBytes(scan, dir); e == nil {
			out.Disk = &size
		}
	}
	if ctx.Err() == nil {
		s.disk.items[id] = diskSample{app.CreatedAt, now.Add(5 * time.Minute), out.Disk}
	}
	return out, nil
}

type diskSample struct {
	created int64
	until   time.Time
	size    *int64
}
type diskCache struct {
	mu    sync.Mutex
	items map[string]diskSample
}

// Docker-Zähler sind gerundet. Nur zwei zeitnahe Messungen derselben
// laufenden Container vergleichen. Ein Zählerrückgang ist kein Durchsatz.
func (next usageSnapshot) rates(prev usageSnapshot, dt time.Duration) {
	if dt < time.Second || dt > 2*time.Minute {
		return
	}
	rate := func(a, b *int64) *float64 {
		if a == nil || b == nil || *b < *a {
			return nil
		}
		v := float64(*b-*a) / dt.Seconds()
		return &v
	}
	for id, m := range next {
		p, ok := prev[id]
		if !ok || !slices.Equal(p.runningIDs, m.runningIDs) {
			continue
		}
		m.rxRate, m.txRate = rate(p.rx, m.rx), rate(p.tx, m.tx)
		next[id] = m
	}
}

// st_blocks zählt die tatsächlich belegten 512-Byte-Blöcke, auch für
// sparse Dateien. Verzeichnisdeskriptoren statt zusammengesetzter Pfade.
// Keine Links verfolgen, keine weiteren Mounts, keine Dateiinhalte lesen.
func allocatedBytes(ctx context.Context, dir string) (int64, error) {
	seen := map[uint64]bool{}
	remaining := 200000
	var size int64
	var walk func(int, string, int) error
	walk = func(parent int, name string, depth int) error {
		if depth > 64 {
			return unix.ELOOP
		}
		how := unix.OpenHow{Flags: unix.O_RDONLY | unix.O_DIRECTORY | unix.O_CLOEXEC | unix.O_NOFOLLOW, Resolve: unix.RESOLVE_NO_SYMLINKS}
		if depth > 0 {
			how.Resolve |= unix.RESOLVE_NO_XDEV | unix.RESOLVE_BENEATH
		}
		fd, err := safeopen.Open(parent, name, &how)
		if err == unix.EXDEV && depth > 0 {
			return nil
		}
		if err != nil {
			return err
		}
		f := os.NewFile(uintptr(fd), name)
		defer f.Close()
		var st unix.Stat_t
		if err = unix.Fstat(fd, &st); err != nil {
			return err
		}
		size += st.Blocks * 512
		for {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			names, err := f.Readdirnames(128)
			if err == io.EOF {
				return nil
			}
			if err != nil {
				return err
			}
			remaining -= len(names)
			if remaining < 0 {
				return unix.EFBIG
			}
			for _, entry := range names {
				var info unix.Stat_t
				if err = unix.Fstatat(fd, entry, &info, unix.AT_SYMLINK_NOFOLLOW|unix.AT_NO_AUTOMOUNT); err != nil {
					return err
				}
				if info.Dev != st.Dev {
					continue
				}
				switch info.Mode & unix.S_IFMT {
				case unix.S_IFDIR:
					if err = walk(fd, entry, depth+1); err != nil {
						return err
					}
				case unix.S_IFREG:
					if info.Nlink > 1 {
						if seen[info.Ino] {
							continue
						}
						seen[info.Ino] = true
					}
					size += info.Blocks * 512
				}
			}
		}
	}
	if err := walk(unix.AT_FDCWD, dir, 0); err != nil {
		return 0, err
	}
	return size, nil
}
