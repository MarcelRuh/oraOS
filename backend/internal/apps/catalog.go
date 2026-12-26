// Package apps ist der App-Store von oraOS: Katalog, Prüfung der
// Compose-Dateien (ARCHITECTURE.md 10.2), Installation und Verwaltung der
// Apps über docker compose.
package apps

import (
	"bytes"
	"embed"
	"fmt"
	"io/fs"
	"path"
	"regexp"
	"slices"
	"sort"
	"strings"

	"gopkg.in/yaml.v3"
)

//go:embed all:catalog
var embedded embed.FS

// Localized ist ein Text auf Deutsch und Englisch.
type Localized struct {
	De string `yaml:"de" json:"de"`
	En string `yaml:"en" json:"en"`
}

// Web beschreibt, wie die App im Browser geöffnet wird.
type Web struct {
	Port  string `yaml:"port"`
	Path  string `yaml:"path"`
	HTTPS bool   `yaml:"https"`
}

// PortSpec ist ein Port der App.
type PortSpec struct {
	Name        string     `yaml:"name"`
	Container   int        `yaml:"container"`
	Default     int        `yaml:"default"`
	Protocol    string     `yaml:"protocol"`
	Fixed       bool       `yaml:"fixed"`
	Link        bool       `yaml:"link"` // in der Oberfläche als Link zeigen
	Description *Localized `yaml:"description"`
}

// VolumeSpec ist ein Datenordner der App.
type VolumeSpec struct {
	Name        string     `yaml:"name"`
	Shared      bool       `yaml:"shared"`
	ReadOnly    bool       `yaml:"readOnly"`
	Certificate bool       `yaml:"certificate"`
	Description *Localized `yaml:"description"`
}

// EnvSpec ist eine zusätzliche Variable für die .env-Datei.
type EnvSpec struct {
	Name  string `yaml:"name"`
	Value string `yaml:"value"`
}

// Requirements sind die Voraussetzungen der App.
type Requirements struct {
	MemoryMB    int      `yaml:"memoryMB"`
	Arch        []string `yaml:"arch"`
	Devices     []string `yaml:"devices"`
	HostNetwork bool     `yaml:"hostNetwork"`
	// NetAdmin erlaubt cap_add: NET_ADMIN (nur Apps aus NetAdminAllowed).
	NetAdmin bool `yaml:"netAdmin"`
}

// SettingSpec ist eine Einstellung, die bei der Installation abgefragt wird.
type SettingSpec struct {
	Key      string    `yaml:"key"`
	Title    Localized `yaml:"title"`
	Type     string    `yaml:"type"`
	Default  string    `yaml:"default"`
	Generate bool      `yaml:"generate"`
	Required bool      `yaml:"required"`
}

// Manifest ist der Inhalt von app.yaml.
type Manifest struct {
	ID           string        `yaml:"id"`
	Name         string        `yaml:"name"`
	Version      string        `yaml:"version"`
	Category     []string      `yaml:"category"`
	Description  Localized     `yaml:"description"`
	Website      string        `yaml:"website"`
	Icon         string        `yaml:"icon"`
	Web          *Web          `yaml:"web"`
	Ports        []PortSpec    `yaml:"ports"`
	Volumes      []VolumeSpec  `yaml:"volumes"`
	Env          []EnvSpec     `yaml:"env"`
	Requirements Requirements  `yaml:"requirements"`
	Notes        *Localized    `yaml:"notes"`
	Settings     []SettingSpec `yaml:"settings"`

	Compose  []byte `yaml:"-"`
	IconData []byte `yaml:"-"`

	// compat: auf welchen Architekturen die App läuft (siehe platforms.go).
	compat compat
}

// Catalog ist der eingebaute App-Katalog.
type Catalog struct {
	apps []*Manifest
	byID map[string]*Manifest
}

// HostNetworkAllowed sind die Apps, die network_mode: host nutzen dürfen.
var HostNetworkAllowed = []string{"homeassistant", "frps", "frpc"}

// NetAdminAllowed sind die Apps, die NET_ADMIN bekommen dürfen (VPN-Server,
// die eine WireGuard-Schnittstelle im eigenen Netz-Namensraum anlegen).
var NetAdminAllowed = []string{"wireguard", "wgdashboard"}

