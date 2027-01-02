// Package installer ist der grafische Installer des Live-Systems: Er legt auf
// einer gewählten Platte GPT-Partitionen an, kopiert das Systemabbild des
// Mediums, richtet das neue System ein (Name, Zeitzone, Tastatur, Konto) und
// macht es startfähig (GRUB für BIOS und UEFI).
//
// Alle Befehle laufen über sysexec mit einer Freigabe, deren Prüfung vor
// jedem Befehl die Platten neu einliest: Die Zielplatte muss dieselbe sein
// (Fingerabdruck), und jeder Befehl darf nur sie bzw. das eingehängte
// Zielsystem betreffen.
package installer

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"oraos/internal/auth"
	"oraos/internal/disks"
	"oraos/internal/sysexec"
	"oraos/internal/units"
)

// MinDiskBytes ist die kleinste Zielplatte (8 GB).
const MinDiskBytes = 8 << 30

// logRing ist die Zahl der Protokollzeilen, die der Installer behält.
const logRing = 500

// DiskSource liest die Platten ein (disks.Scanner oder die Entwicklungs-
// Simulation).
type DiskSource interface {
	// Identify liest die Platten ohne Signatur-Prüfung (schnell, vor jedem
	// Befehl).
	Identify(ctx context.Context) (*disks.Inventory, error)
	// Scan liest die Platten samt Datenhinweisen (für die Auswahl).
	Scan(ctx context.Context) (*disks.Inventory, error)
}

// Env ist die Umgebung des Installers.
type Env struct {
	Run   sysexec.Runner
	Disks DiskSource
	// Root ist die Dateisicht auf das eingehängte Zielsystem. Befehle
	// arbeiten immer mit sysexec.TargetRoot; in Produktion ist Root
	// dasselbe Verzeichnis, in der Entwicklung ein Testordner.
	Root string
	// Medium ist das Installationsmedium (sysexec.LiveMedium).
	Medium string
	// ZoneinfoDir prüft Zeitzonen gegen die Zeitzonen-Datenbank ("" = nicht
	// prüfen).
	ZoneinfoDir string
	// WaitParts wartet, bis die Partitionen der Platte unter by-id
	// erscheinen.
	WaitParts func(ctx context.Context, d sysexec.ByID) error
	// Used liefert die belegten Bytes des Dateisystems unter path (für den
	// Fortschritt beim Kopieren; nil = kein Fortschritt).
	Used func(path string) (uint64, error)
	Now  func() time.Time
	Log  *slog.Logger
	// NICs sind die Netzwerkkarten, die im neuen System DHCP bekommen.
	NICs    []string
	Version string
	// PowerDelay ist die Wartezeit vor Neustart/Ausschalten, damit die
	// Oberfläche die Antwort noch anzeigen kann.
	PowerDelay time.Duration
}

// Phase ist der Zustand der Installation.
type Phase string

// Phasen.
const (
	PhaseIdle    Phase = "idle"
	PhaseRunning Phase = "running"
	PhaseDone    Phase = "done"
	PhaseFailed  Phase = "failed"
)

// Status ist der aktuelle Stand (für die Oberfläche).
type Status struct {
	Phase      Phase      `json:"phase"`
	Step       string     `json:"step,omitempty"`
	StepIndex  int        `json:"stepIndex"`
	Steps      []string   `json:"steps"`
	Percent    int        `json:"percent"`
	Error      string     `json:"error,omitempty"`
	Disk       string     `json:"disk,omitempty"`
	Hostname   string     `json:"hostname,omitempty"`
	User       string     `json:"user,omitempty"`
	StartedAt  *time.Time `json:"startedAt,omitempty"`
	FinishedAt *time.Time `json:"finishedAt,omitempty"`
	Warnings   []string   `json:"warnings,omitempty"`
	LogSeq     int64      `json:"logSeq"`
	// Power ist "reboot" oder "poweroff", sobald die Aktion angestoßen ist.
	Power string `json:"power,omitempty"`
}

// Protokoll-Stufen.
const (
	LevelInfo  = "info"
	LevelWarn  = "warn"
	LevelError = "error"
	LevelCmd   = "cmd"
)

// LogEntry ist eine Zeile des Installationsprotokolls.
type LogEntry struct {
	Seq   int64     `json:"seq"`
	Time  time.Time `json:"time"`
	Level string    `json:"level"`
	Text  string    `json:"text"`
}

// Settings sind die Eingaben der Oberfläche.
type Settings struct {
	Disk     string `json:"disk"`
	Confirm  string `json:"confirm"`
	Hostname string `json:"hostname"`
	Timezone string `json:"timezone"`
	Keyboard string `json:"keyboard"`
	User     string `json:"user"`
	Password string `json:"password"`
}

// FieldError ist ein Eingabefehler in einem Feld der Oberfläche.
type FieldError struct {
	Field   string `json:"field"`
	Message string `json:"message"`
}

func (e *FieldError) Error() string { return e.Message }

// Fehler für die API.
var (
	ErrBusy      = errors.New("Die Installation läuft bereits.")
	ErrDone      = errors.New("Die Installation ist bereits abgeschlossen. Bitte neu starten.")
	ErrBadAction = errors.New("Unbekannte Aktion.")
)

// Choice ist ein Eintrag einer Auswahlliste.
type Choice struct {
	ID    string `json:"id"`
	Label string `json:"label"`
	Group string `json:"group,omitempty"`
}

