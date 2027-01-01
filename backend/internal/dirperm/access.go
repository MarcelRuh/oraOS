package dirperm

import (
	"encoding/binary"
	"errors"
	"os"
	"slices"

	"golang.org/x/sys/unix"
)

// Linux UAPI, linux/posix_acl{,_xattr}.h. Nur die Zugriffs-ACL des
// geöffneten Ordners, nie die vererbbare Standard-ACL, bearbeiten.
const (
	accessAttr = "system.posix_acl_access"
	version    = 2
	owner      = 1
	namedUser  = 2
	group      = 4
	namedGroup = 8
	mask       = 16
	other      = 32
	noID       = ^uint32(0)
)

type entry struct {
	Tag, Bits uint16
	ID        uint32
}

func readAccess(fd int, st *unix.Stat_t) ([]entry, error) {
	if err := unix.Fstat(fd, st); err != nil {
		return nil, err
	}
	if st.Mode&unix.S_IFMT != unix.S_IFDIR {
		return nil, unix.ENOTDIR
	}
	n, err := unix.Fgetxattr(fd, accessAttr, nil)
	if errors.Is(err, unix.ENODATA) {
		// Auch beim Zurücksetzen als minimale ACL schreiben. Entfernen des
		// Attributs allein ließe die neue Maske als Gruppenmodus stehen.
		b := uint16(st.Mode)
		return []entry{{owner, b >> 6 & 7, noID}, {group, b >> 3 & 7, noID}, {other, b & 7, noID}}, nil
	}
	if err != nil {
		return nil, err
	}
	if n < 28 || n > 65536 || (n-4)%8 != 0 {
		return nil, unix.EINVAL
	}
	buf := make([]byte, n)
	size, err := unix.Fgetxattr(fd, accessAttr, buf)
	if err != nil {
		return nil, err
	}
	if size != n || binary.LittleEndian.Uint32(buf) != version {
		return nil, unix.EINVAL
	}
	acl := make([]entry, (n-4)/8)
	if _, err := binary.Decode(buf[4:], binary.LittleEndian, acl); err != nil {
		return nil, err
	}
	return acl, nil
}

func writeAccess(fd int, acl []entry) error {
	buf := make([]byte, 4+8*len(acl))
	binary.LittleEndian.PutUint32(buf, version)
	if _, err := binary.Encode(buf[4:], binary.LittleEndian, acl); err != nil {
		return err
	}
	return unix.Fsetxattr(fd, accessAttr, buf, 0)
}

var ErrMasked = errors.New("ACL-Maske beschränkt weitere Benutzer oder Gruppen")

func grantUser(acl []entry, uid, ownerID uint32) ([]entry, error) {
	if uid == 0 || uid == noID {
		return nil, unix.EINVAL
	}
	out := slices.Clone(acl)
	if uid == ownerID {
		out[0].Bits = 7
		return out, nil
	}
	// Eine erweiterte ACL begrenzt fremde Benutzer und Gruppen über
	// dieselbe Maske. Keine verdeckten Rechte anderer Konten freischalten.
	i := len(out) - 2
	if out[i].Tag == mask {
		for _, e := range out[1:i] {
			if e.Tag == namedUser && e.ID == uid {
				continue
			}
			if e.Bits&^out[i].Bits != 0 {
				return nil, ErrMasked
			}
		}
		out[i].Bits = 7
	} else {
		out = slices.Insert(out, len(out)-1, entry{mask, 7, noID})
	}
	i = 1
	for out[i].Tag == namedUser && out[i].ID < uid {
		i++
	}
	if out[i].Tag == namedUser && out[i].ID == uid {
		out[i].Bits = 7
	} else {
		out = slices.Insert(out, i, entry{namedUser, 7, uid})
	}
	return out, nil
}

// GrantAccess gibt genau einer UID rwx. Zum Rückgängigmachen muss der
// Aufrufer den Deskriptor offen halten. Spätere Änderungen Dritter bleiben stehen.
func GrantAccess(f *os.File, uid uint32) (undo func() error, err error) {
	var st unix.Stat_t
	old, err := readAccess(int(f.Fd()), &st)
	if err != nil {
		return nil, err
	}
	want, err := grantUser(old, uid, st.Uid)
	if err != nil {
		return nil, err
	}
	if slices.Equal(old, want) {
		return func() error { return nil }, nil
	}
	if err = writeAccess(int(f.Fd()), want); err != nil {
		return nil, err
	}
	return func() error {
		var now unix.Stat_t
		got, err := readAccess(int(f.Fd()), &now)
		if err != nil {
			return err
		}
		if now.Uid != st.Uid || now.Gid != st.Gid || !slices.Equal(got, want) {
			return unix.ESTALE
		}
		return writeAccess(int(f.Fd()), old)
	}, nil
}

// AccessBits berücksichtigt die ACL-Maske. Bei einer erweiterten ACL
// zeigen die Gruppenbits von stat nur die Maske an. Zusätzliche Gruppen
// des Containers sind dem Host nicht bekannt.
func AccessBits(path string, uid, gid uint32) (os.FileMode, error) {
	fd, err := unix.Open(path, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil {
		return 0, err
	}
	defer unix.Close(fd)
	var st unix.Stat_t
	acl, err := readAccess(fd, &st)
	if err != nil {
		return 0, err
	}
	limit := os.FileMode(st.Mode >> 3 & 7)
	var groups os.FileMode
	var matched bool
	for _, e := range acl {
		switch {
		case e.Tag == owner && uid == st.Uid:
			return os.FileMode(e.Bits), nil
		case e.Tag == namedUser && uid == e.ID:
			return os.FileMode(e.Bits) & limit, nil
		case e.Tag == group && gid == st.Gid, e.Tag == namedGroup && gid == e.ID:
			matched = true
			groups |= os.FileMode(e.Bits)
		}
	}
	if matched {
		return groups & limit, nil
	}
	return os.FileMode(st.Mode & 7), nil
}
