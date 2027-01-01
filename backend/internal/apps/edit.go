package apps

import (
	"bytes"
	"context"
	"errors"
	"maps"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"gopkg.in/yaml.v3"

	"oraos/internal/plans"
	"oraos/internal/store"
	"oraos/internal/svc"
)

// JobEdit ist ein Auftrag, der eine installierte App ändert.
const JobEdit = "app.edit"

// Die Compose-Datei und .env so, wie sie eingegeben wurden. Sie dienen nur
// zum Anzeigen und Bearbeiten – Docker nutzt die aufgelöste compose.yaml.
const (
	originalCompose = ".oraos-original.yaml"
	originalEnv     = ".oraos-original.env"
)

// ConfigPort ist ein Port einer installierten App aus dem Katalog.
type ConfigPort struct {
	Name     string `json:"name"`
	Title    string `json:"title"`
	TitleEn  string `json:"titleEn"`
	Protocol string `json:"protocol"`
	Fixed    bool   `json:"fixed"`
	Web      bool   `json:"web"`
	Value    int    `json:"value"`
}

// ConfigSetting ist eine Einstellung einer installierten App aus dem
// Katalog. Passwörter werden nie ausgeliefert, nur ob eines gesetzt ist.
type ConfigSetting struct {
	Key      string `json:"key"`
	Title    string `json:"title"`
	TitleEn  string `json:"titleEn"`
	Type     string `json:"type"`
	Value    string `json:"value"`
	Set      bool   `json:"set"`
	Required bool   `json:"required"`
	// Nur bei Ordnern: Pfad im Container und vorgeschlagener Ordner (leer,
	// wenn die App nicht auf der Systemplatte liegt).
	Path     string `json:"path"`
	Default  string `json:"default"`
	Disabled bool   `json:"disabled,omitempty"`
}

// AppConfig ist die bearbeitbare Konfiguration einer installierten App.
type AppConfig struct {
	Custom      bool            `json:"custom"`
	FolderHints []Localized     `json:"folderHints,omitempty"`
	Compose     string          `json:"compose"`
	Env         string          `json:"env"`
	Ports       []ConfigPort    `json:"ports"`
	Settings    []ConfigSetting `json:"settings"`
	// Nur bei Apps aus dem Katalog: Änderungen aus dem Formular.
	ExtraPorts   []ExtraPort   `json:"extraPorts"`
	ExtraFolders []ExtraFolder `json:"extraFolders"`
	Variables    []EnvVar      `json:"variables"`
	HostNetwork  bool          `json:"hostNetwork"`
}

// ComposeInput ist eine geänderte Compose-Datei samt .env.
type ComposeInput struct {
	AutoPermissions bool   `json:"autoPermissions,omitempty"`
	Compose         string `json:"compose"`
	Env             string `json:"env"`
}

// SettingsInput sind geänderte Ports und Einstellungen einer App aus dem
// Katalog. Fehlende Angaben bleiben, wie sie sind; ein leeres Passwort
// behält das bisherige.
type SettingsInput struct {
	AutoPermissions bool              `json:"autoPermissions,omitempty"`
	Ports           map[string]int    `json:"ports"`
	Settings        map[string]string `json:"settings"`
	// Extra ersetzt zusätzliche Ports, Ordner und Variablen; fehlt es,
	// bleiben sie, wie sie sind.
	Extra *ExtraInput `json:"extra,omitempty"`
}