// Timezones ist die feste Auswahl der Zeitzonen.
var Timezones = []Choice{
	{"Europe/Berlin", "Berlin", "Europa"},
	{"Europe/Vienna", "Wien", "Europa"},
	{"Europe/Zurich", "Zürich", "Europa"},
	{"Europe/Amsterdam", "Amsterdam", "Europa"},
	{"Europe/Brussels", "Brüssel", "Europa"},
	{"Europe/Luxembourg", "Luxemburg", "Europa"},
	{"Europe/Paris", "Paris", "Europa"},
	{"Europe/London", "London", "Europa"},
	{"Europe/Dublin", "Dublin", "Europa"},
	{"Europe/Madrid", "Madrid", "Europa"},
	{"Europe/Lisbon", "Lissabon", "Europa"},
	{"Europe/Rome", "Rom", "Europa"},
	{"Europe/Copenhagen", "Kopenhagen", "Europa"},
	{"Europe/Stockholm", "Stockholm", "Europa"},
	{"Europe/Oslo", "Oslo", "Europa"},
	{"Europe/Helsinki", "Helsinki", "Europa"},
	{"Europe/Warsaw", "Warschau", "Europa"},
	{"Europe/Prague", "Prag", "Europa"},
	{"Europe/Budapest", "Budapest", "Europa"},
	{"Europe/Athens", "Athen", "Europa"},
	{"Europe/Istanbul", "Istanbul", "Europa"},
	{"UTC", "UTC (koordinierte Weltzeit)", "Weltweit"},
	{"America/New_York", "New York", "Amerika"},
	{"America/Chicago", "Chicago", "Amerika"},
	{"America/Denver", "Denver", "Amerika"},
	{"America/Los_Angeles", "Los Angeles", "Amerika"},
	{"America/Toronto", "Toronto", "Amerika"},
	{"America/Sao_Paulo", "São Paulo", "Amerika"},
	{"Asia/Tokyo", "Tokio", "Asien"},
	{"Asia/Shanghai", "Shanghai", "Asien"},
	{"Asia/Singapore", "Singapur", "Asien"},
	{"Asia/Dubai", "Dubai", "Asien"},
	{"Asia/Kolkata", "Kolkata", "Asien"},
	{"Australia/Sydney", "Sydney", "Ozeanien"},
}

// Keyboards ist die feste Auswahl der Tastaturbelegungen (XKB).
var Keyboards = []Choice{
	{ID: "de", Label: "Deutsch"},
	{ID: "at", Label: "Deutsch (Österreich)"},
	{ID: "ch", Label: "Deutsch (Schweiz)"},
	{ID: "us", Label: "Englisch (USA)"},
	{ID: "gb", Label: "Englisch (Großbritannien)"},
	{ID: "fr", Label: "Französisch"},
}

// Defaults sind die Vorschläge der Oberfläche.
type Defaults struct {
	Hostname string `json:"hostname"`
	Timezone string `json:"timezone"`
	Keyboard string `json:"keyboard"`
	User     string `json:"user"`
}

// Info beschreibt den Installer (öffentlich, ohne Anmeldung).
type Info struct {
	Product      string   `json:"product"`
	Version      string   `json:"version"`
	MinDiskBytes uint64   `json:"minDiskBytes"`
	MinPassword  int      `json:"minPassword"`
	Timezones    []Choice `json:"timezones"`
	Keyboards    []Choice `json:"keyboards"`
	Defaults     Defaults `json:"defaults"`
}

// DiskView ist eine Platte in der Auswahl.
type DiskView struct {
	*disks.Disk
	// Confirm ist der Text, den die Person zur Bestätigung eintippt
	// (Seriennummer oder WWN).
	Confirm  string `json:"confirm,omitempty"`
	Eligible bool   `json:"eligible"`
	Why      string `json:"why,omitempty"`
}

// DiskList ist die Plattenauswahl.
type DiskList struct {
	Disks      []DiskView `json:"disks"`
	FailClosed bool       `json:"failClosed"`
	Warnings   []string   `json:"warnings,omitempty"`
	Container  string     `json:"container,omitempty"`
	ScannedAt  time.Time  `json:"scannedAt"`
	MinBytes   uint64     `json:"minBytes"`
}

// Schritte der Installation mit ihrem Anteil am Fortschritt.
type stepDef struct {
	name     string
	from, to int
	run      func(in *Installer, ctx context.Context, j *job) error
}

var steps = []stepDef{
	{"Platte vorbereiten", 0, 3, (*Installer).stepPrepare},
	{"Formatieren", 3, 5, (*Installer).stepFormat},
	{"System kopieren", 5, 70, (*Installer).stepCopy},
	{"System einrichten", 70, 85, (*Installer).stepConfigure},
	{"Startfähig machen", 85, 98, (*Installer).stepBoot},
	{"Abschließen", 98, 100, (*Installer).stepFinish},
}

func stepNames() []string {
	out := make([]string, len(steps))
	for i, s := range steps {
		out[i] = s.name
	}
	return out
}

// Live-Pakete, die im installierten System nichts verloren haben.
var livePackages = []string{
	"live-boot", "live-boot-initramfs-tools", "live-config", "live-config-systemd",
	"live-tools", "cage", "firefox-esr",
}

// job ist eine laufende Installation (nur von ihrer Goroutine benutzt).
type job struct {
	planID   string
	disk     disks.Disk
	fp       disks.Fingerprint
	byID     sysexec.ByID
	hostname string
	timezone string
	keyboard string
	user     string
	password string

	esp, root sysexec.Part
	espID     string
	rootUUID  string
	kver      string
	mounted   bool
}

// Installer führt eine Installation aus.
type Installer struct {
	env Env

	ctx    context.Context
	cancel context.CancelFunc
	wg     sync.WaitGroup

	mu  sync.Mutex
	st  Status
	log []LogEntry
	seq int64
}

