package apps

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"unicode"

	"gopkg.in/yaml.v3"
)

// overrideFile hält die Änderungen aus dem Formular an einer App aus dem
// Katalog: Containerpfade, zusätzliche Ports, Ordner und Variablen. Sie liegen getrennt von
// der Compose-Datei des Katalogs, damit Updates aus dem Katalog weiter gehen.
const overrideFile = ".oraos-changes.json"

// ExtraPort ist ein zusätzlicher Port: Host-Port → Port im Container.
type ExtraPort struct {
	Container int    `json:"container"`
	Host      int    `json:"host"`
	Protocol  string `json:"protocol"`
}

// ExtraFolder ist ein zusätzlicher Ordner aus „Dateien“ im Container.
type ExtraFolder struct {
	Folder   string `json:"folder"` // Pfad aus „Dateien“, z. B. /DATA/Media
	Path     string `json:"path"`   // Pfad im Container
	ReadOnly bool   `json:"readOnly"`
}

// EnvVar ist eine Umgebungsvariable des Containers. Locked heißt: Den Wert
// setzt oraOS (z. B. ein internes Passwort) – er lässt sich nicht ändern.
type EnvVar struct {
	Key     string `json:"key"`
	Value   string `json:"value"`
	Catalog bool   `json:"catalog,omitempty"`
	Locked  bool   `json:"locked,omitempty"`
}

// ExtraInput ersetzt die zusätzlichen Listen vollständig. Targets und
// DisabledFolders ändern nur die angegebenen Katalogordner.
type ExtraInput struct {
	Targets         map[string]string `json:"targets,omitempty"`
	DisabledFolders map[string]bool   `json:"disabledFolders,omitempty"`
	Ports           []ExtraPort       `json:"ports"`
	Folders         []ExtraFolder     `json:"folders"`
	Env             []EnvVar          `json:"env"`
}

type override struct {
	Targets         map[string]string `json:"targets,omitempty"`
	DisabledFolders map[string]bool   `json:"disabledFolders,omitempty"`
	Emulate         bool              `json:"emulate,omitempty"`
	Ports           []ExtraPort       `json:"ports,omitempty"`
	Folders         []ExtraFolder     `json:"folders,omitempty"`
	Env             map[string]string `json:"env,omitempty"`
}

func (ov *override) empty() bool {
	return ov == nil || (!ov.Emulate && len(ov.Targets) == 0 && len(ov.DisabledFolders) == 0 && len(ov.Ports) == 0 && len(ov.Folders) == 0 && len(ov.Env) == 0)
}

// loadOverride liest die Änderungen einer App (keine Datei: keine Änderungen).
func (s *Service) loadOverride(id string) (*override, error) {
	raw, err := os.ReadFile(filepath.Join(s.Dir, id, overrideFile))
	if errors.Is(err, os.ErrNotExist) {
		return &override{}, nil
	}
	if err != nil {
		return nil, err
	}
	ov := &override{}
	if err := json.Unmarshal(raw, ov); err != nil {
		return nil, fmt.Errorf("%s ist beschädigt: %w", overrideFile, err)
	}
	return ov, nil
}

// saveOverride schreibt die Änderungen einer App (leer: Datei weg).
func (s *Service) saveOverride(id string, ov *override) error {
	p := filepath.Join(s.Dir, id, overrideFile)
	if ov.empty() {
		if err := os.Remove(p); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		return nil
	}
	raw, err := json.MarshalIndent(ov, "", "  ")
	if err != nil {
		return err
	}
	if err := ensureDir(filepath.Join(s.Dir, id), 0o700); err != nil {
		return err
	}
	return writeFileAtomic(p, raw, 0o600)
}

// extraPortMap liefert die zusätzlichen Ports als Einträge für app.Ports.
func (ov *override) extraPortMap() map[string]int {
	out := map[string]int{}
	if ov == nil {
		return out
	}
	for _, p := range ov.Ports {
		out[extraKey(p.Container, p.Protocol)] = p.Host
	}
	return out
}

