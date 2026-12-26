package apps

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"gopkg.in/yaml.v3"
)

// MaxComposeSize begrenzt eigene Compose-Dateien.
const MaxComposeSize = 64 << 10

// ComposeError ist ein Verstoß gegen die App-Regeln. Die Meldung ist für
// Menschen gedacht und enthält nie Werte (Passwörter!) aus der Datei.
type ComposeError struct {
	Msg string
	// Bei „docker compose config“ nur die erkannte Klasse und den Status behalten.
	issueCode string
	exitCode  int
}

func (e *ComposeError) Error() string { return e.Msg }

func composeErr(format string, a ...any) error {
	return &ComposeError{Msg: fmt.Sprintf(format, a...)}
}

// Precheck ist die erste Stufe: die Datei so, wie sie geschrieben wurde.
// Verboten ist alles, was andere Dateien nachlädt oder Images baut.
func Precheck(raw []byte) error {
	if len(raw) > MaxComposeSize {
		return composeErr("Die Compose-Datei ist zu groß (höchstens 64 KB).")
	}
	var doc map[string]any
	if err := yaml.Unmarshal(raw, &doc); err != nil {
		return composeErr("Die Compose-Datei ist kein gültiges YAML.")
	}
	if doc == nil {
		return composeErr("Die Compose-Datei ist leer.")
	}
	for k := range doc {
		switch {
		case strings.HasPrefix(k, "x-"):
		case slices.Contains([]string{"name", "version", "services", "networks", "volumes", "secrets", "configs"}, k):
		default:
			return composeErr("„%s“ wird aus Sicherheitsgründen nicht unterstützt.", k)
		}
	}
	services, ok := doc["services"].(map[string]any)
	if !ok || len(services) == 0 {
		return composeErr("Die Compose-Datei enthält keine Dienste (services).")
	}
	if len(services) > 20 {
		return composeErr("Zu viele Dienste (höchstens 20).")
	}
	for name, v := range services {
		svc, ok := v.(map[string]any)
		if !ok {
			return composeErr("Dienst „%s“ ist ungültig.", safeName(name))
		}
		for _, k := range []string{"build", "extends", "develop", "provider", "label_file", "use_api_socket"} {
			if _, ok := svc[k]; ok {
				return composeErr("Dienst „%s“: „%s“ wird aus Sicherheitsgründen nicht unterstützt.", safeName(name), k)
			}
		}
		if img, _ := svc["image"].(string); img == "" {
			return composeErr("Dienst „%s“ braucht ein Image.", safeName(name))
		}
	}
	// env_file nur als Datei neben der Compose-Datei (legt oraOS selbst an).
	if _, err := EnvFiles(raw); err != nil {
		return err
	}
	return nil
}

// Policy beschreibt, was eine App darf.
type Policy struct {
	Project     string   // oraos-<id>
	Dir         string   // Projektordner (für relative Pfade)
	Roots       []string // erlaubte Host-Ordner für Bind-Mounts
	Devices     []string // von orad eingetragene Geräte (Host-Seite)
	HostNetwork bool     // network_mode: host erlaubt
	NetAdmin    bool     // cap_add: NET_ADMIN erlaubt (Katalog-Freigabe)
	// Custom: eigene App aus dem Netz. Erlaubt zusätzlich network_mode: host,
	// NET_ADMIN, freie Container-/Netzwerknamen (außer oraos-…), externe
	// Netzwerke und übliche Geräte (Grafik, USB-Seriell, Ton, Kamera, tun).
	Custom bool
	// Shared sind die Hauptordner aus „Dateien“ (Pfade auf dem Rechner).
	// Ordner darin sind erlaubt, solange sie keine App-Daten berühren.
	Shared []string
	// Deny sind Ordner mit Daten von Apps und oraOS (nie über Shared).
	Deny []string
}