// New erzeugt einen Installer.
func New(env Env) *Installer {
	if env.Now == nil {
		env.Now = time.Now
	}
	if env.Log == nil {
		env.Log = slog.New(slog.DiscardHandler)
	}
	if env.Root == "" {
		env.Root = sysexec.TargetRoot
	}
	if env.Medium == "" {
		env.Medium = sysexec.LiveMedium
	}
	ctx, cancel := context.WithCancel(context.Background())
	return &Installer{env: env, ctx: ctx, cancel: cancel,
		st: Status{Phase: PhaseIdle, Steps: stepNames()}}
}

// Close bricht laufende Arbeit ab und wartet darauf.
func (in *Installer) Close() {
	in.cancel()
	in.wg.Wait()
}

// Info liefert die Beschreibung für die Oberfläche.
func (in *Installer) Info() Info {
	return Info{
		Product: "oraOS", Version: in.env.Version, MinDiskBytes: MinDiskBytes,
		MinPassword: auth.MinPasswordRunes,
		Timezones:   slices.Clone(Timezones), Keyboards: slices.Clone(Keyboards),
		Defaults: Defaults{Hostname: "oraos", Timezone: "Europe/Berlin", Keyboard: "de", User: "sysadmin"},
	}
}

// Status liefert eine Kopie des aktuellen Stands.
func (in *Installer) Status() Status {
	in.mu.Lock()
	defer in.mu.Unlock()
	s := in.st
	s.Steps = slices.Clone(s.Steps)
	s.Warnings = slices.Clone(s.Warnings)
	s.LogSeq = in.seq
	return s
}

// Log liefert die Protokollzeilen nach since und die letzte Nummer.
func (in *Installer) Log(since int64) ([]LogEntry, int64) {
	in.mu.Lock()
	defer in.mu.Unlock()
	out := []LogEntry{}
	for _, e := range in.log {
		if e.Seq > since {
			out = append(out, e)
		}
	}
	return out, in.seq
}

func (in *Installer) logf(level, format string, a ...any) {
	text := fmt.Sprintf(format, a...)
	in.mu.Lock()
	in.seq++
	in.log = append(in.log, LogEntry{Seq: in.seq, Time: in.env.Now(), Level: level, Text: text})
	if len(in.log) > logRing {
		in.log = slices.Delete(in.log, 0, len(in.log)-logRing)
	}
	in.mu.Unlock()
	switch level {
	case LevelError:
		in.env.Log.Error(text, "op", "install")
	case LevelWarn:
		in.env.Log.Warn(text, "op", "install")
	default:
		in.env.Log.Info(text, "op", "install")
	}
}

func (in *Installer) warn(format string, a ...any) {
	msg := fmt.Sprintf(format, a...)
	in.mu.Lock()
	in.st.Warnings = append(in.st.Warnings, msg)
	in.mu.Unlock()
	in.logf(LevelWarn, "%s", msg)
}

// progress setzt den Fortschritt (steigt nur).
func (in *Installer) progress(p int) {
	p = min(max(p, 0), 100)
	in.mu.Lock()
	if p > in.st.Percent {
		in.st.Percent = p
	}
	in.mu.Unlock()
}

// Disks liefert die Plattenauswahl.
func (in *Installer) Disks(ctx context.Context) (DiskList, error) {
	inv, err := in.env.Disks.Scan(ctx)
	if err != nil {
		return DiskList{}, err
	}
	out := DiskList{Disks: []DiskView{}, FailClosed: inv.FailClosed, Warnings: inv.Warnings,
		Container: inv.Container, ScannedAt: inv.ScannedAt, MinBytes: MinDiskBytes}
	for _, d := range inv.Disks {
		why := ineligible(d)
		out.Disks = append(out.Disks, DiskView{Disk: d, Confirm: d.Identity(), Eligible: why == "", Why: why})
	}
	return out, nil
}

// ineligible nennt den Grund, warum eine Platte nicht in Frage kommt ("" =
// geeignet).
func ineligible(d *disks.Disk) string {
	switch {
	case d.Role == disks.RoleSystem:
		// Im Live-System ist das der Datenträger, von dem der Installer läuft.
		return "Von dieser Platte läuft gerade das Live-System – sie kann nicht das Ziel sein."
	case !d.Available():
		if len(d.Reasons) == 0 {
			return "Diese Platte ist gesperrt."
		}
		return strings.Join(d.Reasons, " ")
	case d.SizeBytes < MinDiskBytes:
		return "Zu klein – oraOS braucht mindestens " + units.Bytes(MinDiskBytes) + "."
	case d.Identity() == "":
		return "Die Platte meldet keine Seriennummer und ist damit nicht sicher wiederzuerkennen. Bei virtuellen Platten (VirtIO) bitte eine Seriennummer setzen."
	}
	return ""
}

func validUTF8Printable(s string) bool {
	for _, r := range s {
		if r == '�' || r < 0x20 || r == 0x7f {
			return false
		}
	}
	return true
}

func hasChoice(list []Choice, id string) bool {
	return slices.ContainsFunc(list, func(c Choice) bool { return c.ID == id })
}

