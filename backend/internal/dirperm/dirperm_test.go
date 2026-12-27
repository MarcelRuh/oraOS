package dirperm

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"syscall"
	"testing"
)

func TestSetMode(t *testing.T) {
	const inherited = os.ModeSetgid | 0o770
	for _, tc := range []struct {
		name                   string
		first, second, wantErr error
		want                   []os.FileMode
	}{
		{"inherit", nil, nil, nil, []os.FileMode{inherited}},
		{"RestrictSUIDSGID", syscall.EPERM, nil, nil, []os.FileMode{inherited, 0o770}},
		{"still denied", syscall.EPERM, syscall.EACCES, syscall.EACCES, []os.FileMode{inherited, 0o770}},
		{"access denied", syscall.EACCES, nil, syscall.EACCES, []os.FileMode{inherited}},
		{"read only", syscall.EROFS, nil, syscall.EROFS, []os.FileMode{inherited}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var modes []os.FileMode
			err := setMode(inherited, func(mode os.FileMode) error {
				modes = append(modes, mode)
				if len(modes) == 1 && tc.first != nil {
					return &os.PathError{Op: "chmod", Path: "movies", Err: tc.first}
				}
				return tc.second
			})
			if !errors.Is(err, tc.wantErr) || !slices.Equal(modes, tc.want) {
				t.Fatalf("chmod %v, error %v; want %v, %v", modes, err, tc.want, tc.wantErr)
			}
		})
	}
}

func TestSetModeKeepsPermissions(t *testing.T) {
	for _, mode := range []os.FileMode{0o700, 0o750 | os.ModeSetgid, 0o770 | os.ModeSetgid | os.ModeSticky} {
		var got []os.FileMode
		err := setMode(mode, func(m os.FileMode) error {
			got = append(got, m)
			return syscall.EPERM
		})
		want := []os.FileMode{mode}
		if mode&os.ModeSetgid != 0 {
			want = append(want, mode&^os.ModeSetgid)
		}
		if !errors.Is(err, syscall.EPERM) || !slices.Equal(got, want) {
			t.Fatalf("chmod %v: %v, erwartet %v", got, err, want)
		}
	}
}

func TestPrepareDir(t *testing.T) {
	base := t.TempDir()
	dir := filepath.Join(base, "movies")
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(base, "link")
	if err := os.Symlink(dir, link); err != nil {
		t.Fatal(err)
	}
	if err := Set(link, os.Getuid(), os.Getgid(), os.ModeSetgid|0o770); err == nil {
		t.Fatal("followed a symlink")
	}
	fi, err := os.Stat(dir)
	if err != nil || fi.Mode().Perm() != 0o700 {
		t.Fatalf("link target changed: %v, %v", fi, err)
	}
	if err := Set(dir, os.Getuid(), os.Getgid(), os.ModeSetgid|0o770); err != nil {
		t.Fatal(err)
	}
	fi, err = os.Stat(dir)
	if err != nil || fi.Mode().Perm() != 0o770 {
		t.Fatalf("unexpected folder permissions: %v, %v", fi, err)
	}
}
