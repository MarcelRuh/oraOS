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

// Im Heimnetz nur verschlüsselt.
func TestDefaultsUseTLS(t *testing.T) {
	cfg := Default()
	// Im Netz nur mit HTTPS: Standard ist :443 mit TLS und Umleitung von :80.
	if cfg.Listen != ":443" || !cfg.TLS || cfg.Redirect != ":80" {
		t.Errorf("Standard = %q tls=%v redirect=%q", cfg.Listen, cfg.TLS, cfg.Redirect)
	}
	if err := cfg.Validate(); err != nil {
		t.Fatal(err)
	}
	cfg.TLS = false
	if err := cfg.Validate(); err == nil {
		t.Error("Umleitung ohne TLS muss abgelehnt werden")
	}
	cfg, _, err := Load([]string{"-tls=false", "-redirect=", "-listen", "127.0.0.1:8080"}, func(string) string { return "" })
	if err != nil || cfg.TLS || cfg.Redirect != "" {
		t.Fatalf("Entwicklung: %+v %v", cfg, err)
	}
	cfg, _, err = Load(nil, func(k string) string {
		return map[string]string{"ORAD_TLS": "false", "ORAD_REDIRECT": "off", "ORAD_LISTEN": "127.0.0.1:1"}[k]
	})
	if err != nil || cfg.TLS || cfg.Redirect != "" {
		t.Fatalf("Umgebung: %+v %v", cfg, err)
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

func TestAutoARC(t *testing.T) {
	if !Default().AutoARC {
		t.Fatal("Automatik nicht aktiv")
	}
	cfg, _, err := Load(nil, env(map[string]string{"ORAD_AUTO_ARC": "off"}))
	if err != nil || cfg.AutoARC || !cfg.UpdateCheck {
		t.Fatal("ORAD_AUTO_ARC=off", cfg, err)
	}
	cfg, _, err = Load([]string{"-auto-arc=false"}, env(nil))
	if err != nil || cfg.AutoARC {
		t.Fatal("-auto-arc=false", cfg, err)
	}
}

// Die tägliche Update-Suche ist an, lässt sich aber abschalten.
func TestUpdateCheck(t *testing.T) {
	if !Default().UpdateCheck {
		t.Fatal("Update-Suche sollte standardmäßig an sein")
	}
	for _, v := range []string{"0", "off", "false", "no", "OFF"} {
		cfg, _, err := Load(nil, env(map[string]string{"ORAD_UPDATE_CHECK": v}))
		if err != nil || cfg.UpdateCheck {
			t.Errorf("ORAD_UPDATE_CHECK=%q: an=%v err=%v", v, cfg.UpdateCheck, err)
		}
	}
	cfg, _, err := Load(nil, env(map[string]string{"ORAD_UPDATE_CHECK": "on"}))
	if err != nil || !cfg.UpdateCheck {
		t.Errorf("ORAD_UPDATE_CHECK=on: an=%v err=%v", cfg.UpdateCheck, err)
	}
	cfg, _, err = Load([]string{"-update-check=false"}, env(nil))
	if err != nil || cfg.UpdateCheck {
		t.Errorf("Flag: an=%v err=%v", cfg.UpdateCheck, err)
	}
}

func TestPortsFixed(t *testing.T) {
	for _, c := range []struct {
		name string
		args []string
		env  map[string]string
		want bool
	}{
		{"Standard", nil, nil, false},
		{"anderes Env", nil, map[string]string{"ORAD_LOG_LEVEL": "debug"}, false},
		{"ORAD_LISTEN", nil, map[string]string{"ORAD_LISTEN": ":8443"}, true},
		{"ORAD_REDIRECT", nil, map[string]string{"ORAD_REDIRECT": ":8080"}, true},
		{"Flag", []string{"-redirect", ":8080"}, nil, true},
	} {
		cfg, _, err := Load(c.args, env(c.env))
		if err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		if cfg.PortsFixed != c.want {
			t.Errorf("%s: PortsFixed = %v", c.name, cfg.PortsFixed)
		}
	}
}
