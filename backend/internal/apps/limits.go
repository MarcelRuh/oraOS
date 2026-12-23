package apps

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"

	"gopkg.in/yaml.v3"

	"oraos/internal/plans"
	"oraos/internal/store"
	"oraos/internal/svc"
	"oraos/internal/sysexec"
)

// Grenzen für die Leistung einer App. Sie stehen in der compose.yaml der App
// – dem Stand, aus dem Docker die Container anlegt. Damit gelten sie nach
// jedem Neustart, Update und Wiederherstellen weiter und liegen in jeder
// Sicherung. limitsKey hält fest, was oraOS eingetragen und was es dabei
// ersetzt hat; so lässt sich jede Grenze wieder vollständig entfernen.
const (
	limitsKey    = "x-oraos-limits"
	minCPULimit  = 10
	maxCPULimit  = 100_000
	minMemoryMiB = 32
	maxMemoryMiB = 4 << 20
)

// cpuShares sind die Anteile bei voll ausgelastetem Prozessor. Docker rechnet
// sie in ein cgroup-Gewicht um; ohne Angabe gilt 100. Je nach Version wird aus
// 256 ein Gewicht von 10 oder 35, aus 8192 eines von 313 oder 531.
var cpuShares = map[string]int{"low": 256, "high": 8192}

// Limits begrenzt eine App. 0 bzw. "" heißt: keine Vorgabe.
type Limits struct {
	// CPULimit in Prozent eines Kerns (150 = anderthalb Kerne), je Container.
	CPULimit int `json:"cpuLimit"`
	// MemoryMiB ist der höchste Arbeitsspeicher je Container.
	MemoryMiB int `json:"memoryMiB"`
	// CPUPriority ist "", "low" oder "high".
	CPUPriority string `json:"cpuPriority"`
}

func (l Limits) valid() bool {
	return (l.CPULimit == 0 || l.CPULimit >= minCPULimit && l.CPULimit <= maxCPULimit) &&
		(l.MemoryMiB == 0 || l.MemoryMiB >= minMemoryMiB && l.MemoryMiB <= maxMemoryMiB) &&
		(l.CPUPriority == "" || cpuShares[l.CPUPriority] != 0)
}

// Angaben eines Dienstes, die oraOS für die Grenzen anfasst. Nur sie darf
// limitsKey nennen – die Datei kann aus einer fremden Sicherung stammen.
const (
	deployCPU = "deploy.resources.limits.cpus"
	deployMem = "deploy.resources.limits.memory"
	reserved  = "deploy.resources.reservations.memory"
)

var limitPaths = []string{"cpus", "cpu_quota", "cpu_period", deployCPU,
	"mem_limit", "memswap_limit", "mem_reservation", deployMem, reserved, "cpu_shares"}

// limitsOf liest die Grenzen einer App aus ihrer compose.yaml.
func (s *Service) limitsOf(id string) Limits {
	raw, err := os.ReadFile(filepath.Join(s.Dir, id, "compose.yaml"))
	if err != nil {
		return Limits{}
	}
	return readLimits(raw)
}

func readLimits(raw []byte) Limits {
	if !bytes.Contains(raw, []byte(limitsKey)) {
		return Limits{}
	}
	var doc struct {
		Limits struct {
			CPULimit    int    `yaml:"cpuLimit"`
			MemoryMiB   int    `yaml:"memoryMiB"`
			CPUPriority string `yaml:"cpuPriority"`
		} `yaml:"x-oraos-limits"`
	}
	if yaml.Unmarshal(raw, &doc) != nil {
		return Limits{}
	}
	l := Limits(doc.Limits)
	if !l.valid() {
		return Limits{}
	}
	return l
}

