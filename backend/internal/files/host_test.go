package files

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"golang.org/x/sys/unix"
)

func TestAdoptSharedSubdirectory(t *testing.T) {
	base := t.TempDir()
	d, err := os.Open(base)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	p := filepath.Join(base, "movies")
	if err := os.Mkdir(p, 0o700); err != nil {
		t.Fatal(err)
	}
	// Ein vorhandener Freigabeordner kann SGID haben, selbst wenn orad
	// das Bit unter RestrictSUIDSGID nicht selbst setzen darf.
	parent := unix.Stat_t{Mode: unix.S_IFDIR | unix.S_ISGID | 0o750}
	if err := (&Service{}).adoptDir(int(d.Fd()), "movies", &parent); err != nil {
		t.Fatal(err)
	}
	fi, err := os.Stat(p)
	if err != nil || fi.Mode().Perm() != 0o750 {
		t.Fatalf("Unterordner: %v, %v", fi, err)
	}
}

func TestHostDir(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	write(t, filepath.Join(e.data, "datei.txt"), "x")
	if err := os.Symlink(e.outside, filepath.Join(e.data, "raus")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("AppData", filepath.Join(e.data, "innen")); err != nil {
		t.Fatal(err)
	}
	for p, want := range map[string]string{
		"/DATA":         e.data,
		"/DATA/":        e.data,
		"/tank/media":   filepath.Join(e.tank, "media"),
		"/DATA/innen":   filepath.Join(e.data, "AppData"),
		"/DATA/AppData": filepath.Join(e.data, "AppData"),
	} {
		got, err := e.s.HostDir(ctx, p)
		if err != nil || got != want {
			t.Errorf("HostDir(%s) = %q, %v – erwartet %q", p, got, err, want)
		}
	}
	for _, p := range []string{"/DATA/fehlt", "/DATA/datei.txt", "/DATA/raus", "/DATA/../outside", "/outside", "", "/"} {
		if got, err := e.s.HostDir(ctx, p); err == nil {
			t.Errorf("HostDir(%s) = %q ohne Fehler", p, got)
		}
	}
	roots := e.s.HostRoots(ctx)
	if len(roots) == 0 {
		t.Fatal("keine Hauptordner")
	}
	for _, r := range roots {
		if !filepath.IsAbs(r) {
			t.Errorf("Hauptordner %q nicht absolut", r)
		}
	}
}

func TestEnsureAppDirOnlyNewLeaf(t *testing.T) {
	e := newEnv(t)
	ctx := t.Context()
	e.s.Chown = true
	parent := filepath.Join(e.tank, "media")
	if err := os.Chmod(parent, 0700); err != nil {
		t.Fatal(err)
	}
	uid, gid := os.Getuid(), os.Getgid()
	if uid == 0 {
		uid, gid = 40987, 40986
	}
	dir, err := e.s.EnsureAppDir(ctx, "/tank/media/tv/neu", uid, gid)
	if err != nil {
		t.Fatal(err)
	}
	verify := func(p string, u, g int, mode uint32) {
		t.Helper()
		var st unix.Stat_t
		if err := unix.Stat(p, &st); err != nil || int(st.Uid) != u || int(st.Gid) != g || st.Mode&0777 != mode {
			t.Fatalf("%s: %d:%d %04o %v", p, st.Uid, st.Gid, st.Mode, err)
		}
	}
	verify(dir, uid, gid, 0770)
	verify(filepath.Dir(dir), os.Getuid(), os.Getgid(), 0700)
	if _, err = e.s.EnsureAppDir(ctx, "/tank/media", uid, gid); err != nil {
		t.Fatal(err)
	}
	verify(parent, os.Getuid(), os.Getgid(), 0700)
	if err := os.Symlink(e.outside, filepath.Join(parent, "link")); err != nil {
		t.Fatal(err)
	}
	if _, err = e.s.EnsureAppDir(ctx, "/tank/media/link/x", uid, gid); err == nil {
		t.Fatal("Link nach außen akzeptiert")
	}
	if err := os.Symlink("tv", filepath.Join(parent, "alias")); err != nil {
		t.Fatal(err)
	}
	if _, err = e.s.EnsureAppDir(ctx, "/tank/media/alias/new", uid, gid); err == nil {
		t.Fatal("über Link angelegt")
	}
	if _, err = os.Stat(filepath.Join(parent, "tv", "new")); !os.IsNotExist(err) {
		t.Fatal(err)
	}
}
