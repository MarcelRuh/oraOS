// orad ist der Systemdienst von oraOS. Er verwaltet Platten, Speicher,
// Freigaben und Apps und liefert die Weboberfläche aus.
//
// Phase 1: Datenbank, Anmeldung, Plattenerkennung, SMART, ZFS-Pools anlegen
// (Plan → Bestätigung → Auftrag) und REST-API mit OpenAPI-Vertrag.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	apispec "oraos/api"
	"oraos/internal/api"
	"oraos/internal/auth"
	"oraos/internal/config"
	"oraos/internal/disks"
	"oraos/internal/plans"
	"oraos/internal/smart"
	"oraos/internal/store"
	"oraos/internal/sysexec"
	"oraos/internal/version"
)

// SetupCodeFile liegt im Datenverzeichnis (0600) und wird von Konsole bzw.
// Bildschirm angezeigt, solange noch kein Admin existiert.
const SetupCodeFile = "setup-code"

func main() {
	os.Exit(run(os.Args[1:]))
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
		log.Warn("Entwicklungsmodus aktiv – nicht auf echten Systemen verwenden")
	}
	if !cfg.ListenIsLoopback() {
		// Noch kein TLS: Passwörter und Sitzungs-Cookies gingen im Klartext übers Netz.
		log.Warn("orad lauscht im Netzwerk ohne Verschlüsselung (TLS folgt in Phase 2) – nur in einer Test-VM verwenden",
			"listen", cfg.Listen)
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	st, err := store.Open(ctx, cfg.DataDir, log)
	if err != nil {
		log.Error("Datenbank konnte nicht geöffnet werden", "err", err)
		return 1
	}
	defer st.Close()

	runner := sysexec.NewExec(log)
	scanner := disks.NewScanner(runner, cfg.Dev, log)
	planSvc := &plans.Service{
		Store:   st,
		Disks:   scanner,
		Run:     runner,
		Log:     log,
		DevMode: cfg.Dev,
	}
	if err := planSvc.Recover(ctx); err != nil {
		log.Error("Unterbrochene Aufträge konnten nicht aufgeräumt werden", "err", err)
		return 1
	}

	authMgr := auth.New(st, log, 2)
	authMgr.OnSetupCode = setupCodeNotifier(log, filepath.Join(cfg.DataDir, SetupCodeFile))
	if err := authMgr.EnsureSetupCode(ctx, true); err != nil {
		log.Error("Einrichtungs-Code konnte nicht erzeugt werden", "err", err)
		return 1
	}
	go authMgr.RunSetupCode(ctx, time.Minute)
	go purgeLoop(ctx, st, log, 10*time.Minute)

	srv := &http.Server{
		Addr: cfg.Listen,
		Handler: api.New(api.Deps{
			Log:   log,
			Store: st,
			Auth:  authMgr,
			Plans: planSvc,
			Disks: scanner,
			SMART: smart.NewService(runner, smart.DefaultTTL, smart.DefaultParallel),
			Run:   runner,
			Spec:  apispec.Spec,
		}).Handler(),
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       60 * time.Second,
		// Kein WriteTimeout: lange Antworten (Log-Streams, WebSocket) kommen später;
		// die werden pro Handler über http.ResponseController begrenzt.
		IdleTimeout:    120 * time.Second,
		MaxHeaderBytes: 64 << 10,
	}

	errCh := make(chan error, 1)
	go func() {
		log.Info("orad startet", "version", version.Version, "listen", cfg.Listen, "dataDir", cfg.DataDir)
		// TLS (selbstsigniertes Zertifikat) folgt in Phase 2, siehe ARCHITECTURE.md.
		// Bis dahin ist der Standard 127.0.0.1:8080 (nur lokal).
		errCh <- srv.ListenAndServe()
	}()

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
	if err := srv.Shutdown(shutdownCtx); err != nil {
		log.Error("sauberes Beenden des Webservers fehlgeschlagen", "err", err)
		code = 1
	}
	// Laufende Aufträge (z. B. zpool create) werden nie abgebrochen: Warten,
	// bis sie fertig sind. systemd gibt dafür TimeoutStopSec Zeit.
	waitCtx, cancelWait := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancelWait()
	if err := planSvc.Wait(waitCtx); err != nil {
		log.Error("Laufende Aufträge nicht rechtzeitig fertig – Zustand nach dem Neustart prüfen", "err", err)
		code = 1
	}
	log.Info("orad beendet")
	return code
}

// setupCodeNotifier zeigt den Einrichtungs-Code im Journal und schreibt ihn
// in eine Datei für Konsole/Bildschirm; code == "" löscht die Datei.
func setupCodeNotifier(log *slog.Logger, path string) func(string, time.Time) {
	write := auth.CodeFile(path)
	return func(code string, expires time.Time) {
		if code != "" {
			log.Warn("Einrichtungs-Code für den ersten Admin (nur in der Weboberfläche eingeben)",
				"code", code, "gültigBis", expires.UTC().Format(time.RFC3339), "datei", path)
		}
		if err := write(code, expires); err != nil {
			log.Error("Einrichtungs-Code-Datei konnte nicht geschrieben werden", "path", path, "err", err)
		}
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