// withLimits ersetzt die Grenzen in einer compose.yaml. Mit services = false
// werden sie nur vermerkt und noch bei keinem Dienst eingetragen. Ohne
// frühere und neue Grenzen bleibt die Datei Byte für Byte gleich.
func withLimits(raw []byte, l Limits, services bool) ([]byte, error) {
	if l == (Limits{}) && !bytes.Contains(raw, []byte(limitsKey)) {
		return raw, nil
	}
	bad := composeErr("Die Compose-Datei konnte nicht gelesen werden.")
	var doc yaml.Node
	if err := yaml.Unmarshal(raw, &doc); err != nil || len(doc.Content) == 0 || doc.Content[0].Kind != yaml.MappingNode {
		return nil, bad
	}
	root := doc.Content[0]
	delPath(root, limitsKey)
	if l != (Limits{}) {
		setPath(root, limitsKey, mapping(
			"cpuLimit", scalar("!!int", strconv.Itoa(l.CPULimit)),
			"memoryMiB", scalar("!!int", strconv.Itoa(l.MemoryMiB)),
			"cpuPriority", quoted(l.CPUPriority)))
	}
	if list := mapValue(root, "services"); list != nil && list.Kind == yaml.MappingNode {
		for i := 0; i+1 < len(list.Content); i += 2 {
			name, svc := list.Content[i].Value, list.Content[i+1]
			if svc.Kind != yaml.MappingNode {
				if services && l != (Limits{}) {
					return nil, composeErr("Dienst „%s“ nutzt eine YAML-Schreibweise, bei der oraOS keine Grenzen eintragen kann.", safeName(name))
				}
				continue
			}
			restoreLimits(svc)
			if services && l != (Limits{}) {
				if err := limitService(svc, l); err != nil {
					return nil, composeErr("Dienst „%s“: %s", safeName(name), err.Error())
				}
			}
		}
	}
	if raw := bytes.TrimSpace(raw); len(raw) > 0 && raw[0] == '{' {
		// Aufgelöste Fassung einer eigenen App: JSON bleibt JSON.
		var v any
		if err := doc.Decode(&v); err != nil {
			return nil, bad
		}
		out, err := json.MarshalIndent(v, "", "  ")
		return append(out, '\n'), err
	}
	var out bytes.Buffer
	enc := yaml.NewEncoder(&out)
	enc.SetIndent(2)
	if err := enc.Encode(&doc); err != nil {
		return nil, err
	}
	err := enc.Close()
	return out.Bytes(), err
}

// limitService trägt die Grenzen bei einem Dienst ein und merkt sich, was
// vorher dort stand.
func limitService(svc *yaml.Node, l Limits) error {
	if mapValue(svc, "<<") != nil {
		return composeErr("Bei Vorlagen mit „<<“ kann oraOS keine Grenzen eintragen.")
	}
	set, keep := &yaml.Node{Kind: yaml.SequenceNode, Tag: "!!seq"}, mapping()
	change := func(path string, v *yaml.Node) error {
		if old := getPath(svc, path); old != nil {
			if old.Kind != yaml.ScalarNode {
				return composeErr("„%s“ ist ungültig.", path)
			}
			setPath(keep, strings.ReplaceAll(path, ".", "/"), &yaml.Node{Kind: old.Kind, Tag: old.Tag, Style: old.Style, Value: old.Value})
		} else if v == nil {
			return nil
		}
		if v == nil {
			delPath(svc, path)
			return nil
		}
		set.Content = append(set.Content, quoted(path))
		setPath(svc, path, v)
		return nil
	}
	todo := []struct {
		path string
		v    *yaml.Node
	}{}
	add := func(path string, v *yaml.Node) {
		todo = append(todo, struct {
			path string
			v    *yaml.Node
		}{path, v})
	}
	if l.CPULimit > 0 {
		// Mehr Kerne, als der Rechner hat, lehnt Docker ab.
		cpus := quoted(strconv.FormatFloat(float64(min(l.CPULimit, runtime.NumCPU()*100))/100, 'f', -1, 64))
		add("cpus", cpus)
		if getPath(svc, deployCPU) != nil { // Compose verlangt gleiche Werte
			add(deployCPU, cpus)
		}
		add("cpu_quota", nil)
		add("cpu_period", nil)
	}
	if l.MemoryMiB > 0 {
		mem := quoted(strconv.Itoa(l.MemoryMiB) + "m")
		add("mem_limit", mem)
		if getPath(svc, deployMem) != nil {
			add(deployMem, mem)
		}
		// Sie dürfen nicht zur neuen Grenze im Widerspruch stehen.
		add("memswap_limit", nil)
		add("mem_reservation", nil)
		add(reserved, nil)
	}
	if n := cpuShares[l.CPUPriority]; n > 0 {
		add("cpu_shares", scalar("!!int", strconv.Itoa(n)))
	}
	for _, t := range todo {
		if err := change(t.path, t.v); err != nil {
			return err
		}
	}
	setPath(svc, limitsKey, mapping("set", set, "keep", keep))
	return nil
}

