package vms

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"oraos/internal/svc"
	"oraos/internal/sysexec"
)

// guestAnon zählt den tatsächlich belegten anonymen RAM, ohne den Dateicache
// der VM. Fehlt die cgroup, behandeln wir die ganze Zusage als noch offen.
func guestAnon(id string) int {
	unit, err := sysexec.VMUnit(id)
	if err != nil {
		return 0
	}
	b, err := os.ReadFile(filepath.Join("/sys/fs/cgroup/system.slice", unit, "memory.stat"))
	if err != nil {
		return 0
	}
	for _, line := range strings.Split(string(b), "\n") {
		if strings.HasPrefix(line, "anon ") {
			var n uint64
			if _, err := fmt.Sscanf(line, "anon %d", &n); err == nil {
				return int(n >> 20)
			}
		}
	}
	return 0
}

// QEMU belegt den Gast-RAM erst beim Zugriff. MemAvailable enthält somit
// auch bereits zugesagten RAM. Berechne die Zusagen zusätzlich zum Hostlimit.
func checkRAM(guests []VM, requested, limit int, used func(string) int, mem func() (int, int)) error {
	const overhead = 128
	promised := 0
	for _, g := range guests {
		switch g.State {
		case "stopped", "failed":
			continue
		case "running", "starting", "stopping":
			if !g.broken {
				limit -= g.Memory + overhead
				promised += max(0, g.Memory+overhead-used(g.ID))
				continue
			}
		}
		return svc.Conflict("vm_unknown", "Der Zustand einer VM ist unbekannt. Prüfe die VM-Dienste.")
	}
	_, free := mem()
	if requested > limit || requested+overhead+promised > free-512 {
		return svc.Conflict("vm_ram", "Zu wenig freier Arbeitsspeicher. Beende zuerst andere Maschinen oder Apps.")
	}
	return nil
}

func (s *Service) checkPower() error {
	if time.Now().Before(s.powerUntil) {
		return svc.Conflict("vm_power", "Das Gerät wird gerade heruntergefahren oder neu gestartet.")
	}
	return nil
}

// PreparePower verhindert, dass systemd beim Herunterfahren den Gästen
// die Stromversorgung entzieht. Auch während der Verzögerung bis systemctl
// darf kein Gast starten. Scheitert der Befehl, endet die Sperre von selbst.
func (s *Service) PreparePower(ctx context.Context) error {
	if s.dev {
		return nil
	}
	if !s.create.TryLock() {
		if s.Saving() {
			return svc.Conflict("vm_saving", "Gerade wird eine virtuelle Maschine gesichert oder wiederhergestellt. Warte, bis das fertig ist.")
		}
		return busy()
	}
	defer s.create.Unlock()
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.checkPower(); err != nil {
		return err
	}
	if _, err := os.Stat(s.dir); !errors.Is(err, os.ErrNotExist) {
		guests, err := s.inventory()
		if err != nil {
			return err
		}
		s.states(ctx, guests)
		for _, g := range guests {
			switch g.State {
			case "stopped", "failed":
			case "unknown":
				return svc.Conflict("vm_unknown", "Prüfe zuerst den Zustand der virtuellen Maschinen.")
			default:
				return svc.Conflict("vm_running", "Fahre zuerst die virtuellen Maschinen herunter. „"+g.Name+"“ ist noch aktiv.")
			}
		}
	}
	s.powerUntil = time.Now().Add(time.Minute)
	return nil
}
