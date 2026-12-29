package files

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"math"
	"os"
	"path"
	"slices"
	"strings"

	"golang.org/x/sys/unix"
	"oraos/internal/backupdest"
	"oraos/internal/safeopen"
	"oraos/internal/svc"
)

const diskFolder = "oraos-sync"

type syncRoot struct {
	transferKeys map[string]bool
	dir          *os.File
	host         string
	key          string
	mount        string
	missing      bool
	external     bool
	network      bool
	nested       map[string]bool
	free         int64
}
type syncRoots []*syncRoot

func (rs syncRoots) close() {
	for _, r := range rs {
		r.dir.Close()
	}
}
func (rs syncRoots) keys() []string {
	ids := make([]string, 0, len(rs))
	for _, r := range rs {
		ids = append(ids, r.key)
	}
	return ids
}

func syncDir(parent *os.File, name string, nested bool) (*os.File, error) {
	how := &unix.OpenHow{Flags: unix.O_RDONLY | unix.O_DIRECTORY | unix.O_CLOEXEC, Resolve: unix.RESOLVE_NO_SYMLINKS | unix.RESOLVE_BENEATH}
	if !nested {
		how.Resolve |= unix.RESOLVE_NO_XDEV
	}
	fd, e := safeopen.Open(int(parent.Fd()), name, how)
	if e != nil {
		return nil, e
	}
	return os.NewFile(uintptr(fd), name), nil
}

func syncDisk(sel string) (*syncRoot, error) {
	targets, err := backupdest.List()
	if err != nil {
		return nil, err
	}
	for _, t := range targets {
		if t.ID != sel || (t.Kind != "disk" && t.Kind != "nas") {
			continue
		}
		mount, err := t.OpenSyncDisk()
		if err != nil {
			return nil, err
		}
		r := &syncRoot{key: sel, mount: t.Name, host: path.Join(t.Name, diskFolder), external: true, network: t.Kind == "nas"}
		sub, err := syncDir(mount, diskFolder, false)
		if errors.Is(err, os.ErrNotExist) {
			// Preview holds only the mount. Create the directory after confirmation.
			r.dir = mount
			r.missing = true
		} else {
			mount.Close()
			if err != nil {
				return nil, svc.Conflict("sync_disk", "Der Ordner oraos-sync auf dem Ziel kann nicht sicher geöffnet werden.")
			}
			r.dir = sub
		}
		return r, nil
	}
	return nil, svc.Conflict("sync_offline", "Die gewählte Zielplatte ist nicht eingehängt. Bitte erneut verbinden und die Vorschau prüfen.")
}

func (r *syncRoot) materialize() error {
	if !r.missing {
		return nil
	}
	if err := unix.Mkdirat(int(r.dir.Fd()), diskFolder, 0700); err != nil {
		return err
	}
	d, err := syncDir(r.dir, diskFolder, false)
	if err != nil {
		return err
	}
	r.dir.Close()
	r.dir = d
	r.missing = false
	return nil
}