// restoreLimits stellt die Angaben eines Dienstes ohne Grenzen wieder her.
func restoreLimits(svc *yaml.Node) {
	mark := mapValue(svc, limitsKey)
	if mark == nil {
		return
	}
	if set := mapValue(mark, "set"); set != nil && set.Kind == yaml.SequenceNode {
		for _, n := range set.Content {
			if slices.Contains(limitPaths, n.Value) {
				delPath(svc, n.Value)
			}
		}
	}
	keep := mapValue(mark, "keep")
	for _, path := range limitPaths {
		if v := mapValue(keep, strings.ReplaceAll(path, ".", "/")); v != nil && v.Kind == yaml.ScalarNode {
			setPath(svc, path, v)
		}
	}
	delPath(svc, limitsKey)
}

func scalar(tag, v string) *yaml.Node {
	return &yaml.Node{Kind: yaml.ScalarNode, Tag: tag, Value: v}
}

func quoted(v string) *yaml.Node {
	return &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Style: yaml.DoubleQuotedStyle, Value: v}
}

// mapping baut eine Zuordnung aus Schlüssel und *yaml.Node im Wechsel.
func mapping(kv ...any) *yaml.Node {
	m := &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map"}
	for i := 0; i+1 < len(kv); i += 2 {
		m.Content = append(m.Content, scalar("!!str", kv[i].(string)), kv[i+1].(*yaml.Node))
	}
	return m
}

func getPath(n *yaml.Node, path string) *yaml.Node {
	for _, k := range strings.Split(path, ".") {
		n = mapValue(n, k)
	}
	return n
}

// setPath setzt einen Wert und legt fehlende Zuordnungen dazwischen an.
func setPath(n *yaml.Node, path string, v *yaml.Node) {
	key, rest, deeper := strings.Cut(path, ".")
	if n.Kind != yaml.MappingNode {
		return
	}
	child := mapValue(n, key)
	if deeper {
		if child == nil {
			child = mapping()
			n.Content = append(n.Content, scalar("!!str", key), child)
		}
		setPath(child, rest, v)
		return
	}
	for i := 0; i+1 < len(n.Content); i += 2 {
		if n.Content[i].Value == key {
			n.Content[i+1] = v
			return
		}
	}
	n.Content = append(n.Content, scalar("!!str", key), v)
}

func delPath(n *yaml.Node, path string) {
	if i := strings.LastIndexByte(path, '.'); i >= 0 {
		n, path = getPath(n, path[:i]), path[i+1:]
	}
	if n == nil || n.Kind != yaml.MappingNode {
		return
	}
	for i := 0; i+1 < len(n.Content); i += 2 {
		if n.Content[i].Value == path {
			n.Content = slices.Delete(n.Content, i, i+2)
			return
		}
	}
}

