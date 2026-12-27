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
