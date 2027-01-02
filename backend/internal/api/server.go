// Package api stellt die REST-API von orad bereit (Präfix /api/v1).
//
// Die verbindliche Beschreibung steht in backend/api/openapi.yaml; ein Test
// gleicht sie mit den registrierten Routen ab. Sicherheitsrelevant:
//   - Sitzung nur per HttpOnly-Cookie, SameSite=Strict (unter TLS __Host-).
//   - Jede verändernde Anfrage braucht X-CSRF-Token, ein passendes Origin
//     bzw. Sec-Fetch-Site und JSON als Inhaltstyp (Regel 7).
//   - Rate-Limits im Speicher zusätzlich zur Login-Sperre in der Datenbank.
//   - Platten, Pools, Pläne, Aufträge und Audit nur für Administratoren.
package api

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"oraos/internal/accounts"
	"oraos/internal/apps"
	"oraos/internal/auth"
	"oraos/internal/backup"
	"oraos/internal/backupcrypt"
	"oraos/internal/disks"
	"oraos/internal/events"
	"oraos/internal/external"
	"oraos/internal/files"
	"oraos/internal/gateway"
	"oraos/internal/lxc"
	"oraos/internal/notify"
	"oraos/internal/plans"
	"oraos/internal/shares"
	"oraos/internal/smart"
	"oraos/internal/storage"
	"oraos/internal/store"
	"oraos/internal/sysexec"
	"oraos/internal/system"
	"oraos/internal/version"
	"oraos/internal/vmbackup"
	"oraos/internal/vms"
	"oraos/internal/webport"
)

// DiskScanner liest den Plattenbestand. *disks.Scanner erfüllt es.
type DiskScanner interface {
	Scan(ctx context.Context) (*disks.Inventory, error)
	Identify(ctx context.Context) (*disks.Inventory, error)
}

// Deps sind die Abhängigkeiten der Handler.
type Deps struct {
	External *external.Service
	Gateway  *gateway.Service
	Log      *slog.Logger
	Store    *store.Store
	Auth     *auth.Manager
	Plans    *plans.Service
	Disks    DiskScanner
	SMART    *smart.Service
	Run      sysexec.Runner // nur lesende Befehle (zpool list/status)
	// Storage: Ordner, Sicherungspunkte, Zeitpläne, Scrub, Plattentests.
	Storage *storage.Service
	// Accounts: Benutzer und Gruppen; Shares: Netzlaufwerke (Samba).
	Accounts *accounts.Service
	Shares   *shares.Service
	// Notify: Benachrichtigungswege und Meldungsverlauf.
	Notify *notify.Service
	// Apps: App-Store (Katalog, Installation, Start/Stopp, Updates).
	Apps *apps.Service
	// Files: Dateien-Modul (Ordner durchsuchen, hoch- und herunterladen).
	Files          *files.Service
	Folders        *files.FolderJobs
	FileSync       *files.SyncJobs
	VMs            *vms.Service
	LXC            *lxc.Service
	TerminalSocket string // leer im Entwicklungsmodus
	// System: Geräteangaben und Einstellungen; Sampler: Auslastung;
	// Updater: neue Versionen; Backups: Sicherung der Einstellungen.
	System  *system.Service
	Sampler *system.Sampler
	Updater *system.Updater
	// AutoUpdate: Zeitplan für automatische Updates.
	AutoUpdate *system.AutoUpdater
	// Network: Netzwerkeinstellung mit Bestätigungsfrist.
	Network *system.Network
	Backups *system.Backups
	// AppBackups: Sicherungsplan für Apps (Ordner, Uhrzeit, Discord).
	AppBackups *backup.Scheduler
	// VMBackups sichert virtuelle Maschinen nach Zeitplan.
	VMBackups *vmbackup.Scheduler
	// BackupCrypt verschlüsselt App- und VM-Sicherungen und verwahrt die Schlüssel.
	BackupCrypt *backupcrypt.Service
	// BackupChecks prüft gespeicherte Sicherungen, auch nach Zeitplan.
	BackupChecks *backup.Checker
	// WebPorts: Ports der Weboberfläche (HTTPS und Umleitung von HTTP).
	WebPorts *webport.Manager
	// Hub verteilt Ereignisse an die Oberfläche (GET /ws).
	Hub *events.Hub
	// Web liefert die Weboberfläche aus (alles außerhalb von /api/).
	Web http.Handler
	// Spec ist die OpenAPI-Beschreibung (ausgeliefert unter /api/v1/openapi.yaml).
	Spec []byte
	// Now ist austauschbar für Tests.
	Now func() time.Time
}

