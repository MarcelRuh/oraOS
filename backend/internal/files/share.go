package files

import (
	"context"
	"os"
	"path"
	"path/filepath"
	"strings"

	"golang.org/x/sys/unix"

	"oraos/internal/safeopen"
	"oraos/internal/storage"
	"oraos/internal/svc"
)

// ShareFolders liest die Speicherübersicht einmal pro Abgleich. Der Aufrufer
// übernimmt den offenen Ordner, damit weder Rechte noch Bind-Mount über einen
// inzwischen ausgetauschten Pfad gesetzt werden.
func (s *Service) ShareFolders(ctx context.Context) func(string) (*os.File, string, error) {
	roots, datasets, _ := s.RootInventory(ctx)
	protected := map[string]map[string]string{}
	return func(p string) (*os.File, string, error) {
		if !validPath(p) || p != path.Clean(p) {
			return nil, "", invalidShareFolder()
		}
		r, rel, err := pick(roots, p)
		if err != nil {
			return nil, "", err
		}
		if protected[r.Path] == nil {
			protected[r.Path] = s.protected(ctx, r)
		}
		return s.openShareFolder(r, rel, datasets, protected[r.Path])
	}
}

func invalidShareFolder() error {
	return svc.Bad("invalid_share_folder", "Wähle einen vorhandenen Unterordner auf einem RAID, Einzellaufwerk oder ZFS-Speicher. Geschützte Ordner und Verknüpfungen sind ausgeschlossen.")
}

func (s *Service) openShareFolder(r Root, rel string, ds []storage.Dataset, protected map[string]string) (*os.File, string, error) {
	for _, part := range strings.Split(rel, "/") {
		if !ValidName(part) || reserved(part) || part == ".zfs" || part == "lost+found" {
			return nil, "", invalidShareFolder()
		}
	}
	p := display(r, rel)
	base, source := r.host, r.Path
	switch r.Kind {
	case RootRAID:
		if r.mountID == 0 {
			return nil, "", offlineErr()
		}
	case RootSingle:
		if r.diskID == "" {
			return nil, "", offlineErr()
		}
		source = "single:" + r.diskID
	case RootPool:
		// Nur über bekannte, eingehängte Datasets wechseln. Keine überdeckten
		// Verzeichnisse unter weiteren Mounts als Teil der Freigabe zeigen.
		var anchor storage.Dataset
		for _, d := range ds {
			mp := d.Mountpoint
			if !path.IsAbs(mp) || !within(mp, r.Path) {
				continue
			}
			if mp != p && within(mp, p) {
				return nil, "", invalidShareFolder()
			}
			if within(p, mp) && len(mp) > len(anchor.Mountpoint) {
				anchor = d
			}
		}
		if anchor.Kind != "pool" && anchor.Kind != "folder" {
			return nil, "", invalidShareFolder()
		}
		source, base = anchor.Name, s.host(anchor.Mountpoint)
		rel = strings.TrimPrefix(strings.TrimPrefix(p, anchor.Mountpoint), "/")
		if rel == "" {
			rel = "."
		}
	default:
		return nil, "", invalidShareFolder()
	}
	host := filepath.Join(base, rel)
	for h := range protected {
		if within(host, h) || within(h, host) {
			return nil, "", invalidShareFolder()
		}
	}
	const flags = unix.O_DIRECTORY | unix.O_RDONLY | unix.O_CLOEXEC
	fd, err := safeopen.Open(unix.AT_FDCWD, base, &unix.OpenHow{Flags: flags, Resolve: unix.RESOLVE_NO_SYMLINKS})
	if err != nil {
		return nil, "", invalidShareFolder()
	}
	defer unix.Close(fd)
	if r.Kind != RootRAID && s.HostPath == nil {
		// Fehlt der echte Mount, darf nicht die Systemplatte einspringen.
		mount := base
		if r.Kind == RootSingle {
			mount = filepath.Dir(base)
		}
		parent, err := os.Open(filepath.Dir(mount))
		if err != nil {
			return nil, "", offlineErr()
		}
		defer parent.Close()
		a, e1 := safeopen.MountID(fd)
		b, e2 := safeopen.MountID(int(parent.Fd()))
		if e1 != nil || e2 != nil || a == b {
			return nil, "", offlineErr()
		}
	}
	child, err := safeopen.Open(fd, rel, &unix.OpenHow{Flags: flags, Resolve: unix.RESOLVE_BENEATH | unix.RESOLVE_NO_SYMLINKS | unix.RESOLVE_NO_XDEV})
	if err != nil {
		return nil, "", invalidShareFolder()
	}
	f := os.NewFile(uintptr(child), host)
	if r.Kind == RootRAID && !r.sameMount(f) {
		f.Close()
		return nil, "", offlineErr()
	}
	return f, source, nil
}