// validate prüft die Eingaben und liest dabei die Platten neu ein.
func (in *Installer) validate(ctx context.Context, s Settings) (*job, error) {
	j := &job{}
	j.hostname = strings.ToLower(strings.TrimSpace(s.Hostname))
	switch {
	case j.hostname == "":
		return nil, &FieldError{"hostname", "Bitte einen Gerätenamen eingeben."}
	case !sysexec.ValidHostname(j.hostname):
		return nil, &FieldError{"hostname", "Nur Kleinbuchstaben, Ziffern und Bindestriche (höchstens 63 Zeichen, nicht am Anfang oder Ende)."}
	}
	j.timezone = strings.TrimSpace(s.Timezone)
	if !hasChoice(Timezones, j.timezone) || !sysexec.ValidTimezone(j.timezone) {
		return nil, &FieldError{"timezone", "Bitte eine Zeitzone aus der Liste wählen."}
	}
	if in.env.ZoneinfoDir != "" {
		if _, err := os.Stat(filepath.Join(in.env.ZoneinfoDir, j.timezone)); err != nil {
			return nil, &FieldError{"timezone", "Diese Zeitzone fehlt im System."}
		}
	}
	j.keyboard = strings.TrimSpace(s.Keyboard)
	if !hasChoice(Keyboards, j.keyboard) {
		return nil, &FieldError{"keyboard", "Bitte eine Tastaturbelegung aus der Liste wählen."}
	}
	j.user = strings.TrimSpace(s.User)
	if err := auth.CheckUserName(j.user); err != nil {
		return nil, &FieldError{"user", err.Error()}
	}
	if !sysexec.ValidAccountName(j.user) || j.user == "root" || j.user == sysexec.KioskUser {
		return nil, &FieldError{"user", fmt.Sprintf("Der Name „%s“ ist für das System reserviert.", j.user)}
	}
	if err := auth.CheckPassword(s.Password); err != nil {
		return nil, &FieldError{"password", err.Error()}
	}
	if len(s.Password) > 256 || !validUTF8Printable(s.Password) {
		return nil, &FieldError{"password", "Das Passwort darf höchstens 256 Zeichen lang sein und keine Steuerzeichen enthalten."}
	}
	j.password = s.Password

	inv, err := in.env.Disks.Scan(ctx)
	if err != nil {
		return nil, fmt.Errorf("Platten konnten nicht gelesen werden: %w", err)
	}
	switch {
	case inv.Container != "":
		return nil, &FieldError{"disk", "oraOS läuft in einem Container (" + inv.Container + ") – hier kann nichts installiert werden."}
	case inv.FailClosed:
		return nil, &FieldError{"disk", "Die Plattenprüfung war unvollständig, alle Platten sind gesperrt: " + strings.Join(inv.Warnings, " ")}
	}
	d, ok := inv.Lookup(s.Disk)
	if !ok {
		return nil, &FieldError{"disk", "Diese Platte wurde nicht gefunden. Bitte die Liste neu laden."}
	}
	if why := ineligible(d); why != "" {
		return nil, &FieldError{"disk", why}
	}
	want := strings.ToUpper(d.Identity())
	got := strings.ToUpper(strings.TrimSpace(s.Confirm))
	if subtle.ConstantTimeCompare([]byte(want), []byte(got)) != 1 {
		return nil, &FieldError{"confirm", "Die Seriennummer stimmt nicht – bitte genau so eintippen, wie sie angezeigt wird."}
	}
	j.disk = *d
	j.fp = d.Fingerprint()
	j.byID = sysexec.ByID(d.ByID)
	return j, nil
}

func randHex(n int) (string, error) {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
}

func newUUID() (string, error) {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	b[6] = b[6]&0x0f | 0x40
	b[8] = b[8]&0x3f | 0x80
	h := hex.EncodeToString(b)
	return h[0:8] + "-" + h[8:12] + "-" + h[12:16] + "-" + h[16:20] + "-" + h[20:], nil
}

// Start prüft die Eingaben und startet die Installation im Hintergrund.
func (in *Installer) Start(ctx context.Context, s Settings) error {
	if err := in.canStart(); err != nil {
		return err
	}
	j, err := in.validate(ctx, s)
	if err != nil {
		return err
	}
	id, err := randHex(8)
	if err != nil {
		return err
	}
	j.planID = "install-" + id

	in.mu.Lock()
	if err := in.canStartLocked(); err != nil {
		in.mu.Unlock()
		return err
	}
	now := in.env.Now()
	in.st = Status{Phase: PhaseRunning, Steps: stepNames(), Step: steps[0].name,
		Disk: j.disk.Label(), Hostname: j.hostname, User: j.user, StartedAt: &now}
	in.mu.Unlock()

	in.logf(LevelInfo, "Installation von oraOS %s auf %s gestartet.", in.env.Version, j.disk.Label())
	in.wg.Add(1)
	go func() {
		defer in.wg.Done()
		in.run(j)
	}()
	return nil
}

func (in *Installer) canStart() error {
	in.mu.Lock()
	defer in.mu.Unlock()
	return in.canStartLocked()
}

func (in *Installer) canStartLocked() error {
	switch in.st.Phase {
	case PhaseRunning:
		return ErrBusy
	case PhaseDone:
		return ErrDone
	}
	if in.st.Power != "" {
		return ErrDone
	}
	return nil
}

func (in *Installer) run(j *job) {
	ctx := sysexec.WithPermit(in.ctx, sysexec.Permit{PlanID: j.planID, Op: "install", Check: in.check(j.fp)})
	for i, s := range steps {
		in.mu.Lock()
		in.st.Step, in.st.StepIndex = s.name, i
		in.mu.Unlock()
		in.progress(s.from)
		in.logf(LevelInfo, "Schritt %d/%d: %s", i+1, len(steps), s.name)
		if err := s.run(in, ctx, j); err != nil {
			in.fail(j, s.name, err)
			return
		}
		in.progress(s.to)
	}
	now := in.env.Now()
	in.mu.Lock()
	in.st.Phase, in.st.Percent, in.st.FinishedAt = PhaseDone, 100, &now
	in.mu.Unlock()
	in.logf(LevelInfo, "Installation abgeschlossen. Bitte das Installationsmedium entfernen und neu starten.")
}

