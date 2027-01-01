package apps

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"maps"
	"net"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"

	"oraos/internal/backupcrypt"
	"oraos/internal/plans"
	"oraos/internal/storage"
	"oraos/internal/store"
	"oraos/internal/svc"
	"oraos/internal/sysexec"
	"oraos/internal/tlsutil"
)

// App-Zustände.
const (
	StateInstalling = "installing"
	StateRunning    = "running"
	StateStopped    = "stopped"
	StatePartial    = "partial"
	StateError      = "error"
	StateRemoving   = "removing"
	StateUpdating   = "updating"
)

// Auftragsarten.
const (
	JobInstall = "app.install"
	JobAction  = "app.action"
	JobRemove  = "app.remove"
)

// EventChanged meldet der Oberfläche geänderte Apps.
const EventChanged = "apps.changed"

// SystemDisk ist der Speicherort „Systemplatte“: Die Daten liegen dann im
// Ordner SystemDir/<id> statt in einem ZFS-Dataset (Dataset bleibt leer).
const SystemDisk = "@system"

// jobTimeout begrenzt einen App-Auftrag (Herunterladen kann dauern).
const jobTimeout = 90 * time.Minute

// customNameRe prüft den Namen einer eigenen App.
var customNameRe = regexp.MustCompile(`^[a-z][a-z0-9-]{1,30}$`)

// Service verwaltet die Apps (Docker Compose).
type Service struct {
	Store   *store.Store
	Run     sysexec.Runner
	Storage *storage.Service
	Log     *slog.Logger
	Events  svc.Publisher
	// Crypt verschlüsselt und öffnet Sicherungen (nil = unverschlüsselt).
	Crypt *backupcrypt.Service
	// UpdateFolder liefert den Zielordner für den Update-Schutz (leer = aus).
	UpdateFolder func(context.Context) (string, error)
	// FailedBackups schützt gemeldete Schäden auch beim Update-Schutz.
	FailedBackups func(ctx context.Context, folder string) func(file string) bool
	// OnJob wird nach jeder Änderung eines Auftrags aufgerufen (optional).
	OnJob func(store.Job)
	// Cat ist der Katalog (nil = eingebauter Katalog).
	Cat *Catalog

	// Dir ist der Ordner mit den Compose-Projekten (DataDir/apps).
	Dir string
	// SystemDir ist der AppData-Ordner für App-Daten auf der Systemplatte
	// (/DATA/AppData). Leer = Apps nur auf einem Speicher-Pool.
	SystemDir string
	// LegacySystemDir ist der Ordner aus oraOS 0.3 (DataDir/appdata). Apps,
	// deren Daten dort schon liegen, nutzen ihn weiter. Leer = keiner.
	LegacySystemDir string
	// DockerRoot ist der Datenordner von Docker (Standard /var/lib/docker).
	DockerRoot string
	// CertDir enthält cert.pem und key.pem von oraOS (für Apps mit HTTPS).
	CertDir string
	// HostPath wandelt einen Einhängepunkt in einen Ordner auf dem Rechner um
	// (Entwicklungsmodus: unter DataDir). nil = unverändert.
	HostPath func(string) string
	// Prepare richtet einen geteilten Ordner ein (Besitzer, Rechte).
	Prepare func(dir string) error
	// IconClient lädt Bilder eigener Apps (nil = Client, der nur öffentliche
	// Adressen erreicht).
	IconClient *http.Client
	// Timezone liefert die Zeitzone (z. B. Europe/Berlin).
	Timezone func(ctx context.Context) string
	// Hostname liefert den Rechnernamen.
	Hostname func() string
	// Addresses liefert die IP-Adressen des Rechners.
	Addresses func() []string
	// ShareIDs liefert UID und GID des Freigabe-Benutzers.
	ShareIDs func() (uid, gid string)
	// PermissionRoots öffnet ausschließlich freigabefähige Datenordner.
	PermissionRoots func(context.Context) func(string) (*os.File, string, error)
	permissionMu    sync.Mutex
	// Reserved sind Ports, die orad selbst nutzt.
	Reserved []PortUse
	// Listening liefert die gerade belegten Ports (nil = keine).
	Listening func() Listeners
	// DeviceExists prüft, ob ein Gerät vorhanden ist (nil = Dateisystem).
	DeviceExists func(string) bool
	// Folder wandelt einen Ordner aus „Dateien“ (z. B. /DATA/Media) in den
	// Pfad auf dem Rechner um und prüft, ob es ihn gibt (nil = keine Ordner).
	Folder func(ctx context.Context, p string) (string, error)
	// EnsureFolder wie Folder, legt fehlende Unterordner aber an (create) bzw.
	// prüft, ob sie sich anlegen ließen (nil = nur vorhandene Ordner).
	EnsureFolder func(ctx context.Context, p string, create bool) (string, error)
	// EnsureAppFolder richtet einen neuen Zielordner für das Freigabekonto ein.
	EnsureAppFolder func(ctx context.Context, p string, uid, gid int) (string, error)
	// FolderRoots liefert die Hauptordner aus „Dateien“ (Pfade auf dem Rechner).
	FolderRoots func(ctx context.Context) []string
	// Registry fragt die Image-Registries ab (nil = öffentliches Internet).
	Registry *Registry
	// SettleStep ist der Abstand der Prüfungen, ob eine App nach einem Update
	// abstürzt (0 = keine Prüfung, dann zählt nur ein Fehler von Docker).
	SettleStep time.Duration
	// Notify meldet Neustarts der Gesundheitsprüfung (optional).
	Notify Notifier
	Now    func() time.Time

	resMu    sync.RWMutex
	reserved []PortUse
	resSet   bool
	health   healthState
	care     careMonitor
	order    autostartState
	mem      memWatch
	issues   issueState
	docker   dockerState

	once     sync.Once
	catErr   error
	mu       sync.Mutex
	busy     map[string]string
	installs map[string]*installControl
	retries  map[string]*retryInput
	disk     diskCache
	wg       sync.WaitGroup
	closing  bool

	// testMu: nur eine Testwiederherstellung gleichzeitig.
	testMu sync.Mutex

	upd   updates
	usage usageCache
}

// --- Ausgaben für die API ---------------------------------------------------

// CatalogPort ist ein Port im Katalog.
type CatalogPort struct {
	Name      string `json:"name"`
	Title     string `json:"title"`
	TitleEn   string `json:"titleEn"`
	Container int    `json:"container"`
	Default   int    `json:"default"`
	Suggested int    `json:"suggested"`
	TakenBy   string `json:"takenBy,omitempty"`
	Protocol  string `json:"protocol"`
	Web       bool   `json:"web"`
	Fixed     bool   `json:"fixed"`
	Link      bool   `json:"link"`
}

// CatalogSetting ist eine Einstellung im Katalog.
type CatalogSetting struct {
	Key      string `json:"key"`
	Title    string `json:"title"`
	TitleEn  string `json:"titleEn"`
	Type     string `json:"type"`
	Default  string `json:"default"`
	Generate bool   `json:"generate"`
	Required bool   `json:"required"`
	// Nur bei Ordnern: Pfad im Container.
	Path string `json:"path"`
}

// CatalogApp ist eine App im Katalog.
type CatalogApp struct {
	ID            string           `json:"id"`
	Name          string           `json:"name"`
	Description   string           `json:"description"`
	DescriptionEn string           `json:"descriptionEn"`
	Category      []string         `json:"category"`
	Version       string           `json:"version"`
	Website       string           `json:"website,omitempty"`
	Ports         []CatalogPort    `json:"ports"`
	Settings      []CatalogSetting `json:"settings"`
	Notes         string           `json:"notes,omitempty"`
	NotesEn       string           `json:"notesEn,omitempty"`
	MemoryMB      int              `json:"memoryMB"`
	// Supported: läuft auf diesem Gerät. Architectures sind die geprüften
	// Prozessor-Architekturen (alle Images der App), UnsupportedReason nennt
	// den genauen Grund, falls die App hier nicht läuft.
	Supported           bool     `json:"supported"`
	Architectures       []string `json:"architectures"`
	Emulation           string   `json:"emulation,omitempty"`
	UnsupportedReason   string   `json:"unsupportedReason,omitempty"`
	UnsupportedReasonEn string   `json:"unsupportedReasonEn,omitempty"`
	Installed           bool     `json:"installed"`
	// Variables sind die Umgebungsvariablen des Hauptdienstes aus dem
	// Katalog (locked = setzt oraOS selbst), HostNetwork: keine
	// zusätzlichen Ports möglich – beides für das Formular beim Installieren.
	Variables   []EnvVar `json:"variables"`
	HostNetwork bool     `json:"hostNetwork"`
}

// Link ist eine Adresse, unter der die App erreichbar ist.
type Link struct {
	Name    string `json:"name"`
	Title   string `json:"title"`
	TitleEn string `json:"titleEn"`
	URL     string `json:"url"`
}

// Container ist ein Container einer App.
type Container struct {
	exitCode int
	Name     string `json:"name"`
	State    string `json:"state"`
	Health   string `json:"health"`
	Image    string `json:"image"`
}

// App ist eine installierte App für die Oberfläche.
type App struct {
	Issue           *AppIssue      `json:"issue,omitempty"`
	ID              string         `json:"id"`
	CatalogID       string         `json:"catalogId,omitempty"`
	Name            string         `json:"name"`
	Custom          bool           `json:"custom"`
	State           string         `json:"state"`
	Pool            string         `json:"pool"`
	Dataset         string         `json:"dataset"`
	Version         string         `json:"version"`
	LatestVersion   string         `json:"latestVersion,omitempty"`
	UpdateAvailable bool           `json:"updateAvailable"`
	Ports           map[string]int `json:"ports"`
	WebURL          string         `json:"webUrl,omitempty"`
	Links           []Link         `json:"links"`
	Containers      []Container    `json:"containers"`
	Message         string         `json:"message,omitempty"`
	Busy            bool           `json:"busy"`
	CreatedAt       time.Time      `json:"createdAt"`
	// HasIcon: Die eigene App hat ein geladenes Original-Bild
	// (GET /apps/{id}/icon).
	HasIcon bool `json:"hasIcon"`
	// ImageVersion ist die Versionsnummer des laufenden Images (leer =
	// unbekannt), NewVersion die des neuen Images beim Hersteller.
	ImageVersion string `json:"imageVersion,omitempty"`
	NewVersion   string `json:"newVersion,omitempty"`
	// ImageUpdate: Beim Hersteller gibt es ein neueres Image.
	ImageUpdate bool `json:"imageUpdate"`
	// UpdateBlocked: Der Hersteller hat eine neue Version, sie läuft aber auf
	// der Architektur dieses Geräts nicht. Die installierte Version bleibt.
	UpdateBlocked *Localized `json:"updateBlocked,omitempty"`
	// AutoUpdate: Die App wird nach der täglichen Prüfung automatisch
	// aktualisiert.
	AutoUpdate bool `json:"autoUpdate"`
	// Limits sind die eingestellten Grenzen für Prozessor und Arbeitsspeicher.
	Limits Limits `json:"limits"`
	// HealthCheck ist die automatische Gesundheitsprüfung.
	HealthCheck AutoHealth `json:"healthCheck"`
	Care        CareState  `json:"care"`
}

// InstallInput ist die Eingabe für eine App aus dem Katalog.
type InstallInput struct {
	AutoPermissions      bool              `json:"autoPermissions,omitempty"`
	SetPermissions       []string          `json:"setPermissions,omitempty"`
	RecursivePermissions []string          `json:"recursivePermissions,omitempty"`
	Emulate              bool              `json:"emulate,omitempty"`
	CatalogID            string            `json:"catalogId"`
	Pool                 string            `json:"pool"`
	Ports                map[string]int    `json:"ports"`
	Settings             map[string]string `json:"settings"`
	// Extra sind zusätzliche Ports, Ordner und Variablen aus dem Formular
	// (wie beim Bearbeiten, optional).
	Extra *ExtraInput `json:"extra,omitempty"`
}

