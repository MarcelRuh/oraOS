package files

import (
	"bytes"
	"crypto/hmac"
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"path"

	"golang.org/x/sys/unix"
)

// A private mode alone does not establish that we created a directory.
// Authenticate the path, inode and initial rights with a session-local key.
// Timestamps change as children are added. Device numbers can change on reboot.
const dirMarker = "user.oraos.rescue-directory"

func (c *rescueCheckpoint) dirTag(fd int, name string) []byte {
	var st unix.Stat_t
	if c.DirectoryKey == "" || unix.Fstat(fd, &st) != nil || st.Mode&unix.S_IFMT != unix.S_IFDIR || st.Uid != uint32(os.Geteuid()) || st.Mode&0077 != 0 {
		return nil
	}
	a, err := readACL(fd, accessACL)
	if err != nil {
		return nil
	}
	d, err := readACL(fd, defaultACL)
	if err != nil {
		return nil
	}
	h := hmac.New(sha256.New, []byte(c.DirectoryKey))
	fmt.Fprintf(h, "%q %d %d %d %d %x %x", name, st.Ino, st.Gid, st.Uid, st.Mode, a, d)
	return h.Sum(nil)
}

func (c *rescueCheckpoint) track(name string) {
	if c.pending == nil {
		c.pending = map[string]bool{}
	}
	c.pending[name] = true
}

func (c *rescueCheckpoint) markDirectory(parent *os.File, name string, st unix.Stat_t) error {
	d, err := syncDir(parent, path.Base(name), false)
	if err != nil {
		return err
	}
	defer d.Close()
	fd := int(d.Fd())
	var got unix.Stat_t
	tag := c.dirTag(fd, name)
	if len(tag) == 0 || unix.Fstat(fd, &got) != nil || got.Dev != st.Dev || got.Ino != st.Ino {
		return syncChanged()
	}
	if err = unix.Fsetxattr(fd, dirMarker, tag, unix.XATTR_CREATE); err != nil {
		// No reliable marker on this filesystem. Finalize only in this run.
		if errors.Is(err, unix.EOPNOTSUPP) {
			return nil
		}
		return err
	}
	c.track(name)
	return d.Sync()
}

func (c *rescueCheckpoint) marked(d *os.File, name string) bool {
	var tag [sha256.Size]byte
	fd := int(d.Fd())
	n, err := unix.Fgetxattr(fd, dirMarker, tag[:])
	return err == nil && n == len(tag) && hmac.Equal(tag[:], c.dirTag(fd, name))
}

func (s *selection) permissionDifference(name string) {
	s.PermissionDifferences++
	s.rows = append(s.rows, RescueRow{Path: name, Kind: "permissions"})
	fmt.Fprintf(s.sum, "permissions %q\n", name)
}

func (p filePermissions) equal(q *filePermissions) bool {
	return q != nil && p.Directory == q.Directory && p.UID == q.UID && p.GID == q.GID && p.Mode == q.Mode && bytes.Equal(p.ACL, q.ACL) && bytes.Equal(p.DefaultACL, q.DefaultACL)
}

func (p filePermissions) matchesFD(fd int) bool {
	var st unix.Stat_t
	if unix.Fstat(fd, &st) != nil || st.Uid != p.UID || st.Gid != p.GID || st.Mode&07777 != p.Mode {
		return false
	}
	a, err := readACL(fd, accessACL)
	if err != nil || !bytes.Equal(p.ACL, a) {
		return false
	}
	if !p.Directory {
		return true
	}
	d, err := readACL(fd, defaultACL)
	return err == nil && bytes.Equal(p.DefaultACL, d)
}
