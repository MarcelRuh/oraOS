package apps

import (
	"bytes"
	"encoding/json"
	"fmt"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"gopkg.in/yaml.v3"

	"oraos/internal/mdraid"
)

// Eigene Compose-Dateien aus dem Netz (Projektseiten, CasaOS, Portainer)
// sollen ohne Umschreiben laufen. Dazu werden sie in drei Schritten
// angenommen:
//
//  1. Precheck: nichts, was Images baut oder fremde Dateien nachlädt.
//     env_file ist erlaubt, wenn es auf eine Datei im Projektordner zeigt –
//     oraOS legt sie mit den Variablen aus dem Feld „.env“ an.
//  2. docker compose config löst Variablen, env_file und relative Pfade auf.
//  3. NormalizeCustom biegt Ordner, die außerhalb der App-Daten liegen, in
//     den AppData-Ordner der App um (z. B. ./config oder /DATA/AppData/x/…).
//     Systemordner und der Docker-Socket bleiben verboten.
//
// Danach prüft CheckConfig (mit Policy.Custom) das Ergebnis wie bisher.

// MaxEnvSize begrenzt den Inhalt des Felds „.env“.
const MaxEnvSize = 32 << 10

// envKeyRe prüft Variablennamen in .env-Dateien (wie docker compose).
var envKeyRe = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]{0,63}$`)

// envFileNameRe: env_file darf nur eine Datei direkt im Projektordner sein –
// „.env“, „.env.<x>“ oder „<name>.env“, damit sie nie eine andere Datei dort trifft.
var envFileNameRe = regexp.MustCompile(`^(\.env(\.[A-Za-z0-9_-]{1,32})?|[A-Za-z0-9_][A-Za-z0-9._-]{0,59}\.env)$`)

// containerNameRe ist das Format von Docker für Container-Namen.
var containerNameRe = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_.-]{0,127}$`)

// customCaps sind zusätzliche Rechte nur für eigene Apps (VPN, DNS/DHCP).
var customCaps = []string{"NET_ADMIN"}

// timeFiles dürfen (nur lesend) in jede App: Zeitzone des Rechners.
var timeFiles = []string{"/etc/localtime", "/etc/timezone", "/usr/share/zoneinfo"}

// blockedRoots sind Systemordner, die eine App nie bekommt – auch nicht
// umgebogen, denn ohne sie würde die App nicht wie gedacht laufen.
var blockedRoots = []string{
	"/bin", "/boot", "/dev", "/etc", "/lib", "/lib32", "/lib64", "/libx32", "/proc",
	"/root", "/run", "/sbin", "/sys", "/usr", "/var/run", "/var/lib", "/var/log",
}

// AppDataDir ist der AppData-Ordner auf der Systemplatte – derselbe Ort wie
// bei CasaOS/ZimaOS, damit übliche Vorlagen passen. Pfade darunter landen bei
// eigenen Apps im Datenordner der App.
const AppDataDir = "/DATA/AppData"

const casaAppData = AppDataDir

// safeDevice meldet Geräte, die eigene Apps nutzen dürfen (Grafik für
// Videoumwandlung, USB-Sticks für Smart Home, Ton, Kameras, VPN).
func safeDevice(d string) bool {
	d = filepath.Clean(d)
	if d == "/dev/net/tun" || d == "/dev/snd" || d == "/dev/dri" || d == "/dev/bus/usb" || d == "/dev/serial" {
		return true
	}
	for _, p := range []string{"/dev/dri/", "/dev/ttyUSB", "/dev/ttyACM", "/dev/serial/", "/dev/bus/usb/", "/dev/snd/", "/dev/video", "/dev/hidraw"} {
		if strings.HasPrefix(d, p) && len(d) > len(p) && !strings.Contains(d[len(p):], "..") {
			return true
		}
	}
	return false
}

func isTimeFile(p string) bool {
	p = filepath.Clean(p)
	for _, t := range timeFiles {
		if within(p, t) {
			return true
		}
	}
	return false
}

func blockedPath(p string) bool {
	p = filepath.Clean(p)
	if p == "/" || strings.Contains(p, "docker.sock") {
		return true
	}
	for _, b := range blockedRoots {
		if within(p, b) {
			return true
		}
	}
	return false
}