func (in *Installer) fail(j *job, step string, err error) {
	msg := fmt.Sprintf("Schritt »%s« fehlgeschlagen: %v", step, err)
	in.logf(LevelError, "%s", msg)
	if j.mounted {
		// Mit eigenem Kontext: auch nach einem Abbruch aufräumen.
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
		ctx = sysexec.WithPermit(ctx, sysexec.Permit{PlanID: j.planID, Op: "install", Check: in.check(j.fp)})
		if err := in.exec(ctx, sysexec.UmountTarget(true)); err != nil {
			in.warn("Das Zielsystem konnte nicht ausgehängt werden: %v", err)
		} else {
			j.mounted = false
		}
		cancel()
	}
	now := in.env.Now()
	in.mu.Lock()
	in.st.Phase, in.st.Error, in.st.FinishedAt = PhaseFailed, msg, &now
	in.mu.Unlock()
}

// Programme, die die Freigabe des Installers erlaubt.
var allowedPrograms = map[sysexec.Program]bool{
	sysexec.Wipefs: true, sysexec.Sgdisk: true, sysexec.MkfsFat: true, sysexec.Mke2fs: true,
	sysexec.Mount: true, sysexec.Umount: true, sysexec.Unsquashfs: true, sysexec.Chroot: true,
}

// targetMountsOnly: Die Platte ist nur am Zielsystem eingehängt.
func targetMountsOnly(d *disks.Disk) bool {
	if len(d.Reasons) == 0 {
		return false
	}
	for _, r := range d.Reasons {
		t, ok := disks.ParseMountedReason(r)
		if !ok || (t != sysexec.TargetRoot && !strings.HasPrefix(t, sysexec.TargetRoot+"/")) {
			return false
		}
	}
	return true
}

// targetMounted: Das Zielsystem ist von dieser Platte eingehängt (und die
// Platte ist sonst nirgends in Gebrauch).
func targetMounted(d *disks.Disk) bool {
	return targetMountsOnly(d) && slices.Contains(d.Reasons, disks.MountedReason(sysexec.TargetRoot))
}

// check ist die zweite Sicherung vor jedem verändernden Befehl.
func (in *Installer) check(fp disks.Fingerprint) func(ctx context.Context, c sysexec.Cmd) error {
	return func(ctx context.Context, c sysexec.Cmd) error {
		class := c.Class()
		if class == sysexec.ReadOnly {
			return nil
		}
		prog := c.Program()
		if !allowedPrograms[prog] {
			return fmt.Errorf("%s ist im Installer nicht erlaubt", prog)
		}
		if (prog == sysexec.Mount || prog == sysexec.Umount) && class == sysexec.Destroy {
			return errors.New("unerwartete Form des Einhängens")
		}
		inv, err := in.env.Disks.Identify(ctx)
		if err != nil {
			return err
		}
		if inv.Container != "" {
			return fmt.Errorf("%w oraOS läuft in einem Container", disks.ErrNotAvailable)
		}
		if inv.FailClosed {
			return fmt.Errorf("%w Systemprüfung unvollständig: %s", disks.ErrNotAvailable, strings.Join(inv.Warnings, "; "))
		}
		if err := inv.Match([]disks.Fingerprint{fp}); err != nil {
			return err
		}
		d, ok := inv.Lookup(fp.ByID)
		if !ok {
			return disks.ErrUnknownDisk
		}
		devs := c.Devices()
		for _, dv := range devs {
			if string(dv) != fp.ByID {
				return fmt.Errorf("Platte %s ist nicht die Zielplatte", dv)
			}
		}
		switch {
		case prog == sysexec.Wipefs || prog == sysexec.Sgdisk || prog == sysexec.MkfsFat || prog == sysexec.Mke2fs:
			if len(devs) == 0 {
				return errors.New("Befehl ohne Zielplatte")
			}
			if !d.Available() {
				return fmt.Errorf("%w %s", disks.ErrNotAvailable, strings.Join(d.Reasons, " "))
			}
		case prog == sysexec.Mount && len(devs) > 0:
			if !d.Available() && !targetMountsOnly(d) {
				return fmt.Errorf("%w %s", disks.ErrNotAvailable, strings.Join(d.Reasons, " "))
			}
		default:
			if !targetMounted(d) {
				return errors.New("Das Zielsystem ist nicht von der Zielplatte eingehängt.")
			}
		}
		return nil
	}
}

// exec führt einen Befehl aus und protokolliert ihn; bei einem Fehler die
// letzten Zeilen der Ausgabe.
func (in *Installer) exec(ctx context.Context, c sysexec.Cmd) error {
	in.logf(LevelCmd, "%s", c.String())
	res, err := in.env.Run.Run(ctx, c)
	if err != nil {
		out := res.Stderr
		if len(strings.TrimSpace(string(out))) == 0 {
			out = res.Stdout
		}
		lines := tailLines(string(out), 20)
		for _, l := range lines {
			in.logf(LevelError, "  %s", l)
		}
		var ee *sysexec.ExitError
		if !errors.As(err, &ee) {
			return err
		}
		// Bei chroot zählt das Programm im Zielsystem.
		name := string(c.Program())
		if a := c.Args(); c.Program() == sysexec.Chroot && len(a) > 1 {
			name = filepath.Base(a[1])
		}
		msg := fmt.Sprintf("%s endete mit Code %d", name, ee.Code)
		if len(lines) > 0 {
			last := []rune(lines[len(lines)-1])
			if len(last) > 200 {
				last = append(last[:200], '…')
			}
			msg += ": " + string(last)
		}
		return errors.New(msg)
	}
	return nil
}