// CustomInput ist die Eingabe für eine eigene App.
type CustomInput struct {
	AutoPermissions      bool     `json:"autoPermissions,omitempty"`
	SetPermissions       []string `json:"setPermissions,omitempty"`
	RecursivePermissions []string `json:"recursivePermissions,omitempty"`
	Name                 string   `json:"name"`
	Compose              string   `json:"compose"`
	Env                  string   `json:"env"` // Inhalt einer .env-Datei (optional)
	Pool                 string   `json:"pool"`
}

// --- Hilfen -----------------------------------------------------------------

func (s *Service) log() *slog.Logger {
	if s.Log == nil {
		return slog.Default()
	}
	return s.Log
}

func (s *Service) now() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now()
}

func (s *Service) catalog() (*Catalog, error) {
	s.once.Do(func() {
		if s.Cat == nil {
			s.Cat, s.catErr = LoadCatalog()
		}
	})
	if s.catErr != nil {
		return nil, svc.Internal("", s.catErr)
	}
	return s.Cat, nil
}

func (s *Service) hostPath(p string) string {
	if s.HostPath != nil {
		return s.HostPath(p)
	}
	return p
}

func (s *Service) project(id string) (sysexec.ComposeProject, error) {
	return sysexec.ParseComposeProject("oraos-"+id, filepath.Join(s.Dir, id))
}

func (s *Service) ready() error {
	if s.Store == nil || s.Run == nil || s.Storage == nil || s.Dir == "" {
		return svc.Unavailable("unavailable", "Der App-Bereich ist gerade nicht verfügbar.", nil)
	}
	return nil
}

func (s *Service) publish(id string) {
	s.usage.invalidate()
	svc.Publish(s.Events, EventChanged, map[string]string{"id": id})
}

func (s *Service) audit(ctx context.Context, a plans.Actor, action, event string, detail any) {
	_ = svc.Audit(ctx, s.Store, s.log(), a, action, event, detail)
}

// userErr wandelt Paket-Fehler in verständliche API-Fehler um.
func userErr(err error) error {
	var ie *InputError
	var ce *ConflictError
	var ke *ComposeError
	switch {
	case err == nil:
		return nil
	case errors.As(err, &ie):
		return svc.Bad("invalid_input", ie.Msg)
	case errors.As(err, &ce):
		return svc.Conflict("app_conflict", ce.Msg)
	case errors.As(err, &ke):
		return svc.Bad("compose_invalid", ke.Msg)
	case errors.Is(err, sysexec.ErrProgramMissing):
		return svc.Unavailable("docker_missing", "Docker ist nicht installiert. Bitte oraOS aktualisieren oder neu installieren.", err)
	}
	return err
}

// message liefert eine verständliche Meldung für Aufträge.
func message(err error, fallback string) string {
	var ae *svc.Error
	if errors.As(err, &ae) && ae.Code == "unsupported" {
		return ae.Message
	}
	code := failureCode(err)
	if code == "download" || code == "start" {
		d := issue(code)
		return d.Detail + " " + d.Hint
	}
	if errors.As(userErr(err), &ae) && (ae.Status < 500 || ae.Code == "docker_missing") {
		return ae.Message
	}
	if d := issue(code); d != nil && code != "unknown" {
		return d.Title + ". " + d.Hint
	}
	return fallback
}

func (s *Service) acquire(id, op string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closing {
		return svc.Unavailable("shutting_down", "oraOS fährt gerade herunter.", nil)
	}
	if s.busy == nil {
		s.busy = map[string]string{}
	}
	if _, ok := s.busy[id]; ok {
		return svc.Conflict("app_busy", "Mit dieser App passiert gerade schon etwas. Bitte warte, bis es fertig ist.")
	}
	s.busy[id] = op
	return nil
}

func (s *Service) release(id string) {
	s.mu.Lock()
	delete(s.busy, id)
	s.mu.Unlock()
}

func (s *Service) isBusy(id string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, ok := s.busy[id]
	return ok
}

func (s *Service) notifyJob(id string) {
	if s.OnJob == nil {
		return
	}
	if j, err := s.Store.JobByID(context.Background(), id); err == nil {
		s.OnJob(j)
	}
}

// progressFn meldet den Fortschritt eines Auftrags.
type progressFn func(p float64, msg string)

// startJob legt einen Auftrag an und führt fn im Hintergrund aus. Die App
// muss vorher mit acquire belegt sein; startJob gibt sie am Ende frei.
func (s *Service) startJob(ctx context.Context, a plans.Actor, kind, id string,
	fn func(ctx context.Context, progress progressFn) (any, error), failMsg string, installInput ...any) (store.Job, error) {
	var initial json.RawMessage
	if kind == JobInstall {
		initial, _ = json.Marshal(map[string]string{"appId": id})
	}
	job, err := s.Store.CreateJobWithResult(ctx, kind, "", a.UserID, initial)
	if err != nil {
		s.release(id)
		return store.Job{}, err
	}
	jobID := job.ID // die Goroutine darf job nicht teilen
	timeout := jobTimeout
	if kind == JobRestore {
		// Große App-Daten auf einer USB-Platte können mehrere Stunden benötigen.
		timeout = 24 * time.Hour
	}
	jctx, cancel := context.WithTimeout(context.Background(), timeout)
	var control *installControl
	s.mu.Lock()
	for key, retry := range s.retries {
		if retry.id == id && kind != JobPermissions {
			s.forgetRetryLocked(key)
		}
	}
	if kind == JobInstall {
		control = s.registerInstall(jobID, id, a.UserID, cancel)
	}
	op := s.busy[id]
	s.wg.Add(1)
	s.mu.Unlock()
	go func() {
		defer s.wg.Done()
		defer cancel()
		_ = s.Store.StartJob(jctx, jobID)
		s.notifyJob(jobID)
		if kind == JobInstall {
			jctx = s.downloadContext(jctx, id, jobID)
		}
		progress := func(p float64, msg string) {
			if kind == JobInstall && p >= 0.85 {
				s.sealInstall(jobID)
				_ = s.Store.InstallProgress(jctx, jobID, p, msg, initial)
			} else {
				_ = s.Store.JobProgress(jctx, jobID, p, msg)
			}
			s.notifyJob(jobID)
		}
		res, err := fn(jctx, progress)
		fctx, fcancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer fcancel()
		if control != nil {
			s.sealInstall(jobID)
		}
		if control != nil && control.cancelled {
			if _, e := s.Store.AppByID(fctx, id); e == nil {
				s.abortInstall(id)
			}
			raw, _ := json.Marshal(map[string]any{"appId": id, "cancelled": true})
			_ = s.Store.FinishJob(fctx, jobID, false, raw, "Installation abgebrochen.")
			s.audit(fctx, a, kind, "cancelled", map[string]string{"id": id})
			s.release(id)
			s.notifyJob(jobID)
			s.publish(id)
			return
		}
		// Ein Rechteauftrag ändert weder den App-Zustand noch die letzte Startdiagnose.
		var failure jobFailure
		if kind != JobPermissions {
			failure = s.recordJobIssue(fctx, id, op, err)
		} else if err != nil {
			failure = jobFailure{Code: failureCode(err), Action: op}
		}
		if control != nil && err != nil && len(installInput) == 1 && !errors.Is(err, errPermissionSelection) {
			s.rememberRetry(fctx, jobID, control, installInput[0])
		}
		s.release(id)
		if err != nil {
			d := failure.jobDiagnosis(err)
			raw, _ := json.Marshal(map[string]any{"appId": id, "issue": d})
			msg := message(err, failMsg)
			if msg == failMsg && (op == "install" || kind == JobPermissions || errors.Is(err, errPermissionSelection)) {
				msg = d.Detail + " " + d.Hint
			}
			s.log().Error("App-Auftrag fehlgeschlagen", "job", jobID, "kind", kind, "app", id, "code", failure.Code)
			_ = s.Store.FinishJob(fctx, jobID, false, raw, msg)
			s.audit(fctx, a, kind, "failed", map[string]any{"id": id, "error": msg})
		} else {
			raw := initial
			if res != nil {
				raw, _ = json.Marshal(res)
			}
			if finishErr := s.Store.FinishJob(fctx, jobID, true, raw, ""); finishErr == nil && kind == JobInstall {
				name := id
				if app, e := s.Store.AppByID(fctx, id); e == nil {
					name = app.Name
				}
				s.notify(fctx, "info", "App installiert", name+" wurde erfolgreich installiert.")
			}
			s.audit(fctx, a, kind, "done", map[string]any{"id": id})
		}
		s.notifyJob(jobID)
		s.publish(id)
	}()
	if j, err := s.Store.JobByID(ctx, job.ID); err == nil {
		job = j
	}
	return job, nil
}

