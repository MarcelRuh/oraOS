package safeopen

import (
	"os"
	"path/filepath"
	"testing"

	"golang.org/x/sys/unix"
)

func TestRestrictedOpen(t *testing.T) {
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, "a"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "a/file"), []byte("data"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("a", filepath.Join(dir, "link")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("file", filepath.Join(dir, "a/link")); err != nil {
		t.Fatal(err)
	}
	root, err := os.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	d := int(root.Fd())
	const beneath = unix.RESOLVE_NO_SYMLINKS | unix.RESOLVE_BENEATH
	const directory = unix.O_DIRECTORY | unix.O_CLOEXEC
	for _, tc := range []struct {
		name  string
		flags uint64
		want  error
	}{
		{".", directory, nil},
		{"a", directory | unix.O_PATH, nil},
		{"a/file", unix.O_NONBLOCK, nil},
		{"a/missing", unix.O_PATH, unix.ENOENT},
		{"a/link", unix.O_PATH, unix.ELOOP},
		{"a/link", unix.O_NONBLOCK, unix.ELOOP},
		{"link/file", unix.O_PATH, unix.ENOTDIR},
		{"../x", unix.O_PATH, unix.EXDEV},
		{dir, unix.O_PATH, unix.EXDEV},
		{"a/../x", unix.O_PATH, unix.EXDEV},
		{"a/file", unix.O_WRONLY | unix.O_TRUNC, unix.EINVAL},
	} {
		fd, e := walk(d, tc.name, &unix.OpenHow{Flags: tc.flags, Resolve: beneath | unix.RESOLVE_NO_XDEV})
		if fd >= 0 {
			unix.Close(fd)
		}
		if e != tc.want {
			t.Errorf("%q flags %x: %v, want %v", tc.name, tc.flags, e, tc.want)
		}
	}
	fd, err := walk(unix.AT_FDCWD, dir, &unix.OpenHow{Flags: directory | unix.O_PATH, Resolve: unix.RESOLVE_NO_SYMLINKS})
	if err != nil {
		t.Fatal(err)
	}
	unix.Close(fd)
}

func TestRestrictedNoMountCrossing(t *testing.T) {
	fd, err := unix.Open("/", unix.O_DIRECTORY|unix.O_PATH|unix.O_CLOEXEC, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer unix.Close(fd)
	child, err := walk(fd, "proc/version", &unix.OpenHow{Flags: unix.O_PATH, Resolve: unix.RESOLVE_BENEATH | unix.RESOLVE_NO_SYMLINKS | unix.RESOLVE_NO_XDEV})
	if child >= 0 {
		unix.Close(child)
	}
	if err != unix.EXDEV {
		t.Fatalf("crossed proc mount: %v", err)
	}
}