func (in *Installer) execAll(ctx context.Context, cmds ...func() (sysexec.Cmd, error)) error {
	for _, mk := range cmds {
		c, err := mk()
		if err != nil {
			return err
		}
		if err := in.exec(ctx, c); err != nil {
			return err
		}
	}
	return nil
}

func tailLines(s string, n int) []string {
	var out []string
	for _, l := range strings.Split(strings.TrimRight(s, "\n"), "\n") {
		l = strings.TrimRight(l, "\r ")
		if l != "" {
			out = append(out, l)
		}
	}
	if len(out) > n {
		out = out[len(out)-n:]
	}
	return out
}

// ---- Schritte ----

func (in *Installer) stepPrepare(ctx context.Context, j *job) error {
	d := j.byID
	if err := in.execAll(ctx,
		func() (sysexec.Cmd, error) { return sysexec.WipefsAll(d) },
		func() (sysexec.Cmd, error) { return sysexec.SgdiskZap(d) },
	); err != nil {
		return err
	}
	in.progress(1)
	c, err := sysexec.SgdiskLayout(d)
	if err != nil {
		return err
	}
	if err := in.exec(ctx, c); err != nil {
		return err
	}
	in.progress(2)
	if err := in.exec(ctx, sysexec.UdevSettle()); err != nil {
		return err
	}
	if in.env.WaitParts != nil {
		if err := in.env.WaitParts(ctx, d); err != nil {
			return err
		}
	}
	if j.esp, err = sysexec.PartOf(d, 2); err != nil {
		return err
	}
	j.root, err = sysexec.PartOf(d, 3)
	return err
}

func (in *Installer) stepFormat(ctx context.Context, j *job) error {
	id, err := randHex(4)
	if err != nil {
		return err
	}
	j.espID = strings.ToUpper(id)
	if j.rootUUID, err = newUUID(); err != nil {
		return err
	}
	c, err := sysexec.MkfsFatESP(j.esp, j.espID)
	if err != nil {
		return err
	}
	if err := in.exec(ctx, c); err != nil {
		return err
	}
	in.progress(4)
	c, err = sysexec.Mke2fsRoot(j.root, j.rootUUID)
	if err != nil {
		return err
	}
	return in.exec(ctx, c)
}

func (in *Installer) stepCopy(ctx context.Context, j *job) error {
	if err := os.MkdirAll(in.env.Root, 0o755); err != nil {
		return err
	}
	c, err := sysexec.MountTargetRoot(j.root)
	if err != nil {
		return err
	}
	if err := in.exec(ctx, c); err != nil {
		return err
	}
	j.mounted = true

	total := in.imageSize()
	stop := make(chan struct{})
	var wg sync.WaitGroup
	if total > 0 && in.env.Used != nil {
		base, _ := in.env.Used(in.env.Root)
		wg.Add(1)
		go func() {
			defer wg.Done()
			t := time.NewTicker(2 * time.Second)
			defer t.Stop()
			for {
				select {
				case <-stop:
					return
				case <-t.C:
				}
				used, err := in.env.Used(in.env.Root)
				if err != nil || used < base {
					continue
				}
				frac := min(float64(used-base)/float64(total), 0.99)
				in.progress(5 + int(frac*65))
			}
		}()
		in.logf(LevelInfo, "Systemabbild: %s", humanBytes(total))
	}
	err = in.exec(ctx, sysexec.UnsquashfsTarget())
	close(stop)
	wg.Wait()
	return err
}

// imageSize liest die entpackte Größe des Systemabbilds aus
// live/filesystem.size (legt der Binary-Hook 7100-oraos-size an, live-build
// selbst nur bei ext-Abbildern); 0 = unbekannt.
func (in *Installer) imageSize() uint64 {
	b, err := os.ReadFile(filepath.Join(in.env.Medium, "live", "filesystem.size"))
	if err != nil {
		return 0
	}
	n, err := strconv.ParseUint(strings.TrimSpace(string(b)), 10, 64)
	if err != nil {
		return 0
	}
	return n
}

func humanBytes(n uint64) string {
	const g = 1 << 30
	if n >= g {
		return strconv.FormatFloat(float64(n)/g, 'f', 1, 64) + " GB"
	}
	return strconv.FormatUint(n>>20, 10) + " MB"
}

func (in *Installer) path(p string) string {
	return filepath.Join(in.env.Root, filepath.FromSlash(strings.TrimPrefix(p, "/")))
}

func exists(p string) bool {
	_, err := os.Lstat(p)
	return err == nil
}

