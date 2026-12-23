package apps

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"

	"oraos/internal/store"
)

func composeFile(t *testing.T, e *env, id string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(e.s.Dir, id, "compose.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// service liest einen Dienst aus einer compose.yaml.
func service(t *testing.T, raw []byte, name string) map[string]any {
	t.Helper()
	var doc struct {
		Services map[string]map[string]any `yaml:"services"`
	}
	if err := yaml.Unmarshal(raw, &doc); err != nil {
		t.Fatalf("%v\n%s", err, raw)
	}
	return doc.Services[name]
}

const ownLimits = `# Kommentar bleibt
services:
  web:
    image: nginx:1.27
    cpu_quota: 50000
    mem_reservation: 64m
    memswap_limit: 512m
    cpu_shares: 700
    deploy:
      resources:
        limits: {cpus: "0.5", memory: 128M}
        reservations: {memory: 32M}
  db:
    image: mariadb:11
`

func TestWithLimits(t *testing.T) {
	all := Limits{CPULimit: 100, MemoryMiB: 256, CPUPriority: "low"}
	raw := []byte(ownLimits)

	if out, err := withLimits(raw, Limits{}, true); err != nil || string(out) != ownLimits {
		t.Fatalf("ohne Grenzen geändert: %v\n%s", err, out)
	}
	out, err := withLimits(raw, all, true)
	if err != nil {
		t.Fatal(err)
	}
	if got := readLimits(out); got != all {
		t.Errorf("readLimits = %+v", got)
	}
	web, db := service(t, out, "web"), service(t, out, "db")
	limits := web["deploy"].(map[string]any)["resources"].(map[string]any)["limits"].(map[string]any)
	if web["cpus"] != "1" || web["mem_limit"] != "256m" || web["cpu_shares"] != 256 || limits["cpus"] != "1" || limits["memory"] != "256m" {
		t.Errorf("web = %v", web)
	}
	for _, k := range []string{"cpu_quota", "mem_reservation", "memswap_limit"} {
		if web[k] != nil {
			t.Errorf("%s widerspricht der Grenze und steht noch da", k)
		}
	}
	if db["cpus"] != "1" || db["mem_limit"] != "256m" || db["deploy"] != nil {
		t.Errorf("db = %v", db)
	}

	// Andere Grenzen ersetzen die ersten; ohne Grenzen steht wieder alles
	// wie vorher da.
	out, err = withLimits(out, Limits{CPUPriority: "high"}, true)
	if err != nil {
		t.Fatal(err)
	}
	if web = service(t, out, "web"); web["cpu_shares"] != 8192 || web["cpus"] != nil || web["cpu_quota"] != 50000 {
		t.Errorf("nur Priorität: %v", web)
	}
	out, err = withLimits(out, Limits{}, true)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(out), limitsKey) || !strings.Contains(string(out), "# Kommentar bleibt") {
		t.Errorf("Rest:\n%s", out)
	}
	for _, name := range []string{"web", "db"} {
		want, _ := json.Marshal(service(t, raw, name))
		if got, _ := json.Marshal(service(t, out, name)); string(got) != string(want) {
			t.Errorf("%s: %s, want %s", name, got, want)
		}
	}
}

func TestWithLimitsJSON(t *testing.T) {
	raw := []byte(`{"name":"oraos-x","services":{"web":{"image":"nginx:1.27","ports":[{"target":80}]}}}`)
	out, err := withLimits(raw, Limits{CPULimit: 50, MemoryMiB: 64}, true)
	if err != nil {
		t.Fatal(err)
	}
	var doc map[string]any
	if err := json.Unmarshal(out, &doc); err != nil {
		t.Fatalf("kein JSON mehr: %v\n%s", err, out)
	}
	if web := service(t, out, "web"); web["cpus"] != "0.5" || web["mem_limit"] != "64m" {
		t.Errorf("web = %v", web)
	}
	if l := readLimits(out); l != (Limits{CPULimit: 50, MemoryMiB: 64}) {
		t.Errorf("Limits = %+v", l)
	}
}

func TestWithLimitsCores(t *testing.T) {
	out, err := withLimits([]byte("services: {a: {image: x}}\n"), Limits{CPULimit: maxCPULimit}, true)
	if err != nil {
		t.Fatal(err)
	}
	var cpus int
	if err := json.Unmarshal([]byte(service(t, out, "a")["cpus"].(string)), &cpus); err != nil || cpus != runtime.NumCPU() {
		t.Errorf("cpus = %d (%v), Rechner hat %d", cpus, err, runtime.NumCPU())
	}
}

// Eine fremde Sicherung darf über die Vermerke nichts anderes ändern.
func TestWithLimitsForeignMarker(t *testing.T) {
	for name, raw := range map[string]string{
		"andere Angaben": "services:\n  a:\n    image: x\n    read_only: true\n    x-oraos-limits:\n      set: [read_only, image, cpus]\n      keep: {privileged: true, cpus: {a: 1}}\n",
		"falsche Form":   "services:\n  a:\n    image: x\n    read_only: true\n    x-oraos-limits: [1, 2]\nx-oraos-limits: 5\n",
	} {
		t.Run(name, func(t *testing.T) {
			out, err := withLimits([]byte(raw), Limits{MemoryMiB: 64}, true)
			if err != nil {
				t.Fatal(err)
			}
			a := service(t, out, "a")
			if a["image"] != "x" || a["read_only"] != true || a["privileged"] != nil || a["mem_limit"] != "64m" {
				t.Errorf("a = %v", a)
			}
		})
	}
	for _, raw := range []string{
		"x-oraos-limits: {cpuLimit: 1}\n", "x-oraos-limits: {cpuPriority: sofort}\n", "x-oraos-limits: {memoryMiB: -5}\n", "x-oraos-limits: [",
	} {
		if l := readLimits([]byte(raw)); l != (Limits{}) {
			t.Errorf("%s → %+v", raw, l)
		}
	}
}

func TestWithLimitsRefused(t *testing.T) {
	for name, raw := range map[string]string{
		"Vorlage": "x-a: &a {image: x}\nservices:\n  a:\n    <<: *a\n",
		"Verweis": "x-a: &a {image: x}\nservices:\n  a: *a\n",
		"kaputt":  "services: [",
		"Liste":   "- a\n",
	} {
		if _, err := withLimits([]byte(raw), Limits{CPULimit: 50}, true); err == nil {
			t.Errorf("%s: angenommen", name)
		}
	}
}

func TestSetLimits(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	e.mustDone(t)(e.s.InstallCustom(ctx, admin, CustomInput{Name: "seite", Compose: customCompose, Pool: "tank"}))
	before := composeFile(t, e, "seite")

	if _, err := e.s.SetLimits(ctx, user, "seite", Limits{CPULimit: 50}); status(err) != 403 {
		t.Errorf("Benutzer darf begrenzen: %v", err)
	}
	if _, err := e.s.SetLimits(ctx, admin, "gibtsnicht", Limits{CPULimit: 50}); status(err) != 404 {
		t.Errorf("unbekannte App: %v", err)
	}
	for _, l := range []Limits{{CPULimit: 9}, {CPULimit: -1}, {CPULimit: maxCPULimit + 1}, {MemoryMiB: 31}, {MemoryMiB: maxMemoryMiB + 1}, {CPUPriority: "sofort"}} {
		if _, err := e.s.SetLimits(ctx, admin, "seite", l); status(err) != 400 {
			t.Errorf("%+v: %v", l, err)
		}
	}

	want := Limits{CPULimit: 50, MemoryMiB: 128, CPUPriority: "low"}
	e.mustDone(t)(e.s.SetLimits(ctx, admin, "seite", want))
	if a := e.app(t, "seite"); a.State != StateRunning || a.Limits != want {
		t.Fatalf("App = %+v", a)
	}
	// Die Compose-Datei des Benutzers bleibt, wie er sie geschrieben hat.
	if cfg, err := e.s.Config(ctx, admin, "seite"); err != nil || cfg.Compose != customCompose {
		t.Errorf("Config = %+v (%v)", cfg, err)
	}

	// Bearbeiten und Aktualisieren behalten die Grenzen.
	changed := strings.Replace(customCompose, "8099:80", "8100:80", 1)
	e.mustDone(t)(e.s.EditCompose(ctx, admin, "seite", ComposeInput{Compose: changed}))
	if web := service(t, []byte(composeFile(t, e, "seite")), "web"); e.app(t, "seite").Limits != want || web["mem_limit"] != "128m" {
		t.Errorf("nach Bearbeiten: %v", web)
	}
	e.mustDone(t)(e.s.Action(ctx, admin, "seite", "update"))
	if got := e.app(t, "seite").Limits; got != want {
		t.Errorf("nach Aktualisieren: %+v", got)
	}

	// Schlägt das Starten fehl, gilt der alte Stand weiter.
	e.run.set("up", true)
	if job := e.finish(t)(e.s.SetLimits(ctx, admin, "seite", Limits{CPULimit: 20})); job.State == store.JobDone {
		t.Errorf("Auftrag = %+v", job)
	}
	e.run.set("up", false)
	if got := e.app(t, "seite").Limits; got != want {
		t.Errorf("nach Fehler: %+v", got)
	}

	// Eine angehaltene App bleibt angehalten.
	e.mustDone(t)(e.s.Action(ctx, admin, "seite", "stop"))
	e.mustDone(t)(e.s.EditCompose(ctx, admin, "seite", ComposeInput{Compose: customCompose}))
	e.mustDone(t)(e.s.Action(ctx, admin, "seite", "stop"))
	e.mustDone(t)(e.s.SetLimits(ctx, admin, "seite", Limits{}))
	if a := e.app(t, "seite"); a.State != StateStopped || a.Limits != (Limits{}) {
		t.Errorf("angehaltene App = %+v", a)
	}
	if got := composeFile(t, e, "seite"); strings.Contains(got, limitsKey) || strings.Contains(got, "mem_limit") {
		t.Errorf("Rest:\n%s\nvorher:\n%s", got, before)
	}
}

func TestSetLimitsCatalog(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	e.mustDone(t)(e.s.Install(ctx, admin, InstallInput{CatalogID: "nextcloud", Pool: "tank", Settings: settingsFor["nextcloud"]}))
	before := composeFile(t, e, "nextcloud")
	want := Limits{MemoryMiB: 1024, CPUPriority: "high"}
	e.mustDone(t)(e.s.SetLimits(ctx, admin, "nextcloud", want))

	cfg, err := e.s.Config(ctx, admin, "nextcloud")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(cfg.Compose, limitsKey) || strings.Contains(cfg.Compose, "mem_limit") {
		t.Errorf("Vermerke im Bearbeiten-Text:\n%s", cfg.Compose)
	}
	for _, p := range cfg.Ports {
		if p.Web {
			e.mustDone(t)(e.s.EditSettings(ctx, admin, "nextcloud", SettingsInput{Ports: map[string]int{p.Name: 18080}}))
		}
	}
	if got := e.app(t, "nextcloud").Limits; got != want {
		t.Errorf("nach Einstellungen: %+v", got)
	}
	e.mustDone(t)(e.s.Action(ctx, admin, "nextcloud", "update"))
	if got := e.app(t, "nextcloud").Limits; got != want {
		t.Errorf("nach Aktualisieren: %+v", got)
	}
	e.mustDone(t)(e.s.SetLimits(ctx, admin, "nextcloud", Limits{}))
	var a, b any
	if yaml.Unmarshal([]byte(before), &a) != nil || yaml.Unmarshal([]byte(composeFile(t, e, "nextcloud")), &b) != nil {
		t.Fatal("unlesbar")
	}
	x, _ := json.Marshal(a)
	if y, _ := json.Marshal(b); string(x) != string(y) {
		t.Errorf("Stand ohne Grenzen weicht ab:\n%s\n%s", x, y)
	}
}