// Server bündelt die Abhängigkeiten der HTTP-Handler.
type Server struct {
	reports reportControl
	chunks  chunkStore
	Deps
	log     *slog.Logger
	mux     *http.ServeMux
	started time.Time
	routes  []string // "GET /api/v1/…" – für den Abgleich mit der Spezifikation

	passkeys   passkeyChallenges
	loginLimit *limiter      // Login und Einrichtung je IP
	chunkLimit *limiter      // Abschnitte großer Uploads je Sitzung
	writeLimit *limiter      // verändernde Anfragen je Sitzung
	iconLimit  *limiter      // Bildabrufe je Sitzung
	iconSlots  chan struct{} // parallele Bildabrufe über alle Sitzungen
	planLimit  *limiter      // Trockenläufe (volle Inventur) je Sitzung
	execLimit  *limiter      // Ausführen von Plänen je Sitzung
	sharing    *sharing      // öffentliche Freigabelinks
}

// New erzeugt den API-Server mit allen Routen.
func New(d Deps) *Server {
	if d.Log == nil {
		d.Log = slog.New(slog.DiscardHandler)
	}
	if d.Now == nil {
		d.Now = time.Now
	}
	s := &Server{
		Deps: d, log: d.Log, mux: http.NewServeMux(), started: d.Now(),
		loginLimit: newLimiter(10, time.Minute, d.Now),
		chunkLimit: newLimiter(3600, time.Minute, d.Now),
		writeLimit: newLimiter(120, time.Minute, d.Now),
		iconLimit:  newLimiter(20, time.Minute, d.Now),
		iconSlots:  make(chan struct{}, 4),
		planLimit:  newLimiter(30, time.Minute, d.Now),
		execLimit:  newLimiter(10, time.Minute, d.Now),
		sharing:    newSharing(d.Now),
	}
	s.register()
	return s
}

// handle registriert eine Route. Platzhalter wie {name...} (Rest des Pfads)
// erscheinen in Routes() als {name} – so steht es in der Spezifikation.
func (s *Server) handle(pattern string, h http.HandlerFunc) {
	s.routes = append(s.routes, strings.ReplaceAll(pattern, "...}", "}"))
	s.mux.HandleFunc(pattern, h)
}

