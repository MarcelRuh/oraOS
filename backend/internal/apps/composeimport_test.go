package apps

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func importExample(t *testing.T) (*env, string) {
	t.Helper()
	e := newEnv(t)
	dir := t.TempDir()
	e.s.Folder = func(ctx context.Context, p string) (string, error) {
		if p != "/DATA/Import" {
			return "", os.ErrNotExist
		}
		return dir, nil
	}
	e.s.SystemDir = filepath.Join(e.tmp, "AppData")
	for name, data := range map[string]string{
		"docker-compose.yml": `services:
  web:
    image: nginx:alpine
    environment:
      TOKEN: ` + "$TOKEN" + `
    volumes:
      - /DATA/AppData/old/config:/config:ro
      - ./uploads:/uploads
      - /DATA/Media:/media
  db:
    image: postgres:16
    volumes:
      - type: volume
        source: pgdata
        target: /var/lib/postgresql/data
volumes:
  pgdata:
x-casaos:
  title: Demo
`,
		".env": "TOKEN=privater-testwert\n", "data/config/.hidden": "ok", "data/uploads/photo": "abc", "volumes/pgdata/db": "sql", "binds/DATA/Media/movie": "film",
	} {
		p := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(p), 0750); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(data), 0640); err != nil {
			t.Fatal(err)
		}
	}
	return e, dir
}

func TestComposeImportRoundTrip(t *testing.T) {
	e, dir := importExample(t)
	ctx := context.Background()
	const name = "meine-app"
	const folder = "/DATA/Import"
	if _, err := e.s.PreviewComposeImport(ctx, user, folder, name); status(err) != 403 {
		t.Fatalf("admin: %v", err)
	}
	preview, err := e.s.PreviewComposeImport(ctx, admin, folder, name)
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(preview)
	if strings.Contains(string(raw), "privater-testwert") || !preview.HasEnv || len(preview.Mounts) != 4 || len(preview.Services) != 2 || preview.Revision == "" {
		t.Fatal("preview")
	}
	if _, err := e.s.ImportCompose(ctx, admin, folder, name, ""); status(err) != 409 {
		t.Fatalf("revision %v", err)
	}
	e.mustDone(t)(e.s.ImportCompose(ctx, admin, folder, name, preview.Revision))
	if _, err := e.s.ImportCompose(ctx, admin, folder, name, preview.Revision); status(err) != 409 {
		t.Fatalf("existing %v", err)
	}
	appData := filepath.Join(e.s.SystemDir, name, "import")
	verify := func() {
		for _, rel := range []string{"data/config/.hidden", "data/uploads/photo", "volumes/pgdata/db", "binds/DATA/Media/movie"} {
			original, _ := os.ReadFile(filepath.Join(dir, rel))
			got, err := os.ReadFile(filepath.Join(appData, rel))
			if err != nil || len(original) == 0 || string(original) != string(got) {
				t.Fatalf("import %s: %v", rel, err)
			}
		}
		cfg, err := os.ReadFile(filepath.Join(e.s.Dir, name, "compose.yaml"))
		if err != nil || !strings.Contains(string(cfg), appData+"/volumes/pgdata") || !strings.Contains(string(cfg), appData+"/data/config") || !strings.Contains(string(cfg), "privater-testwert") {
			t.Fatal("project config incomplete")
		}
	}
	verify()
	dest := t.TempDir()
	res, err := e.s.BackupApp(ctx, admin, name, dest, true)
	if err != nil {
		t.Fatal(err)
	}
	e.s.wg.Wait()
	e.mustDone(t)(e.s.Remove(ctx, admin, name))
	if err := os.RemoveAll(appData); err != nil {
		t.Fatal(err)
	}
	e.s.SystemDir = filepath.Join(e.tmp, "other-disk", "AppData")
	appData = filepath.Join(e.s.SystemDir, name, "import")
	e.mustDone(t)(e.s.RestoreApp(ctx, admin, dest, res.File))
	verify()
}
func TestComposeImportGuards(t *testing.T) {
	e, dir := importExample(t)
	ctx := context.Background()
	preview := func() (ComposeImportPreview, error) {
		return e.s.PreviewComposeImport(ctx, admin, "/DATA/Import", "my-app")
	}
	p, err := preview()
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(dir, ".env"), []byte("TOKEN=other\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err = e.s.ImportCompose(ctx, admin, "/DATA/Import", "my-app", p.Revision); status(err) != 409 {
		t.Fatalf("modified %v", err)
	}
	if err = os.RemoveAll(filepath.Join(dir, "volumes")); err != nil {
		t.Fatal(err)
	}
	if _, err = preview(); err == nil {
		t.Fatal("missing data")
	}
	if err = os.Symlink(t.TempDir(), filepath.Join(dir, "volumes")); err != nil {
		t.Fatal(err)
	}
	if _, err = preview(); err == nil {
		t.Fatal("linked volume")
	}
	for _, bad := range []string{"../outside:/etc", "/var/run/docker.sock:/docker.sock", "/etc:/test", "/anonymous", "./config:/test:shared", "$UNKNOWN:/test"} {
		if err = os.WriteFile(filepath.Join(dir, "docker-compose.yml"), []byte("services:\n  web:\n    image: nginx:alpine\n    volumes: [\""+bad+"\"]\n"), 0600); err != nil {
			t.Fatal(err)
		}
		if _, err = preview(); err == nil {
			t.Fatalf("accepted %s", bad)
		}
	}
}

func TestComposeImportSize(t *testing.T) {
	_, dir := importExample(t)
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	p := &composePackage{root: root}
	ctx := context.Background()
	if size, err := p.measure(ctx, 12); err != nil || size != 12 {
		t.Fatalf("size: %d %v", size, err)
	}
	if _, err := p.measure(ctx, 11); status(err) != 409 {
		t.Fatalf("free space: %v", err)
	}
	if err := os.Symlink("../../outside", filepath.Join(dir, "data", "unsafe")); err != nil {
		t.Fatal(err)
	}
	if _, err := p.measure(ctx, 1000); err == nil {
		t.Fatal("unsafe link")
	}
}
