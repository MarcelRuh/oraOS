package apps

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"oraos/internal/external"
	"oraos/internal/files"
	"oraos/internal/safeopen"
)

func projectFiles(t *testing.T, dir string, entries map[string]string) {
	t.Helper()
	for rel, data := range entries {
		file := filepath.Join(dir, rel)
		if err := os.MkdirAll(filepath.Dir(file), 0750); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(file, []byte(data), 0640); err != nil {
			t.Fatal(err)
		}
	}
}

func projectEnv(t *testing.T, entries map[string]string) (*env, string) {
	t.Helper()
	e := newEnv(t)
	dir := t.TempDir()
	e.s.SystemDir = filepath.Join(e.tmp, "AppData")
	e.s.Folder = func(_ context.Context, p string) (string, error) {
		if p != "/DATA/Import/demo" {
			return "", os.ErrNotExist
		}
		return dir, nil
	}
	projectFiles(t, dir, entries)
	return e, dir
}

func checkImportLayout(t *testing.T, p ComposeImportPreview, layout string, sources ...string) {
	t.Helper()
	b, err := json.Marshal(p)
	if err != nil || !strings.Contains(string(b), `"layout":"`+layout+`"`) || len(p.Mounts) != len(sources) {
		t.Fatalf("unerwartete Vorschau für %s: %s", layout, b)
	}
	for i, src := range sources {
		if p.Mounts[i].Source != src {
			t.Errorf("Quelle %d = %q, erwartet %q", i, p.Mounts[i].Source, src)
		}
	}
}

func TestComposeImportUSBProject(t *testing.T) {
	const drive = "/mnt/oraos/temp-backup-21a3501d38c7"
	const rel = "backup/AppData/nginxproxymanager"
	e := newEnv(t)
	e.s.SystemDir = filepath.Join(e.tmp, "AppData")
	parent := t.TempDir()
	dir := filepath.Join(parent, rel)
	projectFiles(t, dir, map[string]string{
		"docker-compose.yml": `services:
  app:
    image: jc21/nginx-proxy-manager:2.12.3
    volumes:
      - /DATA/AppData/nginxproxymanager/data:/data
      - type: bind
        source: /DATA/AppData/nginxproxymanager/etc/letsencrypt
        target: /etc/letsencrypt
`,
		"data/database.sqlite":                        "db",
		"etc/letsencrypt/archive/demo/fullchain1.pem": "cert",
		"etc/other.txt":                               "private",
	})
	live := filepath.Join(dir, "etc/letsencrypt/live/demo")
	if err := os.MkdirAll(live, 0750); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("../../archive/demo/fullchain1.pem", filepath.Join(live, "fullchain.pem")); err != nil {
		t.Fatal(err)
	}
	d, err := os.Open(parent)
	if err != nil {
		t.Fatal(err)
	}
	id, err := safeopen.MountID(int(d.Fd()))
	d.Close()
	if err != nil {
		t.Fatal(err)
	}
	f := &files.Service{
		USBMounts: func() []external.USBMount {
			return []external.USBMount{{Name: "temp-backup", Path: drive, MountID: id}}
		},
		HostPath: func(string) string { return parent },
	}
	e.s.OpenUSBImport = f.OpenUSBImport
	const folder = drive + "/" + rel
	p, err := e.s.PreviewComposeImport(t.Context(), admin, folder, "proxy")
	if err != nil {
		t.Fatal(err)
	}
	checkImportLayout(t, p, "project", "data", "etc/letsencrypt")
	e.mustDone(t)(e.s.ImportCompose(t.Context(), admin, folder, "proxy", p.Revision))
	imported := filepath.Join(e.s.SystemDir, "proxy", "import/project")
	for rel, want := range map[string]string{"data/database.sqlite": "db", "etc/letsencrypt/live/demo/fullchain.pem": "cert"} {
		for _, base := range []string{imported, dir} {
			if got, err := os.ReadFile(filepath.Join(base, rel)); err != nil || string(got) != want {
				t.Fatalf("%s: %q, %v", rel, got, err)
			}
		}
	}
	if _, err := os.Stat(filepath.Join(imported, "etc/other.txt")); !os.IsNotExist(err) {
		t.Fatal("unbeteiligte Datei kopiert")
	}
	cfg, err := os.ReadFile(filepath.Join(e.s.Dir, "proxy", "compose.yaml"))
	if err != nil || strings.Contains(string(cfg), drive) || !strings.Contains(string(cfg), imported+"/etc/letsencrypt") || !strings.Contains(string(cfg), imported+"/data") {
		t.Fatal("Container verweist nicht auf beide importierten Kopien")
	}
}