// Wait wartet auf laufende Aufträge (beim Herunterfahren).
func (s *Service) Wait(ctx context.Context) error {
	s.mu.Lock()
	s.closing = true
	s.mu.Unlock()
	done := make(chan struct{})
	go func() {
		s.wg.Wait()
		close(done)
	}()
	select {
	case <-done:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// Recover setzt nach einem Neustart unterbrochene Apps auf "error".
func (s *Service) Recover(ctx context.Context) error {
	if s.Store == nil {
		return nil
	}
	all, err := s.Store.ListApps(ctx)
	if err != nil {
		return err
	}
	for _, a := range all {
		switch a.State {
		case StateInstalling, StateUpdating, StateRemoving:
			s.log().Warn("Unterbrochene App auf error gesetzt", "app", a.ID, "state", a.State)
			if err := s.Store.SetAppState(ctx, a.ID, StateError,
				"Der letzte Vorgang wurde unterbrochen, weil oraOS neu gestartet ist. Bitte „Aktualisieren“ wählen oder die App entfernen."); err != nil {
				return err
			}
		}
	}
	s.recoverMoves(ctx)
	s.recoverRestores(ctx)
	s.recoverBackupStops(ctx)
	s.removeRestoreTests(ctx)
	return nil
}

// --- Katalog ----------------------------------------------------------------

func localized(l *Localized) (string, string) {
	if l == nil {
		return "", ""
	}
	return l.De, l.En
}

// Catalog liefert den Katalog mit Port-Vorschlägen.
func (s *Service) Catalog(ctx context.Context) ([]CatalogApp, error) {
	if err := s.ready(); err != nil {
		return nil, err
	}
	cat, err := s.catalog()
	if err != nil {
		return nil, err
	}
	pp, err := s.usedPorts(ctx, "")
	if err != nil {
		return nil, err
	}
	installed := map[string]bool{}
	all, err := s.Store.ListApps(ctx)
	if err != nil {
		return nil, err
	}
	for _, a := range all {
		installed[a.ID] = true
	}
	out := []CatalogApp{}
	arch := s.arch()
	ready := arch == "arm64" && runsOn(arch, "amd64")
	for _, m := range cat.Apps() {
		why := m.unsupported(arch)
		ca := CatalogApp{
			ID: m.ID, Name: m.Name, Description: m.Description.De, DescriptionEn: m.Description.En,
			Category: m.Category, Version: m.Version, Website: m.Website, MemoryMB: m.Requirements.MemoryMB,
			Supported: m.supports(arch), Installed: installed[m.ID],
			Architectures: slices.Clone(m.compat.arch), UnsupportedReason: why.De, UnsupportedReasonEn: why.En,
			Ports: []CatalogPort{}, Settings: []CatalogSetting{},
			Variables: catalogEnv(m.Compose), HostNetwork: m.Requirements.HostNetwork,
		}
		if m.canEmulate(arch) {
			ca.Emulation = "setup"
			if ready {
				ca.Emulation = "available"
			}
		}
		if ca.Variables == nil {
			ca.Variables = []EnvVar{}
		}
		ca.Notes, ca.NotesEn = localized(m.Notes)
		// Vorschläge innerhalb einer App dürfen sich nicht überschneiden.
		local := &portPlan{used: maps.Clone(pp.used), localDNS: maps.Clone(pp.localDNS)}
		for _, p := range m.Ports {
			cp := CatalogPort{Name: p.Name, Container: p.Container, Default: p.Default, Protocol: p.Protocol,
				Fixed: p.Fixed, Link: p.Link, Web: m.Web != nil && m.Web.Port == p.Name}
			cp.Title, cp.TitleEn = localized(p.Description)
			if cp.Title == "" {
				cp.Title, cp.TitleEn = "Port "+p.Name, "Port "+p.Name
			}
			pu := PortUse{p.Default, p.Protocol}
			if p.Fixed {
				cp.Suggested = p.Default
				if who, taken := local.conflict(p, pu); taken {
					cp.TakenBy = who
				}
			} else {
				cp.Suggested = local.suggest(p.Default, p.Protocol)
			}
			if cp.Suggested > 0 {
				local.take(PortUse{cp.Suggested, p.Protocol}, m.Name)
			}
			ca.Ports = append(ca.Ports, cp)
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
			cs := CatalogSetting{Key: FolderKey(v.Name), Title: t, TitleEn: te, Type: "folder", Path: targets[v.Name]}
			if filepath.IsAbs(s.SystemDir) {
				cs.Default = DefaultFolder(m.ID, v.Name)
			}
			ca.Settings = append(ca.Settings, cs)
		}
		for _, st := range m.Settings {
			ca.Settings = append(ca.Settings, CatalogSetting{Key: st.Key, Title: st.Title.De, TitleEn: st.Title.En,
				Type: st.Type, Default: st.Default, Generate: st.Generate, Required: st.Required})
		}
		out = append(out, ca)
	}
	return out, nil
}

// Icon liefert das Symbol einer Katalog-App (SVG oder PNG) mit Content-Type.
func (s *Service) Icon(id string) ([]byte, string, error) {
	cat, err := s.catalog()
	if err != nil {
		return nil, "", err
	}
	m, ok := cat.Get(id)
	if !ok {
		return nil, "", svc.NotFound("app_not_found", "Diese App gibt es nicht im Katalog.")
	}
	return m.IconData, iconTypes[iconExt(m.IconData)], nil
}

// --- Liste und Details ------------------------------------------------------

// List liefert alle installierten Apps. host ist der Rechnername aus der
// Anfrage (für Links). Docker wird für alle Apps zusammen einmal gefragt.
func (s *Service) List(ctx context.Context, host string) ([]App, error) {
	if err := s.ready(); err != nil {
		return nil, err
	}
	all, err := s.Store.ListApps(ctx)
	if err != nil {
		return nil, err
	}
	live, err := s.containersOf(ctx, all)
	if err != nil {
		// Wie bei Get: Dann gelten die gespeicherten Zustände.
		s.log().Debug("Container-Abfrage für die App-Liste fehlgeschlagen", "err", err)
	}
	h := linkHost(host, s.hostname)
	out := make([]App, 0, len(all))
	for _, a := range all {
		cs, known := live[a.ID]
		out = append(out, s.view(ctx, a, h, viewContainers(cs), known))
	}
	return out, nil
}

// Get liefert eine installierte App.
func (s *Service) Get(ctx context.Context, id, host string) (App, error) {
	if err := s.ready(); err != nil {
		return App{}, err
	}
	a, err := s.appByID(ctx, id)
	if err != nil {
		return App{}, err
	}
	cs, err := s.containers(ctx, a.ID)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		s.log().Debug("Container-Abfrage fehlgeschlagen", "app", a.ID, "err", err)
	}
	return s.view(ctx, a, linkHost(host, s.hostname), cs, err == nil), nil
}

func (s *Service) appByID(ctx context.Context, id string) (store.App, error) {
	a, err := s.Store.AppByID(ctx, id)
	if errors.Is(err, store.ErrNotFound) {
		return store.App{}, svc.NotFound("app_not_found", "Diese App ist nicht installiert.")
	}
	return a, err
}

// containers fragt Docker nach den Containern einer App.
func (s *Service) containers(ctx context.Context, id string) ([]Container, error) {
	p, err := s.project(id)
	if err != nil {
		return nil, err
	}
	if _, err := os.Stat(p.File()); err != nil {
		return nil, err
	}
	c, err := sysexec.ComposePs(p)
	if err != nil {
		return nil, err
	}
	res, err := s.Run.Run(ctx, c)
	if err != nil {
		return nil, err
	}
	return parsePs(res.Stdout)
}

type psEntry struct {
	ExitCode int    `json:"ExitCode"`
	ID       string `json:"ID"`
	Name     string `json:"Name"`
	Service  string `json:"Service"`
	State    string `json:"State"`
	Health   string `json:"Health"`
	Image    string `json:"Image"`
}

// parsePs liest die Ausgabe von "docker compose ps --format json" (je
// nach Version eine Liste oder eine Zeile je Container).
func parsePs(out []byte) ([]Container, error) {
	list, err := parsePsEntries(out)
	if err != nil {
		return nil, err
	}
	cs := make([]Container, 0, len(list))
	for _, e := range list {
		cs = append(cs, Container{Name: e.Name, State: strings.ToLower(e.State), Health: e.Health, Image: e.Image, exitCode: e.ExitCode})
	}
	sort.Slice(cs, func(i, j int) bool { return cs[i].Name < cs[j].Name })
	return cs, nil
}

func parsePsEntries(out []byte) ([]psEntry, error) {
	out = bytes.TrimSpace(out)
	var list []psEntry
	if len(out) > 0 && out[0] == '[' {
		if err := json.Unmarshal(out, &list); err != nil {
			return nil, err
		}
	} else {
		for _, line := range bytes.Split(out, []byte("\n")) {
			line = bytes.TrimSpace(line)
			if len(line) == 0 {
				continue
			}
			var e psEntry
			if err := json.Unmarshal(line, &e); err != nil {
				return nil, err
			}
			list = append(list, e)
		}
	}
	return list, nil
}

// deriveState leitet den Zustand aus den Containern ab.
func deriveState(stored string, cs []Container, known bool) string {
	switch stored {
	case StateInstalling, StateRemoving, StateUpdating:
		return stored
	}
	if !known {
		return stored
	}
	if len(cs) == 0 {
		if stored == StateError {
			return StateError
		}
		return StateStopped
	}
	running := 0
	for _, c := range cs {
		if c.State == "running" || c.State == "restarting" {
			running++
		}
	}
	switch {
	case running == len(cs):
		return StateRunning
	case running == 0:
		if stored == StateError {
			return StateError
		}
		return StateStopped
	}
	return StatePartial
}

// view baut die Ansicht einer App. h ist der Rechnername für Links (siehe
// linkHost). known heißt: Docker hat geantwortet, cs sind ihre Container.
func (s *Service) view(ctx context.Context, a store.App, h string, cs []Container, known bool) App {
	v := App{
		ID: a.ID, CatalogID: a.CatalogID, Name: a.Name, Custom: a.Custom, Pool: a.Pool, Dataset: a.Dataset,
		Version: a.Version, Ports: map[string]int{}, Links: []Link{}, Containers: []Container{},
		Message: a.Message, Busy: s.isBusy(a.ID), CreatedAt: time.Unix(a.CreatedAt, 0).UTC(),
	}
	if a.Custom {
		_, _, v.HasIcon = s.iconFile(a.ID)
	}
	for k, p := range a.Ports {
		v.Ports[k] = p
	}
	if known {
		v.Containers = cs
	}
	v.State = deriveState(a.State, cs, known)
	v.Issue = s.currentIssue(ctx, a, v.State, cs)
	if v.State == StateRunning && a.State == StateError {
		v.Message = ""
	}
	u, auto := s.appUpdate(ctx, a.ID)
	v.ImageVersion, v.NewVersion, v.ImageUpdate, v.AutoUpdate = u.Current, u.New, u.Available, auto
	v.UpdateBlocked = u.Blocked
	v.Care = s.careState(ctx, a.ID)
	v.Limits, v.HealthCheck = s.limitsOf(a.ID), s.autoHealth(ctx, a.ID)
	v.UpdateAvailable = u.Available
	var m *Manifest
	if !a.Custom {
		if cat, err := s.catalog(); err == nil {
			m, _ = cat.Get(a.CatalogID)
		}
	}
	if m != nil {
		v.LatestVersion = m.Version
		v.UpdateAvailable = v.UpdateAvailable || (m.Version != a.Version && a.Version != "")
		for _, p := range m.Ports {
			port, ok := a.Ports[portKey(p)]
			if !ok || p.Protocol != "tcp" {
				continue
			}
			isWeb := m.Web != nil && m.Web.Port == p.Name
			if !isWeb && !p.Link {
				continue
			}
			scheme, path := "http", "/"
			if isWeb {
				path = m.Web.Path
				if m.Web.HTTPS {
					scheme = "https"
				}
			}
			u := scheme + "://" + net.JoinHostPort(h, strconv.Itoa(port)) + path
			t, te := localized(p.Description)
			if t == "" {
				t, te = "Öffnen", "Open"
			}
			if isWeb {
				v.WebURL = u
			}
			v.Links = append(v.Links, Link{Name: p.Name, Title: t, TitleEn: te, URL: u})
		}
	} else {
		keys := sortedKeys(a.Ports)
		for _, k := range keys {
			if protoOf(k) != "tcp" {
				continue
			}
			p := a.Ports[k]
			u := "http://" + net.JoinHostPort(h, strconv.Itoa(p)) + "/"
			if v.WebURL == "" {
				v.WebURL = u
			}
			v.Links = append(v.Links, Link{Name: k, Title: "Port " + strconv.Itoa(p), TitleEn: "Port " + strconv.Itoa(p), URL: u})
		}
	}
	return v
}

func (s *Service) hostname() string {
	if s.Hostname != nil {
		if h := s.Hostname(); h != "" {
			return h
		}
	}
	return "oraos"
}

// linkHost bereinigt den Rechnernamen aus der Anfrage. Ungültige Namen
// werden durch name.local ersetzt. Nur dann wird fallback gefragt, denn das
// startet einen Befehl.
func linkHost(host string, fallback func() string) string {
	h := host
	if hh, _, err := net.SplitHostPort(host); err == nil {
		h = hh
	}
	h = strings.TrimSuffix(strings.TrimPrefix(h, "["), "]")
	if ip := net.ParseIP(h); ip != nil {
		return ip.String()
	}
	if h == "" || len(h) > 253 {
		return fallback() + ".local"
	}
	for _, r := range h {
		if !(r == '.' || r == '-' || (r >= '0' && r <= '9') || (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z')) {
			return fallback() + ".local"
		}
	}
	return h
}

// Logs liefert die letzten Zeilen der App-Protokolle.
func (s *Service) Logs(ctx context.Context, id string, lines int) ([]string, error) {
	if err := s.ready(); err != nil {
		return nil, err
	}
	if _, err := s.appByID(ctx, id); err != nil {
		return nil, err
	}
	if lines < 1 || lines > 2000 {
		return nil, svc.Bad("invalid_lines", "Es lassen sich 1 bis 2000 Zeilen anzeigen.")
	}
	p, err := s.project(id)
	if err != nil {
		return nil, svc.Internal("", err)
	}
	if _, err := os.Stat(p.File()); err != nil {
		return []string{}, nil
	}
	c, err := sysexec.ComposeLogs(p, lines)
	if err != nil {
		return nil, svc.Internal("", err)
	}
	res, err := s.Run.Run(ctx, c)
	if err != nil {
		return nil, userErr(svc.Failed("Die Protokolle konnten nicht gelesen werden.", err))
	}
	out := []string{}
	for _, l := range strings.Split(strings.TrimRight(string(res.Stdout), "\n"), "\n") {
		if l != "" {
			out = append(out, strings.ToValidUTF8(l, "?"))
		}
	}
	if len(out) > lines {
		out = out[len(out)-lines:]
	}
	return out, nil
}

// --- Installation -----------------------------------------------------------

func (s *Service) checkPool(ctx context.Context, pool string) error {
	if pool == "" {
		return svc.Bad("invalid_pool", "Bitte einen Speicherbereich wählen.")
	}
	if pool == SystemDisk {
		if !filepath.IsAbs(s.SystemDir) {
			return svc.Bad("invalid_pool", "Apps auf der Systemplatte sind hier nicht möglich. Bitte einen Speicherbereich wählen.")
		}
		return nil
	}
	ds, err := s.Storage.Dataset(ctx, pool)
	if err != nil {
		var se *svc.Error
		if errors.As(err, &se) && se.Status == 404 {
			return svc.NotFound("pool_not_found", "Diesen Speicherbereich gibt es nicht.")
		}
		return err
	}
	if ds.Kind != "pool" {
		return svc.Bad("invalid_pool", "Bitte einen Speicherbereich (Pool) wählen.")
	}
	return nil
}

// defaultPool ist der Speicher für neue Apps ohne Auswahl: die
// Systemplatte (/DATA/AppData), sonst der erste Pool.
func (s *Service) defaultPool(ctx context.Context) string {
	if filepath.IsAbs(s.SystemDir) {
		return SystemDisk
	}
	if s.Storage != nil {
		if all, err := s.Storage.FileDatasets(ctx); err == nil {
			for _, d := range all {
				if d.Kind == "pool" {
					return d.Name
				}
			}
		}
	}
	return ""
}

// appDataset liefert das Daten-Dataset einer App (leer = Systemplatte).
func appDataset(pool, id string) string {
	if pool == SystemDisk {
		return ""
	}
	return pool + "/appdata/" + id
}

// validID prüft eine App-Kennung (Katalog oder eigene App) – sie wird Teil
// eines Pfads.
func validID(id string) bool { return idRe.MatchString(id) || customNameRe.MatchString(id) }

// systemDataDir ist der Datenordner einer App auf der Systemplatte:
// AppData/<id>, bei Apps aus oraOS 0.3 weiter der alte Ordner appdata/<id>.
func (s *Service) systemDataDir(id string) (string, error) {
	if !filepath.IsAbs(s.SystemDir) || !validID(id) {
		return "", svc.Internal("", fmt.Errorf("kein Datenordner auf der Systemplatte für %q", id))
	}
	if filepath.IsAbs(s.LegacySystemDir) {
		old := filepath.Join(s.LegacySystemDir, id)
		if fi, err := os.Lstat(old); err == nil && fi.IsDir() {
			return old, nil
		}
	}
	return filepath.Join(s.SystemDir, id), nil
}

// dataDir legt den Datenordner einer App an (Dataset im Pool oder Ordner
// auf der Systemplatte) und liefert ihn als Pfad auf dem Rechner.
func (s *Service) dataDir(ctx context.Context, a plans.Actor, app store.App) (string, error) {
	dir, err := s.prepareDataDir(ctx, a, app)
	if err != nil {
		return "", err
	}
	// Auch eine Neuinstallation kann einen alten Datenordner vorfinden.
	return dir, checkJournal(dir)
}

func (s *Service) prepareDataDir(ctx context.Context, a plans.Actor, app store.App) (string, error) {
	if app.Pool == SystemDisk {
		dir, err := s.systemDataDir(app.ID)
		if err != nil {
			return "", err
		}
		if err := ensureDir(filepath.Dir(dir), 0o755); err != nil {
			return "", err
		}
		return dir, ensureDir(dir, 0o755)
	}
	ds, err := s.Storage.CreateDatasetKind(ctx, a, app.Dataset, 0, "app")
	if err != nil {
		return "", err
	}
	if !filepath.IsAbs(ds.Mountpoint) {
		return "", svc.Internal("", fmt.Errorf("Dataset %s ohne Einhängepunkt", app.Dataset))
	}
	return s.hostPath(ds.Mountpoint), nil
}

// DefaultFolder ist der vorgeschlagene Ordner eines Volumes auf der
// Systemplatte (wie in „Dateien“ angezeigt).
func DefaultFolder(id, volume string) string { return AppDataDir + "/" + id + "/" + volume }

// ownFolder erkennt einen Ordner im eigenen App-Ordner /DATA/AppData/<id>
// und liefert den Teil darunter.
func ownFolder(id, sel string) (string, bool) {
	base := AppDataDir + "/" + id
	p := path.Clean(sel)
	if p == base {
		return "", true
	}
	return strings.CutPrefix(p, base+"/")
}

// dockerUnsafe meldet Zeichen, die Docker in Pfaden nicht versteht.
func dockerUnsafe(p string) bool {
	return strings.ContainsAny(p, "':") || strings.IndexFunc(p, unicode.IsControl) >= 0
}

var errFolderChars = &InputError{Msg: "Der Ordnername enthält Zeichen, die Docker nicht versteht (' oder :). Bitte den Ordner umbenennen oder einen anderen wählen."}

// pickFolder prüft den Ordner für ein Volume oder einen zusätzlichen
// Ordner und liefert ihn als Pfad auf dem Rechner. Ordner im eigenen
// App-Ordner (nur Systemplatte) und Ordner aus „Dateien“ sind erlaubt;
// create legt fehlende Ordner an.
func (s *Service) pickFolder(ctx context.Context, id, pool, sel string, create bool) (string, error) {
	if pool == SystemDisk && strings.HasPrefix(sel, "/") {
		if rel, ok := ownFolder(id, sel); ok {
			return s.ownFolderPath(id, rel, create)
		}
	}
	return s.folderPath(ctx, sel, create)
}

// ownFolderPath ist ein Ordner direkt im Datenordner der App. Er wird mit
// der App gelöscht.
func (s *Service) ownFolderPath(id, rel string, create bool) (string, error) {
	if rel == "" || strings.Contains(rel, "/") || strings.HasPrefix(rel, ".") || len(rel) > 255 ||
		strings.Contains(rel, "\\") || dockerUnsafe(rel) {
		base := AppDataDir + "/" + id
		return "", &InputError{Msg: fmt.Sprintf("Im App-Ordner bitte einen Unterordner direkt unter %s wählen, z. B. %s/config.", base, base)}
	}
	base, err := s.systemDataDir(id)
	if err != nil {
		return "", err
	}
	dir := filepath.Join(base, rel)
	if !create {
		return dir, nil
	}
	root, err := os.OpenRoot(base)
	if err != nil {
		return "", err
	}
	defer func() { _ = root.Close() }()
	if err := root.Mkdir(rel, 0o755); err != nil && !errors.Is(err, fs.ErrExist) {
		return "", err
	}
	fi, err := root.Lstat(rel)
	if err != nil {
		return "", err
	}
	if !fi.IsDir() {
		return "", &InputError{issueCode: "not_directory", Msg: fmt.Sprintf("„%s“ ist kein Ordner. Bitte einen anderen Namen wählen.", safeName(AppDataDir+"/"+id+"/"+rel))}
	}
	return dir, nil
}

// folderPath prüft einen gewählten Ordner: einen Pfad aus „Dateien“
// (z. B. /DATA/Media) oder – wie in älteren Fassungen – den Namen eines
// Datasets der Art folder. Fehlende Ordner aus „Dateien“ legt create an.
// Ordner mit Daten von Apps sind nie erlaubt.
func (s *Service) folderPath(ctx context.Context, name string, create bool) (string, error) {
	return s.resolveFolder(ctx, name, create, false)
}

func (s *Service) resolveFolder(ctx context.Context, name string, create, shared bool) (string, error) {
	if !strings.HasPrefix(name, "/") {
		ds, err := s.Storage.Dataset(ctx, name)
		if err != nil || ds.Kind != "folder" || !filepath.IsAbs(ds.Mountpoint) {
			return "", &InputError{Msg: "Den gewählten Ordner gibt es nicht (mehr). Bitte einen anderen wählen."}
		}
		return s.hostPath(ds.Mountpoint), nil
	}
	if dockerUnsafe(name) {
		return "", errFolderChars
	}
	var host string
	var err error
	switch {
	case s.EnsureFolder != nil:
		host, err = s.EnsureFolder(ctx, name, false)
	case s.Folder != nil:
		host, err = s.Folder(ctx, name)
	default:
		return "", &InputError{Msg: "Ordner aus „Dateien“ sind hier nicht verfügbar."}
	}
	if err != nil {
		return "", &InputError{Msg: fmt.Sprintf("Den Ordner „%s“ gibt es nicht und er lässt sich dort auch nicht anlegen. Bitte einen Ordner aus „Dateien“ wählen.", safeName(name))}
	}
	deny := s.denyDirs(ctx)
	check := func(host string) error {
		if dockerUnsafe(host) {
			return errFolderChars
		}
		if Overlaps(host, deny) {
			return &InputError{Msg: fmt.Sprintf("Der Ordner „%s“ enthält Daten von Apps oder liegt darin. Bitte einen anderen Ordner wählen.", safeName(name))}
		}
		return nil
	}
	if err := check(host); err != nil {
		return "", err
	}
	if create && s.EnsureFolder != nil {
		var u, g string
		if shared && s.ShareIDs != nil {
			u, g = s.ShareIDs()
		}
		host, err = s.createSelectedFolder(ctx, name, u, g)
		if err != nil {
			return "", &InputError{Msg: fmt.Sprintf("Der Ordner „%s“ konnte nicht angelegt werden.", safeName(name))}
		}
		if err := check(host); err != nil {
			return "", err
		}
	}
	return host, nil
}

// createSelectedFolder erhält nur die IDs des Freigabebenutzers oder
// leere Werte für die normale Vererbung aus dem übergeordneten Ordner.
func (s *Service) createSelectedFolder(ctx context.Context, name, shareUID, shareGID string) (string, error) {
	uid, uerr := strconv.Atoi(shareUID)
	gid, gerr := strconv.Atoi(shareGID)
	if uerr == nil && gerr == nil && uid > 0 && gid > 0 && s.EnsureAppFolder != nil {
		return s.EnsureAppFolder(ctx, name, uid, gid)
	}
	return s.EnsureFolder(ctx, name, true)
}

// denyDirs sind die Ordner mit Daten von Apps und oraOS.
func (s *Service) denyDirs(ctx context.Context) []string {
	return sortedKeys(s.DataDirs(ctx))
}

// sharedRoots sind die Hauptordner aus „Dateien“ (Pfade auf dem Rechner).
func (s *Service) sharedRoots(ctx context.Context) []string {
	if s.FolderRoots == nil {
		return nil
	}
	return s.FolderRoots(ctx)
}

// checkSettings prüft die Einstellungen und ergänzt Standardwerte.
// pool ist der Speicher der App: Der vorgeschlagene Ordner auf der
// Systemplatte wird nicht gespeichert.
func (s *Service) checkSettings(ctx context.Context, m *Manifest, pool string, in map[string]string, disabled map[string]bool) (map[string]string, error) {
	known := map[string]bool{}
	out := map[string]string{}
	for _, v := range m.Volumes {
		if v.Certificate {
			continue
		}
		k := FolderKey(v.Name)
		known[k] = true
		if disabled[k] {
			continue // Auch alte, nicht mehr erreichbare Ordner lassen sich entfernen.
		}
		val := strings.TrimSpace(in[k])
		if strings.HasPrefix(val, "/") {
			val = path.Clean(val)
		}
		if val == "" || pool == SystemDisk && val == DefaultFolder(m.ID, v.Name) {
			continue
		}
		if _, err := s.pickFolder(ctx, m.ID, pool, val, false); err != nil {
			return nil, err
		}
		out[k] = val
	}
	for _, st := range m.Settings {
		known[st.Key] = true
		val, ok := in[st.Key]
		if st.Type != "password" {
			val = strings.TrimSpace(val)
		}
		if !ok || val == "" {
			val = st.Default
		}
		if val == "" && st.Generate {
			g, err := RandomSecret(20)
			if err != nil {
				return nil, err
			}
			val = g
		}
		if val == "" {
			if st.Required {
				return nil, &InputError{Msg: fmt.Sprintf("Bitte „%s“ ausfüllen.", st.Title.De)}
			}
			continue
		}
		if err := checkSettingValue(st, val); err != nil {
			hint := ""
			switch st.Type {
			case "password":
				hint = " Passwörter brauchen 8 bis 128 Zeichen, ohne Hochkomma (')."
			case "number":
				hint = " Bitte eine Zahl eingeben."
			default:
				hint = " Erlaubt sind bis zu 200 Zeichen, ohne Hochkomma (')."
			}
			return nil, &InputError{Msg: fmt.Sprintf("„%s“ ist ungültig.%s", st.Title.De, hint)}
		}
		out[st.Key] = val
	}
	for k := range in {
		if !known[k] {
			return nil, &InputError{Msg: fmt.Sprintf("Die App kennt die Einstellung „%s“ nicht.", safeName(k))}
		}
	}
	return out, nil
}

// Install installiert eine App aus dem Katalog (Auftrag im Hintergrund).
func (s *Service) Install(ctx context.Context, a plans.Actor, in InstallInput) (store.Job, error) {
	m, ov, candidate, err := s.catalogPlan(ctx, a, in)
	if err != nil {
		return store.Job{}, userErr(err)
	}
	permissions, err := installPermissions(in.AutoPermissions, in.SetPermissions, in.RecursivePermissions)
	if err != nil {
		return store.Job{}, err
	}
	if err := s.acquire(m.ID, "install"); err != nil {
		return store.Job{}, err
	}
	app, err := s.Store.CreateApp(ctx, candidate)
	if errors.Is(err, store.ErrExists) {
		err = svc.Conflict("app_installed", "Diese App ist schon installiert.")
	}
	if err != nil {
		s.release(m.ID)
		return store.Job{}, userErr(err)
	}
	details := map[string]any{"id": app.ID, "pool": app.Pool, "ports": app.Ports, "autoPermissions": in.AutoPermissions, "permissionFolders": len(in.SetPermissions), "recursiveFolders": len(permissions.RecursivePermissions)}
	if ov.Emulate {
		details["emulation"] = "amd64"
	}
	if !ov.empty() {
		details["folders"], details["variables"] = len(ov.Folders), sortedKeys(ov.Env)
	}
	s.audit(ctx, a, JobInstall, "started", details)
	s.publish(app.ID)
	return s.startJob(ctx, a, JobInstall, app.ID, func(ctx context.Context, progress progressFn) (any, error) {
		err := s.runInstall(ctx, a, m, app, ov, &permissions, progress)
		return permissions.result(app.ID), err
	}, "Die Installation hat nicht geklappt.", in)
}

func (s *Service) catalogPlan(ctx context.Context, a plans.Actor, in InstallInput) (*Manifest, *override, store.App, error) {
	if !a.Admin {
		return nil, nil, store.App{}, svc.Forbidden("forbidden", "Das darf nur ein Administrator.")
	}
	if err := s.ready(); err != nil {
		return nil, nil, store.App{}, err
	}
	cat, err := s.catalog()
	if err != nil {
		return nil, nil, store.App{}, err
	}
	m, ok := cat.Get(in.CatalogID)
	if !ok {
		return nil, nil, store.App{}, svc.NotFound("app_not_found", "Diese App gibt es nicht im Katalog.")
	}
	if arch := s.arch(); !m.supports(arch) && !(in.Emulate && m.canEmulate(arch) && runsOn(arch, "amd64")) {
		return nil, nil, store.App{}, svc.Bad("unsupported", "Diese App läuft auf diesem Gerät leider nicht. "+m.unsupported(arch).De)
	}
	if in.Pool == "" {
		in.Pool = s.defaultPool(ctx)
	}
	if err := s.checkPool(ctx, in.Pool); err != nil {
		return nil, nil, store.App{}, err
	}
	ov := &override{}
	if in.Extra != nil {
		if ov, err = s.buildOverride(ctx, m, in.Pool, in.Extra); err != nil {
			return nil, nil, store.App{}, userErr(err)
		}
	}
	ov.Emulate = in.Emulate && m.canEmulate(s.arch())
	app, err := s.planInstall(ctx, m, in, ov)
	return m, ov, app, err
}

func (s *Service) planInstall(ctx context.Context, m *Manifest, in InstallInput, ov *override) (store.App, error) {
	if _, err := s.Store.AppByID(ctx, m.ID); err == nil {
		return store.App{}, svc.Conflict("app_installed", "Diese App ist schon installiert.")
	} else if !errors.Is(err, store.ErrNotFound) {
		return store.App{}, err
	}
	settings, err := s.checkSettings(ctx, m, in.Pool, in.Settings, ov.DisabledFolders)
	if err != nil {
		return store.App{}, err
	}
	pp, err := s.usedPorts(ctx, m.ID)
	if err != nil {
		return store.App{}, err
	}
	if in.Ports == nil {
		in.Ports = map[string]int{}
	}
	ports, err := pp.assignAll(m, in.Ports, ov.extraPortMap())
	if err != nil {
		return store.App{}, err
	}
	return store.App{
		ID: m.ID, CatalogID: m.ID, Name: m.Name, Pool: in.Pool, Dataset: appDataset(in.Pool, m.ID),
		Ports: ports, Settings: settings, State: StateInstalling,
	}, nil

}

// abortInstall entfernt eine nicht gestartete Installation wieder. Die
// Daten (Dataset) bleiben erhalten.
func (s *Service) abortInstall(id string) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if err := s.Store.DeleteApp(ctx, id); err != nil {
		s.log().Error("App-Eintrag konnte nicht entfernt werden", "app", id, "err", err)
	}
	if err := os.RemoveAll(filepath.Join(s.Dir, id)); err != nil {
		s.log().Error("App-Ordner konnte nicht entfernt werden", "app", id, "err", err)
	}
}

func (s *Service) failApp(id, msg string) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if err := s.Store.SetAppState(ctx, id, StateError, msg); err != nil {
		s.log().Error("App-Zustand konnte nicht gesetzt werden", "app", id, "err", err)
	}
}

