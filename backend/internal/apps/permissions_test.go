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
	"oraos/internal/dirperm"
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
	for _, op := range []string{"selected", "recursive", "unchecked", "up", "pull", "stale"} {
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
			if op == "recursive" {
				in.RecursivePermissions = in.SetPermissions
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
			if op != "selected" && op != "recursive" && op != "unchecked" {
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
			checkGrant(t, root+"/a", op == "selected" || op == "recursive")
			for _, p := range []string{"a/child", "b", "blocked", "read"} {
				checkGrant(t, root+"/"+p, op == "recursive" && p == "a/child")
			}
		})
	}
}

func TestSonarrBothPermissionTargets(t *testing.T) {
	if err := composeProbe(t.TempDir()); err != nil {
		t.Skipf("docker compose fehlt (%v)", err)
	}
	ctx := t.Context()
	e, root := permissionEnv(t)
	in := InstallInput{
		CatalogID: "sonarr", Pool: "tank",
		Settings: map[string]string{FolderKey("tv"): root + "/a", FolderKey("downloads"): root + "/b"},
		Extra:    &ExtraInput{Targets: map[string]string{FolderKey("tv"): "/media/serien", FolderKey("downloads"): "/media/downloads"}},
	}
	pre, err := e.s.Preflight(ctx, admin, in)
	if err != nil || len(pre.PermissionFolders) != 2 {
		t.Fatal(err, pre)
	}
	for _, folder := range pre.PermissionFolders {
		in.SetPermissions = append(in.SetPermissions, folder.ID)
	}
	e.mustDone(t)(e.s.Install(ctx, admin, in))
	raw, err := composeConfigAt(filepath.Join(e.s.Dir, "sonarr"), "sonarr")
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]string{root + "/a": "/media/serien", root + "/b": "/media/downloads"}
	for _, b := range customBinds(raw, Policy{Shared: []string{root}}) {
		if target, ok := want[b.source]; !ok || b.target != target || b.readOnly || b.uid != "40987" || b.gid != "40986" {
			t.Fatalf("Unerwartete Sonarr-Einbindung: %+v", b)
		}
		if bits, err := dirperm.AccessBits(b.source, 40987, 40986); err != nil || bits != 7 {
			t.Errorf("%s: Rechte %o, erwartet rwx (%v)", b.source, bits, err)
		}
		delete(want, b.source)
	}
	if len(want) != 0 {
		t.Errorf("Fehlende Sonarr-Einbindungen: %v", want)
	}
	checkGrant(t, root+"/a/child", false)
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
		err := e.s.withFolderAccess(ctx, app, cfg, &permissionPlan{PermissionInput: PermissionInput{SetPermissions: []string{choice}}}, nil, func() error { t.Fatal("Start trotz ungültiger Auswahl"); return nil })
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

