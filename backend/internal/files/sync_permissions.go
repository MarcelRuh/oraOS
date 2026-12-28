package files

import (
	"bytes"
	"errors"

	"golang.org/x/sys/unix"
	"oraos/internal/safeopen"
	"oraos/internal/svc"
)

// Only save ownership, rwx and POSIX access/default ACLs. Never copy
// capabilities, set-ID bits or arbitrary xattrs out of a backup.
type filePermissions struct {
	AccountHash string `json:"accountHash,omitempty"`
	Directory   bool   `json:"directory,omitempty"`
	DefaultACL  []byte `json:"defaultACL,omitempty"`
	UID         uint32 `json:"uid"`
	GID         uint32 `json:"gid"`
	Mode        uint32 `json:"mode"`
	ACL         []byte `json:"acl,omitempty"`
}

const defaultACL = "system.posix_acl_default"
const accessACL = "system.posix_acl_access"
const aclLimit = 64 << 10

func (p filePermissions) valid() bool {
	return (p.AccountHash == "" || len(p.AccountHash) == 64) && p.Mode <= 0777 && p.UID != ^uint32(0) && p.GID != ^uint32(0) && len(p.ACL) <= aclLimit && len(p.DefaultACL) <= aclLimit && (p.Directory || len(p.DefaultACL) == 0)
}
func readACL(fd int, attr string) ([]byte, error) {
	n, err := unix.Fgetxattr(fd, attr, nil)
	if errors.Is(err, unix.ENODATA) || errors.Is(err, unix.EOPNOTSUPP) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if n <= 0 || n > aclLimit {
		return nil, syncChanged()
	}
	b := make([]byte, n)
	if v, err := unix.Fgetxattr(fd, attr, b); err != nil || v != n {
		return nil, syncChanged()
	}
	return b, nil
}
func (e syncEntry) capturePermissions(root *syncRoot) (*filePermissions, error) {
	resolve := uint64(unix.RESOLVE_BENEATH | unix.RESOLVE_NO_SYMLINKS)
	if !root.allowsNested(e.rel) {
		resolve |= unix.RESOLVE_NO_XDEV
	}
	fd, err := safeopen.Open(int(root.dir.Fd()), e.rel, &unix.OpenHow{Flags: unix.O_RDONLY | unix.O_NONBLOCK | unix.O_CLOEXEC, Resolve: resolve})
	if err != nil {
		return nil, err
	}
	defer unix.Close(fd)
	var st unix.Stat_t
	kind := uint32(unix.S_IFREG)
	if e.kind == "dir" {
		kind = unix.S_IFDIR
	}
	check := func() bool {
		return unix.Fstat(fd, &st) == nil && st.Mode&unix.S_IFMT == kind && e.fileRef == ref(e.rel, st) && e.ctime == st.Ctim
	}
	if !check() {
		return nil, syncChanged()
	}
	acl, err := readACL(fd, accessACL)
	if err != nil {
		return nil, err
	}
	var def []byte
	if e.kind == "dir" {
		if def, err = readACL(fd, defaultACL); err != nil {
			return nil, err
		}
	}
	if !check() {
		return nil, syncChanged()
	}
	return &filePermissions{Directory: e.kind == "dir", DefaultACL: def, UID: st.Uid, GID: st.Gid, Mode: st.Mode & 0777, ACL: acl}, nil
}

// Apply only to a verified staging file or a directory we just created. A filesystem unable
// to represent the requested ACL or ownership must not silently downgrade.
func (p filePermissions) apply(fd int) error {
	if !p.valid() {
		return syncStale()
	}
	var st unix.Stat_t
	if unix.Fstat(fd, &st) != nil {
		return syncChanged()
	}
	if p.Directory {
		if st.Mode&unix.S_IFMT != unix.S_IFDIR {
			return syncChanged()
		}
	} else if st.Mode&unix.S_IFMT != unix.S_IFREG || st.Nlink > 1 {
		return syncChanged()
	}
	if st.Uid != p.UID || st.Gid != p.GID {
		if err := unix.Fchown(fd, int(p.UID), int(p.GID)); err != nil {
			return err
		}
	}
	if err := unix.Fchmod(fd, p.Mode); err != nil {
		return err
	}
	if err := restoreACL(fd, accessACL, p.ACL); err != nil {
		return err
	}
	if p.Directory {
		if err := restoreACL(fd, defaultACL, p.DefaultACL); err != nil {
			return err
		}
	}
	if unix.Fstat(fd, &st) != nil || st.Uid != p.UID || st.Gid != p.GID || st.Mode&07777 != p.Mode {
		return syncChanged()
	}
	return nil
}
func permissionsMissing() error {
	return svc.Conflict("sync_permissions", "Für diese Dateien fehlen gesicherte Rechte. Bitte ohne Rechte wiederherstellen oder einen Katalog mit Dateirechten wählen.")
}

func restoreACL(fd int, attr string, want []byte) error {
	if len(want) == 0 {
		if err := unix.Fremovexattr(fd, attr); err != nil && !errors.Is(err, unix.ENODATA) && !errors.Is(err, unix.EOPNOTSUPP) {
			return err
		}
	} else if err := unix.Fsetxattr(fd, attr, want, 0); err != nil {
		return err
	}
	got, err := readACL(fd, attr)
	if err != nil {
		return err
	}
	if !bytes.Equal(got, want) {
		return syncChanged()
	}
	return nil
}