// Allowed prüft, ob ein Ordner auf dem Rechner eingebunden werden darf:
// in den eigenen Wurzeln oder in einem Hauptordner aus „Dateien“, ohne
// Daten von Apps zu berühren.
func (pol Policy) Allowed(src string) bool {
	if AllowedHostPath(src, pol.Roots) {
		return true
	}
	if !AllowedHostPath(src, pol.Shared) {
		return false
	}
	return !Overlaps(src, pol.Deny)
}

// Overlaps meldet, ob p in einem der Ordner liegt oder einen davon enthält
// (auch nach Auflösen symbolischer Links).
func Overlaps(p string, dirs []string) bool {
	p = filepath.Clean(p)
	rp := resolveExisting(p)
	for _, d := range dirs {
		if !filepath.IsAbs(d) {
			continue
		}
		d = filepath.Clean(d)
		rd := resolveExisting(d)
		if within(p, d) || within(d, p) || within(rp, rd) || within(rd, rp) {
			return true
		}
	}
	return false
}

// PortUse ist ein veröffentlichter Port.
type PortUse struct {
	Port  int
	Proto string
}

func (p PortUse) String() string { return strconv.Itoa(p.Port) + "/" + p.Proto }

// Checked ist das Ergebnis der Prüfung.
type Checked struct {
	Ports  []PortUse
	Images []string
}

// Erlaubte Dienst-Schlüssel ohne eigene Prüfung.
var plainKeys = map[string]bool{
	"image": true, "command": true, "entrypoint": true, "environment": true, "expose": true,
	"restart": true, "depends_on": true, "healthcheck": true, "networks": true, "links": true,
	"tmpfs": true, "cap_drop": true, "ulimits": true, "user": true, "working_dir": true,
	"hostname": true, "domainname": true, "dns": true, "dns_opt": true, "dns_search": true,
	"extra_hosts": true, "stop_signal": true, "stop_grace_period": true, "shm_size": true,
	"mem_limit": true, "mem_reservation": true, "mem_swappiness": true, "memswap_limit": true,
	"cpus": true, "cpu_count": true, "cpu_percent": true, "cpu_shares": true, "cpu_quota": true,
	"cpu_period": true, "cpu_rt_runtime": true, "cpu_rt_period": true, "cpuset": true,
	"pids_limit": true, "oom_kill_disable": true, "oom_score_adj": true, "init": true,
	"read_only": true, "stdin_open": true, "tty": true, "platform": true, "pull_policy": true,
	"mac_address": true, "group_add": true, "profiles": true, "scale": true, "annotations": true,
	"attach": true, "secrets": true, "configs": true, "stop_timeout": true,
}

// Ausdrücklich verbotene Dienst-Schlüssel.
var forbiddenKeys = []string{
	"device_cgroup_rules", "cgroup_parent", "gpus", "credential_spec", "external_links",
	"storage_opt", "blkio_config", "isolation", "use_api_socket", "label_file", "post_start",
	"pre_stop", "env_file", "build", "develop", "extends", "provider", "models",
}

// Zusätzliche Rechte (capabilities), die eine App bekommen darf.
var allowedCaps = []string{
	"AUDIT_WRITE", "CHOWN", "DAC_OVERRIDE", "FOWNER", "FSETID", "KILL", "MKNOD",
	"NET_BIND_SERVICE", "NET_RAW", "SETFCAP", "SETGID", "SETPCAP", "SETUID", "SYS_CHROOT",
	"NET_BROADCAST", "SYS_NICE", "IPC_LOCK", "WAKE_ALARM",
}

