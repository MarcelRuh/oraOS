package apps

import (
	"context"
	_ "embed"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"gopkg.in/yaml.v3"

	"oraos/internal/svc"
)

// Prozessor-Architekturen der Apps. Drei Stufen:
//
//  1. platforms.json nennt für jedes Image des Katalogs die Architekturen laut
//     Registry (erneuern: TestRefreshPlatforms). Damit zeigt der Store ohne
//     eine einzige Abfrage, was auf diesem Gerät läuft.
//  2. Vor dem Herunterladen (eigene Apps, Updates) fragt oraOS die Registry
//     nach allen Diensten der Compose-Datei.
//  3. Nach dem Herunterladen und vor dem Start zählt, was wirklich auf dem
//     Gerät liegt.
//
// Lässt sich eine Angabe nicht prüfen (kein Netz, private Registry, selbst
// gebaut), hält das eine eigene App nicht auf – Stufe 3 greift trotzdem.

//go:embed platforms.json
var platformsRaw []byte

type imagePlatforms struct {
	Digest  string   `json:"digest"`
	Arch    []string `json:"arch"`
	Checked string   `json:"checked"`
}

type platformData struct {
	Images map[string]imagePlatforms `json:"images"`
}

func loadPlatforms() (platformData, error) {
	var d platformData
	err := json.Unmarshal(platformsRaw, &d)
	return d, err
}

// knownPlatforms sind die mitgelieferten Angaben (nur lesen).
var knownPlatforms = sync.OnceValue(func() map[string]imagePlatforms {
	d, err := loadPlatforms()
	if err != nil {
		return nil // dann gilt jedes Image als ungeprüft
	}
	return d.Images
})

// serviceImage ist das Image eines Dienstes; Platform ist die ausdrückliche Zielvorgabe.
type serviceImage struct {
	Service, Image, Platform string
}

// serviceImages liest alle Dienste mit Image – aus einer Compose-Datei oder
// der Ausgabe von „compose config“ (JSON ist auch gültiges YAML).
func serviceImages(compose []byte) ([]serviceImage, error) {
	var doc struct {
		Services map[string]struct {
			Image    string `yaml:"image"`
			Platform string `yaml:"platform"`
		} `yaml:"services"`
	}
	if err := yaml.Unmarshal(compose, &doc); err != nil {
		return nil, err
	}
	var out []serviceImage
	for _, n := range sortedKeys(doc.Services) {
		if sv := doc.Services[n]; sv.Image != "" {
			out = append(out, serviceImage{n, sv.Image, sv.Platform})
		}
	}
	return out, nil
}

// archLabel nennt eine Architektur so, dass man sie zuordnen kann.
func archLabel(arch string) string {
	switch arch {
	case "amd64":
		return "Intel/AMD (amd64)"
	case "arm64":
		return "ARM (arm64)"
	case "arm":
		return "ARM (32 Bit)"
	case "386":
		return "Intel/AMD (32 Bit)"
	}
	return arch
}

func archList(arch []string, and string) string {
	l := make([]string, 0, len(arch))
	for _, a := range arch {
		l = append(l, archLabel(a))
	}
	if n := len(l); n > 1 {
		return strings.Join(l[:n-1], ", ") + and + l[n-1]
	}
	return strings.Join(l, "")
}

// --- Katalog ----------------------------------------------------------------

// catalogArchs sind die Architekturen, für die oraOS Apps freigibt.
var catalogArchs = []string{"amd64", "arm64"}

// compat sagt, wo eine Katalog-App läuft: arch sind die freigegebenen
// Architekturen, reason nennt für jede andere den Grund.
type compat struct {
	needsAMD64 bool
	arch       []string
	reason     map[string]Localized
}

