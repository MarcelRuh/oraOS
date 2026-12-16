package auth

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// SetupAlphabet: 32 Zeichen ohne Verwechslungsgefahr (kein 0/O, 1/I).
// 8 Zeichen × 5 Bit = 40 Bit.
const SetupAlphabet = "ABCDEFGHJKLMNPQRSTUVWXYZ23456789"

// setupLen ist die Länge eines Codes ohne Bindestrich.
const setupLen = 8

// NewSetupCode erzeugt einen Code in der Form „XXXX-XXXX“.
func NewSetupCode() (string, error) {
	if len(SetupAlphabet) != 32 {
		return "", errors.New("auth: Alphabet muss 32 Zeichen haben")
	}
	b := make([]byte, setupLen)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	var sb strings.Builder
	for i, c := range b {
		if i == setupLen/2 {
			sb.WriteByte('-')
		}
		sb.WriteByte(SetupAlphabet[int(c)&31]) // 256 = 8×32 → gleichverteilt
	}
	return sb.String(), nil
}

// NormalizeSetupCode macht die Eingabe vergleichbar: Großbuchstaben,
// ohne Bindestriche und Leerzeichen (höchstens 64 Zeichen).
func NormalizeSetupCode(s string) string {
	var sb strings.Builder
	for _, r := range strings.ToUpper(s) {
		switch {
		case r == '-' || r == ' ' || r == '\t' || r == ' ':
			continue
		case sb.Len() >= 64:
			return sb.String()
		}
		sb.WriteRune(r)
	}
	return sb.String()
}

// CodeFile schreibt den aktuellen Code in eine Datei (0600, nur root/orad
// lesbar), damit Konsole/Bildschirm ihn anzeigen können; code == "" löscht sie.
func CodeFile(path string) func(code string, expires time.Time) error {
	return func(code string, expires time.Time) error {
		if code == "" {
			err := os.Remove(path)
			if errors.Is(err, os.ErrNotExist) {
				return nil
			}
			return err
		}
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			return err
		}
		tmp, err := os.CreateTemp(filepath.Dir(path), ".setup-code-*")
		if err != nil {
			return err
		}
		defer os.Remove(tmp.Name())
		if err := tmp.Chmod(0o600); err != nil {
			tmp.Close()
			return err
		}
		_, err = fmt.Fprintf(tmp, "%s\n%s\n", code, expires.UTC().Format(time.RFC3339))
		if cerr := tmp.Close(); err == nil {
			err = cerr
		}
		if err != nil {
			return err
		}
		return os.Rename(tmp.Name(), path)
	}
}

// RunSetupCode erneuert den Code im Hintergrund, solange kein Admin existiert
// (abgelaufen oder verworfen → neuer Code). Endet mit ctx.
func (m *Manager) RunSetupCode(ctx context.Context, every time.Duration) {
	t := time.NewTicker(every)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			if err := m.EnsureSetupCode(ctx, false); err != nil && ctx.Err() == nil {
				m.log().Error("Einrichtungs-Code prüfen fehlgeschlagen", "err", err)
			}
		}
	}
}