// Config liefert die bearbeitbare Konfiguration einer App.
func (s *Service) Config(ctx context.Context, a plans.Actor, id string) (AppConfig, error) {
	if !a.Admin {
		return AppConfig{}, svc.Forbidden("forbidden", "Das darf nur ein Administrator.")
	}
	app, err := s.appByID(ctx, id)
	if err != nil {
		return AppConfig{}, err
	}
	out := AppConfig{Custom: app.Custom, Ports: []ConfigPort{}, Settings: []ConfigSetting{},
		ExtraPorts: []ExtraPort{}, ExtraFolders: []ExtraFolder{}, Variables: []EnvVar{}}
	out.Compose, out.Env = s.editableFiles(app)
	if app.Custom {
		out.FolderHints = s.customFolderHints(ctx, app.ID)
		return out, nil
	}
	cat, err := s.catalog()
	if err != nil {
		return out, nil
	}
	m, ok := cat.Get(app.CatalogID)
	if !ok {
		return out, nil
	}
	for _, p := range m.Ports {
		cp := ConfigPort{Name: p.Name, Protocol: p.Protocol, Fixed: p.Fixed,
			Web: m.Web != nil && m.Web.Port == p.Name, Value: app.Ports[portKey(p)]}
		cp.Title, cp.TitleEn = localized(p.Description)
		if cp.Title == "" {
			cp.Title, cp.TitleEn = "Port "+p.Name, "Port "+p.Name
		}
		out.Ports = append(out.Ports, cp)
	}
	ov, err := s.loadOverride(app.ID)
	if err != nil {
		s.log().Warn("Änderungen der App nicht lesbar", "app", app.ID, "err", err)
		ov = &override{}
	}
	targets := volumeTargets(m.Compose)
	for _, v := range m.Volumes {
		if v.Certificate {
			continue
		}
		t, te := localized(v.Description)
		if t == "" {
			t, te = "Ordner „"+v.Name+"“", "Folder “"+v.Name+"”"
		}
		k := FolderKey(v.Name)
		cs := ConfigSetting{Key: k, Title: t, TitleEn: te, Type: "folder",
			Value: app.Settings[k], Set: app.Settings[k] != "", Path: targets[v.Name], Disabled: ov.DisabledFolders[k]}
		if dst := ov.Targets[k]; dst != "" {
			cs.Path = dst
		}
		if app.Pool == SystemDisk {
			cs.Default = DefaultFolder(app.ID, v.Name)
		}
		out.Settings = append(out.Settings, cs)
	}
	for _, st := range m.Settings {
		if st.Generate {
			continue // intern erzeugt, z. B. ein Datenbank-Passwort
		}
		cs := ConfigSetting{Key: st.Key, Title: st.Title.De, TitleEn: st.Title.En, Type: st.Type,
			Required: st.Required && !st.Generate, Set: app.Settings[st.Key] != ""}
		if st.Type != "password" {
			cs.Value = app.Settings[st.Key]
		}
		out.Settings = append(out.Settings, cs)
	}
	out.ExtraPorts, out.ExtraFolders, out.Variables = specOf(m, ov)
	for i, p := range out.ExtraPorts {
		if host, ok := app.Ports[extraKey(p.Container, p.Protocol)]; ok {
			out.ExtraPorts[i].Host = host
		}
	}
	out.HostNetwork = m.Requirements.HostNetwork
	return out, nil
}

// editableFiles liefert Compose-Datei und .env zum Bearbeiten: die
// gespeicherte Eingabe oder – bei älteren Installationen – das, was im
// Projektordner liegt.
func (s *Service) editableFiles(app store.App) (string, string) {
	dir := filepath.Join(s.Dir, app.ID)
	return s.editableFrom(app, func(name string) ([]byte, error) {
		return os.ReadFile(filepath.Join(dir, name))
	})
}

// editableFrom ist editableFiles mit einer eigenen Quelle für die
// Projektdateien (z. B. aus einer Sicherung).
func (s *Service) editableFrom(app store.App, read func(name string) ([]byte, error)) (string, string) {
	if c, err := read(originalCompose); err == nil {
		env, _ := read(originalEnv)
		return string(c), string(env)
	}
	raw, err := read("compose.yaml")
	if err != nil {
		return "", ""
	}
	// Grenzen haben ein eigenes Feld und überstehen das Bearbeiten.
	if plain, err := withLimits(raw, Limits{}, false); err == nil {
		raw = plain
	}
	envRaw, _ := read(".env")
	if !app.Custom {
		// Der Hinweis „wird überschrieben“ gilt nach dem Umwandeln in eine
		// eigene App nicht mehr – darum hier weglassen.
		return string(raw), strings.TrimPrefix(string(envRaw), generatedEnvHeader)
	}
	compose := string(raw)
	if y, err := jsonToYAML(raw); err == nil {
		compose = y
	}
	env, err := ParseEnv(string(envRaw))
	if err != nil {
		return compose, ""
	}
	delete(env, "ORAOS_DATA")
	delete(env, "AppID")
	for k, v := range s.customVars(context.Background(), app.ID, "", nil) {
		if (k == "TZ" || k == "PUID" || k == "PGID") && env[k] == v {
			delete(env, k)
		}
	}
	return compose, formatEnv(env)
}