// catalogCompat gleicht die Angabe im Katalog mit den geprüften Images aller
// Dienste ab. Eine App zählt für eine Architektur nur, wenn jedes Image sie
// anbietet. Ohne Nachweis keine Freigabe, auch auf Intel/AMD.
func catalogCompat(m *Manifest, known map[string]imagePlatforms) (compat, error) {
	c := compat{arch: []string{}, reason: map[string]Localized{}}
	images, err := serviceImages(m.Compose)
	if err != nil {
		return c, err
	}
	for _, i := range images {
		if !slices.Contains(known[i.Image].Arch, "arm64") {
			c.needsAMD64 = true
		}
		if len(known[i.Image].Arch) == 0 {
			for _, a := range catalogArchs {
				c.reason[a] = Localized{
					De: fmt.Sprintf("Das Container-Image %s konnte nicht verifiziert werden.", i.Image),
					En: fmt.Sprintf("The container image %s could not be verified.", i.Image),
				}
			}
			return c, nil
		}
	}
	for _, a := range catalogArchs {
		if !slices.Contains(m.Requirements.Arch, a) {
			c.reason[a] = notReleased(m, images, known, a)
			continue
		}
		var why *Localized
		for _, i := range images {
			p := known[i.Image]
			if !slices.Contains(p.Arch, a) {
				why = missingImage(i.Image, p.Arch, a)
				break
			}
		}
		if why != nil {
			c.reason[a] = *why
			continue
		}
		c.arch = append(c.arch, a)
	}
	return c, nil
}

func missingImage(image string, has []string, arch string) *Localized {
	return &Localized{
		De: fmt.Sprintf("Das Image %s gibt es nicht für %s, nur für %s.", image, archLabel(arch), archList(has, " und ")),
		En: fmt.Sprintf("The image %s is not available for %s, only for %s.", image, archLabel(arch), archList(has, " and ")),
	}
}

func notReleased(m *Manifest, images []serviceImage, known map[string]imagePlatforms, arch string) Localized {
	for _, i := range images {
		if p, ok := known[i.Image]; ok && !slices.Contains(p.Arch, arch) {
			return *missingImage(i.Image, p.Arch, arch)
		}
	}
	return Localized{
		De: fmt.Sprintf("%s ist in oraOS nur für %s freigegeben.", m.Name, archList(m.Requirements.Arch, " und ")),
		En: fmt.Sprintf("%s is only released for %s in oraOS.", m.Name, archList(m.Requirements.Arch, " and ")),
	}
}

func (m *Manifest) supports(arch string) bool { return slices.Contains(m.compat.arch, arch) }

// unsupported nennt den Grund, warum die App auf arch nicht läuft (leer: läuft).
func (m *Manifest) unsupported(arch string) Localized {
	if m.supports(arch) {
		return Localized{}
	}
	if r, ok := m.compat.reason[arch]; ok {
		return r
	}
	return Localized{
		De: fmt.Sprintf("%s gibt es nicht für %s.", m.Name, archLabel(arch)),
		En: fmt.Sprintf("%s is not available for %s.", m.Name, archLabel(arch)),
	}
}

// arch ist die Architektur dieses Geräts.
func (s *Service) arch() string { return s.registry().arch() }

// --- Prüfung vor dem Herunterladen ------------------------------------------

// Emulation ist eine separate, experimentelle Installationsoption. Sie
// ändert keine native Freigabe und setzt vollständige amd64-Nachweise voraus.
func (m *Manifest) canEmulate(host string) bool {
	return host == "arm64" && m.compat.needsAMD64 && m.supports("amd64")
}

// composeFor wird auch vor Updates und beim Bearbeiten aufgerufen. Nur
// Dienste ohne ARM-Image werden übersetzt. Ein neues natives Image hat Vorrang.
func (m *Manifest) composeFor(host string, allow bool) ([]byte, error) {
	if m.supports(host) {
		return m.Compose, nil
	}
	if !allow || !m.canEmulate(host) || !runsOn(host, "amd64") {
		return nil, errArch(m.unsupported(host))
	}
	var doc yaml.Node
	if err := yaml.Unmarshal(m.Compose, &doc); err != nil {
		return nil, err
	}
	if len(doc.Content) == 0 {
		return nil, fmt.Errorf("compose.yaml ist leer")
	}
	services := mapValue(doc.Content[0], "services")
	if services == nil || services.Kind != yaml.MappingNode {
		return nil, fmt.Errorf("Dienste fehlen")
	}
	for i := 1; i < len(services.Content); i += 2 {
		service := services.Content[i]
		img := mapValue(service, "image")
		if img == nil || !slices.Contains(knownPlatforms()[img.Value].Arch, "amd64") || mapValue(service, "platform") != nil {
			return nil, fmt.Errorf("Dienst %s hat keine eindeutige Plattform", services.Content[i-1].Value)
		}
		if !slices.Contains(knownPlatforms()[img.Value].Arch, host) {
			setPath(service, "platform", quoted("linux/amd64"))
		}
	}
	return yaml.Marshal(&doc)
}

// binfmtDir enthält die eingerichteten Emulatoren (QEMU).
var binfmtDir = "/proc/sys/fs/binfmt_misc"