// catalogEnv liest die Variablen des Dienstes app aus der Compose-Datei
// des Katalogs (Reihenfolge wie in der Datei).
func catalogEnv(compose []byte) []EnvVar {
	var doc yaml.Node
	if err := yaml.Unmarshal(compose, &doc); err != nil || len(doc.Content) == 0 {
		return nil
	}
	env := mapValue(mapValue(mapValue(doc.Content[0], "services"), "app"), "environment")
	var out []EnvVar
	add := func(k, v string) {
		out = append(out, EnvVar{Key: k, Value: v, Catalog: true, Locked: strings.Contains(v, "${")})
	}
	switch {
	case env == nil:
	case env.Kind == yaml.MappingNode:
		for i := 0; i+1 < len(env.Content); i += 2 {
			add(env.Content[i].Value, env.Content[i+1].Value)
		}
	case env.Kind == yaml.SequenceNode:
		for _, n := range env.Content {
			k, v, _ := strings.Cut(n.Value, "=")
			add(k, v)
		}
	}
	return out
}

// Ein Katalogordner kann in weiteren Diensten unter anderen Pfaden
// eingebunden sein. Das Formular zeigt die erste Einbindung (app zuerst).
type catalogMount struct {
	service, name, target string
	node                  *yaml.Node
	volumes, entry        *yaml.Node
	short, readOnly       bool
}

func catalogMounts(services *yaml.Node) ([]catalogMount, map[string]string) {
	var mounts []catalogMount
	defaults := map[string]string{}
	primary := map[string]bool{}
	if services == nil || services.Kind != yaml.MappingNode {
		return nil, defaults
	}
	for i := 0; i+1 < len(services.Content); i += 2 {
		service := services.Content[i].Value
		vols := mapValue(services.Content[i+1], "volumes")
		if vols == nil {
			continue
		}
		for _, n := range vols.Content {
			m := catalogMount{service: service, volumes: vols, entry: n}
			var src string
			switch n.Kind {
			case yaml.ScalarNode:
				parts := strings.SplitN(n.Value, ":", 3)
				if len(parts) == 1 {
					m.target = parts[0]
				} else {
					src, m.target = parts[0], parts[1]
					m.node, m.short = n, true
					m.readOnly = len(parts) == 3 && slices.Contains(strings.Split(parts[2], ","), "ro")
				}
			case yaml.MappingNode:
				if source := mapValue(n, "source"); source != nil {
					src = source.Value
				}
				if flag := mapValue(n, "read_only"); flag != nil {
					m.readOnly = flag.Value != "false"
				}
				m.node = mapValue(n, "target")
				if m.node != nil {
					m.target = m.node.Value
				}
			}
			if m.target == "" {
				continue
			}
			m.target = path.Clean(m.target)
			if name, ok := strings.CutPrefix(src, "${ORAOS_VOL_"); ok && strings.HasSuffix(name, "}") {
				m.name = strings.ToLower(strings.TrimSuffix(name, "}"))
				if defaults[m.name] == "" || service == "app" && !primary[m.name] {
					defaults[m.name] = m.target
					primary[m.name] = service == "app"
				}
			}
			mounts = append(mounts, m)
		}
	}
	return mounts, defaults
}

func catalogVolumes(compose []byte) ([]catalogMount, map[string]string) {
	var doc yaml.Node
	if err := yaml.Unmarshal(compose, &doc); err != nil || len(doc.Content) == 0 {
		return nil, nil
	}
	return catalogMounts(mapValue(doc.Content[0], "services"))
}

func volumeTargets(compose []byte) map[string]string {
	_, defaults := catalogVolumes(compose)
	return defaults
}