// ov sind die Änderungen aus dem Formular (leer: keine).
func (s *Service) runInstall(ctx context.Context, a plans.Actor, m *Manifest, app store.App, ov *override, permissions *permissionPlan, progress progressFn) error {
	progress(0.05, "Speicherplatz wird vorbereitet …")
	dir, err := s.dataDir(ctx, a, app)
	if err != nil {
		s.abortInstall(app.ID)
		return &appStepError{err, "App-Speicher konnte nicht vorbereitet werden.", "Could not prepare app storage."}
	}
	progress(0.15, "Einstellungen werden geschrieben …")
	// Immer schreiben: Reste einer früheren Installation dürfen nicht mitwirken.
	if err := s.saveOverride(app.ID, ov); err != nil {
		s.abortInstall(app.ID)
		return &appStepError{err, "Einstellungen konnten nicht gespeichert werden.", "Could not save settings."}
	}
	pol, err := s.renderCatalog(ctx, m, app, dir)
	if err == nil {
		err = s.verify(ctx, app.ID, pol, app.Ports)
	}
	if err != nil {
		s.abortInstall(app.ID)
		var step *appStepError
		if errors.As(err, &step) {
			return err
		}
		return &appStepError{err, "Die App-Konfiguration konnte nicht erstellt oder geprüft werden.", "Could not create or validate the app configuration."}
	}
	if err := s.deployInstall(ctx, app.ID, progress, permissions); err != nil {
		return err
	}
	if err := s.Store.SetAppVersion(ctx, app.ID, m.Version); err != nil {
		return err
	}
	if err := s.Store.SetAppState(ctx, app.ID, StateRunning, ""); err != nil {
		return err
	}
	s.refreshLater(app.ID)
	return nil
}