var qemuNames = map[string]string{"amd64": "x86_64", "386": "i386", "arm64": "aarch64", "arm": "arm"}

func nativeArch(host, arch string) bool {
	return arch == host || (host == "amd64" && arch == "386") || (host == "arm64" && arch == "arm")
}

// runsOn meldet, ob ein Gerät mit Architektur host Programme für arch
// ausführt: dieselbe, die 32-Bit-Fassung oder über einen eingerichteten
// Emulator.
func runsOn(host, arch string) bool {
	if nativeArch(host, arch) {
		return true
	}
	n, ok := qemuNames[arch]
	if !ok {
		n = arch
	}
	if !archRe.MatchString(n) {
		return false
	}
	status, err := os.ReadFile(filepath.Join(binfmtDir, "status"))
	if err != nil || strings.TrimSpace(string(status)) != "enabled" {
		return false
	}
	b, err := os.ReadFile(filepath.Join(binfmtDir, "qemu-"+n))
	if err != nil || !strings.HasPrefix(string(b), "enabled\n") {
		return false
	}
	// Ohne F (fix binary) fehlt der Interpreter im Container-Dateisystem.
	for _, line := range strings.Split(string(b), "\n") {
		if flags, ok := strings.CutPrefix(line, "flags: "); ok {
			return strings.Contains(flags, "F")
		}
	}
	return false
}

// platformArch liest „platform:“ eines Dienstes (linux/arm64/v8, arm64 …).
// Leer: keine Vorgabe.
func platformArch(p string) string {
	parts := strings.Split(strings.ToLower(strings.TrimSpace(p)), "/")
	a := parts[0]
	if len(parts) > 1 {
		a = parts[1]
	}
	switch a {
	case "linux":
		return ""
	case "x86_64", "x86-64":
		return "amd64"
	case "aarch64":
		return "arm64"
	case "armhf", "armel":
		return "arm"
	case "i386":
		return "386"
	}
	return a
}

// errArch ist die Meldung, wenn ein Image hier nicht läuft. Sie gilt wie ein
// gescheitertes Herunterladen: Die laufende App bleibt unberührt.
func errArch(msg Localized) error { return &pullError{svc.Conflict("unsupported", msg.De)} }

// fits vergleicht die Architekturen eines Images mit diesem Gerät und liefert
// die Meldung, falls es nicht läuft (sonst leer).
func (s *Service) fits(i serviceImage, has []string) Localized {
	host := s.arch()
	if want := platformArch(i.Platform); want != "" {
		if !runsOn(host, want) {
			return Localized{
				De: fmt.Sprintf("Der Dienst „%s“ verlangt mit „platform: %s“ ein Gerät mit %s. Dieses Gerät hat %s.",
					i.Service, i.Platform, archLabel(want), archLabel(host)),
				En: fmt.Sprintf("The service “%s” requires a device with %s (“platform: %s”). This device has %s.",
					i.Service, archLabel(want), i.Platform, archLabel(host)),
			}
		}
		if len(has) > 0 && !slices.Contains(has, want) {
			return serviceMissing(i, want, has)
		}
		return Localized{}
	}
	// Keine stillschweigende Emulation bei einem Architekturwechsel im Tag.
	if len(has) == 0 || slices.ContainsFunc(has, func(a string) bool { return nativeArch(host, a) }) {
		return Localized{}
	}
	return serviceMissing(i, host, has)
}

func serviceMissing(i serviceImage, arch string, has []string) Localized {
	m := missingImage(i.Image, has, arch)
	return Localized{
		De: fmt.Sprintf("Dienst „%s“: %s", i.Service, m.De),
		En: fmt.Sprintf("Service “%s”: %s", i.Service, m.En),
	}
}

// platformCheckTimeout begrenzt die Prüfung aller Dienste einer App.
const platformCheckTimeout = 30 * time.Second

