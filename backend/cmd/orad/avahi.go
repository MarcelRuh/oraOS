package main

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
)

// avahiServicePath macht die Weboberfläche im Heimnetz als
// https://<name>.local bekannt. avahi-daemon beobachtet den Ordner und liest
// geänderte Dateien von selbst neu ein.
const avahiServicePath = "/etc/avahi/services/oraos.service"

// avahiService baut die Dienstbeschreibung für den HTTPS-Port.
func avahiService(port int) []byte {
	return []byte(fmt.Sprintf(`<?xml version="1.0" standalone='no'?>
<!DOCTYPE service-group SYSTEM "avahi-service.dtd">
<!-- oraOS: Weboberfläche im Heimnetz bekannt machen (https://<name>.local) -->
<!-- Der Port wird von orad gepflegt (System → Netzwerk → Weboberfläche). -->
<service-group>
  <name replace-wildcards="yes">oraOS auf %%h</name>
  <service>
    <type>_https._tcp</type>
    <port>%d</port>
  </service>
</service-group>
`, port))
}

// writeAvahiService schreibt die Datei atomar – nur wenn Avahi installiert
// ist (der Ordner existiert) und sich der Inhalt ändert.
func writeAvahiService(path string, port int) error {
	if port <= 0 || port > 65535 {
		return fmt.Errorf("ungültiger Port %d", port)
	}
	if _, err := os.Stat(filepath.Dir(path)); errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	want := avahiService(port)
	if cur, err := os.ReadFile(path); err == nil && bytes.Equal(cur, want) {
		return nil
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".oraos-avahi-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if err := tmp.Chmod(0o644); err != nil {
		tmp.Close()
		return err
	}
	_, err = tmp.Write(want)
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}
