// Package config lädt die Startkonfiguration von orad.
//
// Reihenfolge (spätere Quellen gewinnen): eingebaute Standardwerte →
// Umgebungsvariablen (ORAD_*) → Kommandozeilen-Flags.
//
// Hier steht nur, was orad zum Starten braucht. Alles, was Nutzer in der
// Weboberfläche einstellen (Hostname, Freigaben, Apps …), liegt später in der
// SQLite-Datenbank und nicht in dieser Konfiguration.
package config

import (
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"net"
	"os"
	"path/filepath"
	"strings"
)

// Config ist die Startkonfiguration.
type Config struct {
	// Listen ist die Adresse des HTTP-Servers, z. B. "127.0.0.1:8080".
	// Solange orad noch kein TLS spricht (kommt in Phase 2), ist der Standard
	// bewusst nur lokal erreichbar: Ein Login über Klartext-HTTP im Heimnetz
	// würde Passwörter und Sitzungs-Cookies offenlegen.
	Listen string
	// DataDir enthält Datenbank, Zertifikate und Laufzeitdaten.
	DataDir string
	// LogLevel: debug, info, warn oder error.
	LogLevel string
	// LogFormat: text (für Menschen) oder json (für Maschinen).
	LogFormat string
	// Dev schaltet Komfortfunktionen für die Entwicklung ein (z. B. ausführlichere
	// Fehlermeldungen). Darf nie auf einem echten System aktiv sein.
	Dev bool
}

// DefaultListen ist die Standardadresse: nur Loopback, bis TLS umgesetzt ist.
const DefaultListen = "127.0.0.1:8080"

// Default liefert die Standardwerte für ein installiertes System.
func Default() Config {
	return Config{
		Listen:    DefaultListen,
		DataDir:   "/var/lib/oraos",
		LogLevel:  "info",
		LogFormat: "text",
	}
}

// Load liest Umgebungsvariablen und Flags. args sind die Kommandozeilen-
// argumente ohne Programmnamen (os.Args[1:]). Gibt flag.ErrHelp zurück,
// wenn -h/-help angefordert wurde.
func Load(args []string, getenv func(string) string) (Config, bool, error) {
	cfg := Default()
	applyEnv(&cfg, getenv)

	fs := flag.NewFlagSet("orad", flag.ContinueOnError)
	fs.StringVar(&cfg.Listen, "listen", cfg.Listen, "Adresse des Webservers (ORAD_LISTEN)")
	fs.StringVar(&cfg.DataDir, "data-dir", cfg.DataDir, "Datenverzeichnis (ORAD_DATA_DIR)")
	fs.StringVar(&cfg.LogLevel, "log-level", cfg.LogLevel, "debug|info|warn|error (ORAD_LOG_LEVEL)")
	fs.StringVar(&cfg.LogFormat, "log-format", cfg.LogFormat, "text|json (ORAD_LOG_FORMAT)")
	fs.BoolVar(&cfg.Dev, "dev", cfg.Dev, "Entwicklungsmodus – nie auf echten Systemen (ORAD_DEV)")
	showVersion := fs.Bool("version", false, "Version anzeigen und beenden")

	if err := fs.Parse(args); err != nil {
		return cfg, false, err
	}
	if fs.NArg() > 0 {
		return cfg, false, fmt.Errorf("unbekanntes Argument: %q", fs.Arg(0))
	}
	if *showVersion {
		return cfg, true, nil
	}
	return cfg, false, cfg.Validate()
}

func applyEnv(cfg *Config, getenv func(string) string) {
	if v := getenv("ORAD_LISTEN"); v != "" {
		cfg.Listen = v
	}
	if v := getenv("ORAD_DATA_DIR"); v != "" {
		cfg.DataDir = v
	}
	if v := getenv("ORAD_LOG_LEVEL"); v != "" {
		cfg.LogLevel = v
	}
	if v := getenv("ORAD_LOG_FORMAT"); v != "" {
		cfg.LogFormat = v
	}
	if v := getenv("ORAD_DEV"); v == "1" || strings.EqualFold(v, "true") {
		cfg.Dev = true
	}
}

// Validate prüft die Werte und liefert eine verständliche Fehlermeldung.
func (c Config) Validate() error {
	var errs []error
	if _, _, err := net.SplitHostPort(c.Listen); err != nil {
		errs = append(errs, fmt.Errorf("listen: %q ist keine gültige Adresse (Beispiel: 127.0.0.1:8080 oder :8443)", c.Listen))
	}
	if !filepath.IsAbs(c.DataDir) {
		errs = append(errs, fmt.Errorf("data-dir: %q muss ein absoluter Pfad sein", c.DataDir))
	}
	if _, err := c.SlogLevel(); err != nil {
		errs = append(errs, err)
	}
	if c.LogFormat != "text" && c.LogFormat != "json" {
		errs = append(errs, fmt.Errorf("log-format: %q ist unbekannt (erlaubt: text, json)", c.LogFormat))
	}
	return errors.Join(errs...)
}

// ListenIsLoopback meldet, ob orad nur lokal erreichbar ist (127.0.0.0/8, ::1
// oder "localhost"). Eine leere Host-Angabe (":8080") heißt „alle Adressen“
// und ist damit NICHT lokal.
func (c Config) ListenIsLoopback() bool {
	host, _, err := net.SplitHostPort(c.Listen)
	if err != nil || host == "" {
		return false
	}
	if host == "localhost" {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

// SlogLevel übersetzt LogLevel in ein slog.Level.
func (c Config) SlogLevel() (slog.Level, error) {
	switch strings.ToLower(c.LogLevel) {
	case "debug":
		return slog.LevelDebug, nil
	case "info":
		return slog.LevelInfo, nil
	case "warn", "warning":
		return slog.LevelWarn, nil
	case "error":
		return slog.LevelError, nil
	}
	return slog.LevelInfo, fmt.Errorf("log-level: %q ist unbekannt (erlaubt: debug, info, warn, error)", c.LogLevel)
}

// NewLogger baut den Logger passend zur Konfiguration.
func (c Config) NewLogger() *slog.Logger {
	level, _ := c.SlogLevel()
	opts := &slog.HandlerOptions{Level: level}
	if c.LogFormat == "json" {
		return slog.New(slog.NewJSONHandler(os.Stderr, opts))
	}
	return slog.New(slog.NewTextHandler(os.Stderr, opts))
}
