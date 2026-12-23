package backupdest

import (
	"io"
	"path/filepath"

	"golang.org/x/sys/unix"
	"oraos/internal/svc"
)

// ArchiveWriter überwacht bei den eingebundenen WebDAV-Zielen auch den
// lokalen Platz. rclone kann die gesamte Datei bis zum Schließen puffern.
func ArchiveWriter(sel string, dst io.Writer) (io.Writer, error) {
	if !External(sel) {
		return dst, nil
	}
	targets, err := List()
	if err != nil {
		return nil, err
	}
	for _, t := range targets {
		if t.ID != sel {
			continue
		}
		if t.Kind != "cloud" || filepath.Dir(t.Name) != "/mnt/oraos" {
			return dst, nil
		}
		w := &cacheWriter{dst: dst, path: "/var/cache/oraos-cloud-" + filepath.Base(t.Name), stat: unix.Statfs}
		if err := w.check(0); err != nil {
			return nil, err
		}
		return w, nil
	}
	return nil, unavailable()
}

const cacheStep = 4 << 20

type cacheWriter struct {
	dst  io.Writer
	path string
	stat func(string, *unix.Statfs_t) error
	left int
}

func (w *cacheWriter) check(size int) error {
	var fs unix.Statfs_t
	if w.stat(w.path, &fs) != nil || fs.Type == unix.TMPFS_MAGIC || fs.Bsize <= 0 {
		return svc.Conflict("webdav_cache", "Für WebDAV fehlt ein lokaler Zwischenspeicher auf der Festplatte.")
	}
	if fs.Bavail*uint64(fs.Bsize) < 1<<30+uint64(max(size, cacheStep)) {
		return svc.Conflict("webdav_cache_space", "Für WebDAV muss neben der gepufferten Sicherung mindestens 1 GiB auf der lokalen Platte frei bleiben.")
	}
	w.left = cacheStep
	return nil
}

func (w *cacheWriter) Write(p []byte) (int, error) {
	if len(p) > w.left {
		if err := w.check(len(p)); err != nil {
			return 0, err
		}
	}
	w.left -= len(p)
	return w.dst.Write(p)
}