func (s *Server) register() {
	s.handle("GET /api/v1/storage/raid", s.admin(s.handleRaid))
	s.handle("GET /api/v1/storage/single", s.admin(s.handleSingle(false)))
	s.handle("POST /api/v1/storage/single/migrate", s.admin(s.limited(s.writeLimit, s.handleSingle(false))))
	s.handle("POST /api/v1/storage/single/return", s.admin(s.limited(s.writeLimit, s.handleSingle(true))))
	s.handle("GET /api/v1/storage/external", s.admin(s.handleExternalStorage))
	s.handle("POST /api/v1/storage/external", s.admin(s.limited(s.writeLimit, s.handleExternalStorage)))
	s.handle("GET /api/v1/system/domains", s.admin(s.handleDomains))
	s.handle("POST /api/v1/system/domains", s.admin(s.limited(s.writeLimit, s.handleDomains)))
	// Öffentlich.
	s.handle("GET /api/v1/health", s.handleHealth)
	s.handle("GET /api/v1/version", s.handleVersion)
	s.handle("GET /api/v1/openapi.yaml", s.handleSpec)
	s.handle("GET /api/v1/auth/csrf", s.handleCSRF)
	s.handle("POST /api/v1/auth/login", s.preLogin(s.handleLogin))
	s.handle("GET /api/v1/auth/passkeys", s.authed(s.handlePasskeys))
	s.handle("POST /api/v1/auth/passkeys/register/begin", s.authed(s.limited(s.loginLimit, s.beginRegistration)))
	s.handle("POST /api/v1/auth/passkeys/register/finish", s.authed(s.finishRegistration))
	s.handle("POST /api/v1/auth/passkeys/remove", s.authed(s.limited(s.loginLimit, s.removePasskey)))
	s.handle("POST /api/v1/auth/passkeys/login/begin", s.preLogin(s.beginPasskeyLogin))
	s.handle("POST /api/v1/auth/passkeys/login/finish", s.preLogin(s.finishPasskeyLogin))
	s.handle("GET /api/v1/setup", s.handleSetupStatus)
	s.handle("POST /api/v1/setup", s.preLogin(s.handleSetup))
	// Bestätigt eine Netzwerk-Umstellung über die neue Adresse – dort gibt es
	// noch keine Sitzung (Cookies hängen an der alten). Schutz: Einmal-Code.
	s.handle("POST /api/v1/system/network/confirm", s.preLogin(s.handleNetworkConfirm))

	// Mit Sitzung.
	s.handle("GET /api/v1/auth/sessions", s.authed(s.handleSessions))
	s.handle("DELETE /api/v1/auth/sessions/{id}", s.authed(s.limited(s.writeLimit, s.revokeSession)))
	s.handle("GET /api/v1/auth/session", s.authed(s.handleSession))
	s.handle("POST /api/v1/auth/logout", s.authed(s.handleLogout))
	s.handle("PUT /api/v1/auth/password", s.authed(s.limited(s.loginLimit, s.handleOwnPassword)))
	s.handle("GET /api/v1/shares/usage", s.admin(s.handleShareUsage))
	s.handle("GET /api/v1/shares", s.authed(s.handleShares))
	s.handle("GET /api/v1/ws", s.authed(s.handleWS))
	s.handle("GET /api/v1/system/info", s.authed(s.handleSystemInfo))
	s.handle("GET /api/v1/system/stats", s.authed(s.handleSystemStats))
	s.handle("GET /api/v1/system/energy", s.admin(s.handleEnergy))
	s.handle("POST /api/v1/system/energy", s.admin(s.limited(s.writeLimit, s.handleEnergy)))
	s.handle("GET /api/v1/system/power/history", s.admin(s.handlePowerHistory))
	s.handle("GET /api/v1/system/history", s.admin(s.handleHistory))
	s.handle("POST /api/v1/system/repair", s.admin(s.limited(s.writeLimit, s.handleRepair)))
	s.handle("GET /api/v1/system/processes", s.admin(s.handleProcesses))
	s.handle("GET /api/v1/system/timezones", s.authed(s.handleTimezones))
	s.handle("GET /api/v1/system/pi", s.admin(s.handlePi))
	s.handle("GET /api/v1/system/update", s.authed(s.handleUpdateStatus))
	s.handle("GET /api/v1/system/packages", s.admin(s.handlePackageStatus))
	s.handle("POST /api/v1/system/packages", s.admin(s.limited(s.planLimit, s.handleStartPackages)))
	s.handle("GET /api/v1/system/update/schedule", s.admin(s.handleUpdateSchedule))
	s.handle("PUT /api/v1/system/update/schedule", s.admin(s.limited(s.writeLimit, s.handleSaveUpdateSchedule)))
	s.handle("GET /api/v1/system/network", s.admin(s.handleNetwork))
	s.handle("PUT /api/v1/system/network", s.admin(s.limited(s.writeLimit, s.handleSaveNetwork)))
	s.handle("GET /api/v1/system/webports", s.admin(s.handleWebPorts))
	s.handle("PUT /api/v1/system/webports", s.admin(s.limited(s.writeLimit, s.handleSaveWebPorts)))
	s.handle("GET /api/v1/home/order", s.authed(s.handleHomeOrder))
	s.handle("PUT /api/v1/home/order", s.authed(s.handleSetHomeOrder))
	s.handle("GET /api/v1/home/links", s.authed(s.handleHomeLinks))
	s.handle("PUT /api/v1/home/links", s.authed(s.handleSetHomeLinks))
	s.handle("GET /api/v1/home/preferences", s.authed(s.handleHomePreferences))
	s.handle("PUT /api/v1/home/preferences", s.authed(s.handleHomePreferences))
	s.handle("GET /api/v1/home/layout", s.authed(s.handleHomeLayout))
	s.handle("PUT /api/v1/home/layout", s.authed(s.handleSetHomeLayout))
	s.handle("GET /api/v1/home/dock", s.authed(s.handleHomeDock))
	s.handle("PUT /api/v1/home/dock", s.authed(s.handleSetHomeDock))
	s.handle("DELETE /api/v1/home/dock", s.authed(s.handleResetHomeDock))
	s.handle("GET /api/v1/home/icons", s.authed(s.handleHomeIcons))
	s.handle("PUT /api/v1/home/icons", s.authed(s.handleSetHomeIcon))
	s.handle("POST /api/v1/home/icons/fetch", s.authed(s.limited(s.iconLimit, s.handleFetchHomeIcon)))
	s.handle("GET /api/v1/home/folders", s.authed(s.handleHomeFolders))
	s.handle("PUT /api/v1/home/folders", s.authed(s.handleSetHomeFolders))

	// Nur Administratoren.
	s.driveMapRoutes()
	s.handle("GET /api/v1/disks", s.admin(s.handleDisks))
	s.handle("GET /api/v1/disks/{id}/smart", s.admin(s.handleDiskSMART))
	s.handle("GET /api/v1/system/recovery", s.admin(s.limited(newLimiter(4, time.Minute, s.Now), s.handleRecovery)))
	s.handle("GET /api/v1/pools", s.admin(s.handlePools))
	s.handle("POST /api/v1/pools/layouts", s.admin(s.handleLayouts))
	s.handle("POST /api/v1/plans", s.admin(s.limited(s.planLimit, s.handleCreatePlan)))
	s.handle("GET /api/v1/plans/{id}", s.admin(s.handleGetPlan))
	s.handle("DELETE /api/v1/plans/{id}", s.admin(s.handleCancelPlan))
	s.handle("POST /api/v1/plans/{id}/execute", s.admin(s.limited(s.execLimit, s.handleExecutePlan)))
	s.handle("GET /api/v1/jobs", s.admin(s.handleJobs))
	s.handle("POST /api/v1/jobs/{id}/cancel", s.admin(s.limited(s.execLimit, s.handleCancelInstall)))
	s.handle("POST /api/v1/jobs/{id}/retry", s.admin(s.limited(s.execLimit, s.handleRetryInstall)))
	s.handle("GET /api/v1/apps/{id}/metrics", s.admin(s.handleAppMetrics))
	s.handle("GET /api/v1/jobs/{id}", s.admin(s.handleJob))
	s.handle("GET /api/v1/audit", s.admin(s.handleAudit))
	s.handle("GET /api/v1/audit/verify", s.admin(s.handleAuditVerify))
	s.handle("POST /api/v1/disks/{id}/smart/test", s.admin(s.handleSmartTest))
	s.handle("POST /api/v1/pools/{name}/scrub", s.admin(s.handleStartScrub))
	s.handle("DELETE /api/v1/pools/{name}/scrub", s.admin(s.handleStopScrub))
	s.handle("GET /api/v1/datasets", s.admin(s.handleDatasets))
	s.handle("POST /api/v1/datasets", s.admin(s.handleCreateDataset))
	s.handle("PATCH /api/v1/datasets/{name...}", s.admin(s.handleUpdateDataset))
	s.handle("GET /api/v1/snapshots", s.admin(s.handleSnapshots))
	s.handle("POST /api/v1/snapshots", s.admin(s.handleCreateSnapshot))
	s.handle("GET /api/v1/snapshot-policies", s.admin(s.handlePolicies))
	s.handle("PUT /api/v1/snapshot-policies", s.admin(s.handleSetPolicy))
	s.handle("GET /api/v1/schedules", s.admin(s.handleSchedules))
	s.handle("PUT /api/v1/schedules", s.admin(s.handleSetSchedules))
	s.handle("GET /api/v1/users", s.admin(s.handleUsers))
	s.handle("POST /api/v1/users", s.admin(s.handleCreateUser))
	s.handle("PATCH /api/v1/users/{id}", s.admin(s.handleUpdateUser))
	s.handle("DELETE /api/v1/users/{id}", s.admin(s.handleDeleteUser))
	s.handle("GET /api/v1/groups", s.admin(s.handleGroups))
	s.handle("POST /api/v1/groups", s.admin(s.handleCreateGroup))
	s.handle("PUT /api/v1/groups/{id}", s.admin(s.handleUpdateGroup))
	s.handle("DELETE /api/v1/groups/{id}", s.admin(s.handleDeleteGroup))
	s.handle("POST /api/v1/shares", s.admin(s.handleCreateShare))
	s.handle("PUT /api/v1/shares/{id}", s.admin(s.handleUpdateShare))
	s.handle("DELETE /api/v1/shares/{id}", s.admin(s.handleDeleteShare))
	s.handle("GET /api/v1/notify/channels", s.admin(s.handleChannels))
	s.handle("POST /api/v1/notify/channels", s.admin(s.handleCreateChannel))
	s.handle("PUT /api/v1/notify/channels/{id}", s.admin(s.handleUpdateChannel))
	s.handle("DELETE /api/v1/notify/channels/{id}", s.admin(s.handleDeleteChannel))
	s.handle("POST /api/v1/notify/channels/{id}/test", s.admin(s.limited(s.planLimit, s.handleTestChannel)))
	s.handle("GET /api/v1/notify/log", s.admin(s.handleNotifyLog))
	s.handle("PUT /api/v1/system/settings", s.admin(s.handleSystemSettings))
	s.handle("POST /api/v1/system/power", s.admin(s.handlePower))
	s.handle("POST /api/v1/system/update", s.admin(s.limited(s.planLimit, s.handleStartUpdate)))
	s.handle("POST /api/v1/system/backup", s.admin(s.limited(s.execLimit, s.handleBackup)))
	s.handle("POST /api/v1/system/restore", s.admin(s.limited(s.execLimit, s.handleRestore)))
	s.handle("GET /api/v1/apps/catalog", s.admin(s.handleAppCatalog))
	s.handle("GET /api/v1/apps/catalog/{id}/icon", s.admin(s.handleAppIcon))
	s.registerDocker()
	s.handle("GET /api/v1/apps", s.admin(s.handleApps))
	s.handle("GET /api/v1/apps/metrics/usage", s.admin(s.handleAppsUsage))
	s.handle("POST /api/v1/apps", s.admin(s.limited(s.execLimit, s.handleInstallApp)))
	s.handle("POST /api/v1/apps/preflight", s.admin(s.limited(s.planLimit, s.handleAppPreflight)))
	s.handle("POST /api/v1/apps/custom/preflight", s.admin(s.limited(s.planLimit, s.handleCustomPreflight)))
	s.handle("PUT /api/v1/apps/{id}/care", s.admin(s.limited(s.execLimit, s.handleAppCare)))
	s.handle("GET /api/v1/apps/maintenance/cleanup", s.admin(s.handleGetCleanup))
	s.handle("PUT /api/v1/apps/maintenance/cleanup", s.admin(s.limited(s.execLimit, s.handleSetCleanup)))
	s.handle("POST /api/v1/apps/custom", s.admin(s.limited(s.execLimit, s.handleInstallCustom)))
	s.handle("GET /api/v1/apps/{id}", s.admin(s.handleApp))
	s.handle("DELETE /api/v1/apps/{id}", s.admin(s.limited(s.execLimit, s.handleRemoveApp)))
	s.handle("POST /api/v1/apps/updates/check", s.admin(s.limited(s.planLimit, s.handleCheckAppUpdates)))
	s.handle("PUT /api/v1/apps/{id}/autoupdate", s.admin(s.limited(s.writeLimit, s.handleAppAutoUpdate)))
	s.handle("POST /api/v1/apps/{id}/actions", s.admin(s.limited(s.execLimit, s.handleAppAction)))
	s.handle("POST /api/v1/apps/{id}/backup", s.admin(s.limited(s.execLimit, s.handleBackupApp)))
	s.handle("GET /api/v1/backup-targets", s.admin(s.handleBackupTargets))
	s.handle("GET /api/v1/app-backups", s.admin(s.handleListAppBackups))
	s.handle("DELETE /api/v1/app-backups", s.admin(s.limited(s.writeLimit, s.handleDeleteAppBackup)))
	s.handle("POST /api/v1/app-backups/restore", s.admin(s.limited(s.execLimit, s.handleRestoreAppBackup)))
	s.handle("GET /api/v1/app-backups/settings", s.admin(s.handleBackupSettings))
	s.handle("PUT /api/v1/app-backups/settings", s.admin(s.limited(s.writeLimit, s.handleSaveBackupSettings)))
	s.handle("POST /api/v1/app-backups/run", s.admin(s.limited(s.execLimit, s.handleRunBackups)))
	s.handle("POST /api/v1/app-backups/test-webhook", s.admin(s.limited(s.writeLimit, s.handleTestBackupWebhook)))
	s.handle("GET /api/v1/backup-protection", s.admin(s.handleBackupProtection))
	s.handle("PUT /api/v1/backup-protection", s.admin(s.limited(s.writeLimit, s.handleSaveBackupProtection)))
	s.handle("POST /api/v1/backup-protection/key", s.admin(s.limited(s.loginLimit, s.handleCreateBackupKey)))
	s.handle("POST /api/v1/backup-protection/key/show", s.admin(s.limited(s.loginLimit, s.handleShowBackupKey)))
	s.handle("POST /api/v1/backup-protection/key/import", s.admin(s.limited(s.loginLimit, s.handleImportBackupKey)))
	s.handle("GET /api/v1/backup-checks", s.admin(s.handleBackupChecks))
	s.handle("POST /api/v1/backup-checks", s.admin(s.limited(s.writeLimit, s.handleStartBackupCheck)))
	s.handle("DELETE /api/v1/backup-checks", s.admin(s.limited(s.writeLimit, s.handleStopBackupCheck)))
	s.handle("GET /api/v1/apps/{id}/diagnosis", s.admin(s.handleAppDiagnosis))
	s.handle("GET /api/v1/apps/{id}/logs", s.admin(s.handleAppLogs))
	s.handle("GET /api/v1/apps/{id}/icon", s.admin(s.handleInstalledAppIcon))
	s.handle("GET /api/v1/apps/{id}/config", s.admin(s.handleAppConfig))
	s.handle("GET /api/v1/apps/{id}/permissions", s.admin(s.limited(s.execLimit, s.handleAppPermissions)))
	s.handle("POST /api/v1/apps/{id}/permissions", s.admin(s.limited(s.execLimit, s.handleSetAppPermissions)))
	s.handle("PUT /api/v1/apps/{id}/compose", s.admin(s.limited(s.execLimit, s.handleEditCompose)))
	s.handle("PUT /api/v1/apps/{id}/settings", s.admin(s.limited(s.execLimit, s.handleEditSettings)))
	s.handle("GET /api/v1/terminal/status", s.admin(s.handleTerminalStatus))
	s.handle("GET /api/v1/terminal", s.admin(s.limited(s.execLimit, s.handleTerminal)))
	s.handle("GET /api/v1/lxc", s.admin(s.handleLXC))
	s.handle("GET /api/v1/lxc/usage", s.admin(s.handleLXCUsage))
	s.handle("POST /api/v1/lxc", s.admin(s.limited(s.writeLimit, s.handleLXC)))
	s.handle("GET /api/v1/lxc/{name}/terminal", s.admin(s.limited(s.planLimit, s.handleLXCTerminal)))
	s.handle("GET /api/v1/vms", s.admin(s.handleVMs))
	s.handle("POST /api/v1/vms", s.admin(s.limited(s.execLimit, s.handleVMCreate)))
	s.handle("PUT /api/v1/vms/{id}", s.admin(s.limited(s.execLimit, s.handleVMEdit)))
	s.handle("GET /api/v1/vms/devices", s.admin(s.handleVMDevices))
	s.handle("PUT /api/v1/vms/{id}/devices", s.admin(s.limited(s.execLimit, s.handleVMSetDevices)))
	s.handle("POST /api/v1/vms/{id}/clone", s.admin(s.limited(s.execLimit, s.handleVMClone)))
	s.handle("GET /api/v1/vms/{id}/snapshots", s.admin(s.handleVMSnapshots))
	s.handle("POST /api/v1/vms/{id}/snapshots", s.admin(s.limited(s.execLimit, s.handleVMSnapshotCreate)))
	s.handle("POST /api/v1/vms/{id}/preview", s.admin(s.limited(s.planLimit, s.handleVMPreview)))
	s.handle("POST /api/v1/vms/{id}/action", s.admin(s.limited(s.execLimit, s.handleVMAction)))
	s.handle("POST /api/v1/vms/{id}/backup", s.admin(s.limited(s.execLimit, s.handleBackupVM)))
	s.handle("GET /api/v1/vm-backups", s.admin(s.handleListVMBackups))
	s.handle("DELETE /api/v1/vm-backups", s.admin(s.limited(s.writeLimit, s.handleDeleteVMBackup)))
	s.handle("POST /api/v1/vm-backups/restore", s.admin(s.limited(s.execLimit, s.handleRestoreVMBackup)))
	s.handle("GET /api/v1/vm-backups/settings", s.admin(s.handleGetVMBackupSettings))
	s.handle("PUT /api/v1/vm-backups/settings", s.admin(s.limited(s.writeLimit, s.handlePutVMBackupSettings)))
	s.handle("POST /api/v1/vm-backups/run", s.admin(s.limited(s.execLimit, s.handleRunVMBackups)))
	s.handle("GET /api/v1/vms/{id}/console", s.admin(s.limited(s.planLimit, s.handleVMConsole)))
	s.handle("POST /api/v1/files/analysis", s.fileAdmin(s.limited(s.execLimit, s.handleAnalysis)))
	s.registerResources()
	s.registerReports()
	s.registerTools()
	s.handle("GET /api/v1/file-sync/luks", s.admin(s.handleLUKS))
	s.handle("POST /api/v1/file-sync/luks", s.admin(s.limited(s.loginLimit, s.handleLUKS)))
	s.handle("GET /api/v1/file-sync/rescue-log", s.admin(s.limited(s.writeLimit, s.handleFileSync)))
	s.handle("GET /api/v1/file-sync/rescue", s.admin(s.handleFileSync))
	s.handle("GET /api/v1/file-sync/protection", s.admin(s.limited(s.writeLimit, s.handleFileSync)))
	s.handle("POST /api/v1/file-sync/enqueue", s.admin(s.limited(s.writeLimit, s.handleFileSync)))
	s.handle("POST /api/v1/file-sync/dequeue", s.admin(s.limited(s.writeLimit, s.handleFileSync)))
	s.handle("POST /api/v1/file-sync/dispatch", s.admin(s.limited(s.writeLimit, s.handleFileSync)))
	s.handle("POST /api/v1/file-sync/promote", s.admin(s.limited(s.writeLimit, s.handleFileSync)))
	s.handle("POST /api/v1/file-sync/demote", s.admin(s.limited(s.writeLimit, s.handleFileSync)))
	s.handle("POST /api/v1/file-sync/hold", s.admin(s.limited(s.writeLimit, s.handleFileSync)))
	s.handle("POST /api/v1/file-sync/recover", s.admin(s.limited(s.writeLimit, s.handleFileSync)))
	s.handle("GET /api/v1/file-sync/catalog", s.admin(s.limited(s.writeLimit, s.handleFileSync)))
	s.handle("POST /api/v1/file-sync/verify", s.admin(s.limited(s.writeLimit, s.handleFileSync)))
	s.handle("POST /api/v1/file-sync/replace", s.admin(s.limited(s.writeLimit, s.handleFileSync)))
	s.handle("POST /api/v1/file-sync/adopt", s.admin(s.limited(s.writeLimit, s.handleFileSync)))
	s.handle("GET /api/v1/file-sync", s.admin(s.handleFileSync))
	s.handle("POST /api/v1/file-sync/new", s.admin(s.limited(s.writeLimit, s.handleFileSync)))
	s.handle("POST /api/v1/file-sync/select", s.admin(s.limited(s.writeLimit, s.handleFileSync)))
	s.handle("POST /api/v1/file-sync/remove", s.admin(s.limited(s.writeLimit, s.handleFileSync)))
	s.handle("POST /api/v1/file-sync/restore", s.admin(s.limited(s.writeLimit, s.handleFileSync)))
	s.handle("GET /api/v1/file-sync/history", s.admin(s.handleFileSync))
	s.handle("GET /api/v1/file-sync/trash", s.admin(s.handleFileSync))
	s.handle("PUT /api/v1/file-sync", s.admin(s.limited(s.writeLimit, s.handleFileSync)))
	s.handle("POST /api/v1/file-sync/preview", s.admin(s.limited(s.writeLimit, s.handleFileSync)))
	s.handle("POST /api/v1/file-sync/run", s.admin(s.limited(s.writeLimit, s.handleFileSync)))
	s.handle("POST /api/v1/file-sync/pause", s.admin(s.limited(s.writeLimit, s.handleFileSync)))
	s.handle("POST /api/v1/file-sync/resume", s.admin(s.limited(s.writeLimit, s.handleFileSync)))
	s.handle("POST /api/v1/file-sync/cancel", s.admin(s.limited(s.writeLimit, s.handleFileSync)))
	s.handle("GET /api/v1/folder-backups", s.admin(s.handleFolderList))
	s.handle("GET /api/v1/folder-backups/settings", s.admin(s.handleFolderSettings))
	s.handle("PUT /api/v1/folder-backups/settings", s.admin(s.limited(s.writeLimit, s.handleFolderSettings)))
	s.handle("POST /api/v1/folder-backups/run", s.admin(s.limited(s.execLimit, s.handleFolderRun)))
	s.handle("POST /api/v1/folder-backups/restore", s.admin(s.limited(s.execLimit, s.handleFolderRun)))
	s.handle("GET /api/v1/files/roots", s.admin(s.handleFileRoots))
	s.handle("POST /api/v1/files/favorites", s.fileAdmin(s.handleFileFavorite(true)))
	s.handle("POST /api/v1/files/favorites/remove", s.fileAdmin(s.handleFileFavorite(false)))
	s.handle("GET /api/v1/files", s.fileAdmin(s.handleFiles))
	s.handle("GET /api/v1/files/download", s.fileAdmin(s.handleFileDownload))
	s.handle("GET /api/v1/files/preview", s.fileAdmin(s.handleFilePreview))
	s.handle("GET /api/v1/files/media", s.fileAdmin(s.handleFileMedia))
	s.handle("GET /api/v1/files/versions", s.fileAdmin(s.handleFileVersions))
	s.handle("GET /api/v1/files/versions/download", s.fileAdmin(s.handleFileVersionDownload))
	s.handle("POST /api/v1/files/versions/restore", s.fileAdmin(s.limited(s.execLimit, s.handleFileVersionRestore)))
	s.handle("GET /api/v1/files/links", s.admin(s.handleFileLinks))
	s.handle("POST /api/v1/files/links", s.admin(s.limited(s.execLimit, s.handleFileLinkCreate)))
	s.handle("DELETE /api/v1/files/links/{id}", s.admin(s.handleFileLinkRevoke))
	s.handle("POST /api/v1/files/folder", s.fileAdmin(s.handleFileMkdir))
	s.handle("POST /api/v1/files/chunk", s.fileAdmin(s.handleFileChunk))
	s.handle("POST /api/v1/files/upload", s.fileAdmin(s.handleFileUpload))
	s.handle("POST /api/v1/files/copy-jobs", s.fileAdmin(s.handleFileCopyJob))
	s.handle("POST /api/v1/files/copy-jobs/{id}/answer", s.fileAdmin(s.handleFileCopyAnswer))
	s.handle("POST /api/v1/files/copy-jobs/{id}/cancel", s.fileAdmin(s.handleFileCopyCancel))
	s.handle("POST /api/v1/files/copy", s.fileAdmin(s.handleFileCopy))
	s.handle("POST /api/v1/files/move", s.fileAdmin(s.handleFileMove))
	s.handle("POST /api/v1/files/rename", s.fileAdmin(s.handleFileRename))
	s.handle("POST /api/v1/files/delete", s.fileAdmin(s.handleFileDelete))
	s.handle("GET /api/v1/files/trash", s.fileAdmin(s.handleTrash))
	s.handle("POST /api/v1/files/trash/restore", s.fileAdmin(s.handleTrashRestore))
	s.handle("POST /api/v1/files/trash/delete", s.fileAdmin(s.handleTrashDelete))
	s.handle("POST /api/v1/files/trash/empty", s.fileAdmin(s.limited(s.execLimit, s.handleTrashEmpty)))
	// Freigabelinks: ohne Anmeldung, dafür je IP und Link begrenzt.
	s.handle("POST /api/v1/public/share", s.shared(s.handleShareInfo))
	s.handle("POST /api/v1/public/share/download", s.shared(s.handleShareDownload))
	s.mux.HandleFunc("GET /share", s.handleSharePage)
	// Unbekannte Pfade (404) und falsche Methoden (405) beantwortet ServeMux
	// selbst; plainErrorsToJSON wandelt diese Antworten ins JSON-Format um.

	// Weboberfläche: alles außerhalb von /api/ (nicht Teil der Spezifikation).
	if s.Web != nil {
		s.mux.HandleFunc("GET /", s.handleWeb)
	}
}

