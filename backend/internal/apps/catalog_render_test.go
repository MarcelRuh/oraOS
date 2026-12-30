package apps

// Prüft für jede Katalog-App, dass Manifest, Platzhalter und Compose-Datei
// zusammenpassen: „docker compose config“ muss sie annehmen, die
// Sicherheitsregeln müssen greifen und genau die zugeteilten Ports belegt sein.

import (
	"context"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"oraos/internal/sysexec"
)

// composeConfigAt lässt docker compose die Datei in dir auflösen – über
// sysexec wie im echten Betrieb (Regel 6: os/exec nur dort).
func composeConfigAt(dir, id string) ([]byte, error) {
	p, err := sysexec.ParseComposeProject("oraos-"+id, dir)
	if err != nil {
		return nil, err
	}
	c, err := sysexec.ComposeConfig(p)
	if err != nil {
		return nil, err
	}
	res, err := sysexec.NewExec(nil).Run(context.Background(), c)
	if err != nil {
		return nil, fmt.Errorf("compose config: %s", shortLine(string(res.Stderr)))
	}
	return res.Stdout, nil
}

// composeProbe prüft mit einer Mini-Datei, ob docker compose nutzbar ist.
func composeProbe(work string) error {
	dir := filepath.Join(work, "apps", "probe")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(dir, "compose.yaml"), []byte("services:\n  probe:\n    image: busybox\n"), 0o600); err != nil {
		return err
	}
	_, err := composeConfigAt(dir, "probe")
	return err
}

func TestCatalogAppsRender(t *testing.T) {
	work := t.TempDir()
	if err := composeProbe(work); err != nil {
		t.Skipf("docker compose fehlt – Render-Prüfung übersprungen (%v)", err)
	}
	cat, err := fs.Sub(embedded, "catalog")
	if err != nil {
		t.Fatal(err)
	}
	ents, err := fs.ReadDir(cat, ".")
	if err != nil {
		t.Fatal(err)
	}
	for i, e := range ents {
		if !e.IsDir() {
			continue
		}
		id := e.Name()
		t.Run(id, func(t *testing.T) {
			t.Parallel() // eigener Ordner und eigene Ports je App
			if err := renderCatalogApp(cat, work, id, 20000+i*10); err != nil {
				t.Error(err)
			}
		})
	}
}

func renderCatalogApp(cat fs.FS, work, id string, base int) error {
	m, err := readApp(cat, id)
	if err != nil {
		return fmt.Errorf("manifest: %w", err)
	}
	if err := checkSettingsDefaults(m); err != nil {
		return err
	}
	dir := filepath.Join(work, "apps", id)
	root := filepath.Join(work, "data", id)
	vars := map[string]string{"TZ": "Europe/Berlin"}
	roots := []string{}
	for _, v := range m.Volumes {
		p := filepath.Join(root, v.Name)
		if err := os.MkdirAll(p, 0o755); err != nil {
			return err
		}
		vars["ORAOS_VOL_"+strings.ToUpper(v.Name)] = p
		roots = append(roots, p)
	}
	ports := map[string]int{}
	for i, p := range m.Ports {
		ports[portKey(p)] = base + i
		vars["ORAOS_PORT_"+strings.ToUpper(p.Name)] = strconv.Itoa(base + i)
	}
	secrets := map[string]string{}
	for _, k := range m.Secrets() {
		secrets[k] = "S3cretValue0123456789abcdef"
		vars["ORAOS_SECRET_"+strings.ToUpper(k)] = secrets[k]
	}
	settings := map[string]string{}
	for _, s := range m.Settings {
		switch {
		case s.Default != "":
			settings[s.Key] = s.Default
		case s.Type == "password":
			settings[s.Key] = "Passw0rdTest123"
		case s.Type == "number":
			settings[s.Key] = "1"
		default:
			settings[s.Key] = "test"
		}
	}
	sys := map[string]string{"system.timezone": "Europe/Berlin", "system.hostname": "oraos", "system.addresses": "192.168.1.10", "system.shareUid": "1000", "system.shareGid": "1000"}
	for _, e := range m.Env {
		v, err := expand(e.Value, settings, secrets, sys)
		if err != nil {
			return err
		}
		vars[e.Name] = v
	}
	compose := m.Compose
	if len(m.Requirements.Devices) > 0 {
		if compose, err = addDevices(compose, m.Requirements.Devices); err != nil {
			return fmt.Errorf("devices: %w", err)
		}
	}
	env, err := envFile(vars)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(dir, ".env"), env, 0o600); err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(dir, "compose.yaml"), compose, 0o600); err != nil {
		return err
	}
	cfg, err := composeConfigAt(dir, id)
	if err != nil {
		return err
	}
	pol := Policy{Project: "oraos-" + id, Dir: dir, Roots: roots, Devices: m.Requirements.Devices, HostNetwork: m.Requirements.HostNetwork, NetAdmin: m.Requirements.NetAdmin}
	chk, err := CheckConfig(cfg, pol)
	if err != nil {
		return fmt.Errorf("check: %w", err)
	}
	if m.Requirements.HostNetwork {
		// Im Host-Netz gibt es keine Portweiterleitung, die man prüfen könnte.
		return nil
	}
	want := map[PortUse]bool{}
	for k, port := range ports {
		want[PortUse{port, protoOf(k)}] = true
	}
	got := map[PortUse]bool{}
	for _, pu := range chk.Ports {
		got[pu] = true
		if !want[pu] {
			return fmt.Errorf("port %s nicht zugeteilt", pu)
		}
	}
	for pu := range want {
		if !got[pu] {
			return fmt.Errorf("port %s ungenutzt", pu)
		}
	}
	return nil
}

func checkSettingsDefaults(m *Manifest) error {
	for _, s := range m.Settings {
		if s.Default != "" {
			if err := checkSettingValue(s, s.Default); err != nil {
				return fmt.Errorf("setting %s: %w", s.Key, err)
			}
		}
	}
	return nil
}