// checkPlatforms prüft alle Dienste vor dem Herunterladen. trustKnown: Sagt
// platforms.json, dass das Image hier läuft, genügt das (Installation aus dem
// Katalog). Bei Updates zählt nur der Stand der Registry.
func (s *Service) checkPlatforms(ctx context.Context, images []serviceImage, trustKnown bool) error {
	ctx, cancel := context.WithTimeout(ctx, platformCheckTimeout)
	defer cancel()
	seen := map[serviceImage]bool{}
	for _, i := range images {
		key := serviceImage{Image: i.Image, Platform: i.Platform}
		if seen[key] {
			continue
		}
		seen[key] = true
		// Eine unpassende Vorgabe steht ohne Abfrage fest.
		if msg := s.fits(i, nil); msg.De != "" {
			return errArch(msg)
		}
		if p, ok := knownPlatforms()[i.Image]; ok && trustKnown && s.fits(i, p.Arch).De == "" {
			continue
		}
		has, err := s.remotePlatforms(ctx, i.Image)
		if err != nil {
			s.log().Debug("Architektur nicht prüfbar", "image", i.Image, "err", err)
			continue
		}
		if msg := s.fits(i, has); msg.De != "" {
			return errArch(msg)
		}
	}
	return nil
}

// remotePlatforms fragt die Registry nach den Architekturen eines Images.
func (s *Service) remotePlatforms(ctx context.Context, image string) ([]string, error) {
	name, digest, pinned := strings.Cut(image, "@")
	ref, ok := parseImageRef(name)
	if !ok || (pinned && !digestRe.MatchString(digest)) {
		return nil, fmt.Errorf("kein prüfbares Image: %s", image)
	}
	if !pinned {
		d, err := s.registry().Digest(ctx, ref)
		if err != nil {
			return nil, err
		}
		digest = d
	}
	return s.digestPlatforms(ctx, ref, digest)
}

// maxPlatformCache begrenzt den Zwischenspeicher. Ein Digest ändert seinen
// Inhalt nie, Einträge veralten also nicht.
const maxPlatformCache = 500

func (s *Service) digestPlatforms(ctx context.Context, ref imageRef, digest string) ([]string, error) {
	key := ref.key() + "@" + digest
	s.upd.mu.Lock()
	has, ok := s.upd.platforms[key]
	s.upd.mu.Unlock()
	if ok {
		return has, nil
	}
	has, err := s.registry().Platforms(ctx, ref, digest)
	if err != nil {
		return nil, err
	}
	s.upd.mu.Lock()
	defer s.upd.mu.Unlock()
	if s.upd.platforms == nil || len(s.upd.platforms) >= maxPlatformCache {
		s.upd.platforms = map[string][]string{}
	}
	s.upd.platforms[key] = has
	return has, nil
}

// checkUpdatePlatforms prüft die Images, die ein Update laden würde, bevor
// oraOS irgendetwas sichert oder ändert.
func (s *Service) checkUpdatePlatforms(ctx context.Context, id string, custom bool) error {
	var raw []byte
	if !custom {
		cat, err := s.catalog()
		if err != nil {
			return nil // das Update meldet den Fehler selbst
		}
		if m, ok := cat.Get(id); ok {
			ov, err := s.loadOverride(id)
			if err != nil {
				return err
			}
			raw, err = m.composeFor(s.arch(), ov.Emulate)
			if err != nil {
				return err
			}
		}
	}
	if raw == nil {
		b, err := s.composeConfig(ctx, id)
		if err != nil {
			return nil
		}
		raw = b
	}
	images, err := serviceImages(raw)
	if err != nil {
		return nil
	}
	return s.checkPlatforms(ctx, images, false)
}

// checkPulled ist die letzte Prüfung vor dem Start: Welche Architektur haben
// die Images, die jetzt auf dem Gerät liegen? pins sind fest vorgegebene
// Fassungen (Dienst → Image).
func (s *Service) checkPulled(ctx context.Context, images []serviceImage, pins map[string]string) error {
	seen := map[serviceImage]bool{}
	for _, i := range images {
		ref := i.Image
		if pin := pins[i.Service]; pin != "" {
			ref = pin
		}
		key := serviceImage{Image: ref, Platform: i.Platform}
		if seen[key] {
			continue
		}
		seen[key] = true
		li, err := s.inspectImage(ctx, ref)
		if err != nil || li.Architecture == "" {
			if want := platformArch(i.Platform); want != "" && !nativeArch(s.arch(), want) {
				return errArch(Localized{De: fmt.Sprintf("Architektur des Images %s konnte vor der Emulation nicht geprüft werden.", ref), En: fmt.Sprintf("Unable to verify the architecture of %s before emulation.", ref)})
			}
			continue // unbekannt – Docker meldet Fehler beim Start selbst
		}
		if msg := s.fits(i, []string{li.Architecture}); msg.De != "" {
			return errArch(msg)
		}
	}
	return nil
}
