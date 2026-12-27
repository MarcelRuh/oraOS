// Package dirperm setzt Ordnerrechte für den gehärteten oraOS-Dienst.
package dirperm

import (
	"errors"
	"io/fs"
	"os"

	"golang.org/x/sys/unix"
)

// Set setzt Eigentümer und Modus am selben Ordner. -1 lässt die jeweilige ID unverändert.
func Set(path string, uid, gid int, mode fs.FileMode) error {
	return SetAt(unix.AT_FDCWD, path, uid, gid, mode)
}

// SetAt arbeitet relativ zum geöffneten Elternordner und folgt am Ziel keinem Link.
func SetAt(parent int, name string, uid, gid int, mode fs.FileMode) error {
	fd, err := unix.Openat(parent, name, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil {
		return &os.PathError{Op: "open", Path: name, Err: err}
	}
	f := os.NewFile(uintptr(fd), name)
	defer f.Close()
	if uid != -1 || gid != -1 {
		if err := f.Chown(uid, gid); err != nil {
			return err
		}
	}
	// Bereits passende Gruppenvererbung erhalten, auch wenn ein erneutes
	// Setzen unter RestrictSUIDSGID scheitern würde.
	if mode&fs.ModeSetgid != 0 {
		fi, err := f.Stat()
		if err != nil {
			return err
		}
		if fi.Mode() == mode|fs.ModeDir {
			return nil
		}
	}
	return setMode(mode, f.Chmod)
}

func setMode(mode fs.FileMode, chmod func(fs.FileMode) error) error {
	err := chmod(mode)
	// orad.service sperrt SGID auch für Ordner. Nur die Gruppenvererbung
	// ist optional, die eigentlichen Zugriffsrechte bleiben Pflicht.
	if mode&fs.ModeSetgid != 0 && errors.Is(err, unix.EPERM) {
		return chmod(mode &^ fs.ModeSetgid)
	}
	return err
}
