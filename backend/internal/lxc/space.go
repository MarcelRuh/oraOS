package lxc

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"

	"golang.org/x/sys/unix"
	"oraos/internal/svc"
	"oraos/internal/sysexec"
	"oraos/internal/zfs"
)

// Ein halbes GiB frei lassen. Der Export entsteht zunächst bei Incus,
// danach liegt zusätzlich die Kopie in unserem Sicherungsverzeichnis.
func spaceAt(dir string) (int64, error) {
	var st unix.Statfs_t
	if err := unix.Statfs(dir, &st); err != nil {
		return 0, err
	}
	return max(0, int64(st.Bavail)*st.Bsize-(512<<20)), nil
}

func noSpace() error {
	return svc.Conflict("lxc_space", "Zu wenig Platz für Export und Sicherung auf der Systemplatte.")
}

func (s *Service) preflight(ctx context.Context, x instance) error {
	free, err := spaceAt(s.dir)
	if err != nil {
		return err
	}
	stage, err := spaceAt("/var/lib/incus/backups")
	if errors.Is(err, os.ErrNotExist) {
		stage, err = spaceAt("/var/lib/incus")
	}
	if err != nil {
		return err
	}
	// Zwei unkomprimierte Kopien samt Zuschlag für Dateiköpfe und
	// Änderungen im laufenden Gast. Vor dem Kopieren erneut prüfen.
	budget := uint64(min(free, stage) / 2)
	budget -= budget / 10
	if budget < 1<<20 {
		return noSpace()
	}
	pool := x.Devices["root"]["pool"]
	var r resource
	if err := s.get(ctx, "/storage-pools/"+pool, &r); err != nil {
		return err
	}
	if !x.owned() || r.Description != owner {
		return absent()
	}
	name := project + "_" + x.Name
	if id := singleID(pool); id != "" {
		dir, err := s.singleSource(id, false)
		if err != nil {
			return err
		}
		if r.Driver != "dir" || r.Config["source"] != dir {
			return absent()
		}
		return fitsDirectory(ctx, filepath.Join(dir, "containers", name, "rootfs"), budget)
	}
	if pool == "oraos-local" && r.Driver == "dir" {
		return fitsDirectory(ctx, filepath.Join("/var/lib/incus/storage-pools", pool, "containers", name, "rootfs"), budget)
	}
	// Bei Klonen zählt auch der geteilte Inhalt. "used" zählt nur den
	// eigenen Zuwachs, "referenced" kann durch Kompression kleiner sein.
	if r.Driver == "zfs" && validSource(pool, r.Config["source"]) {
		res, err := s.run.Run(ctx, sysexec.ZfsListAll())
		if err != nil {
			return err
		}
		all, err := zfs.ParseDatasets(res.Stdout)
		if err != nil {
			return err
		}
		for _, d := range all {
			if d.Name == r.Config["source"]+"/containers/"+name && d.LogicalRefBytes > 0 {
				if d.LogicalRefBytes > budget {
					return noSpace()
				}
				return nil
			}
		}
	}
	return errors.New("Größe des Container-Dateisystems nicht ermittelbar")
}

// Links im Gast niemals verfolgen. Wenn sich eine Datei während der
// Messung ändert, zählt die neue Größe oder sie ist bereits entfernt.
func fitsDirectory(ctx context.Context, dir string, budget uint64) error {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return err
	}
	defer root.Close()
	return fs.WalkDir(root.FS(), ".", func(path string, d fs.DirEntry, err error) error {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if err == nil {
			var fi fs.FileInfo
			fi, err = d.Info()
			if err == nil {
				n := uint64(1024)
				if fi.Mode().IsRegular() {
					n += uint64(fi.Size())
				}
				if n > budget {
					return noSpace()
				}
				budget -= n
			}
		}
		if path != "." && errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return err
	})
}
