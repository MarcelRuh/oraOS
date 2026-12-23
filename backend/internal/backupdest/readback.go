package backupdest

import (
	"os"
	"path/filepath"

	"golang.org/x/sys/unix"
)

// Readback schließt die Ausgabe auf FUSE vor der Prüfung. WebDAV liefert
// den hochgeladenen Inhalt erst über einen neuen Lesezugriff zurück.
// Auf lokalen Dateisystemen bleibt die Datei durchgehend offen.
func Readback(root *os.Root, name string, f *os.File) (*os.File, error) {
	var st unix.Statfs_t
	if err := unix.Fstatfs(int(f.Fd()), &st); err != nil {
		return f, err
	}
	if st.Type != unix.FUSE_SUPER_MAGIC {
		return f, nil
	}
	return reopen(root, name, f)
}

func reopen(root *os.Root, name string, f *os.File) (*os.File, error) {
	if err := f.Close(); err != nil {
		return nil, err
	}
	// os.Root kann Links innerhalb des Wurzelverzeichnisses auflösen.
	// Nur den erzeugten Dateinamen direkt am Verzeichnis öffnen.
	if filepath.Base(name) != name || name == "." || name == ".." {
		return nil, os.ErrInvalid
	}
	dir, err := root.Open(".")
	if err != nil {
		return nil, err
	}
	defer dir.Close()
	fd, err := unix.Openat(int(dir.Fd()), name, unix.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK|unix.O_CLOEXEC, 0)
	if err != nil {
		return nil, err
	}
	r := os.NewFile(uintptr(fd), name)
	fi, err := r.Stat()
	if err != nil || !fi.Mode().IsRegular() {
		r.Close()
		if err == nil {
			err = os.ErrInvalid
		}
		return nil, err
	}
	return r, nil
}