func (s *Service) deployInstall(ctx context.Context, id string, progress progressFn, permissions *permissionPlan) error {
	err := s.deployProject(ctx, id, JobInstall, progress, nil, permissions)
	if errors.Is(err, errPermissionSelection) {
		// Noch kein Startversuch. Eine neue Vorprüfung mit korrigierter
		// Auswahl muss ohne vorherige Deinstallation möglich bleiben.
		s.abortInstall(id)
	} else if err != nil {
		s.failApp(id, message(err, "Die App konnte nicht gestartet werden. Bitte „Aktualisieren“ wählen, um es erneut zu versuchen."))
	}
	return err
}

// deploy lädt die Images und startet die App.
func (s *Service) deploy(ctx context.Context, id, op string, progress progressFn) error {
	return s.deployImages(ctx, id, op, progress, nil)
}

func (s *Service) deployImages(ctx context.Context, id, op string, progress progressFn, images map[string]string) error {
	return s.deployProject(ctx, id, op, progress, images, nil)
}

func (s *Service) deployProject(ctx context.Context, id, op string, progress progressFn, images map[string]string, permissions *permissionPlan) error {
	p, err := s.project(id)
	if err != nil {
		return err
	}
	progress(0.25, "App wird heruntergeladen – das kann einige Minuten dauern …")
	pullCmd, upCmd := sysexec.ComposePull, sysexec.ComposeUp
	if len(images) > 0 {
		if err := s.pinImages(ctx, id, p, images); err != nil {
			return err
		}
		defer os.Remove(p.PinFile())
		pullCmd, upCmd = sysexec.RestorePull, sysexec.RestoreUp
	}
	pull, err := pullCmd(p)
	if err != nil {
		return err
	}
	services, cfg, err := s.projectImages(ctx, id)
	if err != nil {
		return err
	}
	if !s.localImages(ctx, images) {
		// Updates sind schon geprüft, feste Fassungen (Wiederherstellung) liefen
		// bereits auf diesem Gerät oder fallen nach dem Laden auf.
		if op != "app.update" && len(images) == 0 {
			if err := s.checkPlatforms(ctx, services, true); err != nil {
				return err
			}
		}
		if err := s.pull(ctx, op, p, pull); err != nil {
			if errors.Is(err, sysexec.ErrProgramMissing) {
				return err
			}
			return &pullError{err}
		}
	}
	if err := s.checkPulled(ctx, services, images); err != nil {
		return err
	}
	if op == JobEdit && permissions != nil && permissions.automatic {
		// Eine Installation bleibt auf die Vorschau beschränkt. Beim Speichern
		// zählen nur die neu aufgelösten Pfade, nie die alte Konfiguration.
		for _, folder := range s.permissionOptions(ctx, id, s.permissionBinds(ctx, cfg).writable) {
			permissions.SetPermissions = append(permissions.SetPermissions, folder.ID)
		}
		permissions.RecursivePermissions = permissions.SetPermissions
	}
	grant := permissions != nil && len(permissions.SetPermissions) > 0
	if grant {
		progress(0.85, "Ordnerberechtigungen werden geprüft und gesetzt …")
	} else {
		progress(0.85, "App wird gestartet …")
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	up, err := upCmd(p)
	if err != nil {
		return err
	}
	start := func() error {
		if grant {
			progress(0.87, "App wird gestartet …")
		}
		if _, err := svc.Do(ctx, s.Run, op, up); err != nil {
			if errors.Is(err, sysexec.ErrProgramMissing) {
				return err
			}
			return &upError{err}
		}
		return nil
	}
	if grant {
		err = s.withFolderAccess(ctx, id, cfg, permissions, permissionProgress(progress, 0.85), start)
	} else {
		err = start()
	}
	if err != nil {
		return err
	}
	progress(0.98, "Fast fertig …")
	return nil
}

// projectImages liest die Images aller Dienste eines Projekts.
func (s *Service) projectImages(ctx context.Context, id string) ([]serviceImage, []byte, error) {
	raw, err := s.composeConfig(ctx, id)
	if err != nil {
		return nil, nil, &pullError{err}
	}
	out, err := serviceImages(raw)
	if err != nil {
		return nil, nil, &pullError{err}
	}
	return out, raw, nil
}

type pullError struct{ err error }

func (e *pullError) Error() string { return "pull: " + e.err.Error() }
func (e *pullError) Unwrap() error { return e.err }

type upError struct{ err error }

func (e *upError) Error() string { return "up: " + e.err.Error() }
func (e *upError) Unwrap() error { return e.err }

// system liefert die {{system.…}}-Werte.
func (s *Service) system(ctx context.Context) map[string]string {
	host := s.hostname()
	addrs := []string{host + ".local", host}
	if s.Addresses != nil {
		addrs = append(addrs, s.Addresses()...)
	}
	uid, gid := "1000", "1000"
	if s.ShareIDs != nil {
		if u, g := s.ShareIDs(); u != "" && g != "" {
			uid, gid = u, g
		}
	}
	return map[string]string{
		"system.timezone":  s.timezone(ctx),
		"system.hostname":  host,
		"system.addresses": strings.Join(addrs, " "),
		"system.shareUid":  uid,
		"system.shareGid":  gid,
	}
}

func (s *Service) timezone(ctx context.Context) string {
	if s.Timezone != nil {
		if tz := s.Timezone(ctx); tz != "" && !strings.ContainsAny(tz, "' \n") {
			return tz
		}
	}
	return "Etc/UTC"
}

// renderCatalog legt die Ordner an und schreibt compose.yaml und .env.
// hostMount ist der Datenordner der App auf dem Rechner.
func (s *Service) renderCatalog(ctx context.Context, m *Manifest, app store.App, hostMount string) (Policy, error) {
	if err := ensureDir(hostMount, 0o755); err != nil {
		return Policy{}, err
	}
	ov, err := s.loadOverride(app.ID)
	if err != nil {
		return Policy{}, err
	}
	vars := map[string]string{"TZ": s.timezone(ctx)}
	roots := []string{hostMount}
	for _, v := range m.Volumes {
		if ov.DisabledFolders[FolderKey(v.Name)] {
			if v.Certificate {
				return Policy{}, fmt.Errorf("der Zertifikatsordner darf nicht entfernt werden")
			}
			continue
		}
		key := "ORAOS_VOL_" + strings.ToUpper(v.Name)
		if sel := app.Settings[FolderKey(v.Name)]; sel != "" && !v.Certificate {
			rel, own := ownFolder(app.ID, sel)
			own = own && app.Pool == SystemDisk
			var p string
			var err error
			if own {
				p, err = s.ownFolderPath(app.ID, rel, true)
			} else {
				p, err = s.resolveFolder(ctx, sel, true, v.Shared)
			}
			if err != nil {
				return Policy{}, volumeError(v.Name, err)
			}
			if own && v.Shared && s.Prepare != nil {
				if err := s.Prepare(p); err != nil {
					return Policy{}, volumeError(v.Name, err)
				}
			}
			vars[key] = p
			roots = append(roots, p)
			continue
		}
		dir := filepath.Join(hostMount, v.Name)
		if err := ensureDir(dir, 0o755); err != nil {
			return Policy{}, volumeError(v.Name, err)
		}
		if v.Shared && s.Prepare != nil {
			if err := s.Prepare(dir); err != nil {
				return Policy{}, volumeError(v.Name, err)
			}
		}
		if v.Certificate {
			if err := s.writeCertificate(dir); err != nil {
				return Policy{}, err
			}
		}
		vars[key] = dir
	}
	dnsHost := sync.OnceValue(func() string {
		if s.Listening == nil {
			return ""
		}
		return s.dnsHost(s.Listening())
	})
	for _, p := range m.Ports {
		port, ok := app.Ports[portKey(p)]
		if !ok {
			return Policy{}, fmt.Errorf("Port %s nicht zugewiesen", p.Name)
		}
		binding := strconv.Itoa(port)
		if fixedDNS(p) && port == 53 && dnsHost() != "" {
			binding = dnsHost() + ":" + binding
		}
		vars["ORAOS_PORT_"+strings.ToUpper(p.Name)] = binding
	}
	secrets, err := loadSecrets(hostMount, m.Secrets())
	if err != nil {
		return Policy{}, err
	}
	for k, v := range secrets {
		vars["ORAOS_SECRET_"+strings.ToUpper(k)] = v
	}
	sys := s.system(ctx)
	for _, e := range m.Env {
		v, err := expand(e.Value, app.Settings, secrets, sys)
		if err != nil {
			return Policy{}, err
		}
		vars[e.Name] = v
	}
	exists := s.DeviceExists
	if exists == nil {
		exists = deviceExists
	}
	devices := presentDevices(m.Requirements.Devices, exists)
	compose, err := m.composeFor(s.arch(), ov.Emulate)
	if err != nil {
		return Policy{}, err
	}
	if len(devices) > 0 {
		if compose, err = addDevices(compose, devices); err != nil {
			return Policy{}, err
		}
	}
	if !ov.empty() {
		folders := make([]string, 0, len(ov.Folders))
		for _, f := range ov.Folders {
			p, err := s.pickFolder(ctx, app.ID, app.Pool, f.Folder, true)
			if err != nil {
				return Policy{}, err
			}
			folders = append(folders, p)
			roots = append(roots, p)
		}
		for i, p := range ov.Ports {
			host, ok := app.Ports[extraKey(p.Container, p.Protocol)]
			if !ok {
				return Policy{}, fmt.Errorf("Port %d/%s nicht zugewiesen", p.Container, p.Protocol)
			}
			ov.Ports[i].Host = host
		}
		if compose, err = applyOverride(compose, ov, folders); err != nil {
			return Policy{}, err
		}
	}
	if err := s.writeProject(app.ID, compose, vars, true); err != nil {
		return Policy{}, err
	}
	return Policy{Project: "oraos-" + app.ID, Dir: filepath.Join(s.Dir, app.ID), Roots: roots,
		Devices: devices, HostNetwork: m.Requirements.HostNetwork, NetAdmin: m.Requirements.NetAdmin}, nil
}

// writeProject schreibt die Dateien einer App. Ihre bisherigen Grenzen gelten
// weiter; final = false heißt: compose wird gleich noch aufgelöst.
func (s *Service) writeProject(id string, compose []byte, vars map[string]string, final bool) error {
	env, err := envFile(vars)
	if err != nil {
		return err
	}
	if compose, err = withLimits(compose, s.limitsOf(id), final); err != nil {
		return err
	}
	if err := ensureDir(s.Dir, 0o700); err != nil {
		return err
	}
	dir := filepath.Join(s.Dir, id)
	if err := ensureDir(dir, 0o700); err != nil {
		return err
	}
	if err := writeFileAtomic(filepath.Join(dir, ".env"), env, 0o600); err != nil {
		return err
	}
	return writeFileAtomic(filepath.Join(dir, "compose.yaml"), compose, 0o600)
}

// writeCertificate legt das Zertifikat von oraOS in den Ordner.
func (s *Service) writeCertificate(dir string) error {
	var certPEM, keyPEM []byte
	if s.CertDir != "" {
		c, err1 := os.ReadFile(filepath.Join(s.CertDir, tlsutil.CertFile))
		k, err2 := os.ReadFile(filepath.Join(s.CertDir, tlsutil.KeyFile))
		if err1 == nil && err2 == nil {
			certPEM, keyPEM = c, k
		}
	}
	if certPEM == nil {
		host := s.hostname()
		var ips []net.IP
		if s.Addresses != nil {
			for _, a := range s.Addresses() {
				if ip := net.ParseIP(a); ip != nil {
					ips = append(ips, ip)
				}
			}
		}
		c, k, err := tlsutil.Generate([]string{host, host + ".local", "localhost"}, ips, s.now())
		if err != nil {
			return err
		}
		certPEM, keyPEM = c, k
	}
	if err := writeFileAtomic(filepath.Join(dir, tlsutil.CertFile), certPEM, 0o644); err != nil {
		return err
	}
	return writeFileAtomic(filepath.Join(dir, tlsutil.KeyFile), keyPEM, 0o600)
}

// verify lässt Docker die Compose-Datei auflösen und prüft das Ergebnis.
func (s *Service) verify(ctx context.Context, id string, pol Policy, ports map[string]int) error {
	_, err := s.checkProject(ctx, id, pol, ports, false)
	return err
}

// composeConfig lässt docker compose die Projektdatei auflösen (JSON).
func (s *Service) composeConfig(ctx context.Context, id string) ([]byte, error) {
	p, err := s.project(id)
	if err != nil {
		return nil, err
	}
	c, err := sysexec.ComposeConfig(p)
	if err != nil {
		return nil, err
	}
	res, err := s.Run.Run(ctx, c)
	if err != nil {
		if errors.Is(err, sysexec.ErrProgramMissing) {
			return nil, err
		}
		s.log().Warn("docker compose config fehlgeschlagen", "app", id, "exitCode", res.ExitCode)
		ce := &ComposeError{Msg: "Die Compose-Datei ist fehlerhaft. Bitte Syntax, Dienste und Variablen prüfen.", exitCode: res.ExitCode}
		if code := failureCode(err); code != "unknown" {
			if d := issue(code); d != nil {
				ce.issueCode = code
				ce.Msg = d.Title + ". " + d.Hint
			}
		}
		return nil, ce
	}
	return res.Stdout, nil
}

func (s *Service) checkProject(ctx context.Context, id string, pol Policy, ports map[string]int, anyPorts bool) (Checked, error) {
	cfg, err := s.composeConfig(ctx, id)
	if err != nil {
		return Checked{}, err
	}
	chk, err := CheckConfig(cfg, pol)
	if err != nil {
		return Checked{}, err
	}
	if anyPorts {
		return chk, nil
	}
	want := map[PortUse]bool{}
	if !pol.HostNetwork {
		for k, port := range ports {
			want[PortUse{port, protoOf(k)}] = true
		}
	}
	got := map[PortUse]bool{}
	for _, pu := range chk.Ports {
		got[pu] = true
		if !want[pu] {
			return Checked{}, &ComposeError{Msg: fmt.Sprintf("Die App will den Port %s nutzen, der ihr nicht zugeteilt ist.", pu)}
		}
	}
	for pu := range want {
		if !got[pu] {
			return Checked{}, &ComposeError{Msg: fmt.Sprintf("Der Port %s wird von der App nicht genutzt.", pu)}
		}
	}
	return chk, nil
}

func shortLine(s string) string {
	s = strings.TrimSpace(s)
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		s = s[:i]
	}
	s = strings.ToValidUTF8(s, "?")
	if r := []rune(s); len(r) > 200 {
		s = string(r[:200]) + " …"
	}
	if s == "" {
		return "unbekannter Fehler."
	}
	return s
}

