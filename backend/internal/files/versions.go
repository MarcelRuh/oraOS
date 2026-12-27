package files

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"

	"golang.org/x/sys/unix"

	"oraos/internal/plans"
	"oraos/internal/safeopen"
	"oraos/internal/storage"
	"oraos/internal/svc"
)

// maxVersionScan: so viele Snapshots werden je Datei höchstens angesehen.
const maxVersionScan = 200

// Version ist ein früherer Stand einer Datei aus einem ZFS-Snapshot.
type Version struct {
	Snapshot   string `json:"snapshot"`
	SnapshotAt string `json:"snapshotAt"`
	ModifiedAt string `json:"modifiedAt"`
	Size       int64  `json:"size"`
}

// VersionList sind die früheren Stände einer Datei, der neueste zuerst.
type VersionList struct {
	Items []Version `json:"items"`
	// Reason sagt, warum es hier keinen Verlauf geben kann.
	Reason string `json:"reason,omitempty"`
	// Skipped: Snapshots, die nicht lesbar waren.
	Skipped int `json:"skipped"`
	// Truncated: Es gibt noch ältere Snapshots, die nicht angesehen wurden.
	Truncated bool `json:"truncated"`
}

// origin sagt, wo eine Datei in den Snapshots ihres Datasets liegt.
type origin struct {
	mount, rel string
	current    unix.Stat_t
	snapshots  []storage.Snapshot // neueste zuerst
	reason     string
}

func (s *Service) origin(ctx context.Context, p string) (origin, error) {
	f, _, err := s.Open(ctx, p)
	if err != nil {
		return origin{}, err
	}
	defer f.Close()
	var o origin
	if err := unix.Fstat(int(f.Fd()), &o.current); err != nil {
		return origin{}, mapErr(err)
	}
	none := origin{reason: "Dieser Ordner liegt nicht auf ZFS. Frühere Versionen gibt es nur für Dateien in einem ZFS-Speicher."}
	real := realDir(f, "")
	if real == "" || s.Datasets == nil || s.Snapshots == nil {
		return none, nil
	}
	sets, err := s.Datasets(ctx)
	if err != nil {
		return origin{}, err
	}
	name := ""
	for _, d := range sets {
		if d.Offline != "" || !strings.HasPrefix(d.Mountpoint, "/") {
			continue
		}
		mount := realPath(s.host(d.Mountpoint))
		if within(real, mount) && len(mount) > len(o.mount) {
			o.mount, name = mount, d.Name
		}
	}
	// Liegt dazwischen ein anderes Dateisystem, passt der Snapshot nicht.
	var st unix.Stat_t
	if name == "" || unix.Stat(o.mount, &st) != nil || st.Dev != o.current.Dev {
		return none, nil
	}
	if o.rel, err = filepath.Rel(o.mount, real); err != nil {
		return none, nil
	}
	if o.snapshots, err = s.Snapshots(ctx, name); err != nil {
		return origin{}, err
	}
	o.snapshots = slices.DeleteFunc(slices.Clone(o.snapshots), func(sn storage.Snapshot) bool {
		return sn.Dataset != name || !ValidName(sn.Label)
	})
	slices.SortStableFunc(o.snapshots, func(a, b storage.Snapshot) int { return strings.Compare(b.CreatedAt, a.CreatedAt) })
	return o, nil
}

// open öffnet den Stand eines Snapshots nur zum Lesen. Kein Bestandteil des
// Pfads darf ein Link sein, denn dessen Ziel läge außerhalb des Snapshots.
func (o origin) open(label string) (*os.File, error) {
	d, err := unix.Open(o.mount, unix.O_PATH|unix.O_DIRECTORY|unix.O_CLOEXEC, 0)
	if err != nil {
		return nil, err
	}
	defer unix.Close(d)
	rel := path.Join(".zfs/snapshot", label, filepath.ToSlash(o.rel))
	fd, err := safeopen.Open(d, rel, &unix.OpenHow{
		Flags:   unix.O_RDONLY | unix.O_NONBLOCK | unix.O_CLOEXEC,
		Resolve: unix.RESOLVE_BENEATH | unix.RESOLVE_NO_SYMLINKS | unix.RESOLVE_NO_MAGICLINKS,
	})
	if err != nil {
		return nil, &fs.PathError{Op: "open", Path: rel, Err: err}
	}
	return os.NewFile(uintptr(fd), rel), nil
}

