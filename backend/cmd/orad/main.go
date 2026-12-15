// orad ist der Systemdienst von oraOS. Er verwaltet Platten, Speicher,
// Freigaben und Apps und liefert die Weboberfläche aus.
//
// Phase 0: nur das Grundgerüst (Konfiguration, Logging, HTTP-Server mit
// Health-/Version-Endpunkt, sauberes Herunterfahren).
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"oraos/internal/api"
	"oraos/internal/config"
	"oraos/internal/version"
)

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

	srv := &http.Server{
		Addr:              cfg.Listen,
		Handler:           api.New(log).Handler(),
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       60 * time.Second,
		// Kein WriteTimeout: lange Antworten (Log-Streams, WebSocket) kommen später;
		// die werden pro Handler über http.ResponseController begrenzt.
		IdleTimeout:    120 * time.Second,
		MaxHeaderBytes: 64 << 10,
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	errCh := make(chan error, 1)
	go func() {
		log.Info("orad startet", "version", version.Version, "listen", cfg.Listen, "dataDir", cfg.DataDir)
		// TLS (selbstsigniertes Zertifikat) folgt in Phase 2, siehe ARCHITECTURE.md.
		// Bis dahin ist der Standard 127.0.0.1:8080 (nur lokal).
		errCh <- srv.ListenAndServe()
	}()

	select {
	case err := <-errCh:
		if !errors.Is(err, http.ErrServerClosed) {
			log.Error("Webserver konnte nicht starten", "err", err)
			return 1
		}
	case <-ctx.Done():
		log.Info("orad wird beendet …")
	}

	shutdownCtx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	if err := srv.Shutdown(shutdownCtx); err != nil {
		log.Error("sauberes Beenden fehlgeschlagen", "err", err)
		return 1
	}
	log.Info("orad beendet")
	return 0
}