var (
	idRe       = regexp.MustCompile(`^[a-z][a-z0-9-]{1,30}[a-z0-9]$`)
	keyRe      = regexp.MustCompile(`^[a-z][a-z0-9_]{0,30}$`)
	versionRe  = regexp.MustCompile(`^[0-9A-Za-z.+_-]+-[0-9]+$`)
	envNameRe  = regexp.MustCompile(`^[A-Z][A-Z0-9_]{0,63}$`)
	iconRe     = regexp.MustCompile(`^[a-z0-9._-]+\.(svg|png)$`)
	deviceRe   = regexp.MustCompile(`^/dev/(dri(/(card|renderD)[0-9]{1,3})?|ttyUSB[0-9]{1,3}|ttyACM[0-9]{1,3}|serial/by-id/[A-Za-z0-9][A-Za-z0-9._:+-]{0,199}|net/tun)$`)
	placeRe    = regexp.MustCompile(`\{\{([^{}]*)\}\}`)
	varRefRe   = regexp.MustCompile(`\$\{([A-Za-z_][A-Za-z0-9_]*)[^}]*\}`)
	categories = []string{"ora", "media", "photos", "files", "security", "smarthome", "network", "documents", "sync", "productivity", "development", "other"}
)

// systemPlaceholders sind die erlaubten {{system.…}}-Platzhalter.
var systemPlaceholders = []string{"system.timezone", "system.hostname", "system.addresses", "system.shareUid", "system.shareGid"}

// LoadCatalog liest den eingebauten Katalog.
func LoadCatalog() (*Catalog, error) {
	sub, err := fs.Sub(embedded, "catalog")
	if err != nil {
		return nil, err
	}
	return ReadCatalog(sub)
}

// ReadCatalog liest einen Katalog (ein Ordner je App) und prüft jede App.
func ReadCatalog(fsys fs.FS) (*Catalog, error) {
	entries, err := fs.ReadDir(fsys, ".")
	if err != nil {
		return nil, err
	}
	c := &Catalog{byID: map[string]*Manifest{}}
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		m, err := readApp(fsys, e.Name())
		if err != nil {
			return nil, fmt.Errorf("katalog %s: %w", e.Name(), err)
		}
		c.apps = append(c.apps, m)
		c.byID[m.ID] = m
	}
	sort.Slice(c.apps, func(i, j int) bool { return strings.ToLower(c.apps[i].Name) < strings.ToLower(c.apps[j].Name) })
	return c, nil
}

// Apps liefert alle Apps, nach Name sortiert.
func (c *Catalog) Apps() []*Manifest { return c.apps }

// Get sucht eine App im Katalog.
func (c *Catalog) Get(id string) (*Manifest, bool) {
	m, ok := c.byID[id]
	return m, ok
}

func readApp(fsys fs.FS, dir string) (*Manifest, error) {
	raw, err := fs.ReadFile(fsys, path.Join(dir, "app.yaml"))
	if err != nil {
		return nil, err
	}
	dec := yaml.NewDecoder(bytes.NewReader(raw))
	dec.KnownFields(true)
	var m Manifest
	if err := dec.Decode(&m); err != nil {
		return nil, fmt.Errorf("app.yaml: %w", err)
	}
	if m.ID != dir {
		return nil, fmt.Errorf("id %q passt nicht zum Ordner", m.ID)
	}
	if m.Icon == "" {
		m.Icon = "icon.svg"
	}
	if m.Compose, err = fs.ReadFile(fsys, path.Join(dir, "compose.yaml")); err != nil {
		return nil, err
	}
	if !iconRe.MatchString(m.Icon) {
		return nil, fmt.Errorf("ungültiges Symbol %q", m.Icon)
	}
	if m.IconData, err = fs.ReadFile(fsys, path.Join(dir, m.Icon)); err != nil {
		return nil, err
	}
	// Endung und Inhalt müssen zusammenpassen, sonst ginge ein falscher
	// Content-Type an den Browser.
	if ext := path.Ext(m.Icon)[1:]; iconExt(m.IconData) != ext {
		return nil, fmt.Errorf("Symbol %q ist kein %s-Bild", m.Icon, strings.ToUpper(ext))
	}
	for i := range m.Ports {
		if m.Ports[i].Protocol == "" {
			m.Ports[i].Protocol = "tcp"
		}
	}
	if len(m.Requirements.Arch) == 0 {
		m.Requirements.Arch = []string{"amd64"}
	}
	if m.Web != nil && m.Web.Path == "" {
		m.Web.Path = "/"
	}
	if err := m.validate(); err != nil {
		return &m, err
	}
	m.compat, err = catalogCompat(&m, knownPlatforms())
	return &m, err
}

// FolderKey ist der Schlüssel der Einstellung, mit der für einen geteilten
// Ordner eine vorhandene Freigabe gewählt wird.
func FolderKey(volume string) string { return "folder_" + volume }

