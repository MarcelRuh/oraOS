package apps

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

func TestEnvFile(t *testing.T) {
	b, err := envFile(map[string]string{"B": "x$y", "A": "1"})
	if err != nil {
		t.Fatal(err)
	}
	s := string(b)
	if !strings.Contains(s, "A='1'\nB='x$y'\n") {
		t.Fatalf("envFile = %q", s)
	}
	for _, bad := range []map[string]string{
		{"A": "it's"}, {"A": "a\nB=1"}, {"1a": "1"}, {"A-B": "1"}, {"A": "x\x7f"},
	} {
		if _, err := envFile(bad); err == nil {
			t.Errorf("envFile(%q) sollte scheitern", bad)
		}
	}
}

func TestExpand(t *testing.T) {
	set := map[string]string{"user": "anna"}
	sec := map[string]string{"db": "S3cr3t"}
	sys := map[string]string{"system.hostname": "oraos"}
	got, err := expand("{{setting:user}}@{{system.hostname}}:{{secret:db}}", set, sec, sys)
	if err != nil || got != "anna@oraos:S3cr3t" {
		t.Fatalf("expand = %q, %v", got, err)
	}
	if _, err := expand("{{secret:fehlt}}", set, sec, sys); err == nil {
		t.Fatal("fehlendes Geheimnis nicht erkannt")
	}
	if _, err := expand("{{system.unbekannt}}", set, sec, sys); err == nil {
		t.Fatal("unbekannter Platzhalter nicht erkannt")
	}
}

func TestLoadSecretsStable(t *testing.T) {
	dir := t.TempDir()
	a, err := loadSecrets(dir, []string{"db", "redis"})
	if err != nil {
		t.Fatal(err)
	}
	if !validSecret(a["db"]) || !validSecret(a["redis"]) || a["db"] == a["redis"] {
		t.Fatalf("Geheimnisse = %v", a)
	}
	b, err := loadSecrets(dir, []string{"db", "redis", "neu"})
	if err != nil {
		t.Fatal(err)
	}
	if a["db"] != b["db"] || a["redis"] != b["redis"] || !validSecret(b["neu"]) {
		t.Fatal("vorhandene Geheimnisse wurden geändert")
	}
	fi, err := os.Stat(filepath.Join(dir, secretsFile))
	if err != nil || fi.Mode().Perm() != 0o600 {
		t.Fatalf("Rechte der Geheimnis-Datei: %v %v", fi.Mode(), err)
	}
	// Ungültige Werte werden ersetzt.
	if err := os.WriteFile(filepath.Join(dir, secretsFile), []byte(`{"db":"kurz"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	c, err := loadSecrets(dir, []string{"db"})
	if err != nil || !validSecret(c["db"]) {
		t.Fatalf("ungültiges Geheimnis nicht ersetzt: %v %v", c, err)
	}
}

func TestLoadSecretsHex(t *testing.T) {
	dir := t.TempDir()
	// Ein altes, alphanumerisches Geheimnis unter einem _hex-Namen wird ersetzt.
	if err := os.WriteFile(filepath.Join(dir, secretsFile), []byte(`{"key_hex":"abcdefghijklmnopqrstuvwxyz012345"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	a, err := loadSecrets(dir, []string{"key_hex", "pw"})
	if err != nil {
		t.Fatal(err)
	}
	if len(a["key_hex"]) != 64 || strings.Trim(a["key_hex"], "0123456789abcdef") != "" {
		t.Fatalf("Hex-Geheimnis = %q", a["key_hex"])
	}
	if !validSecret(a["pw"]) || len(a["pw"]) != secretLength {
		t.Fatalf("normales Geheimnis = %q", a["pw"])
	}
	b, err := loadSecrets(dir, []string{"key_hex", "pw"})
	if err != nil || b["key_hex"] != a["key_hex"] {
		t.Fatal("Hex-Geheimnis nicht stabil")
	}
}

func TestRandomSecret(t *testing.T) {
	s, err := RandomSecret(32)
	if err != nil || len(s) != 32 || !validSecret(s) {
		t.Fatalf("RandomSecret = %q, %v", s, err)
	}
}

func TestAddDevices(t *testing.T) {
	in := []byte("services:\n  app:\n    image: x\n  db:\n    image: y\n")
	out, err := addDevices(in, []string{"/dev/dri"})
	if err != nil {
		t.Fatal(err)
	}
	var doc struct {
		Services map[string]struct {
			Devices []string `yaml:"devices"`
		} `yaml:"services"`
	}
	if err := yaml.Unmarshal(out, &doc); err != nil {
		t.Fatal(err)
	}
	if d := doc.Services["app"].Devices; len(d) != 1 || d[0] != "/dev/dri:/dev/dri" {
		t.Fatalf("devices = %v", d)
	}
	if len(doc.Services["db"].Devices) != 0 {
		t.Fatal("Gerät beim falschen Dienst")
	}
	if same, _ := addDevices(in, nil); string(same) != string(in) {
		t.Fatal("ohne Geräte darf sich nichts ändern")
	}
	if _, err := addDevices([]byte("services:\n  web:\n    image: x\n"), []string{"/dev/dri"}); err == nil {
		t.Fatal("fehlender Dienst app nicht erkannt")
	}
	got := presentDevices([]string{"/dev/a", "/dev/b"}, func(p string) bool { return p == "/dev/b" })
	if len(got) != 1 || got[0] != "/dev/b" {
		t.Fatalf("presentDevices = %v", got)
	}
}