func TestComposeImportGenericProject(t *testing.T) {
	e, _ := projectEnv(t, map[string]string{
		"compose.yaml": `services:
  api:
    image: nginx:1.27
    volumes:
      - ./settings/site.conf:/site.conf:ro
      - /srv/stacks/demo/uploads:/uploads
      - /mnt/media:/media
      - cache:/cache
  worker:
    image: nginx:1.27
    volumes:
      - ./uploads:/images
      - ./uploads/sub:/sub
volumes:
  cache:
`,
		"settings/site.conf": "config", "uploads/sub/.hidden": "photo", "mnt/media/movie": "film", "volumes/cache/file": "sql",
		"volumes/unrelated/password": "skip", "settings/secret": "skip", ".env": "TOKEN=test-secret\n",
	})
	const folder = "/DATA/Import/demo"
	p, err := e.s.PreviewComposeImport(t.Context(), admin, folder, "example")
	if err != nil {
		t.Fatal(err)
	}
	checkImportLayout(t, p, "project", "settings/site.conf", "uploads", "mnt/media", "volumes/cache", "uploads", "uploads/sub")
	e.mustDone(t)(e.s.ImportCompose(t.Context(), admin, folder, "example", p.Revision))
	dst := filepath.Join(e.s.SystemDir, "example", "import/project")
	for rel, want := range map[string]string{"settings/site.conf": "config", "uploads/sub/.hidden": "photo", "mnt/media/movie": "film", "volumes/cache/file": "sql"} {
		if got, err := os.ReadFile(filepath.Join(dst, rel)); err != nil || string(got) != want {
			t.Errorf("%s: %q %v", rel, got, err)
		}
	}
	for _, rel := range []string{"volumes/unrelated", "settings/secret", ".env", "compose.yaml"} {
		if _, err := os.Stat(filepath.Join(dst, rel)); !os.IsNotExist(err) {
			t.Errorf("unbeteiligte Datei kopiert: %s", rel)
		}
	}
}

func TestComposeImportOnlyDeclaredData(t *testing.T) {
	const folder = "/DATA/Import/demo"
	for _, tt := range []struct {
		name, spec string
		want       uint64
	}{
		{"no mounts", "", 0},
		{"named volume", "    volumes: [cache:/cache]\nvolumes:\n  cache:\n", 2},
		{"explicit relative bind", "    volumes:\n      - type: bind\n        source: volumes/settings.conf\n        target: /settings.conf\n        read_only: true\n", 3},
	} {
		t.Run(tt.name, func(t *testing.T) {
			e, _ := projectEnv(t, map[string]string{
				"compose.yaml":   "services:\n  app:\n    image: nginx:1.27\n" + tt.spec,
				"data/unrelated": "password", "binds/private": "key",
				"volumes/other/db": "do not copy", "volumes/cache/db": "ok", "volumes/settings.conf": "cfg",
			})
			p, err := e.s.composePackage(t.Context(), admin, folder, "example")
			if err != nil {
				t.Fatal(err)
			}
			defer p.close()
			if got, err := p.measure(t.Context(), 100); err != nil || got != tt.want {
				t.Fatalf("kopiert %d statt %d Bytes: %v", got, tt.want, err)
			}
			e.mustDone(t)(e.s.ImportCompose(t.Context(), admin, folder, "example", p.Revision))
		})
	}
}

func TestComposeImportChangedLayout(t *testing.T) {
	const folder = "/DATA/Import/demo"
	e, dir := projectEnv(t, map[string]string{
		"compose.yml":      "services:\n  app:\n    image: nginx:1.27\n    volumes: [./config:/conf]\n",
		"data/config/item": "packaged",
	})
	p, err := e.s.PreviewComposeImport(t.Context(), admin, folder, "demo")
	if err != nil {
		t.Fatal(err)
	}
	checkImportLayout(t, p, "package", "data/config")
	projectFiles(t, dir, map[string]string{"config/item": "project"})
	if _, err := e.s.PreviewComposeImport(t.Context(), admin, folder, "demo"); status(err) != 400 || !strings.Contains(err.Error(), "mehrdeutig") {
		t.Fatalf("zwei mögliche Quellen: %v", err)
	}
	if err := os.Rename(filepath.Join(dir, "data"), filepath.Join(dir, "old")); err != nil {
		t.Fatal(err)
	}
	if _, err := e.s.ImportCompose(t.Context(), admin, folder, "demo", p.Revision); status(err) != 409 {
		t.Fatalf("anderes Format seit Vorschau: %v", err)
	}
}