func TestExistingAppPermissions(t *testing.T) {
	for _, custom := range []bool{false, true} {
		t.Run(fmt.Sprintf("custom=%v", custom), func(t *testing.T) {
			e, root := permissionEnv(t)
			ctx := t.Context()
			id := "sonarr"
			if custom {
				id = "mine"
				e.mustDone(t)(e.s.InstallCustom(ctx, admin, CustomInput{Name: id, Pool: SystemDisk, Compose: fmt.Sprintf("services:\n  app:\n    image: nginx\n    user: \"40987:40986\"\n    volumes:\n      - %s/a:/media\n      - %s/read:/ro:ro\n", root, root)}))
			} else {
				e.mustDone(t)(e.s.Install(ctx, admin, InstallInput{CatalogID: id, Pool: "tank", Settings: map[string]string{FolderKey("tv"): root + "/a", FolderKey("downloads"): root + "/b"}}))
			}
			e.mustDone(t)(e.s.Action(ctx, admin, id, "stop"))
			e.run.set("up", true)
			if _, err := e.s.PermissionOptions(ctx, user, id); err == nil {
				t.Fatal("Auswahl ohne Admin")
			}
			options, err := e.s.PermissionOptions(ctx, admin, id)
			if err != nil || len(options.PermissionFolders) == 0 || options.PermissionFolders[0].Path != root+"/a" {
				t.Fatal(options, err)
			}
			choice := options.PermissionFolders[0].ID
			chosen := []string{choice}
			deep := PermissionInput{SetPermissions: chosen, RecursivePermissions: chosen}
			if _, err := e.s.SetPermissions(ctx, user, id, deep); err == nil {
				t.Fatal("Änderung ohne Admin")
			}
			for _, in := range []PermissionInput{{}, {RecursivePermissions: chosen}, {SetPermissions: chosen, RecursivePermissions: []string{strings.Repeat("b", 64)}}, {SetPermissions: chosen, RecursivePermissions: []string{choice, choice}}} {
				if _, err := e.s.SetPermissions(ctx, admin, id, in); err == nil {
					t.Fatal("Ungültige Rekursion angenommen")
				}
			}
			checkGrant(t, root+"/a", false)
			e.mustDone(t)(e.s.SetPermissions(ctx, admin, id, PermissionInput{SetPermissions: chosen}))
			checkGrant(t, root+"/a", true)
			checkGrant(t, root+"/a/child", false)
			options, err = e.s.PermissionOptions(ctx, admin, id)
			if err != nil || len(options.PermissionFolders) == 0 {
				t.Fatal(options, err)
			}
			chosen[0] = options.PermissionFolders[0].ID
			e.mustDone(t)(e.s.SetPermissions(ctx, admin, id, deep))
			if bits, err := dirperm.AccessBits(root+"/a/child", 40987, 40986); err != nil || bits != 7 {
				t.Fatalf("Unterordner: %o %v", bits, err)
			}
			for _, path := range []string{"read", "b", "blocked"} {
				checkGrant(t, root+"/"+path, false)
			}
			app, err := e.st.AppByID(ctx, id)
			if err != nil || app.State != StateStopped || app.Custom != custom {
				t.Fatal(app.State, err)
			}
			if err := os.Rename(root+"/a", root+"/moved"); err != nil {
				t.Fatal(err)
			}
			if err := os.Mkdir(root+"/a", 0700); err != nil {
				t.Fatal(err)
			}
			if j := e.finish(t)(e.s.SetPermissions(ctx, admin, id, deep)); j.State != store.JobFailed {
				t.Fatal("Veraltete Auswahl akzeptiert")
			}
			checkGrant(t, root+"/a", false)
		})
	}
}

func TestRecursiveInstallPermissions(t *testing.T) {
	for _, op := range []string{"ok", "up", "readOnlyChild"} {
		t.Run(op, func(t *testing.T) {
			e, root := permissionEnv(t)
			ctx := t.Context()
			in := CustomInput{Name: "shared", Pool: SystemDisk, Compose: fmt.Sprintf("services:\n  app:\n    image: nginx\n    volumes:\n      - %s/a:/media\n", root)}
			if op == "readOnlyChild" {
				in.Compose += "      - " + root + "/a/child:/child:ro\n"
			}
			pre, err := e.s.PreflightCustom(ctx, admin, in)
			if err != nil || len(pre.PermissionFolders) != 1 {
				t.Fatal(pre, err)
			}
			in.RecursivePermissions = []string{pre.PermissionFolders[0].ID}
			if _, err := e.s.InstallCustom(ctx, admin, in); err == nil {
				t.Fatal("Rekursion ohne Hauptauswahl")
			}
			in.SetPermissions = in.RecursivePermissions
			if op == "up" {
				e.run.set("up", true)
			}
			job := e.finish(t)(e.s.InstallCustom(ctx, admin, in))
			if (job.State == store.JobDone) != (op == "ok") {
				t.Fatal(job.State, job.Error)
			}
			checkGrant(t, root+"/a", op == "ok")
			checkGrant(t, root+"/a/child", op == "ok")
		})
	}
}