// setMountTargets prüft die endgültigen Ziele pro Dienst, auch nach einem
// Katalogupdate. Beim Tauschen zweier Pfade zählt nur der Endzustand.
func setMountTargets(services *yaml.Node, targets map[string]string, disabled map[string]bool) (map[string]bool, map[string]string, error) {
	mounts, defaults := catalogMounts(services)
	used := map[string]map[string]bool{"app": {}}
	applied := map[string]bool{}
	for _, m := range mounts {
		key := FolderKey(m.name)
		if dst, ok := targets[key]; ok && m.name != "" && defaults[m.name] == m.target {
			if err := checkContainerPath(dst); err != nil {
				return nil, nil, err
			}
			m.target = path.Clean(dst)
			if m.short {
				parts := strings.SplitN(m.node.Value, ":", 3)
				parts[1] = m.target
				m.node.Value = strings.Join(parts, ":")
			} else {
				m.node.Value = m.target
			}
			applied[key] = true
		}
		// Eine Abwahl gilt für die gesamte Quelle, auch bei abweichenden
		// Zielen in anderen Diensten. Das Ziel ist danach wieder frei.
		if m.name != "" && disabled[key] {
			m.volumes.Content = slices.DeleteFunc(m.volumes.Content, func(n *yaml.Node) bool { return n == m.entry })
			continue
		}
		if used[m.service] == nil {
			used[m.service] = map[string]bool{}
		}
		if used[m.service][m.target] {
			return nil, nil, occupiedTarget(m.target)
		}
		used[m.service][m.target] = true
	}
	if len(applied) != len(targets) {
		return nil, nil, &InputError{Msg: "Ein geänderter Ordner fehlt in der Compose-Datei der App."}
	}
	return used["app"], defaults, nil
}

func occupiedTarget(p string) error {
	return &InputError{Msg: fmt.Sprintf("Der Pfad %s im Container ist schon belegt.", p)}
}

// checkContainerPath prüft einen Pfad im Container.
func checkContainerPath(p string) error {
	if !strings.HasPrefix(p, "/") || len(p) > 200 || strings.Contains(p+"/", "/../") || strings.ContainsAny(p, ":'\"$\\") ||
		strings.IndexFunc(p, unicode.IsControl) >= 0 || strings.IndexFunc(p, unicode.IsSpace) >= 0 {
		return &InputError{Msg: fmt.Sprintf("„%s“ ist kein gültiger Pfad im Container. Er muss mit / beginnen und darf keine Leerzeichen oder : enthalten.", safeName(p))}
	}
	if path.Clean(p) == "/" {
		return &InputError{Msg: "Ein Ordner kann nicht auf / im Container eingehängt werden."}
	}
	for _, bad := range []string{"/proc", "/sys", "/dev", "/etc", "/bin", "/sbin", "/lib", "/usr", "/boot"} {
		c := path.Clean(p)
		if c == bad || strings.HasPrefix(c, bad+"/") && (bad == "/proc" || bad == "/sys" || bad == "/dev") {
			return &InputError{Msg: fmt.Sprintf("Der Pfad %s im Container ist für Systemdateien reserviert. Bitte einen anderen wählen.", c)}
		}
	}
	return nil
}

