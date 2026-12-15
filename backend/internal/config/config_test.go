package config

import (
	"errors"
	"flag"
	"testing"
)

func env(m map[string]string) func(string) string {
	return func(k string) string { return m[k] }
}

func TestDefaultsAreValid(t *testing.T) {
	if err := Default().Validate(); err != nil {
		t.Fatalf("Standardwerte ungültig: %v", err)
	}
}

// Solange orad kein TLS spricht, darf der Standard nur lokal lauschen.
func TestDefaultListenIsLoopback(t *testing.T) {
	cfg := Default()
	if cfg.Listen != "127.0.0.1:8080" {
		t.Errorf("Standard-Listen = %q, erwartet 127.0.0.1:8080", cfg.Listen)
	}
	if !cfg.ListenIsLoopback() {
		t.Error("Standard-Listen muss Loopback sein")
	}
}

func TestListenIsLoopback(t *testing.T) {
	cases := map[string]bool{
		"127.0.0.1:8080": true,
		"127.1.2.3:80":   true,
		"[::1]:8080":     true,
		"localhost:8080": true,
		":8080":          false, // alle Adressen
		"0.0.0.0:8080":   false,
		"[::]:8080":      false,
		"192.168.1.5:80": false,
		"kaputt":         false,
	}
	for listen, want := range cases {
		if got := (Config{Listen: listen}).ListenIsLoopback(); got != want {
			t.Errorf("ListenIsLoopback(%q) = %v, erwartet %v", listen, got, want)
		}
	}
}

func TestPrecedenceFlagOverEnvOverDefault(t *testing.T) {
	cfg, _, err := Load(
		[]string{"-listen", "127.0.0.1:9000"},
		env(map[string]string{"ORAD_LISTEN": "127.0.0.1:8000", "ORAD_LOG_LEVEL": "debug"}),
	)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Listen != "127.0.0.1:9000" {
		t.Errorf("Listen = %q, Flag sollte gewinnen", cfg.Listen)
	}
	if cfg.LogLevel != "debug" {
		t.Errorf("LogLevel = %q, Umgebungsvariable sollte greifen", cfg.LogLevel)
	}
	if cfg.DataDir != "/var/lib/oraos" {
		t.Errorf("DataDir = %q, Standardwert erwartet", cfg.DataDir)
	}
}

func TestInvalidValues(t *testing.T) {
	cases := map[string][]string{
		"listen":     {"-listen", "kein-port"},
		"data-dir":   {"-data-dir", "relativ/pfad"},
		"log-level":  {"-log-level", "laut"},
		"log-format": {"-log-format", "xml"},
		"argument":   {"zuviel"},
	}
	for name, args := range cases {
		t.Run(name, func(t *testing.T) {
			if _, _, err := Load(args, env(nil)); err == nil {
				t.Errorf("Fehler erwartet für %v", args)
			}
		})
	}
}

func TestVersionFlag(t *testing.T) {
	_, showVersion, err := Load([]string{"-version"}, env(nil))
	if err != nil || !showVersion {
		t.Fatalf("showVersion=%v err=%v", showVersion, err)
	}
}

func TestHelpFlag(t *testing.T) {
	_, _, err := Load([]string{"-h"}, env(nil))
	if !errors.Is(err, flag.ErrHelp) {
		t.Fatalf("flag.ErrHelp erwartet, bekam %v", err)
	}
}
