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
	// Listen ist die Adresse der Weboberfläche, Standard ":443" (HTTPS mit
	// selbstsigniertem Zertifikat in DataDir/tls).
	Listen string
	// TLS schaltet HTTPS ein (Standard). Ohne TLS nur für die Entwicklung auf
	// 127.0.0.1: Passwörter und Sitzungs-Cookies gingen sonst im Klartext übers Netz.
	TLS bool
	// Redirect ist die Adresse, auf der Aufrufe über http:// auf https://
	// umgeleitet werden (Standard ":80", leer = aus).
	Redirect string
	// DataDir enthält Datenbank, Zertifikate und Laufzeitdaten.
	DataDir string
	// LogLevel: debug, info, warn oder error.
	LogLevel string
	// LogFormat: text (für Menschen) oder json (für Maschinen).
	LogFormat string
	// Dev schaltet Komfortfunktionen für die Entwicklung ein (z. B. ausführlichere
	// Fehlermeldungen). Darf nie auf einem echten System aktiv sein.
	Dev bool
	// UpdateCheck erlaubt die automatische Suche nach neuen oraOS-Versionen
	// (Zeitplan unter System → Updates, Standard: an). Dabei wird nur die
	// öffentliche Release-Liste abgefragt,
	// es werden keine Gerätedaten übertragen.
	UpdateCheck bool
	// AutoARC begrenzt den ZFS-Lesecache nach Plattengröße und RAM.
	AutoARC bool
	// PortsFixed meldet, dass Listen oder Redirect ausdrücklich gesetzt sind
	// (ORAD_LISTEN/ORAD_REDIRECT oder Flag). Dann lassen sich die Ports der
	// Weboberfläche nicht in der Oberfläche ändern.
	PortsFixed bool
}

// DefaultListen ist die Standardadresse der Weboberfläche (HTTPS).
const DefaultListen = ":443"

// Default liefert die Standardwerte für ein installiertes System.
func Default() Config {
	return Config{
		Listen:      DefaultListen,
		TLS:         true,
		Redirect:    ":80",
		DataDir:     "/var/lib/oraos",
		LogLevel:    "info",
		LogFormat:   "text",
		UpdateCheck: true,
		AutoARC:     true,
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
	fs.BoolVar(&cfg.TLS, "tls", cfg.TLS, "HTTPS mit eigenem Zertifikat (ORAD_TLS)")
	fs.StringVar(&cfg.Redirect, "redirect", cfg.Redirect, "Umleitung http→https, leer = aus (ORAD_REDIRECT)")
	fs.StringVar(&cfg.DataDir, "data-dir", cfg.DataDir, "Datenverzeichnis (ORAD_DATA_DIR)")
	fs.StringVar(&cfg.LogLevel, "log-level", cfg.LogLevel, "debug|info|warn|error (ORAD_LOG_LEVEL)")
	fs.StringVar(&cfg.LogFormat, "log-format", cfg.LogFormat, "text|json (ORAD_LOG_FORMAT)")
	fs.BoolVar(&cfg.Dev, "dev", cfg.Dev, "Entwicklungsmodus – nie auf echten Systemen (ORAD_DEV)")
	fs.BoolVar(&cfg.UpdateCheck, "update-check", cfg.UpdateCheck, "täglich nach neuen Versionen suchen (ORAD_UPDATE_CHECK)")
	fs.BoolVar(&cfg.AutoARC, "auto-arc", cfg.AutoARC, "ZFS-Lesecache automatisch begrenzen (ORAD_AUTO_ARC)")
	showVersion := fs.Bool("version", false, "Version anzeigen und beenden")

	if err := fs.Parse(args); err != nil {
		return cfg, false, err
	}
	fs.Visit(func(f *flag.Flag) {
		if f.Name == "listen" || f.Name == "redirect" {
			cfg.PortsFixed = true
		}
	})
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
		cfg.PortsFixed = true
	}
	if v, ok := lookup(getenv, "ORAD_TLS"); ok {
		cfg.TLS = !(v == "0" || strings.EqualFold(v, "false") || strings.EqualFold(v, "no"))
	}
	if v, ok := lookup(getenv, "ORAD_REDIRECT"); ok {
		if v == "off" || v == "-" {
			v = ""
		}
		cfg.Redirect = v
		cfg.PortsFixed = true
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
	if v, ok := lookup(getenv, "ORAD_UPDATE_CHECK"); ok {
		cfg.UpdateCheck = !disabled(v)
	}
	if v, ok := lookup(getenv, "ORAD_AUTO_ARC"); ok {
		cfg.AutoARC = !disabled(v)
	}
}

func disabled(v string) bool {
	return v == "0" || strings.EqualFold(v, "false") || strings.EqualFold(v, "no") || strings.EqualFold(v, "off")
}

// lookup liest eine Variable; leer zählt als „nicht gesetzt“.
func lookup(getenv func(string) string, k string) (string, bool) {
	v := getenv(k)
	return v, v != ""
}

// Validate prüft die Werte und liefert eine verständliche Fehlermeldung.
func (c Config) Validate() error {
	var errs []error
	if _, _, err := net.SplitHostPort(c.Listen); err != nil {
		errs = append(errs, fmt.Errorf("listen: %q ist keine gültige Adresse (Beispiel: 127.0.0.1:8080 oder :8443)", c.Listen))
	}
	if c.Redirect != "" {
		if _, _, err := net.SplitHostPort(c.Redirect); err != nil {
			errs = append(errs, fmt.Errorf("redirect: %q ist keine gültige Adresse (Beispiel: :80)", c.Redirect))
		}
		if !c.TLS {
			errs = append(errs, errors.New("redirect: Umleitung geht nur zusammen mit HTTPS (-tls)"))
		}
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