// EnvFiles liefert die Dateinamen aller env_file-Einträge (sortiert, ohne
// Doppelte). Erlaubt sind nur Dateien direkt im Projektordner.
func EnvFiles(raw []byte) ([]string, error) {
	var doc map[string]any
	if err := yaml.Unmarshal(raw, &doc); err != nil {
		return nil, composeErr("Die Compose-Datei ist kein gültiges YAML.")
	}
	services, _ := doc["services"].(map[string]any)
	seen := map[string]bool{}
	for _, name := range sortedKeys(services) {
		svc, _ := services[name].(map[string]any)
		v, ok := svc["env_file"]
		if !ok || v == nil {
			continue
		}
		var list []any
		switch x := v.(type) {
		case string:
			list = []any{x}
		case []any:
			list = x
		default:
			return nil, composeErr("Dienst „%s“: „env_file“ ist ungültig.", safeName(name))
		}
		for _, item := range list {
			var p string
			switch x := item.(type) {
			case string:
				p = x
			case map[string]any:
				p, _ = x["path"].(string)
			}
			p = strings.TrimPrefix(strings.TrimSpace(p), "./")
			if !envFileNameRe.MatchString(p) || p == "compose.yaml" {
				return nil, composeErr("Dienst „%s“: „env_file“ darf nur eine Datei neben der Compose-Datei sein (z. B. .env).", safeName(name))
			}
			seen[p] = true
		}
	}
	out := make([]string, 0, len(seen))
	for p := range seen {
		out = append(out, p)
	}
	sort.Strings(out)
	return out, nil
}