func (s *Service) localSyncRoot(ctx context.Context, sel string, writable, allowChildren bool) (*syncRoot, error) {
	root, d, err := s.directory(ctx, sel)
	if err != nil {
		return nil, err
	}
	ok := false
	defer func() {
		if !ok {
			d.Close()
		}
	}()
	host := realDir(d, "")
	if host == "" || strings.HasSuffix(host, " (deleted)") || strings.Contains(sel+"/", "/.zfs/") {
		return nil, offlineErr()
	}
	// Do not follow a link at the selected path across runs.
	if host != path.Join(realPath(root.host), strings.TrimPrefix(sel, root.Path)) {
		return nil, svc.Bad("sync_path", "Bitte den Ordner direkt und ohne Verknüpfungen wählen.")
	}
	if writable {
		for protected := range s.protected(ctx, root) {
			if within(host, protected) || within(protected, host) {
				return nil, svc.Bad("sync_protected", "Als Schreibziel bitte einen eigenen Ordner außerhalb geschützter App-Daten auswählen.")
			}
		}
	}
	var st unix.Stat_t
	var fs unix.Statfs_t
	if err = unix.Fstat(int(d.Fd()), &st); err != nil {
		return nil, err
	}
	if err = unix.Fstatfs(int(d.Fd()), &fs); err != nil {
		return nil, err
	}
	r := &syncRoot{dir: d, host: host, nested: map[string]bool{}}
	// Include the complete set of mounted datasets below a source. A missing
	// child dataset must never look like a batch of deleted files.
	var pins []string
	for mp, on := range root.hostMounts {
		if mp == host || !within(mp, host) {
			continue
		}
		if !on {
			return nil, offlineErr()
		}
		if !allowChildren {
			return nil, svc.Bad("sync_mount", "Der Zielordner enthält weitere Speicherbereiche. Bitte einen Unterordner wählen.")
		}
		var sub unix.Statfs_t
		if e := unix.Statfs(mp, &sub); e != nil {
			return nil, offlineErr()
		}
		r.nested[mp] = true
		pins = append(pins, fmt.Sprintf("%q:%v", mp, sub.Fsid))
	}
	slices.Sort(pins)
	r.key = fmt.Sprintf("%x", sha256.Sum256([]byte(fmt.Sprintf("%q:%v:%d:%q", host, fs.Fsid, st.Ino, pins))))
	ok = true
	return r, nil
}

func (s *Service) syncRoots(ctx context.Context, p SyncPlan) (syncRoots, error) {
	var rs syncRoots
	ok := false
	defer func() {
		if !ok {
			rs.close()
		}
	}()
	for i, sel := range append([]string{p.Source}, p.Targets...) {
		var r *syncRoot
		var err error
		if i > 0 && backupdest.External(sel) {
			r, err = syncDisk(sel)
		} else {
			r, err = s.localSyncRoot(ctx, sel, i > 0 || p.Mode == "both", i == 0 || p.Mode == "both")
		}
		if err != nil {
			return nil, err
		}
		rs = append(rs, r)
		if i > 0 && p.RequireEncrypted && (!r.external || r.network || !backupdest.Encrypted(r.dir)) {
			return nil, svc.Bad("encrypted_target", "Für diesen Plan muss jede Zielplatte mit LUKS2 verschlüsselt und entsperrt sein.")
		}
		if r.network && (p.Mode != "copy" || p.Spread || p.OnConnect || p.Eject || p.Rotate || p.Portable || p.Remind) {
			return nil, svc.Bad("sync_nas", "Für ein NAS bitte Kopieren ohne Verteilung oder Anschlussautomatik wählen.")
		}
		var fs unix.Statfs_t
		if err = unix.Fstatfs(int(r.dir.Fd()), &fs); err != nil {
			return nil, err
		}
		if fs.Bsize <= 0 || fs.Bavail > math.MaxInt64/uint64(fs.Bsize) {
			return nil, offlineErr()
		}
		r.free = int64(fs.Bavail) * int64(fs.Bsize)
		for j, other := range rs[:i] {
			if within(r.host, other.host) || within(other.host, r.host) || sameDirectory(r.dir, other.dir) {
				return nil, svc.Bad("overlap", "Quelle und Ziele müssen getrennte Ordner sein.")
			}
			if j > 0 && p.Spread && devOf(r.dir) == devOf(other.dir) {
				return nil, svc.Bad("sync_disk", "Für die Verteilung unterschiedliche Dateisysteme wählen.")
			}
		}
	}
	ok = true
	return rs, nil
}

func sameDirectory(a, b *os.File) bool {
	x, e := a.Stat()
	y, f := b.Stat()
	return e == nil && f == nil && os.SameFile(x, y)
}

func (rs syncRoots) unchanged(other syncRoots) bool {
	if !slices.Equal(rs.keys(), other.keys()) {
		return false
	}
	for i, r := range rs {
		if r.missing != other[i].missing || !sameDirectory(r.dir, other[i].dir) {
			return false
		}
	}
	return true
}