func (m *Manifest) validate() error {
	switch {
	case !idRe.MatchString(m.ID):
		return fmt.Errorf("ungültige id %q", m.ID)
	case m.Name == "" || len(m.Name) > 60:
		return fmt.Errorf("ungültiger Name")
	case !versionRe.MatchString(m.Version):
		return fmt.Errorf("ungültige Version %q", m.Version)
	case len(m.Category) == 0:
		return fmt.Errorf("keine Kategorie")
	case m.Description.De == "" || m.Description.En == "":
		return fmt.Errorf("Beschreibung fehlt")
	case m.Requirements.HostNetwork && !slices.Contains(HostNetworkAllowed, m.ID):
		return fmt.Errorf("network_mode host ist für diese App nicht erlaubt")
	case m.Requirements.NetAdmin && !slices.Contains(NetAdminAllowed, m.ID):
		return fmt.Errorf("NET_ADMIN ist für diese App nicht erlaubt")
	}
	for _, c := range m.Category {
		if !slices.Contains(categories, c) {
			return fmt.Errorf("unbekannte Kategorie %q", c)
		}
	}
	for _, a := range m.Requirements.Arch {
		if a != "amd64" && a != "arm64" {
			return fmt.Errorf("unbekannte Architektur %q", a)
		}
	}
	for _, d := range m.Requirements.Devices {
		if !deviceRe.MatchString(d) {
			return fmt.Errorf("Gerät %q ist nicht erlaubt", d)
		}
	}
	keys := map[string]bool{}
	ports := map[string]bool{}
	for _, p := range m.Ports {
		if !keyRe.MatchString(p.Name) || ports[p.Name] {
			return fmt.Errorf("ungültiger oder doppelter Port %q", p.Name)
		}
		ports[p.Name] = true
		if !validPort(p.Container) || !validPort(p.Default) || (p.Protocol != "tcp" && p.Protocol != "udp") {
			return fmt.Errorf("Port %q ist ungültig", p.Name)
		}
	}
	if m.Web != nil && !ports[m.Web.Port] {
		return fmt.Errorf("web.port %q ist kein Port der App", m.Web.Port)
	}
	if m.Web != nil && !strings.HasPrefix(m.Web.Path, "/") {
		return fmt.Errorf("web.path muss mit / beginnen")
	}
	vols := map[string]bool{}
	for _, v := range m.Volumes {
		if !keyRe.MatchString(v.Name) || vols[v.Name] {
			return fmt.Errorf("ungültiger oder doppelter Ordner %q", v.Name)
		}
		if v.Shared && v.Certificate {
			return fmt.Errorf("Ordner %q: shared und certificate schließen sich aus", v.Name)
		}
		vols[v.Name] = true
		if !v.Certificate {
			keys[FolderKey(v.Name)] = true
		}
	}
	for _, s := range m.Settings {
		if !keyRe.MatchString(s.Key) || keys[s.Key] {
			return fmt.Errorf("ungültige oder doppelte Einstellung %q", s.Key)
		}
		keys[s.Key] = true
		if s.Title.De == "" || s.Title.En == "" {
			return fmt.Errorf("Einstellung %q ohne Titel", s.Key)
		}
		switch s.Type {
		case "text", "password", "number":
		default:
			return fmt.Errorf("Einstellung %q: unbekannter Typ %q", s.Key, s.Type)
		}
		if s.Generate && s.Type != "password" {
			return fmt.Errorf("Einstellung %q: generate nur für Passwörter", s.Key)
		}
		if s.Default != "" {
			if err := checkSettingValue(s, s.Default); err != nil {
				return fmt.Errorf("Einstellung %q: Standardwert ungültig", s.Key)
			}
		}
	}
	envs := map[string]bool{}
	for _, e := range m.Env {
		if !envNameRe.MatchString(e.Name) || strings.HasPrefix(e.Name, "ORAOS_") || e.Name == "TZ" || envs[e.Name] {
			return fmt.Errorf("ungültige oder doppelte Variable %q", e.Name)
		}
		envs[e.Name] = true
		for _, ph := range placeRe.FindAllStringSubmatch(e.Value, -1) {
			if err := m.checkPlaceholder(ph[1]); err != nil {
				return fmt.Errorf("Variable %s: %w", e.Name, err)
			}
		}
		if strings.ContainsAny(e.Value, "'\n\r") {
			return fmt.Errorf("Variable %s: unerlaubtes Zeichen", e.Name)
		}
	}
	// Alle ${…} in compose.yaml müssen von orad gesetzt werden.
	known := m.envNames()
	for _, ref := range varRefRe.FindAllStringSubmatch(string(m.Compose), -1) {
		if !known[ref[1]] {
			return fmt.Errorf("compose.yaml nutzt unbekannte Variable %s", ref[1])
		}
	}
	if err := Precheck(m.Compose); err != nil {
		return fmt.Errorf("compose.yaml: %w", err)
	}
	return checkCatalogImages(m)
}

