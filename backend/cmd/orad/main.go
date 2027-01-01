// orad ist der Systemdienst von oraOS. Er verwaltet Platten, Speicher,
// Freigaben, Konten und Apps und liefert die Weboberfläche aus (HTTPS).
//
// Unterbefehle:
//
//	orad            Dienst starten (systemd: orad.service)
//	orad restore-dns     Fehlende statische DNS-Server nach ifup/dhcpcd ergänzen
//	orad zevent     ZFS-Ereignis an den laufenden Dienst melden (aus dem zedlet)
//	orad installer  Installationsmodus (Live-ISO, oraos-installer.service)
//	orad terminal-login  Linux-Anmeldung am privaten systemd-Socket
//	orad -version   Version anzeigen
package main

import (
	"context"
	"crypto/tls"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"os/user"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	apispec "oraos/api"
	"oraos/internal/accounts"
	"oraos/internal/api"
	"oraos/internal/apps"
	"oraos/internal/auth"
	"oraos/internal/backup"
	"oraos/internal/backupcrypt"
	"oraos/internal/config"
	"oraos/internal/disks"
	"oraos/internal/events"
	"oraos/internal/external"
	"oraos/internal/fakesys"
	"oraos/internal/files"
	"oraos/internal/gateway"
	"oraos/internal/lxc"
	"oraos/internal/mdraid"
	"oraos/internal/notify"
	"oraos/internal/plans"
	"oraos/internal/shares"
	"oraos/internal/single"
	"oraos/internal/smart"
	"oraos/internal/storage"
	"oraos/internal/store"
	"oraos/internal/svc"
	"oraos/internal/sysexec"
	"oraos/internal/system"
	"oraos/internal/tlsutil"
	"oraos/internal/version"
	"oraos/internal/vmbackup"
	"oraos/internal/vms"
	"oraos/internal/webport"
	"oraos/internal/webui"
	"oraos/internal/zevent"
)

// SetupCodeFile liegt im Datenverzeichnis (0600) und wird von Konsole bzw.
// Bildschirm angezeigt, solange noch kein Admin existiert.
const SetupCodeFile = "setup-code"

func main() {
	if len(os.Args) == 2 && os.Args[1] == "restore-dns" {
		if err := (&system.Service{}).RestoreStaticDNS(); err != nil {
			fmt.Fprintln(os.Stderr, "oraOS DNS:", err)
			os.Exit(1)
		}
		return
	}
	if len(os.Args) == 2 && os.Args[1] == "mount-data" {
		manager := single.Manager{Dir: single.ConfigDir}
		if err := manager.Boot(context.Background(), sysexec.NewExec(nil)); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		return
	}
	if len(os.Args) == 2 && os.Args[1] == "terminal-login" {
		if err := sysexec.TerminalLogin(); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		return
	}
	if len(os.Args) > 1 && os.Args[1] == "zevent" {
		os.Exit(runZevent())
	}
	if len(os.Args) > 1 && os.Args[1] == "installer" {
		os.Exit(runInstaller(os.Args[2:]))
	}
	os.Exit(run(os.Args[1:]))
}

// runZevent wird vom zedlet (/etc/zfs/zed.d/all-oraos.sh) aufgerufen und
// reicht das Ereignis aus den ZEVENT_*-Variablen an orad weiter.
func runZevent() int {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	socket := os.Getenv("ORAD_EVENT_SOCKET")
	if socket == "" {
		socket = zevent.DefaultSocket
	}
	if err := zevent.Send(ctx, socket, zevent.FromEnv(os.Getenv)); err != nil {
		// orad läuft nicht (z. B. beim Hochfahren): nicht schlimm, zed protokolliert.
		fmt.Fprintf(os.Stderr, "orad zevent: %v\n", err)
		return 1
	}
	return 0
}