// --- Eigene Apps ------------------------------------------------------------

// InstallCustom installiert eine eigene Compose-Datei.
func (s *Service) InstallCustom(ctx context.Context, a plans.Actor, in CustomInput) (store.Job, error) {
	app, userEnv, err := s.customPlan(ctx, a, in)
	if err != nil {
		return store.Job{}, err
	}
	permissions, err := installPermissions(in.AutoPermissions, in.SetPermissions, in.RecursivePermissions)
	if err != nil {
		return store.Job{}, err
	}
	if err := s.acquire(in.Name, "install"); err != nil {
		return store.Job{}, err
	}
	app, err = s.Store.CreateApp(ctx, app)
	if err != nil {
		s.release(in.Name)
		if errors.Is(err, store.ErrExists) {
			return store.Job{}, svc.Conflict("name_taken", "Es gibt schon eine App mit diesem Namen.")
		}
		return store.Job{}, err
	}
	s.audit(ctx, a, JobInstall, "started", map[string]any{"id": app.ID, "pool": app.Pool, "custom": true, "autoPermissions": in.AutoPermissions, "permissionFolders": len(in.SetPermissions), "recursiveFolders": len(permissions.RecursivePermissions)})
	s.publish(app.ID)
	compose := []byte(in.Compose)
	return s.startJob(ctx, a, JobInstall, app.ID, func(ctx context.Context, progress progressFn) (any, error) {
		err := s.runCustom(ctx, a, app, compose, in.Env, userEnv, &permissions, progress)
		return permissions.result(app.ID), err
	}, "Die Installation hat nicht geklappt.", in)
}

