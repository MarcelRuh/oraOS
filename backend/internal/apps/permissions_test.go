package apps

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"golang.org/x/sys/unix"
	"oraos/internal/store"
)

func permissionEnv(t *testing.T) (*env, string) {
	t.Helper()
	e := newEnv(t)
	root := t.TempDir()
	for _, sub := range []string{"a", "a/child", "b", "read", "blocked"} {
		if err := os.Mkdir(filepath.Join(root, sub), 0700); err != nil {
			t.Fatal(err)
		}
	}
	e.s.SystemDir = t.TempDir()
	e.s.ShareIDs = func() (string, string) { return "40987", "40986" }
	e.s.FolderRoots = func(context.Context) []string { return []string{root} }
	e.s.EnsureFolder = func(_ context.Context, p string, create bool) (string, error) { return p, nil }
	e.s.PermissionRoots = func(context.Context) func(string) (*os.File, string, error) {
		return func(p string) (*os.File, string, error) {
			if filepath.Dir(p) != root || p == root+"/blocked" {
				return nil, "", os.ErrPermission
			}
			fd, err := unix.Open(p, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW, 0)
			if err != nil {
				return nil, "", err
			}
			return os.NewFile(uintptr(fd), p), "raid", nil
		}
	}
	return e, root
}

func checkGrant(t *testing.T, p string, expected bool) {
	t.Helper()
	n, err := unix.Getxattr(p, "system.posix_acl_access", nil)
	if err != nil && !errors.Is(err, unix.ENODATA) {
		t.Fatal(err)
	}
	if (n > 0) != expected {
		t.Errorf("ACL %s: %v, erwartet %v", p, n > 0, expected)
	}
	if !expected {
		checkMode(t, p, 0700)
	}
}

func TestInstallPermissionChoices(t *testing.T) {
	for _, op := range []string{"selected", "unchecked", "up", "pull", "stale"} {
		t.Run(op, func(t *testing.T) {
			ctx := t.Context()
			e, root := permissionEnv(t)
			in := InstallInput{CatalogID: "sonarr", Pool: "tank", Settings: map[string]string{FolderKey("tv"): root + "/a", FolderKey("downloads"): root + "/b"},
				Extra: &ExtraInput{Folders: []ExtraFolder{{Folder: root + "/read", Path: "/ro", ReadOnly: true}, {Folder: root + "/blocked", Path: "/blocked"}, {Folder: root + "/a", Path: "/also"}}}}
			pre, err := e.s.Preflight(ctx, admin, in)
			if err != nil {
				t.Fatal(err)
			}
			dirs := pre.PermissionFolders
			if len(dirs) != 2 || dirs[0].Path != root+"/a" || dirs[1].Path != root+"/b" || dirs[0].UID != 40987 {
				t.Fatalf("Vorschau %+v", pre)
			}
			checkGrant(t, root+"/a", false)
			if op != "unchecked" {
				in.SetPermissions = []string{dirs[0].ID}
			}
			if op == "stale" {
				in.SetPermissions = append(in.SetPermissions, dirs[1].ID)
				if err := os.Rename(root+"/b", root+"/old"); err != nil {
					t.Fatal(err)
				}
				if err := os.Mkdir(root+"/b", 0700); err != nil {
					t.Fatal(err)
				}
			}
			if op == "pull" || op == "up" {
				e.run.set(op, true)
			}
			job := e.finish(t)(e.s.Install(ctx, admin, in))
			want := store.JobDone
			if op != "selected" && op != "unchecked" {
				want = store.JobFailed
			}
			if job.State != want {
				t.Fatalf("%v %s", job.State, job.Error)
			}
			if op == "stale" {
				if _, e := e.st.AppByID(ctx, "sonarr"); !errors.Is(e, store.ErrNotFound) {
					t.Error("Erneute Installation nach veralteter Auswahl blockiert")
				}
				if e.s.RetryUntil(job.ID, admin.UserID) != 0 {
					t.Error("Veraltete Auswahl zum Wiederholen gespeichert")
				}
			}
			checkGrant(t, root+"/a", op == "selected")
			for _, p := range []string{"a/child", "b", "blocked", "read"} {
				checkGrant(t, root+"/"+p, false)
			}
		})
	}
}

