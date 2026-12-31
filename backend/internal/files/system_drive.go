package files

import (
	"errors"
	"os"
	"path/filepath"

	"golang.org/x/sys/unix"
	"oraos/internal/safeopen"
)

// Wenn /DATA auf der Einzelplatte liegt, ist die frühere Kopie darunter
// absichtlich verdeckt. Für eigene Dateien auf der Systemplatte gibt es
// ab diesem Umzug einen getrennten, dauerhaften Bereich neben /DATA.
const systemFilesPath = "/srv/oraos-system/Files"

// prepareSystemFiles läuft nur beim Start, auch wenn die Standardfavoriten
// bereits angelegt sind. Nach einer Rückkehr bleibt der Bereich zugänglich.
func (s *Service) prepareSystemFiles() error {
	s.systemFiles = nil
	if s.SystemRoot != filepath.Join(s.host("/"), "DATA") {
		return nil
	}
	create := false
	if s.Single != nil {
		view, err := s.Single.Status()
		if err != nil {
			return err
		}
		create = len(view.Disks) > 0 && view.Disks[0].State == "active"
	}
	info, err := s.systemFilesInfo(create)
	if !create && errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	s.systemFiles = info
	return nil
}

// Keine Symlinks, fremden Mounts oder vorhandenen fremden Verzeichnisse
// übernehmen. Das Kennzeichen liegt außerhalb des sichtbaren Bereichs.
func (s *Service) systemFilesInfo(create bool) (os.FileInfo, error) {
	base, err := os.Open(s.host("/"))
	if err != nil {
		return nil, err
	}
	defer base.Close()
	fd := int(base.Fd())
	for _, name := range []string{"srv", "oraos-system", "Files"} {
		made := false
		if create {
			mode := uint32(0700)
			if name == "srv" {
				mode = 0755
			}
			err := unix.Mkdirat(fd, name, mode)
			if err != nil && !errors.Is(err, unix.EEXIST) {
				return nil, err
			}
			made = err == nil
		}
		child, err := safeopen.Open(fd, name, &unix.OpenHow{
			Flags:   unix.O_DIRECTORY | unix.O_CLOEXEC,
			Resolve: unix.RESOLVE_NO_SYMLINKS | unix.RESOLVE_NO_XDEV | unix.RESOLVE_BENEATH,
		})
		if err != nil {
			return nil, err
		}
		dir := os.NewFile(uintptr(child), name)
		defer dir.Close()
		fd = child
		var st unix.Stat_t
		if err := unix.Fstat(fd, &st); err != nil {
			return nil, err
		}
		if st.Uid != uint32(os.Geteuid()) || st.Mode&0022 != 0 {
			return nil, unix.EPERM
		}
		if name == "oraos-system" {
			const marker = ".oraos-files"
			if made {
				if err := unix.Mkdirat(fd, marker, 0700); err != nil {
					return nil, err
				}
			}
			if err := unix.Fstatat(fd, marker, &st, unix.AT_SYMLINK_NOFOLLOW); err != nil {
				return nil, err
			}
			if st.Mode&unix.S_IFMT != unix.S_IFDIR || st.Uid != uint32(os.Geteuid()) {
				return nil, unix.EPERM
			}
		}
		if name == "Files" {
			return dir.Stat()
		}
	}
	return nil, unix.ENOENT
}
