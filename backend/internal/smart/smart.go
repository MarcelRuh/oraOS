// Package smart liest den Plattenzustand über `smartctl --json` und bewertet
// ihn als Ampel: in Ordnung, beobachten, tauschen – oder unbekannt.
//
// smartctl meldet Probleme über die Bits seines Exit-Codes und liefert die
// Werte trotzdem als JSON. Ein Exit-Code ungleich 0 ist deshalb kein Fehler
// des Aufrufs, sondern Teil der Bewertung.
package smart

import (
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"
)

// Health ist die Ampel für eine Platte.
type Health string

const (
	HealthOK      Health = "ok"      // in Ordnung
	HealthWarning Health = "warning" // beobachten
	HealthFailing Health = "failing" // tauschen
	HealthUnknown Health = "unknown" // nicht prüfbar
)

// Summary ist der deutsche Kurztext zur Ampel.
func (h Health) Summary() string {
	switch h {
	case HealthOK:
		return "In Ordnung"
	case HealthWarning:
		return "Beobachten"
	case HealthFailing:
		return "Tauschen"
	default:
		return "Unbekannt"
	}
}

// Exit-Bits von smartctl (siehe smartctl(8), Abschnitt RETURN VALUES).
const (
	bitCmdLine    = 1 << 0 // Aufruf nicht verstanden / Gerätetyp unbekannt
	bitOpen       = 1 << 1 // Gerät nicht geöffnet oder im Ruhezustand
	bitCommand    = 1 << 2 // ein SMART-Befehl schlug fehl
	bitFailing    = 1 << 3 // Platte meldet „DISK FAILING“
	bitPrefailNow = 1 << 4 // Vorausfall-Wert jetzt unter der Grenze
	bitPastThresh = 1 << 5 // ein Wert war früher unter der Grenze
	bitErrorLog   = 1 << 6 // Fehlerprotokoll enthält Einträge
	bitSelfTest   = 1 << 7 // Selbsttest-Protokoll enthält Fehler
)

// Grenzwerte für Warnungen.
const (
	hddHotC        = 55 // ab hier ist eine Festplatte zu warm
	ssdHotC        = 70 // ab hier ist eine SSD zu warm
	wearWarnPct    = 90 // Verschleiß einer SSD in Prozent
	maxAttributes  = 512
	maxMessageText = 300
)

// Attribute ist ein ATA-SMART-Wert.
type Attribute struct {
	ID         int    `json:"id"`
	Name       string `json:"name"`
	Value      int    `json:"value"`
	Worst      int    `json:"worst"`
	Threshold  int    `json:"threshold"`
	Raw        uint64 `json:"raw"`
	RawText    string `json:"rawText"`
	Prefailure bool   `json:"prefailure"`
	WhenFailed string `json:"whenFailed,omitempty"` // "", "now", "past"
}

// Report ist der bewertete Zustand einer Platte.
type Report struct {
	Health    Health   `json:"health"`
	Summary   string   `json:"summary"`
	Reasons   []string `json:"reasons"` // warum nicht „in Ordnung“ – deutsch
	Notes     []string `json:"notes"`   // Hinweise ohne Einfluss auf die Ampel
	Standby   bool     `json:"standby"` // Platte ruhte, Werte stammen ggf. von früher
	Supported bool     `json:"supported"`

	Protocol       string      `json:"protocol,omitempty"` // ATA, NVMe, SCSI
	Model          string      `json:"model,omitempty"`
	Serial         string      `json:"serial,omitempty"`
	Firmware       string      `json:"firmware,omitempty"`
	CapacityBytes  uint64      `json:"capacityBytes,omitempty"`
	RotationRPM    *int        `json:"rotationRpm,omitempty"` // 0 = SSD
	TemperatureC   *int        `json:"temperatureC,omitempty"`
	PowerOnHours   *uint64     `json:"powerOnHours,omitempty"`
	PowerCycles    *uint64     `json:"powerCycles,omitempty"`
	PercentageUsed *int        `json:"percentageUsed,omitempty"` // Verschleiß (NVMe)
	Attributes     []Attribute `json:"attributes,omitempty"`
	ExitStatus     int         `json:"exitStatus"`
	CheckedAt      time.Time   `json:"checkedAt"`
}

// ---- Rohformat von smartctl --json (nur die genutzten Felder) ----

