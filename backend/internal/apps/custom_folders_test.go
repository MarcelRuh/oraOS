package apps

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCustomSharedFolderAccess(t *testing.T) {
	e := newEnv(t)
	ctx := t.Context()
	root := t.TempDir()
	existing := filepath.Join(root, "existing")
	if err := os.Mkdir(existing, 0700); err != nil {
		t.Fatal(err)
	}
	putFile(t, filepath.Join(existing, "keep"))
	e.s.SystemDir = t.TempDir()
	e.s.ShareIDs = func() (string, string) { return "40987", "40986" }
	e.s.FolderRoots = func(context.Context) []string { return []string{root} }
	var changes []string
	e.s.EnsureFolder = func(_ context.Context, p string, create bool) (string, error) {
		if create {
			changes = append(changes, "normal:"+p)
			return p, os.MkdirAll(p, 0750)
		}
		return p, nil
	}
	e.s.EnsureAppFolder = func(_ context.Context, p string, uid, gid int) (string, error) {
		if uid != 40987 || gid != 40986 {
			t.Fatalf("falsche IDs: %d:%d", uid, gid)
		}
		changes = append(changes, "share:"+p)
		return p, os.MkdirAll(p, 0770)
	}
	compose := fmt.Sprintf(`services:
  app:
    image: linuxserver/sonarr:latest
    environment:
      PUID: "${PUID}"
      PGID: "${PGID}"
    volumes:
      - %[1]s/series:/series
      - %[1]s/existing:/existing
      - %[1]s/read:/read:ro
      - type: bind
        source: %[1]s/never
        target: /never
        bind:
          create_host_path: false
      - ./config:/config
  second:
    image: example:1
    user: "40404:40404"
    volumes:
      - %[1]s/other:/other
`, root)
	in := CustomInput{Name: "shared", Pool: SystemDisk, Compose: compose}
	pre, err := e.s.PreflightCustom(ctx, admin, in)
	if err != nil {
		t.Fatal(err)
	}
	if len(changes) != 0 {
		t.Fatal("Vorprüfung ändert Dateien")
	}
	check := func(hints []Localized) {
		t.Helper()
		var msg string
		for _, h := range hints {
			msg += " " + h.De
			if h.En == "" {
				t.Error("Übersetzung fehlt")
			}
		}
		for _, part := range []string{"40987", "40986", "/existing", "0700", "/read", "schreibgeschützt"} {
			if !strings.Contains(msg, part) {
				t.Errorf("Hinweis %s fehlt: %s", part, msg)
			}
		}
	}
	check(pre.Warnings)
	e.mustDone(t)(e.s.InstallCustom(ctx, admin, in))
	if got := strings.Join(changes, ","); got != "share:"+root+"/series,normal:"+root+"/other" {
		t.Fatal(got)
	}
	cfg, err := e.s.Config(ctx, admin, "shared")
	if err != nil {
		t.Fatal(err)
	}
	check(cfg.FolderHints)
	e.mustDone(t)(e.s.EditCompose(ctx, admin, "shared", ComposeInput{Compose: strings.Replace(compose, "/series:/series", "/new:/series", 1)}))
	if len(changes) != 3 || changes[2] != "share:"+root+"/new" {
		t.Fatal(changes)
	}
	checkMode(t, existing, 0700)
	checkFile(t, filepath.Join(existing, "keep"))
	for _, p := range []string{"read", "never"} {
		if _, err := os.Stat(filepath.Join(root, p)); !os.IsNotExist(err) {
			t.Fatal(p, err)
		}
	}
}

func TestCustomFolderGuards(t *testing.T) {
	root := t.TempDir()
	link := filepath.Join(root, "out")
	if err := os.Symlink(t.TempDir(), link); err != nil {
		t.Fatal(err)
	}
	pol := Policy{Shared: []string{root}, Deny: []string{filepath.Join(root, "secret")}}
	for _, p := range []string{root, root + "/secret/data", root + "/out/dir", "/etc/passwd", "/etc/localtime"} {
		raw := []byte(fmt.Sprintf(`{"services":{"web":{"volumes":[{"type":"bind","source":%q,"target":"/data","bind":{"create_host_path":true}}]}}}`, p))
		if got := customBinds(raw, pol); len(got) != 0 {
			t.Errorf("%s zugelassen", p)
		}
	}
}

func TestCustomRAIDMountMustStayOnArray(t *testing.T) {
	const array = "/srv/oraos-raid/test"
	const src = array + "/Serien"
	raw := []byte(`{"services":{"web":{"image":"example:1","volumes":[{"type":"bind","source":"` + src + `","target":"/series"}]}}}`)
	data := t.TempDir()
	pol := Policy{Custom: true, Roots: []string{data}}
	if _, _, err := NormalizeCustom(raw, pol, data); err == nil || !strings.Contains(err.Error(), "RAID") {
		t.Fatalf("RAID offline: %v", err)
	}
	pol.Shared = []string{array}
	out, moved, err := NormalizeCustom(raw, pol, data)
	if err != nil || len(moved) != 0 || !strings.Contains(string(out), src) {
		t.Fatalf("RAID online: %s %v %v", out, moved, err)
	}
	pol.Deny = []string{src}
	if _, _, err := NormalizeCustom(raw, pol, data); err == nil {
		t.Fatal("geschützter Pfad auf dem RAID akzeptiert")
	}
}