func (in *Installer) stepConfigure(ctx context.Context, j *job) error {
	if err := os.MkdirAll(in.path("/boot/efi"), 0o755); err != nil {
		return err
	}
	c, err := sysexec.MountTargetESP(j.esp)
	if err != nil {
		return err
	}
	if err := in.exec(ctx, c); err != nil {
		return err
	}
	for _, dir := range []string{"/dev", "/proc", "/sys"} {
		if err := os.MkdirAll(in.path(dir), 0o755); err != nil {
			return err
		}
		if err := in.execAll(ctx,
			func() (sysexec.Cmd, error) { return sysexec.MountTargetBind(dir) },
			func() (sysexec.Cmd, error) { return sysexec.MountTargetSlave(dir) },
		); err != nil {
			return err
		}
	}
	in.progress(72)

	if err := in.writeConfig(j); err != nil {
		return fmt.Errorf("Konfiguration schreiben: %w", err)
	}
	in.logf(LevelInfo, "Konfiguration geschrieben (Name %s, Zeitzone %s, Tastatur %s).", j.hostname, j.timezone, j.keyboard)

	if j.kver, err = in.latestKernel(); err != nil {
		return err
	}
	in.logf(LevelInfo, "Kernel %s", j.kver)
	if err := in.ensureKernelImage(j.kver); err != nil {
		return err
	}
	if !exists(in.path("/boot/initrd.img-" + j.kver)) {
		c, err := sysexec.UpdateInitramfs(j.kver, true)
		if err != nil {
			return err
		}
		if err := in.exec(ctx, c); err != nil {
			return err
		}
	}
	in.progress(75)

	if pkgs := in.installedPackages(livePackages); len(pkgs) > 0 {
		c, err := sysexec.AptPurge(pkgs...)
		if err != nil {
			return err
		}
		if err := in.exec(ctx, c); err != nil {
			in.warn("Live-Pakete konnten nicht entfernt werden (%v).", err)
		} else if c, err := sysexec.AptAutoremove(); err == nil {
			if err := in.exec(ctx, c); err != nil {
				in.warn("Nicht mehr benötigte Pakete konnten nicht entfernt werden (%v).", err)
			}
		}
	}
	in.progress(80)

	if in.hasAccount(sysexec.KioskUser) {
		if c, err := sysexec.ChrootUserdelKiosk(); err == nil {
			if err := in.exec(ctx, c); err != nil {
				in.warn("Das Konto der Installer-Oberfläche konnte nicht entfernt werden (%v).", err)
			}
		}
	}
	if in.hasAccount(j.user) {
		return fmt.Errorf("Das Konto „%s“ gibt es im System schon – bitte einen anderen Namen wählen.", j.user)
	}
	c, err = sysexec.ChrootUseradd(j.user, in.loginShell())
	if err != nil {
		return err
	}
	if err := in.exec(ctx, c); err != nil {
		return err
	}
	c, err = sysexec.ChrootChpasswd(j.user, j.password)
	if err != nil {
		return err
	}
	if err := in.exec(ctx, c); err != nil {
		return err
	}
	err = in.installWebAdmin(ctx, j.user, j.password)
	j.password = ""
	if err != nil {
		return fmt.Errorf("Web-Administrator konnte nicht eingerichtet werden: %w", err)
	}
	in.logf(LevelInfo, "Konto %s für Konsole (sudo) und Weboberfläche (Admin) eingerichtet.", j.user)
	c, err = sysexec.LocaleGen()
	if err != nil {
		return err
	}
	if err := in.exec(ctx, c); err != nil {
		return err
	}
	if exists(in.path("/usr/bin/ssh-keygen")) {
		keys, _ := filepath.Glob(in.path("/etc/ssh/ssh_host_*"))
		for _, k := range keys {
			if err := os.Remove(k); err != nil {
				return err
			}
		}
		c, err := sysexec.SSHKeygenHost()
		if err != nil {
			return err
		}
		if err := in.exec(ctx, c); err != nil {
			return err
		}
	}
	return nil
}

// latestKernel liefert die höchste Kernel-Version unter /usr/lib/modules.
func (in *Installer) latestKernel() (string, error) {
	ents, err := os.ReadDir(in.path("/usr/lib/modules"))
	if err != nil {
		return "", fmt.Errorf("keine Kernel-Module im System: %w", err)
	}
	var best string
	for _, e := range ents {
		if !e.IsDir() || !sysexec.ValidKernelVersion(e.Name()) {
			continue
		}
		if best == "" || compareVersions(e.Name(), best) > 0 {
			best = e.Name()
		}
	}
	if best == "" {
		return "", errors.New("kein Kernel im System gefunden")
	}
	return best, nil
}

// compareVersions vergleicht Versionen Abschnitt für Abschnitt (Zahlen
// numerisch, Text lexikalisch).
func compareVersions(a, b string) int {
	pa, pb := splitVersion(a), splitVersion(b)
	for i := 0; i < len(pa) && i < len(pb); i++ {
		x, errX := strconv.Atoi(pa[i])
		y, errY := strconv.Atoi(pb[i])
		switch {
		case errX == nil && errY == nil:
			if x != y {
				if x < y {
					return -1
				}
				return 1
			}
		case pa[i] != pb[i]:
			return strings.Compare(pa[i], pb[i])
		}
	}
	return len(pa) - len(pb)
}

func splitVersion(s string) []string {
	var out []string
	cur := ""
	digit := false
	for i, r := range s {
		d := r >= '0' && r <= '9'
		if i > 0 && d != digit {
			out = append(out, cur)
			cur = ""
		}
		cur += string(r)
		digit = d
	}
	if cur != "" {
		out = append(out, cur)
	}
	return out
}

// ensureKernelImage kopiert den Kernel vom Medium, falls das Systemabbild
// ihn nicht enthält.
func (in *Installer) ensureKernelImage(kver string) error {
	dst := in.path("/boot/vmlinuz-" + kver)
	if exists(dst) {
		return nil
	}
	for _, name := range []string{"vmlinuz-" + kver, "vmlinuz"} {
		src := filepath.Join(in.env.Medium, "live", name)
		if !exists(src) {
			continue
		}
		in.logf(LevelInfo, "Kernel vom Medium übernehmen (%s).", name)
		return copyFile(src, dst, 0o644)
	}
	return fmt.Errorf("Kernel %s fehlt im System und auf dem Medium", kver)
}

