package apps

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math/big"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"syscall"

	"gopkg.in/yaml.v3"
)

const (
	secretsFile  = ".oraos-secrets.json"
	secretLength = 32
	secretChars  = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789"
	// Geheimnisse, deren Name auf hexSuffix endet (z. B. ${ORAOS_SECRET_KEY_HEX}),
	// bestehen aus hexLength Hex-Zeichen – für Apps, die einen Schlüssel im
	// Format von `openssl rand -hex 32` verlangen.
	hexSuffix = "_hex"
	hexLength = 64
	hexChars  = "0123456789abcdef"
)

// RandomSecret erzeugt ein zufälliges Passwort aus Buchstaben und Ziffern.
// In .env-Dateien und Compose-Variablen braucht es so kein Escaping.
func RandomSecret(n int) (string, error) {
	var b strings.Builder
	max := big.NewInt(int64(len(secretChars)))
	for range n {
		i, err := rand.Int(rand.Reader, max)
		if err != nil {
			return "", err
		}
		b.WriteByte(secretChars[i.Int64()])
	}
	return b.String(), nil
}

// randomHex erzeugt n zufällige Hex-Zeichen (Kleinbuchstaben).
func randomHex(n int) (string, error) {
	buf := make([]byte, (n+1)/2)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	return hex.EncodeToString(buf)[:n], nil
}

// newSecret erzeugt ein Geheimnis im passenden Format für seinen Namen.
func newSecret(name string) (string, error) {
	if strings.HasSuffix(name, hexSuffix) {
		return randomHex(hexLength)
	}
	return RandomSecret(secretLength)
}

