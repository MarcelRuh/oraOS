package apps

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"oraos/internal/store"
	"oraos/internal/sysexec"
)

type noDocker struct{ sysexec.Runner }

func (n noDocker) Run(ctx context.Context, c sysexec.Cmd) (sysexec.Result, error) {
	if c.Program() == sysexec.Docker {
		return sysexec.Result{}, errors.New("Docker antwortet nicht")
	}
	return n.Runner.Run(ctx, c)
}

func TestUnused(t *testing.T) {
	e := newDockerEnv(t)
	ctx := t.Context()
	if _, err := e.s.Unused(ctx, user); status(err) != 403 {
		t.Fatalf("Benutzer: %v", err)
	}
	e.s.SystemDir, e.s.LegacySystemDir = filepath.Join(e.tmp, "sys"), filepath.Join(e.tmp, "alt")
	addUsageApp(t, e.env, store.App{ID: "wiki", Name: "Wiki", State: StateStopped, Pool: SystemDisk})
	addUsageApp(t, e.env, store.App{ID: "umgezogen", Name: "Umgezogen", State: StateStopped, Pool: "tank", Dataset: "tank/appdata/umgezogen"})
	p, err := e.s.project("wiki")
	if err != nil {
		t.Fatal(err)
	}
	// alpine und „geteilt“ stehen nur in der Compose-Datei.
	compose := "services:\n  a:\n    image: alpine:3.20\n    volumes: [" + filepath.Join(e.s.SystemDir, "geteilt") + ":/x]\n"
	if err := os.WriteFile(p.File(), []byte(compose), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, dir := range []string{"sys/wiki", "sys/geteilt", "sys/verwaist", "sys/umgezogen", "sys/.versteckt", "alt/uralt"} {
		if err := os.MkdirAll(filepath.Join(e.tmp, dir), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(e.tmp, "sys/verwaist/daten"), make([]byte, 100_000), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("/etc", filepath.Join(e.tmp, "sys/link")); err != nil {
		t.Fatal(err)
	}

	got, err := e.s.Unused(ctx, admin)
	if err != nil {
		t.Fatal(err)
	}
	data := func(u Unused) []string {
		out := []string{}
		for _, d := range u.Data {
			out = append(out, d.ID)
		}
		slices.Sort(out)
		return out
	}
	want := []string{"umgezogen", "uralt", "verwaist"}
	if !slices.Equal(data(got), want) || got.Data[0].ID != "verwaist" || *got.Data[0].Bytes < 100_000 || got.DataBytes < 100_000 {
		t.Fatalf("Daten: %+v", got.Data)
	}
	if !got.DockerAvailable || slices.ContainsFunc(got.Images, func(i UnusedImage) bool {
		return slices.Contains(i.Tags, "alpine:3.20") || slices.Contains(i.Tags, "nginx:1.27")
	}) {
		t.Fatalf("Images: %+v", got.Images)
	}
	if !slices.ContainsFunc(got.Volumes, func(v UnusedVolume) bool { return v.Name == "alte-daten" }) ||
		slices.ContainsFunc(got.Volumes, func(v UnusedVolume) bool { return v.Name == "webserver-daten" }) {
		t.Fatalf("Volumes: %+v", got.Volumes)
	}
	// Gefunden, sobald keine App es mehr nennt.
	if err := os.WriteFile(p.File(), []byte("services: {}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got, err = e.s.Unused(ctx, admin); err != nil || got.ImageBytes <= 0 || !slices.ContainsFunc(got.Images, func(i UnusedImage) bool { return slices.Contains(i.Tags, "alpine:3.20") }) {
		t.Fatalf("%+v, %v", got.Images, err)
	}

	// Ohne Docker bleiben die App-Daten sichtbar, gelöscht wird nie etwas.
	e.s.Run = noDocker{e.s.Run}
	got, err = e.s.Unused(ctx, admin)
	if err != nil || got.DockerAvailable || len(got.Data) != 4 {
		t.Fatalf("ohne Docker: %+v, %v", got, err)
	}
	if b, _ := json.Marshal(got); strings.Contains(string(b), `"images":null`) || strings.Contains(string(b), `"volumes":null`) {
		t.Fatalf("null in %s", b)
	}
}
