package storage

import (
	"context"
	"encoding/json"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"oraos/internal/disks"
	"oraos/internal/plans"
	"oraos/internal/smart"
	"oraos/internal/svc"
)

const (
	keyLooks    = "drive.looks"
	maxLookName = 40
	// slowUSB: Bis hierhin (USB 2) bremst die Verbindung jede Festplatte aus.
	slowUSB = 480
	// driveMapTimeout begrenzt die Anfrage, wenn ein Laufwerk nicht antwortet.
	driveMapTimeout = 25 * time.Second
)

var (
	lookColors = []string{"", "violet", "blue", "teal", "rose", "sand", "slate"}
	lookIcons  = []string{"", "disk", "media", "backup", "star", "camera", "folder", "image", "server", "vm", "lock"}
	kernelName = regexp.MustCompile(`^[a-z]{1,8}[a-z0-9]{0,23}$`)
)

// DriveLook ist die eigene Darstellung eines Laufwerks. Sie gilt für alle
// Verwalter dieses Servers und ändert am Laufwerk selbst nichts.
type DriveLook struct {
	Name  string `json:"name"`
	Color string `json:"color"`
	Icon  string `json:"icon"`
}

// USBLink beschreibt die ausgehandelte USB-Verbindung.
type USBLink struct {
	Mbps float64 `json:"mbps"`
	Slow bool    `json:"slow"`
	// USB3: Das Gerät kann laut eigener Angabe vermutlich mehr als USB 2.
	USB3 bool `json:"usb3"`
	Hub  bool `json:"hub"`
}

// DriveStatus ergänzt den Plattenbestand um Messwerte und Darstellung.
type DriveStatus struct {
	ByID         string       `json:"byId"`
	Standby      bool         `json:"standby"`
	TemperatureC *int         `json:"temperatureC,omitempty"`
	Health       smart.Health `json:"health,omitempty"`
	Summary      string       `json:"summary,omitempty"`
	CheckedAt    *time.Time   `json:"checkedAt,omitempty"`
	WearPercent  *int         `json:"wearPercent,omitempty"`
	BadSectors   *uint64      `json:"badSectors,omitempty"`
	USB          *USBLink     `json:"usb,omitempty"`
	Look         *DriveLook   `json:"look,omitempty"`
}

// health liefert den SMART-Dienst; ohne gemeinsamen Dienst einen eigenen.
func (s *Service) health() *smart.Service {
	s.smartOnce.Do(func() {
		if s.SMART == nil {
			s.SMART = smart.NewService(s.Run, smart.DefaultTTL, smart.DefaultParallel)
		}
	})
	return s.SMART
}

func (s *Service) looks(ctx context.Context) (map[string]DriveLook, error) {
	raw, ok, err := s.Store.Setting(ctx, keyLooks)
	if err != nil {
		return nil, svc.Internal("Die Darstellung der Laufwerke konnte nicht gelesen werden.", err)
	}
	m := map[string]DriveLook{}
	if ok && (json.Unmarshal([]byte(raw), &m) != nil || m == nil) {
		s.log().Warn("Darstellung der Laufwerke unlesbar, Standard wird verwendet")
		m = map[string]DriveLook{}
	}
	return m, nil
}

// DriveMap liest Messwerte und Darstellung aller Laufwerke. Schlafende
// Laufwerke werden nicht geweckt und melden ihre letzten bekannten Werte.
func (s *Service) DriveMap(ctx context.Context) ([]DriveStatus, error) {
	ctx, cancel := context.WithTimeout(ctx, driveMapTimeout)
	defer cancel()
	inv, err := s.Disks.Identify(ctx)
	if err != nil {
		return nil, err
	}
	looks, err := s.looks(ctx)
	if err != nil {
		return nil, err
	}
	var targets []smart.Target
	for _, d := range inv.Disks {
		if d.ByID != "" {
			targets = append(targets, smart.Target{ByID: d.ByID, Serial: d.Serial})
		}
	}
	// Ein stummes Laufwerk darf die Übersicht der anderen nicht verhindern.
	reports, err := s.health().CheckMany(ctx, targets)
	if err != nil {
		s.log().Debug("SMART-Werte teilweise nicht lesbar", "err", err)
	}
	out := make([]DriveStatus, 0, len(targets))
	for _, d := range inv.Disks {
		if d.ByID == "" {
			continue
		}
		v := DriveStatus{ByID: d.ByID}
		if r := reports[d.ByID]; r != nil {
			v.Standby, v.TemperatureC, v.Health, v.Summary = r.Standby, r.TemperatureC, r.Health, r.Summary
			if !r.CheckedAt.IsZero() {
				v.CheckedAt = new(r.CheckedAt)
			}
			if n, ok := r.Wear(); ok {
				v.WearPercent = &n
			}
			if n, ok := r.BadSectors(); ok {
				v.BadSectors = &n
			}
		}
		if d.Transport == "usb" {
			v.USB = usbLink(s.sysfs(), path.Base(d.DevPath))
		}
		if l, ok := looks[d.ByID]; ok {
			v.Look = &l
		}
		out = append(out, v)
	}
	return out, nil
}

