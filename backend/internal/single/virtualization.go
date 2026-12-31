package single

import (
	"os"
	"path/filepath"
	"strings"

	"golang.org/x/sys/unix"
	"oraos/internal/sysexec"
)

// VirtualDisk uses the filesystem identity, never a display name or a client path.
type VirtualDisk struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Free uint64 `json:"freeBytes"`
	Root string `json:"-"`
}

type VirtualStorage func() *VirtualDisk

func (f VirtualStorage) Current() *VirtualDisk {
	if f == nil {
		return nil
	}
	return f()
}

func VirtualUUID(id string) string {
	uuid, ok := strings.CutPrefix(id, "single:")
	if !ok || !sysexec.ValidUUID(uuid) {
		return ""
	}
	return uuid
}

// VirtualDisk never creates a missing mount point on the system disk.
func (m *Manager) VirtualDisk() *VirtualDisk {
	if m == nil {
		return nil
	}
	c, err := m.read()
	if err != nil || !c.online() {
		return nil
	}
	dev, ok := c.device()
	var st unix.Stat_t
	var fs unix.Statfs_t
	if !ok || unix.Lstat(private, &st) != nil || st.Dev != dev || st.Uid != 0 || st.Mode&unix.S_IFMT != unix.S_IFDIR || st.Mode&0077 != 0 ||
		unix.Statfs(private, &fs) != nil || fs.Flags&unix.ST_RDONLY != 0 {
		return nil
	}
	return &VirtualDisk{ID: "single:" + c.UUID, Name: c.Name, Free: fs.Bavail * uint64(fs.Bsize), Root: private}
}

// GuestDir checks each immediate child before use. Incus can set search
// permissions on its pool, but the parent remains private to root.
func GuestDir(parent, name string, create bool) (string, error) {
	if !filepath.IsAbs(parent) || !filepath.IsLocal(name) || name == "." || name != filepath.Base(name) {
		return "", os.ErrInvalid
	}
	var base, st unix.Stat_t
	if err := unix.Lstat(parent, &base); err != nil {
		return "", err
	}
	if base.Mode&unix.S_IFMT != unix.S_IFDIR {
		return "", os.ErrPermission
	}
	p := filepath.Join(parent, name)
	if create {
		if err := os.Mkdir(p, 0700); err != nil && !os.IsExist(err) {
			return "", err
		}
	}
	if err := unix.Lstat(p, &st); err != nil {
		return "", err
	}
	if st.Dev != base.Dev || st.Mode&unix.S_IFMT != unix.S_IFDIR || st.Uid != uint32(os.Geteuid()) || st.Mode&0022 != 0 {
		return "", os.ErrPermission
	}
	return p, nil
}