func TestAutoPermissionsSonarr(t *testing.T) {
	for _, step := range []string{"install", "save", "noPreview", "stale"} {
		t.Run(step, func(t *testing.T) {
			ctx := t.Context()
			e, root := permissionEnv(t)
			in := InstallInput{CatalogID: "sonarr", Pool: "tank", AutoPermissions: step != "save",
				Settings: map[string]string{FolderKey("tv"): root + "/a", FolderKey("downloads"): root + "/b"},
				Extra:    &ExtraInput{Targets: map[string]string{FolderKey("tv"): "/media"}}}
			pre, err := e.s.Preflight(ctx, admin, in)
			if err != nil || len(pre.PermissionFolders) != 2 {
				t.Fatal(pre, err)
			}
			if step == "install" || step == "stale" {
				for _, f := range pre.PermissionFolders {
					in.SetPermissions = append(in.SetPermissions, f.ID)
				}
			}
			if step == "stale" {
				if err := os.Rename(root+"/b", root+"/old"); err != nil {
					t.Fatal(err)
				}
				if err := os.Mkdir(root+"/b", 0700); err != nil {
					t.Fatal(err)
				}
			}
			job := e.finish(t)(e.s.Install(ctx, admin, in))
			if (job.State == store.JobDone) != (step != "stale") {
				t.Fatal(job.State, job.Error)
			}
			if step == "save" {
				checkGrant(t, root+"/a/child", false)
				e.mustDone(t)(e.s.EditSettings(ctx, admin, "sonarr", SettingsInput{AutoPermissions: true}))
			}
			for _, sub := range []string{"a", "a/child", "b"} {
				checkGrant(t, root+"/"+sub, step == "install" || step == "save")
			}
		})
	}
}

func TestAutoPermissionsPaperless(t *testing.T) {
	ctx := t.Context()
	e, root := permissionEnv(t)
	in := InstallInput{CatalogID: "paperless-ngx", Pool: "tank", AutoPermissions: true,
		Settings: map[string]string{"admin_password": settingsFor["paperless-ngx"]["admin_password"], FolderKey("consume"): root + "/a"}}
	pre, err := e.s.Preflight(ctx, admin, in)
	if err != nil || len(pre.PermissionFolders) != 1 {
		t.Fatal(pre, err)
	}
	in.SetPermissions = []string{pre.PermissionFolders[0].ID}
	e.mustDone(t)(e.s.Install(ctx, admin, in))
	checkGrant(t, root+"/a/child", true)
	checkGrant(t, root+"/b", false)
	opts, err := e.s.PermissionOptions(ctx, admin, in.CatalogID)
	if err != nil || len(opts.PermissionFolders) != 1 || opts.PermissionFolders[0].Path != root+"/a" {
		t.Fatal(opts, err)
	}
}

func TestBindIdentity(t *testing.T) {
	for _, tt := range []struct {
		name, user string
		env        map[string]any
		uid, gid   string
	}{
		{"usermap", "", map[string]any{"USERMAP_UID": "997", "USERMAP_GID": "986"}, "997", "986"},
		{"userUID", "", map[string]any{"USER_UID": "997", "USER_GID": "986"}, "997", "986"},
		{"missingUID", "", map[string]any{"USER_GID": "986"}, "", ""},
		{"emptyUID", "", map[string]any{"PUID": "997", "USER_UID": ""}, "", ""},
		{"groupConflict", "997", map[string]any{"PUID": "997", "PGID": "986", "USER_UID": "997", "USER_GID": "1000"}, "", ""},
		{"partialUser", ":986", map[string]any{"USERMAP_UID": "997"}, "", ""},
	} {
		t.Run(tt.name, func(t *testing.T) {
			u, g := bindIdentity(map[string]any{"user": tt.user, "environment": tt.env})
			if u != tt.uid || g != tt.gid {
				t.Fatalf("got %q:%q, want %q:%q", u, g, tt.uid, tt.gid)
			}
		})
	}
}

func TestPermissionInheritedBinds(t *testing.T) {
	for _, tt := range []struct {
		name, uid, mode string
		allow           bool
	}{
		{"same", "40987", ":rw", true},
		{"different", "1000", "", false},
		{"readonly", "40987", ":ro", false},
		{"unknown", "", "", false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			cfg := []byte(`{"services":{
				"source":{"user":"40987","volumes":["/mnt/raid5/a:/data"]},
				"other":{"user":"40987","volumes":["/mnt/raid5/b:/data"]},
				"middle":{"user":"40987","volumes_from":["source"]},
				"consumer":{"user":"` + tt.uid + `","volumes_from":["middle` + tt.mode + `"]}
			}}`)
			m := permissionMounts{binds: resolvedBinds(cfg)}
			if m.matches(PermissionFolder{Path: "/mnt/raid5/a", UID: 40987}) != tt.allow {
				t.Fatal("falsche Freigabe über volumes_from")
			}
			if !m.matches(PermissionFolder{Path: "/mnt/raid5/b", UID: 40987}) {
				t.Fatal("unabhängiger Dienst blockiert")
			}
		})
	}
}