// handleWeb liefert die Oberfläche aus; unbekannte API-Pfade bleiben JSON-404.
func (s *Server) handleWeb(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path == "/api" || strings.HasPrefix(r.URL.Path, "/api/") {
		writeError(w, http.StatusNotFound, "not_found", "Diese Funktion gibt es nicht.")
		return
	}
	s.Web.ServeHTTP(w, r)
}

// Routes liefert die registrierten Routen ("METHODE /pfad").
func (s *Server) Routes() []string { return append([]string(nil), s.routes...) }

// Handler liefert den vollständigen HTTP-Handler inklusive Middleware.
// Reihenfolge von außen nach innen: Panic-Schutz → Log → Sicherheits-Header
// → Herkunftsprüfung (CSRF) → Routing.
func (s *Server) Handler() http.Handler {
	return s.recoverer(s.requestLog(securityHeaders(s.checkOrigin(plainErrorsToJSON(s.mux)))))
}

func (s *Server) handleHealth(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{
		"status":        "ok",
		"uptimeSeconds": int64(s.Now().Sub(s.started).Seconds()),
	})
}

func (s *Server) handleVersion(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, version.Get())
}

func (s *Server) handleSpec(w http.ResponseWriter, _ *http.Request) {
	if len(s.Spec) == 0 {
		writeError(w, http.StatusNotFound, "not_found", "Keine API-Beschreibung vorhanden.")
		return
	}
	w.Header().Set("Content-Type", "application/yaml; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache")
	_, _ = w.Write(s.Spec)
}

// ErrorBody ist das einheitliche Fehlerformat der API.
//
//	{"error": {"code": "not_found", "message": "Für Menschen verständlicher Text"}}
//
// code ist stabil und für Programme gedacht, message für die Oberfläche.
// Technische Details gehören ins Log, nicht in message.
type ErrorBody struct {
	Error ErrorDetail `json:"error"`
}

// ErrorDetail beschreibt einen Fehler.
type ErrorDetail struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeError(w http.ResponseWriter, status int, code, message string) {
	writeJSON(w, status, ErrorBody{Error: ErrorDetail{Code: code, Message: message}})
}
