package files

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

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
