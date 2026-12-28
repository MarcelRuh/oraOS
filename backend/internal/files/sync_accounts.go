package files

import (
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"fmt"
	"os/user"
	"strconv"
)

type accountID struct {
	group bool
	id    uint32
}

// Cache per scan, never across preview and execution. A catalog stores a
// fingerprint of the mappings, not account names or the host's account list.
type accountCache map[accountID]string

func (a accountCache) resolve(k accountID) (string, error) {
	if name, ok := a[k]; ok {
		return name, nil
	}
	if len(a) >= 65536 {
		return "", syncStale()
	}
	id := strconv.FormatUint(uint64(k.id), 10)
	var name string
	if k.group {
		g, err := user.LookupGroupId(id)
		var unknown user.UnknownGroupIdError
		if err == nil {
			name = g.Name
		} else if !errors.As(err, &unknown) {
			return "", err
		}
	} else {
		u, err := user.LookupId(id)
		var unknown user.UnknownUserIdError
		if err == nil {
			name = u.Username
		} else if !errors.As(err, &unknown) {
			return "", err
		}
	}
	a[k] = name
	return name, nil
}

func (a accountCache) fingerprint(p *filePermissions) (string, bool, error) {
	h := sha256.New()
	known := true
	add := func(group bool, id uint32) error {
		name, err := a.resolve(accountID{group, id})
		if err != nil {
			return err
		}
		if name == "" {
			known = false
		}
		fmt.Fprintf(h, "%t:%d:%q\n", group, id, name)
		return nil
	}
	if err := add(false, p.UID); err != nil {
		return "", false, err
	}
	if err := add(true, p.GID); err != nil {
		return "", false, err
	}
	for _, acl := range [][]byte{p.ACL, p.DefaultACL} {
		if len(acl) == 0 {
			continue
		}
		// Linux POSIX ACL xattr v2, little-endian tag, permissions and ID.
		if len(acl) < 4 || (len(acl)-4)%8 != 0 || binary.LittleEndian.Uint32(acl) != 2 {
			return "", false, syncStale()
		}
		for b := acl[4:]; len(b) > 0; b = b[8:] {
			tag := binary.LittleEndian.Uint16(b)
			id := binary.LittleEndian.Uint32(b[4:])
			if binary.LittleEndian.Uint16(b[2:]) > 7 {
				return "", false, syncStale()
			}
			switch tag {
			case 2, 8:
				if id == ^uint32(0) {
					return "", false, syncStale()
				}
				if err := add(tag == 8, id); err != nil {
					return "", false, err
				}
			case 1, 4, 16, 32:
				if id != ^uint32(0) {
					return "", false, syncStale()
				}
			default:
				return "", false, syncStale()
			}
		}
	}
	return fmt.Sprintf("%x", h.Sum(nil)), known, nil
}

func (a accountCache) check(p *filePermissions, portable bool) string {
	if p.AccountHash == "" {
		return "legacy"
	}
	actual, known, err := a.fingerprint(p)
	if err != nil {
		return "unknown"
	}
	if actual != p.AccountHash {
		return "changed"
	}
	// Local application/container IDs can intentionally lack an NSS entry.
	// On a replacement system an unknown principal cannot be verified.
	if portable && !known {
		return "unknown"
	}
	return ""
}