// buildOverride prüft die Eingabe aus dem Formular und macht daraus die
// gespeicherten Änderungen.
// pool ist der Speicher der App (für Ordner im eigenen App-Ordner).
func (s *Service) buildOverride(ctx context.Context, m *Manifest, pool string, in *ExtraInput) (*override, error) {
	ov := &override{Env: map[string]string{}}
	if len(in.Ports) > 0 && m.Requirements.HostNetwork {
		return nil, &InputError{Msg: "Diese App nutzt das Netzwerk des Rechners direkt – zusätzliche Ports sind nicht nötig."}
	}
	if len(in.Ports) > 20 || len(in.Folders) > 20 || len(in.Env) > 100 {
		return nil, &InputError{Msg: "Das sind zu viele Einträge."}
	}
	seen := map[string]bool{}
	for _, p := range in.Ports {
		proto := strings.ToLower(strings.TrimSpace(p.Protocol))
		if proto == "" {
			proto = "tcp"
		}
		if proto != "tcp" && proto != "udp" {
			return nil, &InputError{Msg: "Als Protokoll gehen nur TCP und UDP."}
		}
		if !validPort(p.Container) || !validPort(p.Host) {
			return nil, &InputError{Msg: "Ports müssen zwischen 1 und 65535 liegen."}
		}
		k := extraKey(p.Container, proto)
		if seen[k] {
			return nil, &InputError{Msg: fmt.Sprintf("Der Container-Port %d/%s ist doppelt eingetragen.", p.Container, proto)}
		}
		seen[k] = true
		ov.Ports = append(ov.Ports, ExtraPort{Container: p.Container, Host: p.Host, Protocol: proto})
	}
	var doc yaml.Node
	if err := yaml.Unmarshal(m.Compose, &doc); err != nil {
		return nil, err
	}
	if len(doc.Content) == 0 {
		return nil, fmt.Errorf("compose.yaml ist leer")
	}
	services := mapValue(doc.Content[0], "services")
	used, defaults, err := setMountTargets(services, in.Targets, in.DisabledFolders)
	if err != nil {
		return nil, err
	}
	if len(in.Targets) > 0 || len(in.DisabledFolders) > 0 {
		ov.Targets = map[string]string{}
		ov.DisabledFolders = map[string]bool{}
		known := 0
		for _, v := range m.Volumes {
			if v.Certificate || defaults[v.Name] == "" {
				continue
			}
			k := FolderKey(v.Name)
			if dst, ok := in.Targets[k]; ok {
				known++
				if path.Clean(dst) != defaults[v.Name] {
					ov.Targets[k] = path.Clean(dst)
				}
			}
			if disabled, ok := in.DisabledFolders[k]; ok {
				known++
				if disabled {
					ov.DisabledFolders[k] = true
				}
			}
		}
		if known != len(in.Targets)+len(in.DisabledFolders) {
			return nil, &InputError{Msg: "Dieser Ordner gehört nicht zu den einstellbaren Ordnern der App."}
		}
	}
	for _, f := range in.Folders {
		f.Folder, f.Path = strings.TrimSpace(f.Folder), strings.TrimSpace(f.Path)
		if f.Folder == "" || f.Path == "" {
			return nil, &InputError{Msg: "Bei jedem Ordner bitte den Ordner und den Pfad im Container angeben."}
		}
		if !strings.HasPrefix(f.Folder, "/") {
			return nil, &InputError{Msg: "Bitte einen Ordner aus „Dateien“ wählen."}
		}
		f.Folder = path.Clean(f.Folder)
		if err := checkContainerPath(f.Path); err != nil {
			return nil, err
		}
		c := path.Clean(f.Path)
		if used[c] {
			return nil, occupiedTarget(c)
		}
		used[c] = true
		if _, err := s.pickFolder(ctx, m.ID, pool, f.Folder, false); err != nil {
			return nil, err
		}
		ov.Folders = append(ov.Folders, ExtraFolder{Folder: f.Folder, Path: c, ReadOnly: f.ReadOnly})
	}
	base := map[string]EnvVar{}
	for _, e := range catalogEnv(m.Compose) {
		base[e.Key] = e
	}
	for _, e := range in.Env {
		e.Key = strings.TrimSpace(e.Key)
		if e.Key == "" && e.Value == "" {
			continue
		}
		if !envKeyRe.MatchString(e.Key) {
			return nil, &InputError{Msg: fmt.Sprintf("„%s“ ist kein gültiger Variablenname (Buchstaben, Ziffern und _).", safeName(e.Key))}
		}
		if _, dup := ov.Env[e.Key]; dup {
			return nil, &InputError{Msg: fmt.Sprintf("Die Variable %s ist doppelt eingetragen.", e.Key)}
		}
		if len(e.Value) > 4096 || strings.IndexFunc(e.Value, unicode.IsControl) >= 0 {
			return nil, &InputError{Msg: fmt.Sprintf("Der Wert von %s ist zu lang oder enthält Steuerzeichen.", e.Key)}
		}
		if b, ok := base[e.Key]; ok {
			if b.Locked {
				if e.Value != b.Value {
					return nil, &InputError{Msg: fmt.Sprintf("Die Variable %s setzt oraOS selbst – sie lässt sich nicht ändern.", e.Key)}
				}
				continue
			}
			if e.Value == b.Value {
				continue
			}
		}
		ov.Env[e.Key] = e.Value
	}
	if len(ov.Env) == 0 {
		ov.Env = nil
	}
	return ov, nil
}