// loadSecrets liest die gespeicherten Geheimnisse einer App und ergänzt
// fehlende. Sie liegen im Daten-Ordner der App, damit eine Neuinstallation
// mit den alten Daten (z. B. Datenbank-Passwort) weiter funktioniert.
func loadSecrets(dataDir string, names []string) (map[string]string, error) {
	file := filepath.Join(dataDir, secretsFile)
	out := map[string]string{}
	if b, err := os.ReadFile(file); err == nil {
		if err := json.Unmarshal(b, &out); err != nil {
			return nil, fmt.Errorf("%s: %w", file, err)
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	changed := false
	for _, n := range names {
		if v, ok := out[n]; ok && validSecretFor(n, v) {
			continue
		}
		v, err := newSecret(n)
		if err != nil {
			return nil, err
		}
		out[n], changed = v, true
	}
	if changed {
		b, _ := json.MarshalIndent(out, "", "  ")
		if err := writeFileAtomic(file, b, 0o600); err != nil {
			return nil, err
		}
	}
	return out, nil
}

func validSecret(v string) bool {
	return len(v) >= 16 && strings.Trim(v, secretChars) == ""
}

// validSecretFor prüft ein gespeichertes Geheimnis gegen das Format, das sein
// Name verlangt.
func validSecretFor(name, v string) bool {
	if strings.HasSuffix(name, hexSuffix) {
		return len(v) == hexLength && strings.Trim(v, hexChars) == ""
	}
	return validSecret(v)
}

// generatedEnvHeader steht über jeder .env, die oraOS für Katalog-Apps schreibt.
const generatedEnvHeader = "# Von oraOS erzeugt – Änderungen werden überschrieben.\n"

// envFile erzeugt den Inhalt einer .env-Datei. Alle Werte stehen in
// Hochkommas; darin ersetzt docker compose nichts ($ bleibt $).
func envFile(vars map[string]string) ([]byte, error) {
	keys := make([]string, 0, len(vars))
	for k := range vars {
		if !envKeyRe.MatchString(k) {
			return nil, fmt.Errorf("ungültiger Variablenname %q", k)
		}
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var b bytes.Buffer
	b.WriteString(generatedEnvHeader)
	for _, k := range keys {
		v := vars[k]
		for _, r := range v {
			if r == '\'' || r < 0x20 || r == 0x7f {
				return nil, fmt.Errorf("Variable %s enthält ein unerlaubtes Zeichen", k)
			}
		}
		fmt.Fprintf(&b, "%s='%s'\n", k, v)
	}
	return b.Bytes(), nil
}

// expand setzt die Platzhalter {{…}} eines Manifest-Werts ein.
func expand(v string, settings, secrets, system map[string]string) (string, error) {
	var bad error
	out := placeRe.ReplaceAllStringFunc(v, func(m string) string {
		p := placeRe.FindStringSubmatch(m)[1]
		if k, ok := strings.CutPrefix(p, "setting:"); ok {
			return settings[k]
		}
		if k, ok := strings.CutPrefix(p, "secret:"); ok {
			if s, ok := secrets[k]; ok {
				return s
			}
		}
		if s, ok := system[p]; ok {
			return s
		}
		bad = fmt.Errorf("Platzhalter {{%s}} ohne Wert", p)
		return ""
	})
	return out, bad
}

// addDevices trägt Geräte beim Dienst "app" ein (nur vorhandene).
func addDevices(compose []byte, devices []string) ([]byte, error) {
	if len(devices) == 0 {
		return compose, nil
	}
	var doc yaml.Node
	if err := yaml.Unmarshal(compose, &doc); err != nil {
		return nil, err
	}
	if doc.Kind != yaml.DocumentNode || len(doc.Content) == 0 {
		return nil, fmt.Errorf("compose.yaml ist leer")
	}
	services := mapValue(doc.Content[0], "services")
	app := mapValue(services, "app")
	if app == nil || app.Kind != yaml.MappingNode {
		return nil, fmt.Errorf("Dienst app fehlt")
	}
	list := mapValue(app, "devices")
	if list == nil {
		list = &yaml.Node{Kind: yaml.SequenceNode, Tag: "!!seq"}
		app.Content = append(app.Content, &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: "devices"}, list)
	}
	for _, d := range devices {
		list.Content = append(list.Content, &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: d + ":" + d})
	}
	var out bytes.Buffer
	enc := yaml.NewEncoder(&out)
	enc.SetIndent(2)
	if err := enc.Encode(&doc); err != nil {
		return nil, err
	}
	return out.Bytes(), enc.Close()
}

func mapValue(n *yaml.Node, key string) *yaml.Node {
	if n == nil || n.Kind != yaml.MappingNode {
		return nil
	}
	for i := 0; i+1 < len(n.Content); i += 2 {
		if n.Content[i].Value == key {
			return n.Content[i+1]
		}
	}
	return nil
}

// presentDevices liefert die Geräte, die es auf dem Rechner gibt.
func presentDevices(wanted []string, exists func(string) bool) []string {
	var out []string
	for _, d := range wanted {
		if exists(d) {
			out = append(out, d)
		}
	}
	return out
}

func deviceExists(p string) bool {
	_, err := os.Stat(p)
	return err == nil
}

// writeFileAtomic schreibt eine Datei über eine temporäre Datei.
func writeFileAtomic(path string, data []byte, mode os.FileMode) error {
	tmp, err := os.CreateTemp(filepath.Dir(path), ".tmp-*")
	if err != nil {
		return err
	}
	name := tmp.Name()
	defer os.Remove(name)
	if err := tmp.Chmod(mode); err != nil {
		tmp.Close()
		return err
	}
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(name, path)
}

// ensureDir legt einen Ordner an (ohne vorhandene Rechte zu ändern).
func ensureDir(p string, mode os.FileMode) error {
	if fi, err := os.Lstat(p); err == nil {
		if !fi.IsDir() {
			return &os.PathError{Op: "mkdir", Path: p, Err: syscall.ENOTDIR}
		}
		return nil
	}
	if err := os.MkdirAll(p, mode); err != nil {
		return err
	}
	return os.Chmod(p, mode)
}