// SetDriveLook speichert Anzeigename, Farbe und Symbol. Eine leere Darstellung
// entfernt den Eintrag, auch wenn das Laufwerk gerade nicht angeschlossen ist.
func (s *Service) SetDriveLook(ctx context.Context, a plans.Actor, byID string, l DriveLook) (DriveLook, error) {
	if !a.Admin {
		return DriveLook{}, svc.Forbidden("forbidden", "Nur Verwalter dürfen Laufwerke umbenennen.")
	}
	l.Name = strings.TrimSpace(l.Name)
	if !utf8.ValidString(l.Name) || utf8.RuneCountInString(l.Name) > maxLookName || strings.ContainsFunc(l.Name, unicode.IsControl) {
		return DriveLook{}, svc.Bad("invalid_name", "Der Name darf höchstens 40 Zeichen lang sein.")
	}
	if !slices.Contains(lookColors, l.Color) || !slices.Contains(lookIcons, l.Icon) {
		return DriveLook{}, svc.Bad("invalid_look", "Wähle eine der angebotenen Farben und Symbole.")
	}
	s.lookMu.Lock()
	defer s.lookMu.Unlock()
	looks, err := s.looks(ctx)
	if err != nil {
		return DriveLook{}, err
	}
	if _, known := looks[byID]; !known || l != (DriveLook{}) {
		inv, err := s.Disks.Identify(ctx)
		if err != nil {
			return DriveLook{}, err
		}
		if _, ok := inv.Lookup(byID); !ok {
			return DriveLook{}, svc.NotFound("disk_unknown", disks.ErrUnknownDisk.Error())
		}
	}
	if l == (DriveLook{}) {
		delete(looks, byID)
	} else {
		looks[byID] = l
	}
	raw, err := json.Marshal(looks)
	if err != nil {
		return DriveLook{}, svc.Internal("Die Darstellung wurde nicht gespeichert.", err)
	}
	if err := s.Store.SetSetting(ctx, keyLooks, string(raw)); err != nil {
		return DriveLook{}, svc.Internal("Die Darstellung wurde nicht gespeichert.", err)
	}
	return l, svc.Audit(ctx, s.Store, s.log(), a, "storage.look", "done", map[string]any{"disk": byID, "look": l})
}

func (s *Service) sysfs() string {
	if s.Sysfs != "" {
		return s.Sysfs
	}
	return "/sys"
}

// usbLink sucht zum Blockgerät das nächstgelegene USB-Gerät im Gerätebaum des
// Kernels und liest dessen ausgehandelte Geschwindigkeit. Es wird nur gelesen.
func usbLink(root, kname string) *USBLink {
	if !kernelName.MatchString(kname) {
		return nil
	}
	root, err := filepath.EvalSymlinks(root)
	if err != nil {
		return nil
	}
	dir, err := filepath.EvalSymlinks(filepath.Join(root, "block", kname))
	if err != nil {
		return nil
	}
	for ; strings.HasPrefix(dir, root+"/"); dir = filepath.Dir(dir) {
		if sysfsValue(dir, "busnum") == "" {
			continue
		}
		mbps, err := strconv.ParseFloat(sysfsValue(dir, "speed"), 64)
		if err != nil || !(mbps > 0 && mbps < 1e6) {
			return nil
		}
		// USB-3-Geräte melden sich an einem USB-2-Anschluss als Version 2.10.
		version, _ := strconv.ParseFloat(sysfsValue(dir, "version"), 64)
		return &USBLink{
			Mbps: mbps,
			Slow: mbps <= slowUSB,
			USB3: mbps > slowUSB || version >= 2.1,
			Hub:  strings.Contains(filepath.Base(dir), "."),
		}
	}
	return nil
}

func sysfsValue(dir, name string) string {
	b, err := os.ReadFile(filepath.Join(dir, name))
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(b))
}