// CheckConfig ist die zweite Stufe: die von docker compose config
// aufgelöste Datei (JSON). Kurz- und Langform werden beide verstanden.
func CheckConfig(cfgJSON []byte, pol Policy) (Checked, error) {
	var res Checked
	var doc map[string]any
	if err := json.Unmarshal(cfgJSON, &doc); err != nil {
		return res, composeErr("Die Compose-Datei konnte nicht gelesen werden.")
	}
	for k, v := range doc {
		switch {
		case strings.HasPrefix(k, "x-"), k == "name", k == "version":
		case k == "services":
		case k == "volumes":
			if err := checkTopLevel("Speicher", k, v, pol, []string{"", "local"}); err != nil {
				return res, err
			}
		case k == "networks":
			if err := checkTopLevel("Netzwerk", k, v, pol, []string{"", "bridge"}); err != nil {
				return res, err
			}
		case k == "secrets" || k == "configs":
			if err := checkSecrets(k, v); err != nil {
				return res, err
			}
		default:
			return res, composeErr("„%s“ wird aus Sicherheitsgründen nicht unterstützt.", k)
		}
	}
	services, ok := doc["services"].(map[string]any)
	if !ok || len(services) == 0 {
		return res, composeErr("Die Compose-Datei enthält keine Dienste (services).")
	}
	for _, name := range sortedKeys(services) {
		svc, ok := services[name].(map[string]any)
		if !ok {
			return res, composeErr("Dienst „%s“ ist ungültig.", safeName(name))
		}
		if err := checkService(safeName(name), svc, pol, &res); err != nil {
			return res, err
		}
	}
	return res, nil
}

func checkService(name string, svc map[string]any, pol Policy, res *Checked) error {
	fail := func(format string, a ...any) error {
		return composeErr("Dienst „"+name+"“: "+format, a...)
	}
	for _, k := range sortedKeys(svc) {
		v := svc[k]
		if v == nil || strings.HasPrefix(k, "x-") || plainKeys[k] {
			if k == "image" {
				img, _ := v.(string)
				if img == "" {
					return fail("Es fehlt ein Image.")
				}
				res.Images = append(res.Images, img)
			}
			continue
		}
		if slices.Contains(forbiddenKeys, k) {
			return fail("„%s“ wird aus Sicherheitsgründen nicht unterstützt.", k)
		}
		switch k {
		case "privileged":
			if b, _ := v.(bool); b {
				return fail("„privileged“ ist verboten.")
			}
		case "pid", "ipc", "uts", "cgroup", "userns_mode":
			s := str(v)
			if s == "host" || strings.HasPrefix(s, "container:") {
				return fail("„%s: %s“ ist verboten.", k, safeName(s))
			}
		case "network_mode":
			s := str(v)
			switch {
			case s == "" || s == "bridge" || s == "none" || strings.HasPrefix(s, "service:"):
			case s == "host" && (pol.HostNetwork || pol.Custom):
			default:
				return fail("Dieses Netzwerk (network_mode) ist nicht erlaubt.")
			}
		case "security_opt":
			for _, o := range strList(v) {
				if !strings.HasPrefix(o, "no-new-privileges") {
					return fail("Diese Sicherheitsoption (security_opt) ist nicht erlaubt.")
				}
			}
		case "cap_add":
			for _, c := range strList(v) {
				c = strings.TrimPrefix(strings.ToUpper(strings.TrimSpace(c)), "CAP_")
				if !slices.Contains(allowedCaps, c) && !((pol.Custom || pol.NetAdmin) && slices.Contains(customCaps, c)) {
					return fail("Das Recht „%s“ (cap_add) ist nicht erlaubt.", safeName(c))
				}
			}
		case "sysctls":
			for _, s := range sysctlKeys(v) {
				if !strings.HasPrefix(s, "net.") {
					return fail("Die Systemeinstellung „%s“ (sysctls) ist nicht erlaubt.", safeName(s))
				}
			}
		case "runtime":
			if s := str(v); s != "" && s != "runc" {
				return fail("Diese Laufzeit (runtime) ist nicht erlaubt.")
			}
		case "logging":
			m, _ := v.(map[string]any)
			if d := str(m["driver"]); !slices.Contains([]string{"", "json-file", "local", "none", "journald"}, d) {
				return fail("Dieser Protokoll-Treiber ist nicht erlaubt.")
			}
		case "deploy":
			if err := checkDeploy(v); err != nil {
				return fail("%s", err.Error())
			}
		case "container_name":
			s := str(v)
			if pol.Custom {
				if err := customName(s, pol.Project); err != nil {
					return fail("%s", err.Error())
				}
			} else if s != pol.Project && !strings.HasPrefix(s, pol.Project+"-") {
				return fail("Der Container-Name muss mit „%s“ beginnen.", pol.Project)
			}
		case "labels":
			for _, l := range labelKeys(v) {
				if strings.HasPrefix(l, "com.docker.") {
					return fail("Diese Beschriftung (labels) ist nicht erlaubt.")
				}
			}
		case "devices":
			for _, d := range deviceSources(v) {
				if !slices.Contains(pol.Devices, d) && !(pol.Custom && safeDevice(d)) {
					if pol.Custom {
						return fail("Das Gerät „%s“ ist nicht erlaubt (erlaubt: /dev/dri, /dev/ttyUSB…, /dev/ttyACM…, /dev/serial, /dev/bus/usb, /dev/snd, /dev/video…, /dev/net/tun).", safeName(d))
					}
					return fail("Geräte (devices) dürfen nur von oraOS eingetragen werden.")
				}
			}
		case "volumes":
			list, _ := v.([]any)
			for _, item := range list {
				if err := checkVolume(item, pol); err != nil {
					return fail("%s", err.Error())
				}
			}
		case "volumes_from":
			for _, s := range strList(v) {
				if strings.HasPrefix(s, "container:") {
					return fail("„volumes_from: container:…“ ist nicht erlaubt.")
				}
			}
		case "ports":
			if (pol.HostNetwork || pol.Custom) && str(svc["network_mode"]) == "host" {
				if list, _ := v.([]any); len(list) > 0 {
					return fail("Mit network_mode host sind keine Ports erlaubt.")
				}
			}
			ports, err := parsePorts(v)
			if err != nil {
				return fail("%s", err.Error())
			}
			res.Ports = append(res.Ports, ports...)
		default:
			return fail("„%s“ wird aus Sicherheitsgründen nicht unterstützt.", safeName(k))
		}
	}
	return nil
}