func (s *Service) runCustom(ctx context.Context, a plans.Actor, app store.App, compose []byte, envText string, userEnv map[string]string, permissions *permissionPlan, progress progressFn) error {
	progress(0.05, "Speicherplatz wird vorbereitet …")
	dir, err := s.dataDir(ctx, a, app)
	if err != nil {
		s.abortInstall(app.ID)
		return &appStepError{err, "App-Speicher konnte nicht vorbereitet werden.", "Could not prepare app storage."}
	}
	progress(0.15, "Compose-Datei wird geprüft …")
	ports, err := s.renderCustom(ctx, a, app, compose, userEnv, dir)
	if err != nil {
		s.abortInstall(app.ID)
		return &appStepError{err, "Die Compose-Datei konnte nicht eingerichtet werden.", "Could not apply the Compose file."}
	}
	if err := s.Store.UpdateAppPorts(ctx, app.ID, ports); err != nil {
		s.abortInstall(app.ID)
		return err
	}
	s.saveOriginal(app.ID, compose, envText)
	progress(0.2, "App-Bild wird geladen …")
	s.fetchIcon(ctx, app.ID, compose)
	if err := s.deployInstall(ctx, app.ID, progress, permissions); err != nil {
		return err
	}
	if err := s.Store.SetAppState(ctx, app.ID, StateRunning, ""); err != nil {
		return err
	}
	s.refreshLater(app.ID)
	return nil
}

// customVars sind die Variablen einer eigenen App: die Angaben aus „.env“
// und Vorgaben, wie sie Compose-Dateien aus CasaOS/ZimaOS erwarten.
func (s *Service) customVars(ctx context.Context, id, hostMount string, user map[string]string) map[string]string {
	vars := make(map[string]string, len(user)+5)
	for k, v := range user {
		vars[k] = v
	}
	uid, gid := "1000", "1000"
	if s.ShareIDs != nil {
		if u, g := s.ShareIDs(); u != "" && g != "" {
			uid, gid = u, g
		}
	}
	for k, v := range map[string]string{"TZ": s.timezone(ctx), "PUID": uid, "PGID": gid} {
		if vars[k] == "" {
			vars[k] = v
		}
	}
	vars["ORAOS_DATA"] = hostMount
	vars["AppID"] = id
	return vars
}

// renderCustom schreibt die eigene Compose-Datei, lässt Docker sie auflösen,
// biegt Ordner in den AppData-Ordner um, prüft das Ergebnis und liefert die
// veröffentlichten Ports. Gespeichert wird die aufgelöste Fassung (JSON) –
// ein späteres Update liest sie wieder ein und ändert dann nichts mehr.
func (s *Service) renderCustom(ctx context.Context, a plans.Actor, app store.App, compose []byte, userEnv map[string]string, hostMount string) (map[string]int, error) {
	if err := ensureDir(hostMount, 0o755); err != nil {
		return nil, err
	}
	envFiles, err := EnvFiles(compose)
	if err != nil {
		return nil, err
	}
	vars := s.customVars(ctx, app.ID, hostMount, userEnv)
	if err := s.writeProject(app.ID, compose, vars, false); err != nil {
		return nil, err
	}
	dir := filepath.Join(s.Dir, app.ID)
	// env_file-Einträge bekommen dieselben Variablen wie .env.
	env, err := envFile(vars)
	if err != nil {
		return nil, err
	}
	var extra []string
	for _, f := range envFiles {
		if f == ".env" {
			continue
		}
		p := filepath.Join(dir, f)
		if err := writeFileAtomic(p, env, 0o600); err != nil {
			return nil, err
		}
		extra = append(extra, p)
	}
	cfg, err := s.composeConfig(ctx, app.ID)
	for _, p := range extra {
		_ = os.Remove(p)
	}
	if err != nil {
		return nil, err
	}
	roots := []string{hostMount}
	if all, err := s.Storage.FileDatasets(ctx); err == nil {
		for _, d := range all {
			if d.Kind == "folder" && filepath.IsAbs(d.Mountpoint) {
				roots = append(roots, s.hostPath(d.Mountpoint))
			}
		}
	}
	pol := Policy{Project: "oraos-" + app.ID, Dir: dir, Roots: roots, Custom: true,
		Shared: s.sharedRoots(ctx), Deny: s.denyDirs(ctx)}
	normalized, moved, err := NormalizeCustom(cfg, pol, hostMount)
	if err == nil {
		normalized, err = withLimits(normalized, s.limitsOf(app.ID), true)
	}
	if err != nil {
		return nil, err
	}
	if err := writeFileAtomic(filepath.Join(dir, "compose.yaml"), normalized, 0o600); err != nil {
		return nil, err
	}
	if len(moved) > 0 {
		s.log().Info("Ordner der eigenen App in AppData umgelenkt", "app", app.ID, "moved", moved)
		s.audit(ctx, a, JobInstall, "paths_moved", map[string]any{"id": app.ID, "moved": moved})
	}
	chk, err := s.checkProject(ctx, app.ID, pol, nil, true)
	if err != nil {
		return nil, err
	}
	pp, err := s.usedPorts(ctx, app.ID)
	if err != nil {
		return nil, err
	}
	ports := map[string]int{}
	for _, pu := range chk.Ports {
		if who, taken := pp.used[pu]; taken {
			return nil, &ConflictError{port: pu.Port, Msg: fmt.Sprintf("Port %d ist schon belegt (%s). Bitte in der Compose-Datei einen anderen wählen.", pu.Port, who)}
		}
		key := "p" + strconv.Itoa(pu.Port)
		if pu.Proto == "udp" {
			key += "/udp"
		}
		ports[key] = pu.Port
		pp.take(pu, app.Name)
	}
	if err := s.prepareCustomFolders(ctx, normalized, pol); err != nil {
		return nil, err
	}
	return ports, nil
}

// --- Aktionen ---------------------------------------------------------------

// Action startet, stoppt, startet neu oder aktualisiert eine App.
func (s *Service) Action(ctx context.Context, a plans.Actor, id, action string) (store.Job, error) {
	if !a.Admin {
		return store.Job{}, svc.Forbidden("forbidden", "Das darf nur ein Administrator.")
	}
	if err := s.ready(); err != nil {
		return store.Job{}, err
	}
	switch action {
	case "start", "stop", "restart", "update":
	default:
		return store.Job{}, svc.Bad("invalid_action", "Unbekannte Aktion.")
	}
	app, err := s.appByID(ctx, id)
	if err != nil {
		return store.Job{}, err
	}
	if app.State == StateInstalling || app.State == StateRemoving {
		return store.Job{}, svc.Conflict("app_busy", "Mit dieser App passiert gerade schon etwas. Bitte warte, bis es fertig ist.")
	}
	if err := s.acquireChange(ctx, app, action); err != nil {
		return store.Job{}, err
	}
	s.audit(ctx, a, JobAction, "started", map[string]any{"id": id, "action": action})
	fail := map[string]string{
		"start":   "Die App konnte nicht gestartet werden.",
		"stop":    "Die App konnte nicht angehalten werden.",
		"restart": "Die App konnte nicht neu gestartet werden.",
		"update":  "Das Update hat nicht geklappt.",
	}[action]
	return s.startJob(ctx, a, JobAction, id, func(ctx context.Context, progress progressFn) (any, error) {
		if action == "update" {
			return nil, s.runUpdate(ctx, a, app, progress)
		}
		return nil, s.runSimple(ctx, app, action, progress)
	}, fail)
}

func (s *Service) runSimple(ctx context.Context, app store.App, action string, progress progressFn) error {
	p, err := s.project(app.ID)
	if err != nil {
		return err
	}
	if _, err := os.Stat(p.File()); err != nil {
		return svc.Conflict("app_files_missing", "Die Dateien der App fehlen. Bitte „Aktualisieren“ wählen.")
	}
	progress(0.2, map[string]string{"start": "App wird gestartet …", "stop": "App wird angehalten …", "restart": "App wird neu gestartet …"}[action])
	if action == "start" && (app.State == StateError || app.State == StateStopped) {
		// Nach einer unterbrochenen Wiederherstellung sind die Container
		// möglicherweise entfernt. Ein einfaches "start" legt sie nicht an.
		entries, checkErr := s.projectEntries(ctx, app.ID)
		if checkErr != nil {
			return checkErr
		}
		if len(entries) == 0 || app.State == StateError {
			if err := s.localUp(ctx, app.ID); err != nil {
				return err
			}
			return s.Store.SetAppState(ctx, app.ID, StateRunning, "")
		}
	}
	c, err := sysexec.ComposeAction(p, action)
	if err != nil {
		return err
	}
	if _, err := svc.Do(ctx, s.Run, "app."+action, c); err != nil {
		return err
	}
	state := StateRunning
	if action == "stop" {
		state = StateStopped
	}
	return s.Store.SetAppState(ctx, app.ID, state, "")
}

func (s *Service) runUpdate(ctx context.Context, a plans.Actor, app store.App, progress progressFn) error {
	// Die App-Sperre ist bereits belegt. Erst nach vollständiger Sicherung
	// dürfen sich Status, Compose-Projekt und Images für das Update ändern.
	// Gibt es ein neues Image nicht für dieses Gerät, bleibt alles, wie es ist.
	if err := s.checkUpdatePlatforms(ctx, app.ID, app.Custom); err != nil {
		return err
	}
	care, err := s.careConfig(ctx, app.ID)
	if err != nil {
		return err
	}
	var guard updateGuard
	if err := s.protectUpdate(ctx, a, app, progress, &guard); err != nil {
		return err
	}
	if care.Rollback && guard.backup.File == "" {
		return protectionRequired()
	}
	prev := app.State
	if err := s.Store.SetAppState(ctx, app.ID, StateUpdating, ""); err != nil {
		return err
	}
	s.publish(app.ID)
	restore := func(err error) error {
		state, msg := prev, app.Message
		var pe *pullError
		if !errors.As(err, &pe) {
			state, msg = StateError, message(err, "Das Update hat nicht geklappt.")
		}
		if state == StateUpdating || state == StateInstalling {
			state = StateError
		}
		_ = s.Store.SetAppState(context.Background(), app.ID, state, msg)
		return err
	}
	progress(0.05, "Speicherplatz wird geprüft …")
	dir, err := s.dataDir(ctx, a, app)
	if err != nil {
		return restore(err)
	}
	progress(0.15, "Einstellungen werden geschrieben …")
	pins, failing := s.updatePins(ctx, app.ID, guard), s.failingNow(ctx, app)
	snap := s.snapshot(app.ID)
	revertProject := func() {
		s.restore(app.ID, snap)
		_ = s.Store.UpdateAppPorts(context.WithoutCancel(ctx), app.ID, app.Ports)
	}
	version, err := s.rebuild(ctx, a, app, dir)
	if err != nil {
		revertProject()
		return restore(err)
	}
	err = s.deploy(ctx, app.ID, "app.update", progress)
	if err == nil && s.SettleStep > 0 {
		progress(0.95, "Start der neuen Version wird beobachtet …")
		err = s.settle(ctx, app.ID, failing)
	}
	if err != nil {
		var pe *pullError
		var start *upError
		if errors.As(err, &pe) {
			revertProject()
		} else if care.Rollback && errors.As(err, &start) {
			_ = restore(err)
			return s.recoverUpdate(ctx, a, app, guard, progress)
		} else if len(pins) > 0 && ctx.Err() == nil && errors.As(err, &start) {
			// Nach einem Abbruch oder beim Herunterfahren nichts umbauen.
			_ = restore(err)
			return s.recoverVersion(ctx, a, app, pins, failing, revertProject, progress)
		}
		return restore(err)
	}
	if err := s.Store.SetAppVersion(ctx, app.ID, version); err != nil {
		return err
	}
	if err := s.Store.SetAppState(ctx, app.ID, StateRunning, ""); err != nil {
		return err
	}
	progress(0.99, "Installierte Version wird geprüft …")
	guard.completed(ctx, s)
	_ = os.Remove(s.recoveryFile(app.ID))
	s.afterUpdate(ctx, app.ID)
	s.watchUpdate(app.ID)
	return nil
}