func (m *Manifest) checkPlaceholder(p string) error {
	switch {
	case slices.Contains(systemPlaceholders, p):
		return nil
	case strings.HasPrefix(p, "secret:") && keyRe.MatchString(strings.TrimPrefix(p, "secret:")):
		return nil
	case strings.HasPrefix(p, "setting:"):
		k := strings.TrimPrefix(p, "setting:")
		for _, s := range m.Settings {
			if s.Key == k {
				return nil
			}
		}
		return fmt.Errorf("unbekannte Einstellung %q", k)
	}
	return fmt.Errorf("unbekannter Platzhalter {{%s}}", p)
}

// Secrets liefert die Namen aller {{secret:…}}-Platzhalter und
// ${ORAOS_SECRET_…}-Verweise.
func (m *Manifest) Secrets() []string {
	set := map[string]bool{}
	for _, e := range m.Env {
		for _, ph := range placeRe.FindAllStringSubmatch(e.Value, -1) {
			if k, ok := strings.CutPrefix(ph[1], "secret:"); ok {
				set[k] = true
			}
		}
	}
	for _, ref := range varRefRe.FindAllStringSubmatch(string(m.Compose), -1) {
		if k, ok := strings.CutPrefix(ref[1], "ORAOS_SECRET_"); ok {
			set[strings.ToLower(k)] = true
		}
	}
	out := make([]string, 0, len(set))
	for k := range set {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

func (m *Manifest) envNames() map[string]bool {
	known := map[string]bool{"TZ": true}
	for _, p := range m.Ports {
		known["ORAOS_PORT_"+strings.ToUpper(p.Name)] = true
	}
	for _, v := range m.Volumes {
		known["ORAOS_VOL_"+strings.ToUpper(v.Name)] = true
	}
	for _, e := range m.Env {
		known[e.Name] = true
		for _, ph := range placeRe.FindAllStringSubmatch(e.Value, -1) {
			if k, ok := strings.CutPrefix(ph[1], "secret:"); ok {
				known["ORAOS_SECRET_"+strings.ToUpper(k)] = true
			}
		}
	}
	for _, ref := range varRefRe.FindAllStringSubmatch(string(m.Compose), -1) {
		if k, ok := strings.CutPrefix(ref[1], "ORAOS_SECRET_"); ok && keyRe.MatchString(strings.ToLower(k)) {
			known[ref[1]] = true
		}
	}
	return known
}

// checkCatalogImages verlangt einen ausdrücklichen Tag (z. B. latest, stable
// oder eine Hauptversion wie 17-alpine) – neue Images unter dem Tag findet die
// Update-Prüfung (updates.go). Keine Variablen im Image-Namen.
func checkCatalogImages(m *Manifest) error {
	var doc struct {
		Services map[string]struct {
			Image       string `yaml:"image"`
			NetworkMode string `yaml:"network_mode"`
		} `yaml:"services"`
	}
	if err := yaml.Unmarshal(m.Compose, &doc); err != nil {
		return err
	}
	if len(doc.Services) == 0 {
		return fmt.Errorf("compose.yaml ohne Dienste")
	}
	if len(m.Requirements.Devices) > 0 {
		if _, ok := doc.Services["app"]; !ok {
			return fmt.Errorf("Geräte brauchen einen Dienst namens app")
		}
	}
	for name, s := range doc.Services {
		img := s.Image
		if i := strings.LastIndex(img, "/"); i >= 0 {
			img = img[i+1:]
		}
		tag := ""
		if i := strings.LastIndex(img, ":"); i >= 0 {
			tag = img[i+1:]
		}
		if tag == "" || strings.Contains(s.Image, "${") {
			return fmt.Errorf("Dienst %s: Image braucht einen Tag (z. B. :latest)", name)
		}
		if _, ok := parseImageRef(s.Image); !ok {
			return fmt.Errorf("Dienst %s: Image %q ungültig", name, s.Image)
		}
		if s.NetworkMode == "host" && !m.Requirements.HostNetwork {
			return fmt.Errorf("Dienst %s: network_mode host nicht angemeldet", name)
		}
	}
	return nil
}

func validPort(p int) bool { return p >= 1 && p <= 65535 }

// checkSettingValue prüft einen Wert für eine Einstellung. Werte landen in
// Hochkommas in der .env-Datei – deshalb sind ' und Steuerzeichen verboten.
func checkSettingValue(s SettingSpec, v string) error {
	for _, r := range v {
		if r == '\'' || r < 0x20 || r == 0x7f {
			return fmt.Errorf("unerlaubtes Zeichen")
		}
	}
	switch s.Type {
	case "number":
		if v == "" || len(v) > 9 || strings.Trim(v, "0123456789") != "" {
			return fmt.Errorf("keine Zahl")
		}
	case "password":
		if n := len([]rune(v)); n < 8 || n > 128 {
			return fmt.Errorf("Länge")
		}
	default:
		if len([]rune(v)) > 200 {
			return fmt.Errorf("zu lang")
		}
	}
	return nil
}