func checkDeploy(v any) error {
	m, _ := v.(map[string]any)
	res, _ := m["resources"].(map[string]any)
	for _, part := range []string{"reservations", "limits"} {
		p, _ := res[part].(map[string]any)
		for _, k := range []string{"devices", "generic_resources"} {
			if x, ok := p[k]; ok && x != nil {
				return fmt.Errorf("Geräte-Reservierungen (deploy) sind nicht erlaubt.")
			}
		}
	}
	return nil
}

func checkVolume(item any, pol Policy) error {
	var typ, src string
	propagation := ""
	readOnly := false
	switch x := item.(type) {
	case string:
		parts := strings.Split(x, ":")
		if len(parts) == 1 {
			return nil // anonymes Volume
		}
		src = parts[0]
		if strings.HasPrefix(src, "/") || strings.HasPrefix(src, ".") || strings.HasPrefix(src, "~") {
			typ = "bind"
		} else {
			typ = "volume"
		}
		if len(parts) > 2 {
			for _, o := range strings.Split(parts[2], ",") {
				if strings.Contains(o, "shared") || strings.Contains(o, "slave") {
					propagation = o
				}
				if o == "ro" {
					readOnly = true
				}
			}
		}
	case map[string]any:
		typ, src = str(x["type"]), str(x["source"])
		readOnly, _ = x["read_only"].(bool)
		if b, ok := x["bind"].(map[string]any); ok {
			propagation = str(b["propagation"])
		}
	default:
		return fmt.Errorf("Ein Speicher-Eintrag (volumes) ist ungültig.")
	}
	switch typ {
	case "volume", "tmpfs":
		return nil
	case "bind":
	default:
		return fmt.Errorf("Speicher vom Typ „%s“ ist nicht erlaubt.", safeName(typ))
	}
	if propagation != "" && propagation != "rprivate" && propagation != "private" {
		return fmt.Errorf("Diese Mount-Weitergabe (propagation) ist nicht erlaubt.")
	}
	if strings.HasPrefix(src, "~") {
		return fmt.Errorf("Ordner im Benutzerverzeichnis sind nicht erlaubt.")
	}
	if !filepath.IsAbs(src) {
		src = filepath.Join(pol.Dir, src)
	}
	if readOnly && isTimeFile(src) {
		return nil // Zeitzone des Rechners, nur lesend
	}
	if !pol.Allowed(src) {
		return fmt.Errorf("Der Ordner „%s“ ist nicht erlaubt. Erlaubt sind die eigenen Daten der App und Ordner aus „Dateien“, die keine Daten anderer Apps enthalten.", safeName(filepath.Clean(src)))
	}
	return nil
}