type raw struct {
	JSONFormatVersion []int `json:"json_format_version"`
	Smartctl          struct {
		ExitStatus *int `json:"exit_status"`
		Messages   []struct {
			String   string `json:"string"`
			Severity string `json:"severity"`
		} `json:"messages"`
	} `json:"smartctl"`
	Device struct {
		Protocol string `json:"protocol"`
	} `json:"device"`
	ModelName    string `json:"model_name"`
	SerialNumber string `json:"serial_number"`
	Firmware     string `json:"firmware_version"`
	UserCapacity struct {
		Bytes uint64 `json:"bytes"`
	} `json:"user_capacity"`
	RotationRate *int `json:"rotation_rate"`
	SmartSupport *struct {
		Available *bool `json:"available"`
		Enabled   *bool `json:"enabled"`
	} `json:"smart_support"`
	SmartStatus *struct {
		Passed *bool `json:"passed"`
	} `json:"smart_status"`
	Temperature *struct {
		Current *int `json:"current"`
	} `json:"temperature"`
	PowerOnTime *struct {
		Hours *uint64 `json:"hours"`
	} `json:"power_on_time"`
	PowerCycleCount *uint64 `json:"power_cycle_count"`
	ATAAttributes   *struct {
		Table []struct {
			ID         int    `json:"id"`
			Name       string `json:"name"`
			Value      int    `json:"value"`
			Worst      int    `json:"worst"`
			Thresh     int    `json:"thresh"`
			WhenFailed string `json:"when_failed"`
			Flags      struct {
				Prefailure bool `json:"prefailure"`
			} `json:"flags"`
			Raw struct {
				Value  uint64 `json:"value"`
				String string `json:"string"`
			} `json:"raw"`
		} `json:"table"`
	} `json:"ata_smart_attributes"`
	ATASelfTestLog *struct {
		Standard *struct {
			ErrorCountTotal    int `json:"error_count_total"`
			ErrorCountOutdated int `json:"error_count_outdated"`
		} `json:"standard"`
	} `json:"ata_smart_self_test_log"`
	NVMeHealth *struct {
		CriticalWarning         *int    `json:"critical_warning"`
		Temperature             *int    `json:"temperature"`
		AvailableSpare          *int    `json:"available_spare"`
		AvailableSpareThreshold *int    `json:"available_spare_threshold"`
		PercentageUsed          *int    `json:"percentage_used"`
		MediaErrors             *uint64 `json:"media_errors"`
		NumErrLogEntries        *uint64 `json:"num_err_log_entries"`
		PowerOnHours            *uint64 `json:"power_on_hours"`
		PowerCycles             *uint64 `json:"power_cycles"`
	} `json:"nvme_smart_health_information_log"`
	SCSIGrownDefects *uint64 `json:"scsi_grown_defect_list"`
}

// ErrNoJSON heißt: smartctl hat keine verwertbare JSON-Ausgabe geliefert.
var ErrNoJSON = errors.New("smartctl lieferte keine lesbare Ausgabe")

var standbyRe = regexp.MustCompile(`(?i)device is in (standby|sleep|idle)`)