func TestComposeImportProjectGuards(t *testing.T) {
	const folder = "/DATA/Import/demo"
	for _, tt := range []struct {
		name, mounts, reason string
		entries              map[string]string
	}{
		{"incomplete", "./assets:/assets, ./config:/config", "config", map[string]string{"assets/item": "one"}},
		{"project root", ".:/app", "Export", map[string]string{"data/item": "partial", "config/item": "missing"}},
		{"app root", "/DATA/AppData/demo:/app", "Export", map[string]string{"data/item": "partial", "config/item": "missing"}},
		{"override", "./assets:/assets", "override", map[string]string{"assets/item": "one", "docker-compose.override.yml": "services: {}"}},
		{"mixed", "./assets:/assets, ./config:/config", "Struktur", map[string]string{"assets/item": "direct", "data/config/item": "packaged"}},
		{"ambiguous absolute", "/opt/demo/config:/config", "mehrdeutig", map[string]string{"config/item": "project", "opt/demo/config/item": "mirror"}},
		{"same suffix", "/srv/demo/config:/web, /opt/demo/config:/proxy", "mehrdeutig", map[string]string{"config/item": "project"}},
		{"other app", "/opt/another/config:/config", "opt/another/config", map[string]string{"config/item": "wrong"}},
		{"named volume file", "cache:/cache", "volumes/cache", map[string]string{"volumes/cache": "wrong"}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			tt.entries["compose.yml"] = "services:\n  app:\n    image: nginx:1.27\n    volumes: [" + tt.mounts + "]\nvolumes:\n  cache:\n"
			e, _ := projectEnv(t, tt.entries)
			_, err := e.s.PreviewComposeImport(t.Context(), admin, folder, "demo")
			if status(err) != 400 || !strings.Contains(err.Error(), tt.reason) {
				t.Fatalf("erwartet %q, erhalten %v", tt.reason, err)
			}
		})
	}
}

func TestComposeImportProjectLinkBoundaries(t *testing.T) {
	const folder = "/DATA/Import/demo"
	e, dir := projectEnv(t, map[string]string{
		"compose.yaml":     "services:\n  app:\n    image: nginx:1.27\n    volumes: [./tree/config:/cfg]\n",
		"tree/config/item": "inside", "tree/private": "outside",
	})
	p, err := e.s.composePackage(t.Context(), admin, folder, "demo")
	if err != nil {
		t.Fatal(err)
	}
	defer p.close()
	if err := os.Symlink("../private", filepath.Join(dir, "tree/config/link")); err != nil {
		t.Fatal(err)
	}
	if _, err := p.measure(t.Context(), 100); err == nil {
		t.Fatal("Verweis außerhalb des ausgewählten Teilbaums akzeptiert")
	}
	if err := os.Rename(filepath.Join(dir, "tree"), filepath.Join(dir, "orig")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("orig", filepath.Join(dir, "tree")); err != nil {
		t.Fatal(err)
	}
	if _, err := e.s.PreviewComposeImport(t.Context(), admin, folder, "demo"); status(err) != 400 {
		t.Fatalf("verknüpfter Elternordner akzeptiert: %v", err)
	}
}

func TestComposeImportProjectRejectsRecursiveCopy(t *testing.T) {
	const folder = "/DATA/Import/demo"
	e, dir := projectEnv(t, map[string]string{
		"compose.yaml": "services:\n  app:\n    image: nginx:1.27\n    volumes: [./AppData:/cfg]\n", "AppData/example": "private",
	})
	e.s.SystemDir = filepath.Join(dir, "AppData")
	if _, err := e.s.PreviewComposeImport(t.Context(), admin, folder, "demo"); status(err) != 400 {
		t.Fatalf("eigenes Importziel muss ausgeschlossen sein: %v", err)
	}
}
