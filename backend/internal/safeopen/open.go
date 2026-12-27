// Package safeopen opens existing paths for reading without following links.
package safeopen

import (
	"os"
	"path"
	"strconv"
	"strings"

	"golang.org/x/sys/unix"
)

// Open keeps the kernel's atomic lookup when available. With systemd
// RestrictSUIDSGID, openat2 can return ENOSYS even for read-only access.
// Never retry errors from permission or path resolution checks.
func Open(dir int, name string, how *unix.OpenHow) (int, error) {
	fd, err := unix.Openat2(dir, name, how)
	if err != unix.ENOSYS {
		return fd, err
	}
	return walk(dir, name, how)
}

const pin = unix.O_PATH | unix.O_DIRECTORY | unix.O_CLOEXEC | unix.O_NOFOLLOW

// Only support the read-only, no-symlink subset used by orad. Pin every
// component before descending. Never pass a slash or ".." to openat.
func walk(dir int, name string, h *unix.OpenHow) (int, error) {
	const flags = unix.O_PATH | unix.O_DIRECTORY | unix.O_NONBLOCK | unix.O_NOFOLLOW | unix.O_CLOEXEC
	const resolve = unix.RESOLVE_NO_SYMLINKS | unix.RESOLVE_NO_MAGICLINKS | unix.RESOLVE_BENEATH | unix.RESOLVE_NO_XDEV
	if h.Mode != 0 || h.Flags&^flags != 0 || h.Resolve&^resolve != 0 || h.Resolve&unix.RESOLVE_NO_SYMLINKS == 0 {
		return -1, unix.EINVAL
	}
	if name == "" {
		return -1, unix.ENOENT
	}
	if path.IsAbs(name) {
		if h.Resolve&(unix.RESOLVE_BENEATH|unix.RESOLVE_NO_XDEV) != 0 || dir != unix.AT_FDCWD {
			return -1, unix.EXDEV
		}
		root, e := unix.Open("/", pin, 0)
		if e != nil {
			return -1, e
		}
		defer unix.Close(root)
		dir = root
		name = strings.TrimPrefix(name, "/")
		if name == "" {
			name = "."
		}
	}
	if dir == unix.AT_FDCWD || path.Clean(name) != name || name == ".." || strings.HasPrefix(name, "../") || path.IsAbs(name) {
		return -1, unix.EXDEV
	}
	var mount uint64
	if h.Resolve&unix.RESOLVE_NO_XDEV != 0 {
		id, e := MountID(dir)
		if e != nil {
			return -1, e
		}
		mount = id
	}
	parent := dir
	remaining := name
	for {
		part, rest, more := strings.Cut(remaining, "/")
		mode := pin
		if !more {
			mode = int(h.Flags) | unix.O_NOFOLLOW | unix.O_CLOEXEC
		}
		fd, err := unix.Openat(parent, part, mode, 0)
		if parent != dir {
			// A parent moved during lookup must not turn into a read outside
			// the root, or an apparent ENOENT when checking a mirror deletion.
			if err == unix.ENOENT && !atPath(dir, parent, strings.TrimSuffix(name, remaining)) {
				err = unix.EXDEV
			}
			unix.Close(parent)
		}
		if err != nil {
			return -1, err
		}
		if err = check(fd, mode, mount); err != nil {
			unix.Close(fd)
			return -1, err
		}
		if !more {
			if parent != dir && !atPath(dir, fd, name) {
				unix.Close(fd)
				return -1, unix.EXDEV
			}
			return fd, nil
		}
		parent, remaining = fd, rest
	}
}

func atPath(root, fd int, name string) bool {
	link := func(n int) (string, error) { return os.Readlink("/proc/self/fd/" + strconv.Itoa(n)) }
	base, err := link(root)
	if err != nil {
		return false
	}
	current, err := link(fd)
	return err == nil && current == path.Join(base, name)
}

// MountID returns the mount of the pinned descriptor. A device number
// alone cannot distinguish bind mounts on the same filesystem.
func MountID(fd int) (uint64, error) {
	var s unix.Statx_t
	if err := unix.Statx(fd, "", unix.AT_EMPTY_PATH, unix.STATX_MNT_ID, &s); err != nil {
		return 0, err
	}
	if s.Mask&unix.STATX_MNT_ID != 0 && s.Mnt_id != 0 {
		return s.Mnt_id, nil
	}
	// Some kernels and syscall emulators omit the ID even with statx.
	// Use the same ID from procfs or refuse the lookup.
	raw, err := os.ReadFile("/proc/self/fdinfo/" + strconv.Itoa(fd))
	if err != nil {
		return 0, err
	}
	for line := range strings.SplitSeq(string(raw), "\n") {
		if v, ok := strings.CutPrefix(line, "mnt_id:"); ok {
			if id, e := strconv.ParseUint(strings.TrimSpace(v), 10, 64); e == nil && id > 0 {
				return id, nil
			}
			break
		}
	}
	return 0, unix.EOPNOTSUPP
}

func check(fd, mode int, mount uint64) error {
	// O_PATH|O_NOFOLLOW may open the link itself.
	if mode&unix.O_PATH != 0 && mode&unix.O_DIRECTORY == 0 {
		var st unix.Stat_t
		if e := unix.Fstat(fd, &st); e != nil {
			return e
		}
		if st.Mode&unix.S_IFMT == unix.S_IFLNK {
			return unix.ELOOP
		}
	}
	if mount != 0 {
		id, err := MountID(fd)
		if err != nil {
			return err
		}
		if id != mount {
			return unix.EXDEV
		}
	}
	return nil
}