// Parse bewertet die JSON-Ausgabe von `smartctl --json --all`. exitCode ist
// der Exit-Code des Programms; maßgeblich ist aber smartctl.exit_status aus
// dem JSON, falls vorhanden.
func Parse(out []byte, exitCode int, now time.Time) (*Report, error) {
	var r raw
	if len(out) == 0 {
		return nil, ErrNoJSON
	}
	if err := json.Unmarshal(out, &r); err != nil {
		return nil, fmt.Errorf("%w: %v", ErrNoJSON, err)
	}
	if len(r.JSONFormatVersion) == 0 || r.JSONFormatVersion[0] != 1 {
		return nil, fmt.Errorf("%w: unbekanntes JSON-Format %v", ErrNoJSON, r.JSONFormatVersion)
	}
	status := exitCode
	if r.Smartctl.ExitStatus != nil {
		status = *r.Smartctl.ExitStatus
	}
	rep := &Report{
		Protocol:      clean(r.Device.Protocol),
		Model:         clean(r.ModelName),
		Serial:        clean(r.SerialNumber),
		Firmware:      clean(r.Firmware),
		CapacityBytes: r.UserCapacity.Bytes,
		RotationRPM:   r.RotationRate,
		ExitStatus:    status,
		CheckedAt:     now.UTC(),
		Reasons:       []string{},
		Notes:         []string{},
	}
	var msgs []string
	for _, m := range r.Smartctl.Messages {
		msgs = append(msgs, m.String)
	}

	// Ruhezustand: smartctl bricht mit -n standby vor jeder Abfrage ab.
	if status&bitOpen != 0 && standbyRe.MatchString(strings.Join(msgs, "\n")) {
		rep.Standby = true
		return rep.finish(HealthUnknown, "Die Platte ruht gerade und wurde für die Prüfung nicht geweckt."), nil
	}
	if status&(bitCmdLine|bitOpen) != 0 {
		why := "Die SMART-Werte dieser Platte lassen sich nicht abfragen"
		if m := firstError(r); m != "" {
			why += " (" + m + ")"
		}
		return rep.finish(HealthUnknown, why+"."), nil
	}
	if s := r.SmartSupport; s != nil {
		if s.Available != nil && !*s.Available {
			return rep.finish(HealthUnknown, "Die Platte unterstützt kein SMART."), nil
		}
		if s.Enabled != nil && !*s.Enabled {
			return rep.finish(HealthUnknown, "SMART ist auf dieser Platte ausgeschaltet."), nil
		}
	}

	rep.Supported = r.SmartStatus != nil || r.NVMeHealth != nil || r.ATAAttributes != nil
	if r.Temperature != nil {
		rep.TemperatureC = r.Temperature.Current
	}
	if r.PowerOnTime != nil {
		rep.PowerOnHours = r.PowerOnTime.Hours
	}
	rep.PowerCycles = r.PowerCycleCount

	var failing, warning []string

	// 1. Urteil der Platte selbst.
	if (r.SmartStatus != nil && r.SmartStatus.Passed != nil && !*r.SmartStatus.Passed) || status&bitFailing != 0 {
		failing = append(failing, "Die Platte meldet selbst einen bevorstehenden Ausfall.")
	}

	// 2. ATA-Werte.
	if a := r.ATAAttributes; a != nil {
		for i, t := range a.Table {
			if i >= maxAttributes {
				break
			}
			attr := Attribute{
				ID: t.ID, Name: clean(t.Name), Value: t.Value, Worst: t.Worst, Threshold: t.Thresh,
				Raw: t.Raw.Value, RawText: clean(t.Raw.String), Prefailure: t.Flags.Prefailure,
				WhenFailed: strings.ToLower(strings.TrimSpace(t.WhenFailed)),
			}
			if attr.WhenFailed == "-" {
				attr.WhenFailed = ""
			}
			rep.Attributes = append(rep.Attributes, attr)
			switch {
			case attr.WhenFailed == "now" && attr.Prefailure:
				failing = append(failing, fmt.Sprintf("Kritischer Wert unter der Grenze: %s.", attr.Name))
			case attr.WhenFailed == "now":
				warning = append(warning, fmt.Sprintf("Verschleißwert unter der Grenze: %s.", attr.Name))
			case attr.WhenFailed == "past":
				warning = append(warning, fmt.Sprintf("Ein Wert war früher schon einmal unter der Grenze: %s.", attr.Name))
			}
			if w := counterWarning(attr); w != "" {
				warning = append(warning, w)
			}
			if attr.ID == 199 && attr.Raw > 0 {
				rep.Notes = append(rep.Notes, fmt.Sprintf("%d Übertragungsfehler am Kabel gezählt – bei weiter steigender Zahl das Kabel tauschen.", attr.Raw))
			}
		}
	}
	if status&bitPrefailNow != 0 && !hasPrefix(failing, "Kritischer Wert") {
		failing = append(failing, "Ein kritischer Wert liegt unter der Grenze des Herstellers.")
	}
	if status&bitPastThresh != 0 && !hasPrefix(warning, "Ein Wert war früher") && !hasPrefix(warning, "Verschleißwert") {
		warning = append(warning, "Ein Wert war früher schon einmal unter der Grenze des Herstellers.")
	}

	// 3. Selbsttests.
	selfTestFailed := status&bitSelfTest != 0
	if l := r.ATASelfTestLog; l != nil && l.Standard != nil && l.Standard.ErrorCountTotal > l.Standard.ErrorCountOutdated {
		selfTestFailed = true
	}
	if selfTestFailed {
		warning = append(warning, "Ein Selbsttest der Platte ist fehlgeschlagen.")
	}

	// 4. NVMe.
	if n := r.NVMeHealth; n != nil {
		if rep.TemperatureC == nil {
			rep.TemperatureC = n.Temperature
		}
		if rep.PowerOnHours == nil {
			rep.PowerOnHours = n.PowerOnHours
		}
		if rep.PowerCycles == nil {
			rep.PowerCycles = n.PowerCycles
		}
		rep.PercentageUsed = n.PercentageUsed
		if n.CriticalWarning != nil {
			cw := *n.CriticalWarning
			if cw&0x01 != 0 {
				failing = append(failing, "Die Ersatzspeicher-Reserve ist aufgebraucht.")
			}
			if cw&0x02 != 0 {
				warning = append(warning, "Die SSD meldet eine zu hohe oder zu niedrige Temperatur.")
			}
			if cw&0x04 != 0 {
				failing = append(failing, "Die SSD meldet, dass ihre Zuverlässigkeit gesunken ist.")
			}
			if cw&0x08 != 0 {
				failing = append(failing, "Die SSD hat sich auf „nur lesen“ geschaltet.")
			}
			if cw&0x10 != 0 {
				warning = append(warning, "Der Pufferspeicher der SSD arbeitet nicht mehr zuverlässig.")
			}
		}
		if n.MediaErrors != nil && *n.MediaErrors > 0 {
			warning = append(warning, fmt.Sprintf("%d Datenfehler auf dem Speicher gezählt.", *n.MediaErrors))
		}
		if n.NumErrLogEntries != nil && *n.NumErrLogEntries > 0 {
			rep.Notes = append(rep.Notes, "Das Fehlerprotokoll der SSD enthält Einträge (oft harmlos).")
		}
	}
	if p := rep.PercentageUsed; p != nil {
		switch {
		case *p >= 100:
			warning = append(warning, "Die vom Hersteller angegebene Lebensdauer ist erreicht.")
		case *p >= wearWarnPct:
			warning = append(warning, fmt.Sprintf("Die Lebensdauer ist zu %d %% verbraucht.", *p))
		}
	}

	// 5. SCSI/SAS.
	if g := r.SCSIGrownDefects; g != nil && *g > 0 {
		warning = append(warning, fmt.Sprintf("%d defekte Bereiche wurden bereits ersetzt.", *g))
	}

	// 6. Temperatur.
	if t := rep.TemperatureC; t != nil {
		hot := ssdHotC
		if rep.RotationRPM != nil && *rep.RotationRPM > 0 {
			hot = hddHotC
		}
		if *t >= hot && *t < 150 {
			warning = append(warning, fmt.Sprintf("Die Platte ist sehr warm (%d °C).", *t))
		}
	}

	// 7. Hinweise ohne Einfluss auf die Ampel.
	if status&bitCommand != 0 {
		rep.Notes = append(rep.Notes, "Nicht alle SMART-Abfragen waren erfolgreich.")
	}
	if status&bitErrorLog != 0 && r.NVMeHealth == nil {
		rep.Notes = append(rep.Notes, "Das Fehlerprotokoll der Platte enthält Einträge (oft alt und harmlos).")
	}

	switch {
	case len(failing) > 0:
		rep.Reasons = append(failing, warning...)
		return rep.finish(HealthFailing), nil
	case len(warning) > 0:
		rep.Reasons = warning
		return rep.finish(HealthWarning), nil
	case !rep.Supported:
		return rep.finish(HealthUnknown, "Die Platte lieferte keine SMART-Werte."), nil
	default:
		return rep.finish(HealthOK), nil
	}
}