// applyOverride trägt die Änderungen in die Compose-Datei des Katalogs ein.
// folders sind die Ordner auf dem Rechner (gleiche Reihenfolge wie ov.Folders).
func applyOverride(compose []byte, ov *override, folders []string) ([]byte, error) {
	if ov.empty() {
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
	used, _, err := setMountTargets(services, ov.Targets, ov.DisabledFolders)
	if err != nil {
		return nil, err
	}
	app := mapValue(services, "app")
	if app == nil || app.Kind != yaml.MappingNode {
		return nil, fmt.Errorf("Dienst app fehlt")
	}
	str := func(v string) *yaml.Node { return &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: v} }
	seq := func(key string) *yaml.Node {
		n := mapValue(app, key)
		if n == nil {
			n = &yaml.Node{Kind: yaml.SequenceNode, Tag: "!!seq"}
			app.Content = append(app.Content, str(key), n)
		}
		return n
	}
	if len(ov.Ports) > 0 {
		list := seq("ports")
		for _, p := range ov.Ports {
			list.Content = append(list.Content, str(fmt.Sprintf("%d:%d/%s", p.Host, p.Container, p.Protocol)))
		}
	}
	if len(ov.Folders) > 0 {
		if len(folders) != len(ov.Folders) {
			return nil, fmt.Errorf("Ordner fehlen")
		}
		list := seq("volumes")
		for i, f := range ov.Folders {
			if used[f.Path] {
				return nil, occupiedTarget(f.Path)
			}
			used[f.Path] = true
			v := folders[i] + ":" + f.Path
			if f.ReadOnly {
				v += ":ro"
			}
			list.Content = append(list.Content, str(v))
		}
	}
	if len(ov.Env) > 0 {
		env := mapValue(app, "environment")
		if env == nil {
			env = &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map"}
			app.Content = append(app.Content, str("environment"), env)
		}
		esc := func(v string) string { return strings.ReplaceAll(v, "$", "$$") }
		for _, k := range sortedKeys(ov.Env) {
			val := esc(ov.Env[k])
			switch env.Kind {
			case yaml.MappingNode:
				if n := mapValue(env, k); n != nil {
					n.Kind, n.Tag, n.Value, n.Style = yaml.ScalarNode, "!!str", val, 0
				} else {
					env.Content = append(env.Content, str(k), str(val))
				}
			case yaml.SequenceNode:
				kept := env.Content[:0]
				for _, n := range env.Content {
					if name, _, _ := strings.Cut(n.Value, "="); name != k {
						kept = append(kept, n)
					}
				}
				env.Content = append(kept, str(k+"="+val))
			default:
				return nil, fmt.Errorf("environment hat ein unbekanntes Format")
			}
		}
	}
	var out bytes.Buffer
	enc := yaml.NewEncoder(&out)
	enc.SetIndent(2)
	if err := enc.Encode(&doc); err != nil {
		return nil, err
	}
	return out.Bytes(), enc.Close()
}

// specOf liefert die Änderungen aus dem Formular und die Variablen für die
// Anzeige (Katalog plus Änderungen).
func specOf(m *Manifest, ov *override) ([]ExtraPort, []ExtraFolder, []EnvVar) {
	ports := append([]ExtraPort{}, ov.Ports...)
	folders := append([]ExtraFolder{}, ov.Folders...)
	env := []EnvVar{}
	done := map[string]bool{}
	for _, e := range catalogEnv(m.Compose) {
		if v, ok := ov.Env[e.Key]; ok && !e.Locked {
			e.Value = v
		}
		done[e.Key] = true
		env = append(env, e)
	}
	for _, k := range sortedKeys(ov.Env) {
		if !done[k] {
			env = append(env, EnvVar{Key: k, Value: ov.Env[k]})
		}
	}
	return ports, folders, env
}