// AllowedHostPath prüft, ob p (nach Auflösen symbolischer Links) in einer
// der Wurzeln liegt. Systempfade und der Docker-Socket sind nie erlaubt.
func AllowedHostPath(p string, roots []string) bool {
	p = filepath.Clean(p)
	if !filepath.IsAbs(p) || strings.Contains(p, "docker.sock") {
		return false
	}
	rp := resolveExisting(p)
	for _, r := range roots {
		r = filepath.Clean(r)
		if r == "/" || !filepath.IsAbs(r) {
			continue
		}
		rr := resolveExisting(r)
		if within(rp, rr) && within(p, r) {
			return true
		}
	}
	return false
}

func within(p, root string) bool {
	return p == root || strings.HasPrefix(p, root+"/")
}

// resolveExisting löst symbolische Links für den längsten vorhandenen
// Anfang des Pfads auf; der Rest bleibt, wie er ist.
func resolveExisting(p string) string {
	rest := ""
	cur := p
	for {
		if r, err := filepath.EvalSymlinks(cur); err == nil {
			return filepath.Join(r, rest)
		}
		if _, err := os.Lstat(cur); err == nil {
			// Vorhanden, aber nicht auflösbar (z. B. Schleife): nie erlauben.
			return "/\x00"
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			return p
		}
		rest = filepath.Join(filepath.Base(cur), rest)
		cur = parent
	}
}

func checkTopLevel(what, key string, v any, pol Policy, drivers []string) error {
	m, _ := v.(map[string]any)
	for _, name := range sortedKeys(m) {
		e, _ := m[name].(map[string]any)
		if e == nil {
			continue
		}
		if b, _ := e["external"].(bool); b {
			if !pol.Custom {
				return composeErr("%s „%s“: externe Einträge (external) sind nicht erlaubt.", what, safeName(name))
			}
			n := str(e["name"])
			if n == "" {
				n = name
			}
			if err := customName(n, pol.Project); err != nil {
				return composeErr("%s „%s“: %s", what, safeName(name), err.Error())
			}
			continue
		}
		if !slices.Contains(drivers, str(e["driver"])) {
			return composeErr("%s „%s“: dieser Treiber ist nicht erlaubt.", what, safeName(name))
		}
		if o, ok := e["driver_opts"].(map[string]any); ok && len(o) > 0 {
			return composeErr("%s „%s“: Treiber-Optionen (driver_opts) sind nicht erlaubt.", what, safeName(name))
		}
		if n := str(e["name"]); pol.Custom && n != "" {
			if err := customName(n, pol.Project); err != nil {
				return composeErr("%s „%s“: %s", what, safeName(name), err.Error())
			}
		} else if n != "" && !strings.HasPrefix(n, pol.Project+"_") {
			return composeErr("%s „%s“: der Name muss mit „%s_“ beginnen.", what, safeName(name), pol.Project)
		}
		_ = key
	}
	return nil
}

func checkSecrets(key string, v any) error {
	m, _ := v.(map[string]any)
	for _, name := range sortedKeys(m) {
		e, _ := m[name].(map[string]any)
		for k := range e {
			if k != "content" && k != "environment" && k != "name" {
				return composeErr("„%s“ „%s“: nur content oder environment sind erlaubt.", key, safeName(name))
			}
		}
	}
	return nil
}