// ParseEnv liest den Inhalt einer .env-Datei (KEY=wert je Zeile, # für
// Kommentare, Werte wahlweise in "…" oder '…').
func ParseEnv(text string) (map[string]string, error) {
	out := map[string]string{}
	if len(text) > MaxEnvSize {
		return nil, composeErr("Die .env-Angaben sind zu lang (höchstens 32 KB).")
	}
	for i, line := range strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		line = strings.TrimSpace(strings.TrimPrefix(line, "export "))
		k, v, ok := strings.Cut(line, "=")
		k = strings.TrimSpace(k)
		if !ok || !envKeyRe.MatchString(k) {
			return nil, composeErr(".env, Zeile %d: erwartet wird NAME=Wert.", i+1)
		}
		v = strings.TrimSpace(v)
		switch {
		case len(v) >= 2 && v[0] == '"' && v[len(v)-1] == '"':
			v = strings.NewReplacer(`\"`, `"`, `\\`, `\`).Replace(v[1 : len(v)-1])
		case len(v) >= 2 && v[0] == '\'' && v[len(v)-1] == '\'':
			v = v[1 : len(v)-1]
		default:
			if j := strings.Index(v, " #"); j >= 0 {
				v = strings.TrimSpace(v[:j])
			}
		}
		for _, r := range v {
			if r == '\'' || r < 0x20 || r == 0x7f {
				return nil, composeErr(".env, Variable %s: Hochkommas (') und Steuerzeichen sind im Wert nicht erlaubt.", k)
			}
		}
		out[k] = v
		if len(out) > 300 {
			return nil, composeErr("Zu viele Variablen in .env (höchstens 300).")
		}
	}
	return out, nil
}

// Moved ist ein umgebogener Ordner (für Protokoll und Anzeige).
type Moved struct {
	Service string `json:"service"`
	From    string `json:"from"`
	To      string `json:"to"`
}

// NormalizeCustom bereitet die von docker compose config aufgelöste Datei
// (JSON) einer eigenen App vor:
//
//   - Ordner außerhalb der erlaubten Wurzeln wandern in appData (relativ zum
//     Projektordner, unter /DATA/AppData/<app>/… oder per Ordnername),
//   - Zeitzonen-Dateien werden schreibgeschützt eingebunden,
//   - Ports entfallen bei network_mode: host (Docker ignoriert sie dort).
//
// Systemordner und der Docker-Socket führen zu einem Fehler.
func NormalizeCustom(cfgJSON []byte, pol Policy, appData string) ([]byte, []Moved, error) {
	dec := json.NewDecoder(bytes.NewReader(cfgJSON))
	dec.UseNumber()
	var doc map[string]any
	if err := dec.Decode(&doc); err != nil {
		return nil, nil, composeErr("Die Compose-Datei konnte nicht gelesen werden.")
	}
	services, _ := doc["services"].(map[string]any)
	appData = filepath.Clean(appData)
	used := map[string]string{} // Ziel → Quelle
	var moved []Moved
	for _, name := range sortedKeys(services) {
		svc, _ := services[name].(map[string]any)
		if svc == nil {
			continue
		}
		if str(svc["network_mode"]) == "host" {
			delete(svc, "ports")
		}
		list, _ := svc["volumes"].([]any)
		for i, item := range list {
			v, ok := item.(map[string]any)
			if s, isStr := item.(string); isStr {
				v, ok = shortBind(s), true
			}
			if !ok || v == nil || str(v["type"]) != "bind" {
				continue
			}
			list[i] = v
			src := str(v["source"])
			if rest, ok := strings.CutPrefix(src, "~"); ok {
				// Benutzerordner gibt es auf oraOS nicht: Ordnername übernehmen.
				src = filepath.Join(pol.Dir, cleanBase(filepath.Base("/"+rest)))
			}
			if !filepath.IsAbs(src) {
				src = filepath.Join(pol.Dir, src)
			}
			src = filepath.Clean(src)
			switch {
			case isTimeFile(src):
				v["source"], v["read_only"] = src, true
				continue
			case pol.Allowed(src):
				continue
			case mdraid.IsArrayPath(src):
				// Ein fehlendes RAID darf nie durch einen leeren lokalen Ordner ersetzt werden.
				return nil, nil, composeErr("Dienst „%s“: Der gewählte RAID-Ordner ist nicht verfügbar oder geschützt. Bitte das RAID prüfen und einen Ordner aus „Dateien“ wählen.", safeName(name))
			}
			var rel string
			switch {
			case pol.Dir != "" && within(src, filepath.Clean(pol.Dir)):
				rel, _ = filepath.Rel(filepath.Clean(pol.Dir), src)
			case pol.Dir != "" && within(src, filepath.Dir(filepath.Clean(pol.Dir))):
				// „../irgendwas“ neben dem Projektordner
				rel = cleanBase(filepath.Base(src))
			case strings.Contains(src, "docker.sock"):
				return nil, nil, composeErr("Dienst „%s“: Zugriff auf Docker (docker.sock) ist aus Sicherheitsgründen nicht erlaubt.", safeName(name))
			case blockedPath(src):
				return nil, nil, composeErr("Dienst „%s“: Der Systemordner „%s“ darf nicht eingebunden werden.", safeName(name), safeName(src))
			case within(src, casaAppData):
				parts := strings.Split(strings.TrimPrefix(src, casaAppData+"/"), "/")
				if src == casaAppData || len(parts) < 2 {
					rel = "."
				} else {
					rel = filepath.Join(parts[1:]...)
				}
			default:
				rel = cleanBase(filepath.Base(src))
			}
			dst := filepath.Join(appData, rel)
			if rel != "." && !strings.HasPrefix(rel, "..") {
				// Zwei verschiedene Quellen mit gleichem Ordnernamen: hochzählen.
				base := dst
				for n := 2; used[dst] != "" && used[dst] != src; n++ {
					dst = base + "-" + strconv.Itoa(n)
				}
			}
			if !within(dst, appData) {
				return nil, nil, composeErr("Dienst „%s“: Der Ordner „%s“ ist ungültig.", safeName(name), safeName(src))
			}
			used[dst] = src
			v["source"] = dst
			b, _ := v["bind"].(map[string]any)
			if b == nil {
				b = map[string]any{}
			}
			b["create_host_path"] = true
			v["bind"] = b
			list[i] = v
			moved = append(moved, Moved{Service: safeName(name), From: src, To: dst})
		}
	}
	out, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		return nil, nil, composeErr("Die Compose-Datei konnte nicht geschrieben werden.")
	}
	return append(out, '\n'), moved, nil
}

// shortBind wandelt einen Bind-Mount in Kurzform („/a:/b:ro“) in die
// Langform um; andere Einträge (benannte Volumes) liefern nil.
func shortBind(s string) map[string]any {
	parts := strings.Split(s, ":")
	if len(parts) < 2 || !(strings.HasPrefix(parts[0], "/") || strings.HasPrefix(parts[0], ".") || strings.HasPrefix(parts[0], "~")) {
		return nil
	}
	m := map[string]any{"type": "bind", "source": parts[0], "target": parts[1], "bind": map[string]any{"create_host_path": true}}
	if len(parts) > 2 {
		for _, o := range strings.Split(parts[2], ",") {
			if o == "ro" {
				m["read_only"] = true
			}
		}
	}
	return m
}

// cleanBase macht aus einem Ordnernamen einen sicheren Namen.
func cleanBase(b string) string {
	b = strings.Map(func(r rune) rune {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '-', r == '_', r == '.':
			return r
		}
		return '_'
	}, b)
	b = strings.TrimLeft(b, ".")
	if b == "" {
		return "data"
	}
	return path.Clean(b)
}

// customName prüft einen Container- oder Netzwerk-Namen einer eigenen App:
// gültig und nicht im Namensraum anderer oraOS-Apps.
func customName(n, project string) error {
	if !containerNameRe.MatchString(n) {
		return fmt.Errorf("Der Name „%s“ ist ungültig.", safeName(n))
	}
	if strings.HasPrefix(n, "oraos-") && n != project && !strings.HasPrefix(n, project+"-") && !strings.HasPrefix(n, project+"_") {
		return fmt.Errorf("Der Name „%s“ gehört zu einer anderen oraOS-App.", safeName(n))
	}
	return nil
}