func TestCustomInstallPermissions(t *testing.T) {
	e, root := permissionEnv(t)
	ctx := t.Context()
	in := CustomInput{Name: "shared", Pool: SystemDisk, Compose: fmt.Sprintf(`services:
  app:
    image: nginx
    user: "40987:40986"
    volumes:
      - %[1]s/a:/tv
      - %[1]s/read:/ro:ro
      - %[1]s/blocked:/blocked
      - ./settings:/settings
`, root)}
	pre, err := e.s.PreflightCustom(ctx, admin, in)
	if err != nil || len(pre.PermissionFolders) != 1 || pre.PermissionFolders[0].Path != root+"/a" {
		t.Fatal(err, pre)
	}
	in.SetPermissions = []string{pre.PermissionFolders[0].ID}
	again, err := e.s.PreflightCustom(ctx, admin, in)
	if err != nil || !slices.Equal(pre.PermissionFolders, again.PermissionFolders) {
		t.Fatal(err, again)
	}
	checkGrant(t, root+"/a", false)
	e.mustDone(t)(e.s.InstallCustom(ctx, admin, in))
	checkGrant(t, root+"/a", true)
	cfg, err := e.s.Config(ctx, admin, "shared")
	if err != nil {
		t.Fatal(err)
	}
	for _, h := range cfg.FolderHints {
		if strings.Contains(h.De, "/tv") {
			t.Fatalf("Warnung trotz ACL: %s", h.De)
		}
	}
	checkGrant(t, root+"/read", false)
	checkGrant(t, root+"/blocked", false)
	if err := unix.Removexattr(root+"/a", "system.posix_acl_access"); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(root+"/a", 0700); err != nil {
		t.Fatal(err)
	}
	e.mustDone(t)(e.s.Action(ctx, admin, "shared", "update"))
	checkGrant(t, root+"/a", false)
}

func TestRejectPermissionSelection(t *testing.T) {
	e, root := permissionEnv(t)
	ctx := t.Context()
	a := root + "/a"
	id := e.s.permissionOptions(ctx, "myapp", []string{a})[0].ID
	for _, ids := range [][]string{{id, id}, {a}, {""}, make([]string, 65)} {
		if _, err := e.s.InstallCustom(ctx, admin, CustomInput{Name: "myapp", Pool: SystemDisk, Compose: "services:\n  app:\n    image: nginx\n", SetPermissions: ids}); err == nil {
			t.Fatal("ungültige Auswahl angenommen", ids)
		}
	}
	reject := func(app, bind, choice string) {
		t.Helper()
		cfg := fmt.Appendf(nil, `{"services":{"app":{"volumes":[%q]}}}`, bind)
		err := e.s.withFolderAccess(ctx, app, cfg, []string{choice}, func() error { t.Fatal("Start trotz ungültiger Auswahl"); return nil })
		if !errors.Is(err, errPermissionSelection) {
			t.Fatal(err)
		}
	}
	reject("myapp", a+":/tv:ro", id)
	reject("other", a+":/tv", id)
	reject("myapp", a+":/tv", strings.Repeat("a", 64))
	reject("myapp", root+"/b:/tv", id)
	e.s.ShareIDs = func() (string, string) { return "40988", "40986" }
	reject("myapp", a+":/tv", id)
	e.s.ShareIDs = func() (string, string) { return "0", "0" }
	if n := len(e.s.permissionOptions(ctx, "myapp", []string{a})); n != 0 {
		t.Fatal(n)
	}
	checkGrant(t, a, false)
}