// SetLimits ändert die Grenzen einer App (Auftrag im Hintergrund). Docker legt
// die Container dafür neu an: Eine laufende App startet kurz neu, eine
// angehaltene bleibt angehalten.
func (s *Service) SetLimits(ctx context.Context, a plans.Actor, id string, l Limits) (store.Job, error) {
	app, err := s.editable(ctx, a, id)
	if err != nil {
		return store.Job{}, err
	}
	if !l.valid() {
		return store.Job{}, svc.Bad("app_limits", "Die Grenzen sind ungültig: mindestens 10 % eines Kerns und 32 MiB Arbeitsspeicher, Priorität niedrig, normal oder hoch.")
	}
	if err := s.acquireChange(ctx, app, "edit"); err != nil {
		return store.Job{}, err
	}
	s.audit(ctx, a, JobEdit, "started", map[string]any{"id": id, "limits": l})
	return s.startJob(ctx, a, JobEdit, id, func(ctx context.Context, progress progressFn) (any, error) {
		return nil, s.runLimits(ctx, app, l, progress)
	}, "Die Grenzen konnten nicht übernommen werden. Details stehen im Systemprotokoll.")
}

func (s *Service) runLimits(ctx context.Context, app store.App, l Limits, progress progressFn) error {
	p, err := s.project(app.ID)
	if err != nil {
		return err
	}
	raw, err := os.ReadFile(p.File())
	if err != nil {
		return svc.Conflict("app_files_missing", "Die Dateien der App fehlen. Bitte „Aktualisieren“ wählen.")
	}
	next, err := withLimits(raw, l, true)
	if err != nil {
		return err
	}
	if bytes.Equal(next, raw) {
		return nil
	}
	cs, err := s.containers(ctx, app.ID)
	if err != nil {
		return err
	}
	running := slices.ContainsFunc(cs, func(c Container) bool { return c.State != "exited" && c.State != "created" })
	apply := func(ctx context.Context) error {
		switch {
		case running:
			return s.localUp(ctx, app.ID)
		case len(cs) > 0:
			return s.localCreate(ctx, app.ID)
		}
		return nil // ohne Container gelten die Grenzen ab dem nächsten Start
	}
	if err := s.Store.SetAppState(ctx, app.ID, StateUpdating, ""); err != nil {
		return err
	}
	s.publish(app.ID)
	progress(0.2, "Grenzen werden gesetzt …")
	err = writeFileAtomic(p.File(), next, 0o600)
	if err == nil {
		_, err = s.composeConfig(ctx, app.ID)
	}
	changed := false
	if err == nil {
		changed = true
		err = apply(ctx)
	}
	bg := context.WithoutCancel(ctx)
	if err != nil {
		if werr := writeFileAtomic(p.File(), raw, 0o600); werr != nil {
			s.log().Error("Grenzen konnten nicht zurückgenommen werden", "app", app.ID, "err", werr)
		} else if changed {
			if uerr := apply(bg); uerr != nil {
				s.failApp(app.ID, "Die App konnte nach einer Änderung der Grenzen nicht wieder gestartet werden. Bitte „Neu starten“ oder „Aktualisieren“ wählen.")
				return err
			}
		}
		_ = s.Store.SetAppState(bg, app.ID, endState(app.State), app.Message)
		return err
	}
	if running {
		return s.Store.SetAppState(bg, app.ID, StateRunning, "")
	}
	return s.Store.SetAppState(bg, app.ID, endState(app.State), app.Message)
}

// localCreate legt die Container einer angehaltenen App neu an, ohne sie zu
// starten und ohne andere Images zu holen.
func (s *Service) localCreate(ctx context.Context, id string) error {
	return s.localCompose(ctx, id, "app.limits",
		func(p sysexec.ComposeProject) (sysexec.Cmd, error) { return sysexec.ComposeCreate(p, false) },
		func(p sysexec.ComposeProject) (sysexec.Cmd, error) { return sysexec.ComposeCreate(p, true) })
}