func copyFile(src, dst string, mode os.FileMode) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return err
	}
	tmp := dst + ".oraos-tmp"
	out, err := os.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, mode)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		os.Remove(tmp)
		return err
	}
	if err := out.Close(); err != nil {
		os.Remove(tmp)
		return err
	}
	return os.Rename(tmp, dst)
}

// installedPackages liefert die Pakete aus want, die im Zielsystem
// installiert sind.
func (in *Installer) installedPackages(want []string) []string {
	b, err := os.ReadFile(in.path("/var/lib/dpkg/status"))
	if err != nil {
		return nil
	}
	installed := map[string]bool{}
	for _, stanza := range strings.Split(string(b), "\n\n") {
		var name string
		ok := false
		for _, l := range strings.Split(stanza, "\n") {
			switch {
			case strings.HasPrefix(l, "Package: "):
				name = strings.TrimSpace(strings.TrimPrefix(l, "Package: "))
			case strings.HasPrefix(l, "Status: "):
				ok = strings.HasSuffix(strings.TrimSpace(l), " installed")
			}
		}
		if name != "" && ok {
			installed[name] = true
		}
	}
	var out []string
	for _, p := range want {
		if installed[p] {
			out = append(out, p)
		}
	}
	return out
}

// passwdField liefert ein Feld eines Kontos aus /etc/passwd des
// Zielsystems ("" = Konto fehlt).
func (in *Installer) passwdEntry(name string) []string {
	b, err := os.ReadFile(in.path("/etc/passwd"))
	if err != nil {
		return nil
	}
	for _, l := range strings.Split(string(b), "\n") {
		f := strings.Split(l, ":")
		if len(f) == 7 && f[0] == name {
			return f
		}
	}
	return nil
}

func (in *Installer) hasAccount(name string) bool { return in.passwdEntry(name) != nil }

// loginShell übernimmt das Anmelde-Programm von root, wenn es in
// /etc/shells des Zielsystems steht; sonst bleibt es bei der Vorgabe von
// useradd ("").
func (in *Installer) loginShell() string {
	f := in.passwdEntry("root")
	if f == nil || f[6] == "" {
		return ""
	}
	b, err := os.ReadFile(in.path("/etc/shells"))
	if err != nil {
		return ""
	}
	for _, l := range strings.Split(string(b), "\n") {
		if strings.TrimSpace(l) == f[6] {
			return f[6]
		}
	}
	return ""
}

func (in *Installer) stepBoot(ctx context.Context, j *job) error {
	if exists(in.path("/usr/sbin/dkms")) {
		if c, err := sysexec.DkmsAutoinstall(j.kver); err == nil {
			if err := in.exec(ctx, c); err != nil {
				in.warn("Zusatz-Kernelmodule (DKMS, z. B. ZFS) konnten nicht gebaut werden (%v).", err)
			}
		}
	}
	in.progress(88)
	c, err := sysexec.UpdateInitramfs(j.kver, false)
	if err != nil {
		return err
	}
	if err := in.exec(ctx, c); err != nil {
		return err
	}
	in.progress(92)
	c, err = sysexec.GrubInstallBIOS(j.byID)
	if err != nil {
		return err
	}
	if err := in.exec(ctx, c); err != nil {
		return err
	}
	in.progress(94)
	// Die Kernel-Hooks von grub2-common halten das Startmenü bei
	// Kernel-Updates aktuell.
	if !exists(in.path(grubKernelHook)) {
		in.warn("Kernel-Updates aktualisieren das Startmenü nicht von selbst (%s fehlt) – danach update-grub ausführen.", grubKernelHook)
	}
	return in.execAll(ctx, sysexec.GrubInstallEFI, sysexec.UpdateGrub)
}

// grubKernelHook stammt aus dem Paket grub2-common.
const grubKernelHook = "/etc/kernel/postinst.d/zz-update-grub"

func (in *Installer) stepFinish(ctx context.Context, j *job) error {
	if err := in.exec(ctx, sysexec.UmountTarget(false)); err != nil {
		return err
	}
	j.mounted = false
	return nil
}

// Power startet neu oder schaltet aus (nicht während der Installation).
func (in *Installer) Power(action string) error {
	if action != "reboot" && action != "poweroff" {
		return ErrBadAction
	}
	in.mu.Lock()
	if in.st.Phase == PhaseRunning {
		in.mu.Unlock()
		return ErrBusy
	}
	if in.st.Power != "" {
		in.mu.Unlock()
		return nil
	}
	in.st.Power = action
	in.mu.Unlock()
	if action == "reboot" {
		in.logf(LevelInfo, "Neustart …")
	} else {
		in.logf(LevelInfo, "Ausschalten …")
	}
	in.wg.Add(1)
	go func() {
		defer in.wg.Done()
		if in.env.PowerDelay > 0 {
			t := time.NewTimer(in.env.PowerDelay)
			select {
			case <-in.ctx.Done():
				t.Stop()
				return
			case <-t.C:
			}
		}
		c, err := sysexec.SystemctlPower(action)
		if err == nil {
			ctx := sysexec.WithOp(in.ctx, "installer.power", func(_ context.Context, c sysexec.Cmd) error {
				if c.Program() != sysexec.Systemctl {
					return errors.New("nur Neustart oder Ausschalten")
				}
				if a := c.Args(); len(a) != 1 || (a[0] != "reboot" && a[0] != "poweroff") {
					return errors.New("nur Neustart oder Ausschalten")
				}
				return nil
			})
			_, err = in.env.Run.Run(ctx, c)
		}
		if err != nil {
			in.logf(LevelError, "Neustart/Ausschalten fehlgeschlagen: %v", err)
			in.mu.Lock()
			in.st.Power = ""
			in.mu.Unlock()
		}
	}()
	return nil
}