// parsePorts liest veröffentlichte Ports (Kurz- und Langform).
func parsePorts(v any) ([]PortUse, error) {
	list, _ := v.([]any)
	var out []PortUse
	bad := fmt.Errorf("Eine Port-Angabe ist ungültig.")
	for _, item := range list {
		switch x := item.(type) {
		case map[string]any:
			proto := str(x["protocol"])
			if proto == "" {
				proto = "tcp"
			}
			pub := str(x["published"])
			if pub == "" {
				continue // zufälliger Port, von Docker vergeben
			}
			ports, err := portRange(pub)
			if err != nil {
				return nil, bad
			}
			for _, p := range ports {
				out = append(out, PortUse{p, proto})
			}
		case string, float64:
			s := str(x)
			proto := "tcp"
			if i := strings.LastIndex(s, "/"); i >= 0 {
				proto, s = s[i+1:], s[:i]
			}
			if proto != "tcp" && proto != "udp" && proto != "sctp" {
				return nil, bad
			}
			// [ip:]host:container – IPv6-Adressen stehen in [ ].
			if strings.HasPrefix(s, "[") {
				if i := strings.Index(s, "]:"); i >= 0 {
					s = s[i+2:]
				}
			}
			parts := strings.Split(s, ":")
			if len(parts) == 1 {
				continue
			}
			host := parts[len(parts)-2]
			if host == "" {
				continue
			}
			ports, err := portRange(host)
			if err != nil {
				return nil, bad
			}
			for _, p := range ports {
				out = append(out, PortUse{p, proto})
			}
		default:
			return nil, bad
		}
	}
	return out, nil
}

func portRange(s string) ([]int, error) {
	lo, hi, isRange := strings.Cut(s, "-")
	a, err := strconv.Atoi(lo)
	if err != nil || !validPort(a) {
		return nil, fmt.Errorf("port")
	}
	if !isRange {
		return []int{a}, nil
	}
	b, err := strconv.Atoi(hi)
	if err != nil || !validPort(b) || b < a || b-a >= 100 {
		return nil, fmt.Errorf("port")
	}
	out := make([]int, 0, b-a+1)
	for p := a; p <= b; p++ {
		out = append(out, p)
	}
	return out, nil
}

func deviceSources(v any) []string {
	list, _ := v.([]any)
	var out []string
	for _, item := range list {
		switch x := item.(type) {
		case string:
			src, _, _ := strings.Cut(x, ":")
			out = append(out, src)
		case map[string]any:
			out = append(out, str(x["source"]))
		default:
			out = append(out, "?")
		}
	}
	return out
}

func sysctlKeys(v any) []string {
	switch x := v.(type) {
	case map[string]any:
		return sortedKeys(x)
	case []any:
		var out []string
		for _, s := range strList(x) {
			k, _, _ := strings.Cut(s, "=")
			out = append(out, strings.TrimSpace(k))
		}
		return out
	}
	return []string{"?"}
}

func labelKeys(v any) []string {
	switch x := v.(type) {
	case map[string]any:
		return sortedKeys(x)
	case []any:
		var out []string
		for _, s := range strList(x) {
			k, _, _ := strings.Cut(s, "=")
			out = append(out, k)
		}
		return out
	}
	return nil
}

func str(v any) string {
	switch x := v.(type) {
	case string:
		return x
	case float64:
		return strconv.FormatFloat(x, 'f', -1, 64)
	case int:
		return strconv.Itoa(x)
	case bool:
		return strconv.FormatBool(x)
	}
	return ""
}

func strList(v any) []string {
	switch x := v.(type) {
	case []any:
		out := make([]string, 0, len(x))
		for _, i := range x {
			out = append(out, str(i))
		}
		return out
	case string:
		return []string{x}
	}
	return nil
}

func sortedKeys[V any](m map[string]V) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	slices.Sort(out)
	return out
}

// safeName kürzt Namen für Meldungen und entfernt Steuerzeichen.
func safeName(s string) string {
	s = strings.Map(func(r rune) rune {
		if r < 0x20 || r == 0x7f {
			return -1
		}
		return r
	}, s)
	if r := []rune(s); len(r) > 60 {
		return string(r[:60]) + "…"
	}
	return s
}