// jsonToYAML wandelt die aufgelöste Compose-Datei (JSON) in lesbares YAML.
func jsonToYAML(raw []byte) (string, error) {
	var doc yaml.Node
	if err := yaml.Unmarshal(raw, &doc); err != nil {
		return "", err
	}
	if len(doc.Content) == 1 && doc.Content[0].Kind == yaml.MappingNode {
		root := doc.Content[0]
		for i := 0; i+1 < len(root.Content); i += 2 {
			if root.Content[i].Value == "name" {
				root.Content = append(root.Content[:i], root.Content[i+2:]...)
				break
			}
		}
	}
	plainStyle(&doc)
	var buf bytes.Buffer
	enc := yaml.NewEncoder(&buf)
	enc.SetIndent(2)
	if err := enc.Encode(&doc); err != nil {
		return "", err
	}
	if err := enc.Close(); err != nil {
		return "", err
	}
	return buf.String(), nil
}

func plainStyle(n *yaml.Node) {
	n.Style &^= yaml.FlowStyle | yaml.DoubleQuotedStyle | yaml.SingleQuotedStyle
	for _, c := range n.Content {
		plainStyle(c)
	}
}

// formatEnv schreibt Variablen als .env-Text (sortiert, Werte in "…").
func formatEnv(env map[string]string) string {
	keys := make([]string, 0, len(env))
	for k := range env {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var b strings.Builder
	for _, k := range keys {
		v := env[k]
		if v == "" || strings.ContainsAny(v, " #\"\\") {
			v = `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(v) + `"`
		}
		b.WriteString(k + "=" + v + "\n")
	}
	return b.String()
}

// saveOriginal merkt sich die eingegebene Compose-Datei und .env.
func (s *Service) saveOriginal(id string, compose []byte, env string) {
	dir := filepath.Join(s.Dir, id)
	if err := writeFileAtomic(filepath.Join(dir, originalCompose), compose, 0o600); err != nil {
		s.log().Warn("Compose-Datei konnte nicht gemerkt werden", "app", id, "err", err)
		return
	}
	if err := writeFileAtomic(filepath.Join(dir, originalEnv), []byte(env), 0o600); err != nil {
		s.log().Warn(".env konnte nicht gemerkt werden", "app", id, "err", err)
	}
}

// fileSnap hält die Projektdateien einer App fest, um sie bei einem Fehler
// zurückzuschreiben. nil heißt: Die Datei gab es nicht.
type fileSnap map[string][]byte

func (s *Service) snapshot(id string) fileSnap {
	snap := fileSnap{}
	for _, n := range []string{"compose.yaml", ".env", originalCompose, originalEnv, overrideFile} {
		b, err := os.ReadFile(filepath.Join(s.Dir, id, n))
		if err != nil {
			b = nil
		}
		snap[n] = b
	}
	return snap
}

func (s *Service) restore(id string, snap fileSnap) {
	for n, b := range snap {
		p := filepath.Join(s.Dir, id, n)
		var err error
		if b == nil {
			err = os.Remove(p)
			if errors.Is(err, os.ErrNotExist) {
				err = nil
			}
		} else {
			err = writeFileAtomic(p, b, 0o600)
		}
		if err != nil {
			s.log().Error("Datei der App konnte nicht zurückgeschrieben werden", "app", id, "file", n, "err", err)
		}
	}
}

// editable prüft, ob eine App gerade geändert werden darf.
func (s *Service) editable(ctx context.Context, a plans.Actor, id string) (store.App, error) {
	if !a.Admin {
		return store.App{}, svc.Forbidden("forbidden", "Das darf nur ein Administrator.")
	}
	if err := s.ready(); err != nil {
		return store.App{}, err
	}
	app, err := s.appByID(ctx, id)
	if err != nil {
		return store.App{}, err
	}
	if app.State == StateInstalling || app.State == StateRemoving {
		return store.App{}, svc.Conflict("app_busy", "Mit dieser App passiert gerade schon etwas. Bitte warte, bis es fertig ist.")
	}
	return app, nil
}

// endState ist der Zustand nach einem Rückbau.
func endState(prev string) string {
	if prev == StateUpdating || prev == StateInstalling || prev == StateRemoving {
		return StateError
	}
	return prev
}

// EditCompose übernimmt eine geänderte Compose-Datei samt .env und startet
// die App damit neu. Eine App aus dem Katalog wird dabei zur eigenen App
// (sie bekommt dann keine Updates aus dem Katalog mehr).
func (s *Service) EditCompose(ctx context.Context, a plans.Actor, id string, in ComposeInput) (store.Job, error) {
	app, err := s.editable(ctx, a, id)
	if err != nil {
		return store.Job{}, err
	}
	if err := Precheck([]byte(in.Compose)); err != nil {
		return store.Job{}, userErr(err)
	}
	userEnv, err := ParseEnv(in.Env)
	if err != nil {
		return store.Job{}, userErr(err)
	}
	if err := s.acquireChange(ctx, app, "edit"); err != nil {
		return store.Job{}, err
	}
	s.audit(ctx, a, JobEdit, "started", map[string]any{"id": id, "compose": true, "convert": !app.Custom, "autoPermissions": in.AutoPermissions})
	compose := []byte(in.Compose)
	return s.startJob(ctx, a, JobEdit, id, func(ctx context.Context, progress progressFn) (any, error) {
		permissions := permissionPlan{automatic: in.AutoPermissions}
		err := s.runEditCompose(ctx, a, app, compose, in.Env, userEnv, &permissions, progress)
		return permissions.result(id), err
	}, "Die Änderung hat nicht geklappt. Details stehen im Systemprotokoll.")
}

func (s *Service) runEditCompose(ctx context.Context, a plans.Actor, app store.App, compose []byte, envText string, userEnv map[string]string, permissions *permissionPlan, progress progressFn) error {
	guard, err := s.prepareEdit(ctx, a, app, progress)
	if err != nil {
		return err
	}
	snap := s.snapshot(app.ID)
	iconCreated := ""
	if err := s.Store.SetAppState(ctx, app.ID, StateUpdating, ""); err != nil {
		return err
	}
	s.publish(app.ID)
	rollback := func(err error) error {
		bg := context.Background()
		s.restore(app.ID, snap)
		if iconCreated != "" {
			_ = os.Remove(iconCreated)
		}
		_ = s.Store.UpdateAppPorts(bg, app.ID, app.Ports)
		if !app.Custom {
			_ = s.Store.SetAppCustom(bg, app.ID, false, app.Version)
		}
		_ = s.Store.SetAppState(bg, app.ID, endState(app.State), app.Message)
		return err
	}
	progress(0.05, "Speicherplatz wird geprüft …")
	dir, err := s.dataDir(ctx, a, app)
	if err != nil {
		return rollback(err)
	}
	progress(0.15, "Compose-Datei wird geprüft …")
	ports, err := s.renderCustom(ctx, a, app, compose, userEnv, dir)
	if err != nil {
		return rollback(err)
	}
	if err := s.Store.UpdateAppPorts(ctx, app.ID, ports); err != nil {
		return rollback(err)
	}
	if !app.Custom {
		if err := s.Store.SetAppCustom(ctx, app.ID, true, "custom"); err != nil {
			return rollback(err)
		}
		iconCreated = s.keepCatalogIcon(app)
		// Die Änderungen aus dem Formular stecken jetzt in der Compose-Datei.
		_ = os.Remove(filepath.Join(s.Dir, app.ID, overrideFile))
	}
	progress(0.2, "App-Bild wird geladen …")
	if _, _, has := s.iconFile(app.ID); !has || IconURL(compose) != "" {
		s.fetchIcon(ctx, app.ID, compose)
	}
	if err := guard.deployEdit(ctx, s, app.ID, progress, permissions); err != nil {
		var pe *pullError
		if errors.As(err, &pe) || errors.Is(err, errPermissionSelection) {
			// Die laufende App ist unverändert – alles zurück.
			return rollback(err)
		}
		s.saveOriginal(app.ID, compose, envText)
		s.failApp(app.ID, message(err, "Die App konnte mit der neuen Compose-Datei nicht gestartet werden. Bitte die Angaben prüfen."))
		return err
	}
	s.saveOriginal(app.ID, compose, envText)
	if err := s.Store.SetAppState(ctx, app.ID, StateRunning, ""); err != nil {
		return err
	}
	guard.completed(ctx, s)
	_ = os.Remove(s.recoveryFile(app.ID))
	s.refreshLater(app.ID)
	return nil
}

// keepCatalogIcon legt das Bild aus dem Katalog in den Projektordner, damit
// eine umgewandelte App ihr Bild behält. Liefert den Pfad der neuen Datei.
func (s *Service) keepCatalogIcon(app store.App) string {
	if _, _, has := s.iconFile(app.ID); has {
		return ""
	}
	cat, err := s.catalog()
	if err != nil {
		return ""
	}
	m, ok := cat.Get(app.CatalogID)
	if !ok || len(m.IconData) == 0 || len(m.IconData) > maxIconSize {
		return ""
	}
	ext := iconExt(m.IconData)
	if ext == "" {
		return ""
	}
	p := filepath.Join(s.Dir, app.ID, iconBase+"."+ext)
	if err := writeFileAtomic(p, m.IconData, 0o644); err != nil {
		s.log().Warn("App-Bild konnte nicht übernommen werden", "app", app.ID, "err", err)
		return ""
	}
	return p
}

// EditSettings ändert Ports, Ordner und Einstellungen einer App aus dem
// Katalog und startet sie damit neu.
func (s *Service) EditSettings(ctx context.Context, a plans.Actor, id string, in SettingsInput) (store.Job, error) {
	app, err := s.editable(ctx, a, id)
	if err != nil {
		return store.Job{}, err
	}
	if app.Custom {
		return store.Job{}, svc.Bad("app_custom", "Eigene Apps werden über die Compose-Datei bearbeitet.")
	}
	cat, err := s.catalog()
	if err != nil {
		return store.Job{}, err
	}
	m, ok := cat.Get(app.CatalogID)
	if !ok {
		return store.Job{}, svc.Conflict("app_not_in_catalog", "Diese App gibt es nicht mehr im Katalog.")
	}
	if err := s.acquireChange(ctx, app, "edit"); err != nil {
		return store.Job{}, err
	}
	previous, err := s.loadOverride(app.ID)
	if err != nil {
		s.release(id)
		return store.Job{}, userErr(err)
	}
	extra := extraPorts(app.Ports)
	disabled := previous.DisabledFolders
	var ov *override
	if in.Extra != nil {
		patch := *in.Extra
		patch.Targets = map[string]string{}
		maps.Copy(patch.Targets, previous.Targets)
		maps.Copy(patch.Targets, in.Extra.Targets)
		patch.DisabledFolders = map[string]bool{}
		maps.Copy(patch.DisabledFolders, previous.DisabledFolders)
		maps.Copy(patch.DisabledFolders, in.Extra.DisabledFolders)
		if ov, err = s.buildOverride(ctx, m, app.Pool, &patch); err != nil {
			s.release(id)
			return store.Job{}, userErr(err)
		}
		ov.Emulate = previous.Emulate
		extra = ov.extraPortMap()
		disabled = ov.DisabledFolders
	}
	settings, ports, err := s.mergeSettings(ctx, m, app, in, extra, disabled)
	if err != nil {
		s.release(id)
		return store.Job{}, userErr(err)
	}
	details := map[string]any{"id": id, "ports": ports, "autoPermissions": in.AutoPermissions}
	if ov != nil {
		details["folders"], details["variables"] = len(ov.Folders), sortedKeys(ov.Env)
	}
	s.audit(ctx, a, JobEdit, "started", details)
	return s.startJob(ctx, a, JobEdit, id, func(ctx context.Context, progress progressFn) (any, error) {
		permissions := permissionPlan{automatic: in.AutoPermissions}
		err := s.runEditSettings(ctx, a, m, app, ports, settings, ov, &permissions, progress)
		return permissions.result(id), err
	}, "Die Änderung hat nicht geklappt. Details stehen im Systemprotokoll.")
}

// mergeSettings ergänzt die Eingabe um die bisherigen Werte und prüft sie.
// extra sind zusätzliche Ports aus dem Formular (siehe extraKey).
func (s *Service) mergeSettings(ctx context.Context, m *Manifest, app store.App, in SettingsInput, extra map[string]int, disabled map[string]bool) (map[string]string, map[string]int, error) {
	want := map[string]string{}
	for k, v := range in.Settings {
		want[k] = v
	}
	for _, v := range m.Volumes {
		k := FolderKey(v.Name)
		if _, given := want[k]; !v.Certificate && !given && app.Settings[k] != "" {
			want[k] = app.Settings[k]
		}
	}
	for _, st := range m.Settings {
		if st.Generate {
			// Intern erzeugte Werte bleiben immer – die App ist damit eingerichtet.
			delete(want, st.Key)
			if app.Settings[st.Key] != "" {
				want[st.Key] = app.Settings[st.Key]
			}
			continue
		}
		v, given := want[st.Key]
		if (!given || (st.Type == "password" && v == "")) && app.Settings[st.Key] != "" {
			want[st.Key] = app.Settings[st.Key]
		}
	}
	settings, err := s.checkSettings(ctx, m, app.Pool, want, disabled)
	if err != nil {
		return nil, nil, err
	}
	wanted := map[string]int{}
	for _, p := range m.Ports {
		if v, ok := app.Ports[portKey(p)]; ok && !p.Fixed {
			wanted[p.Name] = v
		}
	}
	for k, v := range in.Ports {
		wanted[k] = v
	}
	pp, err := s.usedPorts(ctx, app.ID)
	if err != nil {
		return nil, nil, err
	}
	ports, err := pp.assignAll(m, wanted, extra)
	if err != nil {
		return nil, nil, err
	}
	return settings, ports, nil
}

// ov ersetzt die Änderungen aus dem Formular; nil lässt sie, wie sie sind.
func (s *Service) runEditSettings(ctx context.Context, a plans.Actor, m *Manifest, app store.App, ports map[string]int, settings map[string]string, ov *override, permissions *permissionPlan, progress progressFn) error {
	guard, err := s.prepareEdit(ctx, a, app, progress)
	if err != nil {
		return err
	}
	snap := s.snapshot(app.ID)
	if err := s.Store.SetAppState(ctx, app.ID, StateUpdating, ""); err != nil {
		return err
	}
	s.publish(app.ID)
	rollback := func(err error) error {
		bg := context.Background()
		s.restore(app.ID, snap)
		_ = s.Store.UpdateAppSettings(bg, app.ID, app.Ports, app.Settings)
		_ = s.Store.SetAppState(bg, app.ID, endState(app.State), app.Message)
		return err
	}
	progress(0.05, "Speicherplatz wird geprüft …")
	dir, err := s.dataDir(ctx, a, app)
	if err != nil {
		return rollback(err)
	}
	if err := s.Store.UpdateAppSettings(ctx, app.ID, ports, settings); err != nil {
		return rollback(err)
	}
	if ov != nil {
		if err := s.saveOverride(app.ID, ov); err != nil {
			return rollback(err)
		}
	}
	next := app
	next.Ports, next.Settings = ports, settings
	progress(0.15, "Einstellungen werden geschrieben …")
	pol, err := s.renderCatalog(ctx, m, next, dir)
	if err == nil {
		err = s.verify(ctx, app.ID, pol, ports)
	}
	if err != nil {
		return rollback(err)
	}
	if err := guard.deployEdit(ctx, s, app.ID, progress, permissions); err != nil {
		var pe *pullError
		if errors.As(err, &pe) || errors.Is(err, errPermissionSelection) {
			return rollback(err)
		}
		s.failApp(app.ID, message(err, "Die App konnte mit den neuen Einstellungen nicht gestartet werden. Bitte die Angaben prüfen."))
		return err
	}
	if err := s.Store.SetAppVersion(ctx, app.ID, m.Version); err != nil {
		return err
	}
	if err := s.Store.SetAppState(ctx, app.ID, StateRunning, ""); err != nil {
		return err
	}
	guard.completed(ctx, s)
	_ = os.Remove(s.recoveryFile(app.ID))
	s.refreshLater(app.ID)
	return nil
}