func TestAutoPermissionsCompose(t *testing.T) {
	for _, step := range []string{"install", "edit", "up", "readOnly", "rootReadOnly", "other", "mixed", "unknown", "masked", "usermap", "userUID", "conflict", "userConflict"} {
		t.Run(step, func(t *testing.T) {
			ctx := t.Context()
			e, root := permissionEnv(t)
			identity := "    user: \"40987:40986\"\n"
			switch step {
			case "other":
				identity = "    user: \"1000:40986\"\n    environment:\n      PUID: \"40987\"\n"
			case "unknown":
				identity = ""
			case "usermap":
				identity = "    environment:\n      USERMAP_UID: \"40987\"\n      USERMAP_GID: \"40986\"\n"
			case "userUID":
				identity = "    environment:\n      USER_UID: \"40987\"\n      USER_GID: \"40986\"\n"
			case "conflict":
				identity = "    environment:\n      PUID: \"40987\"\n      USERMAP_UID: \"1000\"\n"
			case "userConflict":
				identity += "    environment:\n      USER_UID: \"1000\"\n"
			}
			in := CustomInput{Name: "shared", Pool: SystemDisk, Compose: "services:\n  app:\n    image: nginx\n" + identity + "    volumes:\n      - " + root + "/a:/media\n      - " + root + "/read:/read:ro\n"}
			if step == "readOnly" {
				in.Compose += "      - " + root + "/a/child:/child:ro\n"
			}
			if step == "rootReadOnly" {
				in.Compose += "      - " + root + ":/all:ro\n"
			}
			if step == "mixed" {
				in.Compose += "  second:\n    image: nginx\n    user: \"1000:1000\"\n    volumes:\n      - " + root + "/a/child:/child\n"
			}
			if step == "edit" || step == "up" || step == "masked" {
				before := strings.Replace(in.Compose, root+"/a:", root+"/b:", 1)
				e.mustDone(t)(e.s.InstallCustom(ctx, admin, CustomInput{Name: in.Name, Pool: in.Pool, Compose: before}))
				if step == "up" {
					e.run.set("up", true)
				}
				if step == "masked" {
					f, err := os.Open(root + "/a")
					if err != nil {
						t.Fatal(err)
					}
					_, err = dirperm.GrantAccess(f, 40000)
					f.Close()
					if err != nil {
						t.Fatal(err)
					}
					if err := os.Chmod(root+"/a", 0700); err != nil {
						t.Fatal(err)
					}
				}
				job := e.finish(t)(e.s.EditCompose(ctx, admin, in.Name, ComposeInput{Compose: in.Compose, AutoPermissions: true}))
				if (job.State == store.JobDone) != (step != "up") {
					t.Fatal(job.State, job.Error)
				}
				if step == "masked" {
					cfg, err := e.s.Config(ctx, admin, in.Name)
					if err != nil || !strings.Contains(cfg.Compose, root+"/a:") || !strings.Contains(string(job.Result), `"permissionsUnavailable":1`) {
						t.Fatal("fehlende Warnung oder Änderung nicht gespeichert", string(job.Result), err)
					}
					checkGrant(t, root+"/a/child", false)
					return
				}
			} else {
				pre, err := e.s.PreflightCustom(ctx, admin, in)
				if err != nil {
					t.Fatal(err)
				}
				for _, f := range pre.PermissionFolders {
					in.SetPermissions = append(in.SetPermissions, f.ID)
				}
				in.AutoPermissions = true
				e.mustDone(t)(e.s.InstallCustom(ctx, admin, in))
			}
			ok := step == "install" || step == "edit" || step == "usermap" || step == "userUID"
			checkGrant(t, root+"/b", false)
			checkGrant(t, root+"/read", false)
			checkGrant(t, root+"/a", ok)
			checkGrant(t, root+"/a/child", ok)
			if !ok && step != "up" {
				opts, err := e.s.PermissionOptions(ctx, admin, in.Name)
				if err != nil || len(opts.PermissionFolders) != 0 {
					t.Fatal("unpassende Freigabe", opts, err)
				}
			}
		})
	}
}