func (r *Report) finish(h Health, reasons ...string) *Report {
	r.Health = h
	r.Summary = h.Summary()
	r.Reasons = append(r.Reasons, reasons...)
	return r
}

// counterWarning bewertet Zähler, die schon ab 1 auf Verschleiß hindeuten.
func counterWarning(a Attribute) string {
	n := a.Raw
	if n == 0 || n > 1<<32 { // sehr große Rohwerte sind herstellerspezifisch gepackt
		return ""
	}
	switch a.ID {
	case 5:
		return fmt.Sprintf("%d defekte Sektoren wurden bereits ersetzt.", n)
	case 187:
		return fmt.Sprintf("%d nicht korrigierbare Lesefehler gemeldet.", n)
	case 197:
		return fmt.Sprintf("%d Sektoren sind unlesbar und warten auf Ersatz.", n)
	case 198:
		return fmt.Sprintf("%d Sektoren ließen sich beim Selbsttest nicht lesen.", n)
	}
	return ""
}

func firstError(r raw) string {
	for _, m := range r.Smartctl.Messages {
		if m.Severity == "error" && m.String != "" {
			return clean(m.String)
		}
	}
	return ""
}

func hasPrefix(list []string, p string) bool {
	for _, s := range list {
		if strings.HasPrefix(s, p) {
			return true
		}
	}
	return false
}

// clean kürzt Text von der Platte und entfernt Steuerzeichen.
func clean(s string) string {
	s = strings.Map(func(r rune) rune {
		if r < 0x20 || r == 0x7f {
			return -1
		}
		return r
	}, s)
	s = strings.TrimSpace(s)
	if len(s) > maxMessageText {
		cut := maxMessageText
		for cut > 0 && !utf8.RuneStart(s[cut]) {
			cut--
		}
		s = s[:cut] + "…"
	}
	return s
}