// Versions sucht frühere Stände einer Datei. Snapshots, in denen sie gleich
// geblieben ist, erscheinen nur einmal.
func (s *Service) Versions(ctx context.Context, p string) (VersionList, error) {
	out := VersionList{Items: []Version{}}
	o, err := s.origin(ctx, p)
	if err != nil {
		return out, err
	}
	out.Reason = o.reason
	last := o.current
	for i, sn := range o.snapshots {
		if i == maxVersionScan {
			out.Truncated = true
			break
		}
		if err := ctx.Err(); err != nil {
			return out, err
		}
		st, err := o.stat(sn.Label)
		if errors.Is(err, fs.ErrNotExist) || errors.Is(err, syscall.ENOTDIR) {
			continue
		}
		if err != nil {
			out.Skipped++
			continue
		}
		if st.Mode&unix.S_IFMT != unix.S_IFREG || st.Ino == last.Ino && st.Size == last.Size && st.Mtim == last.Mtim {
			continue
		}
		last = st
		out.Items = append(out.Items, Version{
			Snapshot: sn.Label, SnapshotAt: sn.CreatedAt, Size: st.Size,
			ModifiedAt: time.Unix(st.Mtim.Unix()).UTC().Format(time.RFC3339),
		})
	}
	return out, nil
}

func (o origin) stat(label string) (unix.Stat_t, error) {
	var st unix.Stat_t
	f, err := o.open(label)
	if err != nil {
		return st, err
	}
	defer f.Close()
	return st, unix.Fstat(int(f.Fd()), &st)
}

// OpenVersion öffnet den Stand einer Datei aus einem Snapshot.
func (s *Service) OpenVersion(ctx context.Context, p, label string) (*os.File, fs.FileInfo, error) {
	f, fi, _, err := s.version(ctx, p, label)
	return f, fi, err
}

func (s *Service) version(ctx context.Context, p, label string) (*os.File, fs.FileInfo, storage.Snapshot, error) {
	gone := svc.NotFound("version_not_found", "Diese Version gibt es nicht (mehr).")
	o, err := s.origin(ctx, p)
	if err != nil {
		return nil, nil, storage.Snapshot{}, err
	}
	i := slices.IndexFunc(o.snapshots, func(sn storage.Snapshot) bool { return sn.Label == label })
	if i < 0 {
		return nil, nil, storage.Snapshot{}, gone
	}
	f, err := o.open(label)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) || errors.Is(err, syscall.ENOTDIR) || errors.Is(err, syscall.ELOOP) {
			return nil, nil, storage.Snapshot{}, gone
		}
		return nil, nil, storage.Snapshot{}, mapErr(err)
	}
	fi, err := f.Stat()
	if err == nil && !fi.Mode().IsRegular() {
		err = gone
	}
	if err != nil {
		f.Close()
		return nil, nil, storage.Snapshot{}, mapErr(err)
	}
	return f, fi, o.snapshots[i], nil
}

// RestoreVersion legt einen früheren Stand als Kopie neben die Datei. Die
// aktuelle Datei bleibt, wie sie ist.
func (s *Service) RestoreVersion(ctx context.Context, a plans.Actor, p, label string) (string, error) {
	f, _, sn, err := s.version(ctx, p, label)
	if err != nil {
		return "", err
	}
	defer f.Close()
	p = path.Clean(p)
	ext := path.Ext(p)
	stem := strings.TrimSuffix(path.Base(p), ext)
	if stem == "" { // „.bashrc“ hat keine Endung
		stem, ext = ext, ""
	}
	when := sn.Label
	if at, err := time.Parse(time.RFC3339, sn.CreatedAt); err == nil {
		when = at.Local().Format("2006-01-02 15.04")
	}
	name := fmt.Sprintf("%s (Version %s)%s", stem, when, ext)
	saved, _, err := s.Upload(ctx, a, path.Dir(p), name, f)
	return saved, err
}