// rebuild schreibt die Dateien einer installierten App neu und prüft sie wie
// bei der Installation (Compose-Richtlinie, Ports). Eigene Apps nutzen ihre
// compose.yaml und .env, Katalog-Apps werden aus dem Katalog erzeugt. Liefert
// die Version, die danach läuft.
func (s *Service) rebuild(ctx context.Context, a plans.Actor, app store.App, dir string) (string, error) {
	if app.Custom {
		p, err := s.project(app.ID)
		if err != nil {
			return "", err
		}
		raw, err := os.ReadFile(p.File())
		if err != nil {
			return "", svc.Conflict("app_files_missing", "Die Compose-Datei dieser App fehlt. Bitte die App entfernen und neu einrichten.")
		}
		// Eigene Angaben aus .env übernehmen (ältere Fassungen haben keine).
		userEnv := map[string]string{}
		if b, err := os.ReadFile(filepath.Join(filepath.Dir(p.File()), ".env")); err == nil {
			if e, err := ParseEnv(string(b)); err == nil {
				userEnv = e
			}
		}
		// Compose speichert absolute Bind-Pfade. Nach der Rücksicherung auf
		// eine andere Platte muss die komplette Unterstruktur erhalten bleiben.
		if old := userEnv["ORAOS_DATA"]; filepath.IsAbs(old) && filepath.Clean(old) == old && filepath.Base(old) == app.ID && old != dir {
			raw = movePaths(raw, old, dir)
		}
		ports, err := s.renderCustom(ctx, a, app, raw, userEnv, dir)
		if err != nil {
			return "", err
		}
		return app.Version, s.Store.UpdateAppPorts(ctx, app.ID, ports)
	}
	cat, err := s.catalog()
	if err != nil {
		return "", err
	}
	m, ok := cat.Get(app.CatalogID)
	if !ok {
		return "", svc.Conflict("app_not_in_catalog", "Diese App gibt es nicht mehr im Katalog.")
	}
	// Neue Ports aus einer neueren Katalog-Version ergänzen.
	ports, err := s.updatePorts(ctx, m, app)
	if err != nil {
		return "", err
	}
	app.Ports = ports
	if err := s.Store.UpdateAppPorts(ctx, app.ID, ports); err != nil {
		return "", err
	}
	pol, err := s.renderCatalog(ctx, m, app, dir)
	if err == nil {
		err = s.verify(ctx, app.ID, pol, ports)
	}
	if err != nil {
		return "", err
	}
	return m.Version, nil
}

// updatePorts behält die bisherigen Ports und verteilt neue.
func (s *Service) updatePorts(ctx context.Context, m *Manifest, app store.App) (map[string]int, error) {
	pp, err := s.usedPorts(ctx, app.ID)
	if err != nil {
		return nil, err
	}
	wanted := map[string]int{}
	for _, p := range m.Ports {
		if v, ok := app.Ports[portKey(p)]; ok && !p.Fixed {
			wanted[p.Name] = v
		}
	}
	return pp.assignAll(m, wanted, extraPorts(app.Ports))
}

// --- Entfernen --------------------------------------------------------------

// Remove entfernt eine App. Die Daten bleiben erhalten.
func (s *Service) Remove(ctx context.Context, a plans.Actor, id string) (store.Job, error) {
	if !a.Admin {
		return store.Job{}, svc.Forbidden("forbidden", "Das darf nur ein Administrator.")
	}
	if err := s.ready(); err != nil {
		return store.Job{}, err
	}
	app, err := s.appByID(ctx, id)
	if err != nil {
		return store.Job{}, err
	}
	if err := s.acquireChange(ctx, app, "remove"); err != nil {
		return store.Job{}, err
	}
	prev := app.State
	if err := s.Store.SetAppState(ctx, id, StateRemoving, ""); err != nil {
		s.release(id)
		return store.Job{}, err
	}
	s.audit(ctx, a, JobRemove, "started", map[string]any{"id": id, "deleteData": false})
	s.publish(id)
	return s.startJob(ctx, a, JobRemove, id, func(ctx context.Context, progress progressFn) (any, error) {
		progress(0.2, "App wird angehalten und entfernt …")
		if err := s.removeProject(ctx, id); err != nil {
			st := prev
			if st == StateInstalling || st == StateUpdating || st == StateRemoving {
				st = StateError
			}
			_ = s.Store.SetAppState(context.Background(), id, st, "Die App konnte nicht entfernt werden. Bitte später noch einmal versuchen.")
			return nil, err
		}
		progress(0.8, "Aufräumen …")
		return nil, s.forget(ctx, id)
	}, "Die App konnte nicht entfernt werden.")
}

// Vor dem Freigeben der Portreservierungen alle Container des Projekts
// prüfen, auch wenn die Compose-Datei oder einzelne Dienste fehlen.
func (s *Service) removeProject(ctx context.Context, id string) error {
	if err := s.composeDown(ctx, id); err != nil {
		return err
	}
	p, err := s.project(id)
	if err != nil {
		return err
	}
	res, err := s.Run.Run(ctx, sysexec.ContainerList())
	if err != nil {
		return err
	}
	list, err := parseLines[listedContainer](res.Stdout)
	if err != nil {
		return err
	}
	for _, c := range list {
		if c.Project == p.Name {
			return fmt.Errorf("Zum Projekt %s gehören noch Container", p.Name)
		}
	}
	return nil
}

// composeDown hält die Container an und entfernt sie. Fehlen die Dateien
// oder gibt es keine Container mehr, gilt die App als entfernt.
func (s *Service) composeDown(ctx context.Context, id string) error {
	p, err := s.project(id)
	if err != nil {
		return err
	}
	if _, err := os.Stat(p.File()); errors.Is(err, os.ErrNotExist) {
		return nil
	}
	c, err := sysexec.ComposeDown(p)
	if err != nil {
		return err
	}
	_, derr := svc.Do(ctx, s.Run, "app.remove", c)
	if derr == nil {
		return nil
	}
	if cs, err := s.containers(ctx, id); err == nil && len(cs) == 0 {
		s.log().Warn("compose down fehlgeschlagen, aber keine Container mehr", "app", id, "err", derr)
		return nil
	}
	return derr
}

// forget löscht Eintrag und Projektordner einer App.
func (s *Service) forget(ctx context.Context, id string) error {
	if err := s.Store.DeleteApp(ctx, id); err != nil {
		return err
	}
	s.forgetUpdates(ctx, id)
	s.forgetHealth(ctx, id)
	s.forgetCare(ctx, id)
	s.rememberIssue(ctx, id, jobFailure{})
	if err := os.RemoveAll(filepath.Join(s.Dir, id)); err != nil {
		s.log().Error("App-Ordner konnte nicht entfernt werden", "app", id, "err", err)
	}
	s.publish(id)
	return nil
}

// AfterRemovePlan räumt nach einem erfolgreichen Plan app.remove auf.
func (s *Service) AfterRemovePlan(ctx context.Context, p store.Plan) error {
	if p.Action != plans.ActionAppRemove {
		return nil
	}
	var params plans.AppPlanParams
	if err := json.Unmarshal(p.Params, &params); err != nil {
		return err
	}
	if params.ID == "" {
		return nil
	}
	if params.DeleteData && params.DataDir != "" {
		// Nur genau den eigenen Datenordner (AppData bzw. alter Ordner) löschen.
		dir, err := s.systemDataDir(params.ID)
		if err != nil || filepath.Clean(params.DataDir) != dir {
			s.log().Error("Datenordner passt nicht zur App, wird nicht gelöscht", "app", params.ID, "dir", params.DataDir)
		} else if err := os.RemoveAll(dir); err != nil {
			s.log().Error("Datenordner konnte nicht gelöscht werden", "app", params.ID, "err", err)
		}
	}
	return s.forget(ctx, params.ID)
}

// AppRef liefert die Daten einer App für Pläne (app.remove).
func (s *Service) AppRef(ctx context.Context, id string) (plans.AppRef, error) {
	if s.Store == nil {
		return plans.AppRef{}, store.ErrNotFound
	}
	app, err := s.Store.AppByID(ctx, id)
	if err != nil {
		return plans.AppRef{}, err
	}
	if s.isBusy(id) || app.State == StateInstalling || app.State == StateRemoving || app.State == StateUpdating {
		return plans.AppRef{}, svc.Conflict("app_busy", "Mit dieser App passiert gerade schon etwas.")
	}
	p, err := s.project(id)
	if err != nil {
		return plans.AppRef{}, err
	}
	ref := plans.AppRef{ID: app.ID, Name: app.Name, Pool: app.Pool, Dataset: app.Dataset, Project: p}
	if app.Pool == SystemDisk {
		ref.Pool, ref.Dataset = "", ""
		if dir, err := s.systemDataDir(app.ID); err == nil {
			if fi, err := os.Lstat(dir); err == nil && fi.IsDir() {
				ref.DataDir, ref.DataBytes = dir, dirSize(dir)
			}
		}
	}
	return ref, nil
}

// dirSize zählt die Bytes aller Dateien unter dir (Fehler werden übergangen).
func dirSize(dir string) uint64 {
	var n uint64
	_ = filepath.WalkDir(dir, func(_ string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.Type().IsRegular() {
			if fi, err := d.Info(); err == nil {
				n += uint64(fi.Size())
			}
		}
		return nil
	})
	return n
}

// InUse nennt die Apps, die einen Pool, ein Dataset oder einen Ordner nutzen
// (kurz, z. B. „App „Jellyfin““ – der Plan baut daraus einen Satz).
func (s *Service) InUse(ctx context.Context, target string) []string {
	if s.Store == nil || target == "" {
		return nil
	}
	all, err := s.Store.ListApps(ctx)
	if err != nil {
		return []string{"Apps (konnten nicht geprüft werden)"}
	}
	under := func(ds string) bool { return ds == target || strings.HasPrefix(ds, target+"/") }
	var out []string
	for _, a := range all {
		used := under(a.Dataset) || a.Pool == target
		for k, v := range a.Settings {
			if strings.HasPrefix(k, "folder_") && v != "" && under(v) {
				used = true
			}
		}
		if used {
			out = append(out, fmt.Sprintf("App „%s“", a.Name))
		}
	}
	return out
}

func (s *Service) customPlan(ctx context.Context, a plans.Actor, in CustomInput) (store.App, map[string]string, error) {
	if !a.Admin {
		return store.App{}, nil, svc.Forbidden("forbidden", "Das darf nur ein Administrator.")
	}
	if err := s.ready(); err != nil {
		return store.App{}, nil, err
	}
	if !customNameRe.MatchString(in.Name) {
		return store.App{}, nil, svc.Bad("invalid_name", "Der Name ist ungültig: 2 bis 31 Zeichen, nur Kleinbuchstaben, Ziffern und -, am Anfang ein Buchstabe.")
	}
	cat, err := s.catalog()
	if err != nil {
		return store.App{}, nil, err
	}
	if _, ok := cat.Get(in.Name); ok {
		return store.App{}, nil, svc.Conflict("name_taken", "Diesen Namen hat schon eine App aus dem Katalog. Bitte einen anderen wählen.")
	}
	if err := Precheck([]byte(in.Compose)); err != nil {
		return store.App{}, nil, userErr(err)
	}
	userEnv, err := ParseEnv(in.Env)
	if err != nil {
		return store.App{}, nil, userErr(err)
	}
	if in.Pool == "" {
		in.Pool = s.defaultPool(ctx)
	}
	if err := s.checkPool(ctx, in.Pool); err != nil {
		return store.App{}, nil, err
	}
	return store.App{
		ID: in.Name, Name: in.Name, Custom: true, Pool: in.Pool, Dataset: appDataset(in.Pool, in.Name),
		Ports: map[string]int{}, Settings: map[string]string{}, Version: "custom", State: StateInstalling,
	}, userEnv, nil
}