func run(args []string) int {
	cfg, showVersion, err := config.Load(args, os.Getenv)
	if errors.Is(err, flag.ErrHelp) {
		return 0
	}
	if err != nil {
		fmt.Fprintf(os.Stderr, "orad: Konfiguration fehlerhaft:\n%v\n", err)
		return 2
	}
	if showVersion {
		v := version.Get()
		fmt.Printf("orad %s (commit %s, gebaut %s, %s)\n", v.Version, v.Commit, v.BuildDate, v.GoVersion)
		return 0
	}

	log := cfg.NewLogger()
	if cfg.Dev {
		log.Warn("Entwicklungsmodus aktiv: simuliertes System, keine echten Befehle – nicht auf echten Systemen verwenden")
	}
	if !cfg.TLS && !cfg.ListenIsLoopback() {
		log.Warn("orad lauscht im Netzwerk ohne Verschlüsselung – nur hinter einem Reverse-Proxy mit HTTPS verwenden",
			"listen", cfg.Listen)
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	// Eine bereitgelegte Sicherung übernehmen, bevor die Datenbank öffnet.
	restored, err := system.ApplyPendingRestore(cfg.DataDir)
	if err != nil {
		log.Error("Wiederherstellung der Sicherung fehlgeschlagen", "err", err)
		// Niemals eine halbfertige oder leere Datenbank öffnen.
		return 1
	}
	if restored {
		log.Info("Sicherung wurde übernommen")
	}

	st, err := store.Open(ctx, cfg.DataDir, log)
	if err != nil {
		log.Error("Datenbank konnte nicht geöffnet werden", "err", err)
		return 1
	}
	defer st.Close()

	// Im Entwicklungsmodus läuft alles gegen ein simuliertes System.
	var runner sysexec.Runner
	var scanner *disks.Scanner
	var mountBusy func(string) (bool, error)
	if cfg.Dev {
		fs := fakesys.New()
		runner, scanner, mountBusy = fs, fs.Scanner(true), fs.MountpointBusy
	} else {
		runner = sysexec.NewExec(log)
		scanner = disks.NewScanner(runner, false, log)
	}
	if restored {
		if err := system.AfterRestore(ctx, st, runner, log); err != nil {
			log.Warn("Konten nach der Wiederherstellung nicht vollständig angelegt", "err", err)
		}
	}

	hub := events.New()
	planSvc := &plans.Service{
		Store:          st,
		Disks:          scanner,
		Run:            runner,
		Log:            log,
		DevMode:        cfg.Dev,
		MountpointBusy: mountBusy,
		OnJob:          func(j store.Job) { hub.Publish("job", j) },
	}
	if !cfg.Dev {
		planSvc.Single = &single.Manager{Dir: single.ConfigDir}
		if path, ok := sysexec.Mdadm.Path(); ok {
			if info, e := os.Stat(path); e == nil && info.Mode().IsRegular() {
				planSvc.RAID = &mdraid.Manager{Dir: mdraid.ConfigDir}
				go planSvc.RAID.Restore(ctx, log)
			}
		}
	}
	if err := planSvc.Recover(ctx); err != nil {
		log.Error("Unterbrochene Aufträge konnten nicht aufgeräumt werden", "err", err)
		return 1
	}

	// Zertifikat (vor dem System-Dienst, der den Fingerabdruck anzeigt).
	var cert tls.Certificate
	if cfg.TLS {
		host, _ := os.Hostname()
		names := []string{host, host + ".local", "oraos", "oraos.local"}
		cert, err = tlsutil.Ensure(filepath.Join(cfg.DataDir, "tls"), names, tlsutil.LocalIPs(), time.Now())
		if err != nil {
			log.Error("HTTPS-Zertifikat konnte nicht angelegt werden", "err", err)
			return 1
		}
		log.Info("HTTPS-Zertifikat", "sha256", tlsutil.Fingerprint(cert))
	}

	// HTTPS-Port der Weboberfläche – kann sich zur Laufzeit ändern (webport).
	var webPort atomic.Int64
	sysSvc := &system.Service{
		Store: st, Run: runner, Log: log, Events: hub, Dev: cfg.Dev,
		Version: version.Version, HTTPS: cfg.TLS, Port: listenPort(cfg.Listen),
		PortFunc: func() int { return int(webPort.Load()) },
	}
	webPort.Store(int64(listenPort(cfg.Listen)))
	if cfg.TLS {
		fp := tlsutil.Fingerprint(cert)
		sysSvc.TLSFingerprint = func() string { return fp }
	}
	hostname := func() string {
		hctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		return sysSvc.Hostname(hctx)
	}

	smartSvc := smart.NewService(runner, smart.DefaultTTL, smart.DefaultParallel)
	storageSvc := &storage.Service{SMART: smartSvc, Store: st, Run: runner, Disks: scanner, Log: log, Events: hub}
	shareSvc := &shares.Service{Store: st, Run: runner, Storage: storageSvc, Log: log, Events: hub, Hostname: hostname}
	if cfg.Dev {
		shareSvc.Dev = true
		shareSvc.ConfPath = filepath.Join(cfg.DataDir, "smb-oraos.conf")
		shareSvc.Prepare = func(string) error { return nil }
	}
	storageSvc.ShareNames = shareSvc.SharesByDataset

	// App-Store.
	backupCrypt := &backupcrypt.Service{Store: st, Path: filepath.Join(cfg.DataDir, backupcrypt.FileName)}
	appsSvc := &apps.Service{
		Crypt: backupCrypt,
		Store: st, Run: runner, Storage: storageSvc, Log: log, Events: hub,
		OnJob:           func(j store.Job) { hub.Publish("job", j) },
		Dir:             filepath.Join(cfg.DataDir, "apps"),
		SystemDir:       apps.AppDataDir,
		LegacySystemDir: filepath.Join(cfg.DataDir, "appdata"),
		CertDir:         filepath.Join(cfg.DataDir, "tls"),
		Hostname:        hostname,
		Timezone:        sysSvc.Timezone,
		Reserved:        reservedPorts(webport.Ports{HTTPS: listenPort(cfg.Listen), HTTP: listenPort(cfg.Redirect)}),
	}
	if cfg.Dev {
		devfs := filepath.Join(cfg.DataDir, "devfs")
		appsSvc.SystemDir = filepath.Join(devfs, apps.AppDataDir)
		appsSvc.HostPath = func(p string) string { return filepath.Join(devfs, p) }
		appsSvc.Prepare = func(string) error { return nil }
		appsSvc.DeviceExists = func(string) bool { return false }
	} else {
		appsSvc.Listening = apps.ListeningPorts
		appsSvc.SettleStep = 5 * time.Second
		appsSvc.Addresses = func() []string { return ipStrings(tlsutil.LocalIPs()) }
		appsSvc.Prepare = shares.PrepareDir
		appsSvc.ShareIDs = shareIDs
	}
	// Dateien-Modul: /DATA, alter App-Datenordner und die Speicherbereiche.
	filesSvc := &files.Service{
		RAID:       planSvc.RAID,
		Single:     planSvc.Single,
		PoolStatus: runner,
		SystemRoot: filepath.Dir(appsSvc.SystemDir),
		LegacyRoot: appsSvc.LegacySystemDir,
		Datasets:   storageSvc.FileDatasets,
		Snapshots:  storageSvc.Snapshots,
		HostPath:   appsSvc.HostPath,
		Protected:  appsSvc.DataDirs,
		Chown:      !cfg.Dev && os.Geteuid() == 0,
		Store:      st,
		Log:        log,
	}
	shareSvc.Folders = filesSvc.ShareFolders
	if err := filesSvc.EnsureDefaults(ctx); err != nil {
		log.Warn("Standardordner auf der Systemplatte nicht angelegt", "err", err)
	}
	// AppData ist von Haus aus ein Favorit in „Dateien“ – es soll ihn geben,
	// auch bevor die erste App installiert ist.
	if filepath.IsAbs(appsSvc.SystemDir) {
		if err := os.MkdirAll(appsSvc.SystemDir, 0o755); err != nil {
			log.Warn("AppData-Ordner nicht angelegt", "err", err)
		}
	}
	// Apps dürfen Ordner aus „Dateien“ einbinden (ohne Daten anderer Apps).
	appsSvc.Folder = filesSvc.HostDir
	appsSvc.EnsureFolder = filesSvc.EnsureDir
	appsSvc.EnsureAppFolder = filesSvc.EnsureAppDir
	appsSvc.PermissionRoots = filesSvc.ShareFolders
	appsSvc.FolderRoots = filesSvc.HostRoots
	planSvc.AppInfo = appsSvc.AppRef
	planSvc.InUse = func(ctx context.Context, target string) []string {
		var out []string
		if storageSvc.LXCInUse(ctx, target) {
			out = append(out, "LXC-Speicher belegt oder nicht prüfbar")
		}
		for ds, names := range shareSvc.SharesByDataset(ctx) {
			if ds == target || strings.HasPrefix(ds, target+"/") {
				for _, n := range names {
					out = append(out, fmt.Sprintf("Freigabe „%s“", n))
				}
			}
		}
		sort.Strings(out)
		return append(out, appsSvc.InUse(ctx, target)...)
	}
	arcChanged := make(chan struct{}, 1)
	refreshARC := func() {
		select {
		case arcChanged <- struct{}{}:
		default:
		}
	}
	planSvc.AfterSuccess = func(ctx context.Context, p store.Plan) error {
		switch p.Action {
		case plans.ActionPoolCreate, plans.ActionPoolDestroy, plans.ActionPoolReplace, plans.ActionPoolExpand:
			refreshARC()
		}
		if p.Action == plans.ActionAppRemove {
			return appsSvc.AfterRemovePlan(ctx, p)
		}
		// Ein Speicher-Plan kann Ordner bringen oder wegnehmen.
		if err := shareSvc.Apply(ctx); err != nil {
			log.Warn("Freigaben konnten nicht aktualisiert werden", "err", err)
		}
		return nil
	}
	if err := appsSvc.Recover(ctx); err != nil {
		log.Warn("Unterbrochene App-Aufträge konnten nicht aufgeräumt werden", "err", err)
	}
	accountSvc := &accounts.Service{Store: st, Run: runner, Log: log, Events: hub,
		OnChange: func(ctx context.Context) {
			if err := shareSvc.Apply(ctx); err != nil {
				log.Warn("Freigaben konnten nicht aktualisiert werden", "err", err)
			}
		}}
	notifySvc := &notify.Service{Store: st, Log: log, Events: hub,
		KeyPath:  filepath.Join(cfg.DataDir, "secret.key"),
		HTTP:     &http.Client{Timeout: 20 * time.Second},
		Hostname: hostname}
	appsSvc.Notify = notifySvc
	backupSched := &backup.Scheduler{Store: st, Apps: appsSvc, Notify: notifySvc, Log: log, Events: hub}
	appsSvc.UpdateFolder = backupSched.UpdateFolder
	lxcSvc := lxc.New(runner, st, log, cfg.Dev)
	lxcSvc.WithPool = planSvc.WithLXCPool
	lxcSvc.Notify = notifySvc.Notify
	vmSvc := vms.New(runner, st, filesSvc, cfg.Dev)
	vmSvc.Single = planSvc.Single.VirtualDisk
	lxcSvc.Single = planSvc.Single.VirtualDisk
	vmSvc.Crypt = backupCrypt
	folders := &files.FolderJobs{Files: filesSvc, Busy: system.BackgroundBusy, Crypt: backupCrypt, Location: appsSvc.Location, Notify: notifySvc, Context: ctx}
	ext := external.New(runner, scanner, planSvc.MountUSB, cfg.Dev)
	filesSvc.USBMounts = ext.USBMounts
	syncJobs := &files.SyncJobs{Events: hub, Folders: folders, Busy: system.BackgroundBusy, Reconnect: ext.ReconnectSyncUSB, Eject: ext.EjectSyncUSB}

	vmBackupSched := &vmbackup.Scheduler{Store: st, VMs: vmSvc, Location: appsSvc.Location, Notify: notifySvc, Log: log, Events: hub}
	backupChecks := &backup.Checker{Store: st, Protection: backupCrypt, Location: appsSvc.Location,
		Sources: []backup.Source{backup.AppSource(appsSvc, backupSched), vmbackup.Source(vmSvc, vmBackupSched)},
		Busy:    func() bool { return backupSched.Running() || vmBackupSched.Running() || system.BackgroundBusy() },
		Notify:  notifySvc, Log: log, Events: hub}
	backupSched.Checks, vmBackupSched.Checks = backupChecks, backupChecks
	appsSvc.FailedBackups = func(ctx context.Context, folder string) func(string) bool {
		return backupChecks.Failed(ctx, backup.KindApp, folder)
	}
	appUpdates := &apps.UpdateChecker{S: appsSvc, Notify: notifySvc,
		Busy: func(ctx context.Context) string {
			if backupSched.Running() {
				return "Es läuft gerade eine Sicherung."
			}
			if system.BackgroundBusy() {
				return "Das Gerät ist stark ausgelastet (Sparmodus)."
			}
			return ""
		}}

	if err := shareSvc.Apply(ctx); err != nil {
		log.Warn("Freigaben konnten beim Start nicht geschrieben werden", "err", err)
	}

	sampler := system.NewSampler(sysSvc)
	updater := system.NewUpdater(sysSvc, filepath.Join(cfg.DataDir, "updates"))
	autoUpdate := &system.AutoUpdater{U: updater, Notify: notifySvc,
		Busy: func(ctx context.Context) string {
			if backupSched.Running() {
				return "Es läuft gerade eine Sicherung."
			}
			if appsSvc.Busy() {
				return "Eine App wird gerade geändert, gesichert oder wiederhergestellt."
			}
			if syncJobs.Running() {
				return "Dateien werden synchronisiert."
			}
			if folders.Running() {
				return "Ein Ordner wird gesichert oder wiederhergestellt."
			}
			if filesSvc.Uploading() {
				return "Es wird gerade eine Datei hochgeladen oder wiederhergestellt."
			}
			if lxcSvc.Busy() {
				return "Eine Container-Aktion läuft noch."
			}
			if vmBackupSched.Running() || vmSvc.Busy() {
				return "Es wird gerade eine virtuelle Maschine angelegt, gesichert oder wiederhergestellt."
			}
			if backupChecks.Running() {
				return "Es werden gerade Sicherungen geprüft."
			}
			if n, err := st.ActiveJobs(ctx); err != nil || n > 0 {
				return "Es laufen noch Aufträge (z. B. App-Installationen oder Speicher-Änderungen)."
			}
			return ""
		}}
	updater.Busy = autoUpdate.Busy
	switch {
	case cfg.Dev:
		autoUpdate.Disabled = "dev"
	case !cfg.UpdateCheck:
		autoUpdate.Disabled = "off"
	}
	appUpdates.Disabled = autoUpdate.Disabled
	appUpdates.Attach()
	// Netzwerk: Umstellen mit Bestätigungsfrist. Im Entwicklungsmodus nur
	// ein Spielzeug-Netz unter dem Datenordner – das echte bleibt unberührt.
	network := &system.Network{S: sysSvc}
	if cfg.Dev {
		if err := system.DevNetwork(network, filepath.Join(cfg.DataDir, "devfs", "network")); err != nil {
			log.Warn("Spielzeug-Netzwerk nicht angelegt", "err", err)
		}
	}
	powerBusy := func(ctx context.Context) string {
		state := updater.Status().State
		if state == system.UpdateDownloading || state == system.UpdateInstalling || updater.PackagesRunning() {
			return "Systemupdate läuft."
		}
		return autoUpdate.Busy(ctx)
	}
	backups := &system.Backups{S: sysSvc, DataDir: cfg.DataDir, Busy: powerBusy}
	if !cfg.Dev {
		backups.Restart = func() { restartSelf(runner, log) }
	}

	authMgr := auth.New(st, log, 2)
	issue := issuePath
	if cfg.Dev {
		issue = "" // im Entwicklungsmodus nichts unter /etc schreiben
	}
	setupNotify := &setupCodeNotifier{log: log, path: filepath.Join(cfg.DataDir, SetupCodeFile), issue: issue,
		port: func() int { return int(webPort.Load()) }}
	authMgr.OnSetupCode = setupNotify.Notify
	if err := authMgr.EnsureSetupCode(ctx, true); err != nil {
		log.Error("Einrichtungs-Code konnte nicht erzeugt werden", "err", err)
		return 1
	}

	// Hintergrundaufgaben.
	go authMgr.RunSetupCode(ctx, time.Minute)
	go purgeLoop(ctx, st, log, 10*time.Minute)
	go storageSvc.RunScheduler(ctx, notifySvc)
	go backupSched.Run(ctx)
	go lxcSvc.Run(ctx, appsSvc.Location)
	vmSvc.Autostart(ctx)
	go folders.Run(ctx)
	go syncJobs.Run(ctx)
	go vmBackupSched.Run(ctx)
	go backupChecks.Run(ctx)
	go shareSvc.RunRetry(ctx, time.Minute)
	go sampler.Run(ctx, 2*time.Second, hub.Count)
	// Nach Zeitplan nach einer neuen Version suchen und sie melden oder
	// installieren (nur die öffentliche Release-Liste, keine Gerätedaten).
	// Abschaltbar: ORAD_UPDATE_CHECK=off; im Entwicklungsmodus immer aus.
	go updater.WatchPackages(ctx, notifySvc)
	go autoUpdate.Run(ctx, 5*time.Minute)
	go appUpdates.Run(ctx, 10*time.Minute)
	go appsSvc.RunAutostart(ctx)
	go appsSvc.RunHealth(ctx)
	if !cfg.Dev {
		go appsSvc.RunCare(ctx)
	}
	// Eine unbestätigte Netzwerk-Umstellung (z. B. vor einem Neustart) weiter
	// überwachen und nach Ablauf der Frist zurücksetzen.
	network.Resume(ctx)
	socket := zevent.DefaultSocket
	if cfg.Dev {
		socket = filepath.Join(cfg.DataDir, "events.sock")
	}
	go func() {
		l := &zevent.Listener{Path: socket, Notify: notifySvc, Events: hub, Log: log, OnTopology: refreshARC}
		if err := l.Serve(ctx); err != nil {
			log.Warn("ZFS-Ereignisse werden nicht empfangen", "socket", socket, "err", err)
		}
	}()

	sysSvc.BeforePower = func(ctx context.Context) error {
		if why := powerBusy(ctx); why != "" {
			return svc.Conflict("power_busy", why+" Warte vor dem Ausschalten oder Neustart, bis der Vorgang abgeschlossen ist.")
		}
		if err := vmSvc.PreparePower(ctx); err != nil {
			return err
		}
		return appsSvc.PreparePower(ctx)
	}
	sysSvc.Energy = &system.Energy{SMART: smartSvc, S: sysSvc, Network: network, Notify: notifySvc, Identify: scanner.Identify, LockDisk: planSvc.MountUSB, Busy: powerBusy}
	if history, err := system.OpenHistory(ctx, cfg.DataDir); err != nil {
		log.Warn("Langzeitstatistik nicht verfügbar", "err", err)
	} else {
		sysSvc.History = history
	}
	var terminalSocket string
	if !cfg.Dev {
		terminalSocket = "/run/oraos-terminal.sock"
	}
	bindHost, _, _ := net.SplitHostPort(cfg.Listen)
	gatewayHost := bindHost
	if cfg.Dev {
		gatewayHost = "127.0.0.1"
	}
	gatewaySvc := gateway.New(filepath.Join(cfg.DataDir, "gateway"), gatewayHost, appsSvc, st)
	apiSrv := api.New(api.Deps{
		External: ext, Gateway: gatewaySvc,
		TerminalSocket: terminalSocket,
		Log:            log,
		Store:          st,
		Auth:           authMgr,
		Plans:          planSvc,
		Disks:          scanner,
		SMART:          smartSvc,
		Run:            runner,
		Storage:        storageSvc,
		Accounts:       accountSvc,
		Shares:         shareSvc,
		Notify:         notifySvc,
		Apps:           appsSvc,
		Files:          filesSvc,
		Folders:        folders,
		FileSync:       syncJobs,
		VMs:            vmSvc,
		LXC:            lxcSvc,
		System:         sysSvc,
		Sampler:        sampler,
		Updater:        updater,
		AutoUpdate:     autoUpdate,
		Network:        network,
		Backups:        backups,
		AppBackups:     backupSched,
		VMBackups:      vmBackupSched,
		BackupCrypt:    backupCrypt,
		BackupChecks:   backupChecks,
		Hub:            hub,
		Web:            webui.Handler(webui.FS()),
		Spec:           apispec.Spec,
	})
	go sysSvc.Energy.Run(ctx)
	go apiSrv.RunHistory(ctx)
	go apiSrv.RunReports(ctx)
	go sysSvc.WatchPi(ctx, notifySvc)
	if cfg.AutoARC && !cfg.Dev {
		go sysSvc.RunARC(ctx, scanner.Identify, arcChanged)
	}
	go sysSvc.RunSaver(ctx, notifySvc)
	go sysSvc.WatchServices(ctx, notifySvc)
	srv := &http.Server{
		Addr:              cfg.Listen,
		Handler:           apiSrv.Handler(),
		ReadHeaderTimeout: 10 * time.Second,
		// Wiederherstellen lädt bis zu einige MB hoch; WebSocket und Downloads
		// setzen ihre Fristen selbst (http.ResponseController).
		ReadTimeout:    5 * time.Minute,
		IdleTimeout:    120 * time.Second,
		MaxHeaderBytes: 64 << 10,
		ErrorLog:       slog.NewLogLogger(log.Handler(), slog.LevelDebug),
	}
	if cfg.TLS {
		srv.TLSConfig = tlsutil.Config(cert)
	}

	errCh := make(chan error, 2)
	defaults := webport.Ports{HTTPS: listenPort(cfg.Listen), HTTP: listenPort(cfg.Redirect)}
	if !cfg.TLS {
		defaults.HTTP = 0
	}
	redirect := &http.Server{
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       10 * time.Second,
		IdleTimeout:       30 * time.Second,
		MaxHeaderBytes:    16 << 10,
		ErrorLog:          slog.NewLogLogger(log.Handler(), slog.LevelDebug),
	}
	var ports *webport.Manager
	ports = &webport.Manager{
		Host: bindHost, TLS: cfg.TLS, Defaults: defaults,
		// Im Entwicklungsmodus (-listen 127.0.0.1:…) lässt sich der Port trotzdem
		// ausprobieren; die Bind-Adresse bleibt dabei erhalten.
		Locked: cfg.PortsFixed && !cfg.Dev,
		Store:  st, Server: srv, Redirect: redirect, Errors: errCh, Log: log,
		InUse: appsSvc.PortOwner,
		OnChange: func(p webport.Ports) {
			webPort.Store(int64(p.HTTPS))
			appsSvc.SetReserved(reservedPorts(p))
			if !cfg.Dev {
				if err := writeAvahiService(avahiServicePath, p.HTTPS); err != nil {
					log.Warn("Avahi-Dienst nicht aktualisiert", "err", err)
				}
				setupNotify.Refresh()
			}
			hub.Publish("webports", ports.View())
		},
	}
	apiSrv.WebPorts = ports
	log.Info("orad startet", "version", version.Version, "listen", cfg.Listen, "https", cfg.TLS, "dataDir", cfg.DataDir)
	if err := ports.Start(ctx); err != nil {
		log.Error("Webserver konnte nicht starten", "err", err)
		return 1
	}

	go updater.RunPostCheck(ctx, scanner.Identify, webui.FS())
	if err := gatewaySvc.Start(srv.Handler); err != nil {
		log.Warn("Domain-Proxy konnte nicht starten", "err", err)
	}
	defer gatewaySvc.Close()
	go ext.Reconnect(ctx, func(id string, err error) {
		log.Warn("Externer Speicher konnte nicht verbunden werden", "id", id, "err", err)
	})
	code := 0
	select {
	case err := <-errCh:
		if !errors.Is(err, http.ErrServerClosed) {
			log.Error("Webserver konnte nicht starten", "err", err)
			code = 1
		}
	case <-ctx.Done():
		log.Info("orad wird beendet …")
	}
	stop()

	shutdownCtx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	_ = redirect.Shutdown(shutdownCtx)
	if err := srv.Shutdown(shutdownCtx); err != nil {
		log.Error("sauberes Beenden des Webservers fehlgeschlagen", "err", err)
		code = 1
	}
	// Laufende Aufträge (z. B. zpool create) werden nie abgebrochen: Warten,
	// bis sie fertig sind. systemd gibt dafür TimeoutStopSec Zeit.
	waitCtx, cancelWait := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancelWait()
	if err := apiSrv.DrainFiles(waitCtx); err != nil {
		log.Error("Dateiaufträge nicht rechtzeitig beendet", "err", err)
		code = 1
	}
	if err := planSvc.Wait(waitCtx); err != nil {
		log.Error("Laufende Aufträge nicht rechtzeitig fertig – Zustand nach dem Neustart prüfen", "err", err)
		code = 1
	}
	if err := appsSvc.Wait(waitCtx); err != nil {
		log.Error("Laufende App-Aufträge nicht rechtzeitig fertig – Zustand nach dem Neustart prüfen", "err", err)
		code = 1
	}
	log.Info("orad beendet")
	return code
}

// listenPort liefert den Port aus einer Adresse wie ":443" (0, wenn unklar).
func listenPort(addr string) int {
	_, p, err := net.SplitHostPort(addr)
	if err != nil {
		return 0
	}
	n, _ := strconv.Atoi(p)
	return n
}

// restartSelf startet orad nach einer Wiederherstellung neu (systemd).
func restartSelf(run sysexec.Runner, log *slog.Logger) {
	c, err := sysexec.SystemctlUnit("restart", "orad")
	if err != nil {
		log.Error("Neustart nicht möglich", "err", err)
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if _, err := svc.Do(ctx, run, "orad.restart", c); err != nil {
		// Beim Stoppen der Unit kann systemd auch systemctl beenden, bevor
		// es den bereits angeforderten Neustart bestätigt.
		var exit *sysexec.ExitError
		if errors.As(err, &exit) && exit.Code == -1 {
			log.Warn("Rückmeldung zum Neustart von orad unterbrochen", "err", err)
			return
		}
		log.Error("Neustart von orad fehlgeschlagen", "err", err)
	}
}

// setupCodeNotifier zeigt den Einrichtungs-Code im Journal und schreibt ihn
// in eine Datei; code == "" löscht die Datei. Ist issue gesetzt, erscheint
// der Code (und immer die Adresse der Weboberfläche) am Bildschirm.
type setupCodeNotifier struct {
	log         *slog.Logger
	path, issue string
	port        func() int

	mu      sync.Mutex
	code    string
	expires time.Time
}

// Notify wird bei jedem neuen (oder gelöschten) Einrichtungs-Code aufgerufen.
func (n *setupCodeNotifier) Notify(code string, expires time.Time) {
	if code != "" {
		n.log.Warn("Einrichtungs-Code für den ersten Admin (nur in der Weboberfläche eingeben)",
			"code", code, "gültigBis", expires.UTC().Format(time.RFC3339), "datei", n.path)
	}
	if err := auth.CodeFile(n.path)(code, expires); err != nil {
		n.log.Error("Einrichtungs-Code-Datei konnte nicht geschrieben werden", "path", n.path, "err", err)
	}
	n.mu.Lock()
	n.code, n.expires = code, expires
	n.mu.Unlock()
	n.Refresh()
}

// Refresh schreibt den Bildschirmtext neu (z. B. nach einem Portwechsel).
func (n *setupCodeNotifier) Refresh() {
	if n.issue == "" {
		return
	}
	n.mu.Lock()
	defer n.mu.Unlock()
	if err := writeIssue(n.issue, agettyReload, n.code, n.expires, n.port()); err != nil {
		n.log.Warn("Hinweis für den Bildschirm konnte nicht geschrieben werden", "path", n.issue, "err", err)
	}
}

// purgeLoop räumt abgelaufene Sitzungen, Pläne und alte Fehlversuche auf.
func purgeLoop(ctx context.Context, st *store.Store, log *slog.Logger, every time.Duration) {
	t := time.NewTicker(every)
	defer t.Stop()
	for {
		if err := st.Purge(ctx); err != nil && ctx.Err() == nil {
			log.Error("Aufräumen der Datenbank fehlgeschlagen", "err", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// reservedPorts sind die Ports, die orad selbst und die Grunddienste
// (SSH, Samba, Avahi) belegen – Apps dürfen sie nicht nehmen.
func reservedPorts(p webport.Ports) []apps.PortUse {
	out := []apps.PortUse{
		{Port: 22, Proto: "tcp"}, {Port: 139, Proto: "tcp"}, {Port: 445, Proto: "tcp"},
		{Port: 137, Proto: "udp"}, {Port: 138, Proto: "udp"}, {Port: 5353, Proto: "udp"},
	}
	for _, port := range []int{p.HTTPS, p.HTTP} {
		if port > 0 {
			out = append(out, apps.PortUse{Port: port, Proto: "tcp"})
		}
	}
	return out
}

// ipStrings wandelt IP-Adressen in Text um.
func ipStrings(ips []net.IP) []string {
	out := make([]string, 0, len(ips))
	for _, ip := range ips {
		out = append(out, ip.String())
	}
	return out
}

// shareIDs liefert UID und GID des Samba-Kontos (für Apps, die in
// Freigabe-Ordner schreiben). Leer, wenn das Konto fehlt.
func shareIDs() (string, string) {
	u, err := user.Lookup(shares.ShareUser)
	if err != nil {
		return "", ""
	}
	return u.Uid, u.Gid
}
