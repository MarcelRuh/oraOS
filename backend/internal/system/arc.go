package system

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strconv"
	"time"

	"oraos/internal/disks"
)

// arcLimit berechnet ein gemeinsames ARC-Budget aus der Rohkapazität aller
// Daten-vdevs. Auf ganze Hersteller-TB runden, damit Partitionsgrenzen und
// geringfügig größere Platten das Ergebnis nicht um ein GiB verschieben.
func arcLimit(raw, ram, minimum uint64) uint64 {
	const tb, gib = 1_000_000_000_000, 1 << 30
	ceiling := ram / 2
	if raw == 0 || minimum == 0 || minimum >= ceiling || ceiling < 64<<20 {
		return 0
	}
	units := raw / tb
	if raw%tb >= tb/2 {
		units++
	}
	// OpenZFS verlangt zur Laufzeit ein Maximum strikt über c_min.
	return min(ceiling, max(units, minimum/gib+1)*gib)
}

const arcParameter = "module/zfs/parameters/zfs_arc_max"

// RunARC prüft beim Start und nach Änderungen der Pool-Mitglieder. Meldungen
// von ZED und Speicherplänen zusammenfassen, bis die Partitionen sichtbar sind.
// Keine periodischen Plattenzugriffe und höchstens eine Inventur gleichzeitig.
func (s *Service) RunARC(ctx context.Context, identify func(context.Context) (*disks.Inventory, error), changes <-chan struct{}) {
	if s.Dev {
		return
	}
	timer := time.NewTimer(0)
	defer timer.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case _, ok := <-changes:
			if !ok {
				return
			}
			timer.Reset(2 * time.Second)
		case <-timer.C:
			scan, cancel := context.WithTimeout(ctx, 30*time.Second)
			target, err := s.adjustARC(scan, identify, "/run/oraos-arc-max")
			cancel()
			if ctx.Err() != nil {
				return
			}
			if err != nil {
				s.log().Warn("ZFS-Cachegrenze konnte nicht angepasst werden", "err", err)
			} else if target != 0 {
				// Der Kernel kann einen ungültigen Wert trotz erfolgreichem
				// Schreiben ignorieren. Nur die wirksame Grenze melden.
				if active := s.arc().maximum; active == target {
					s.log().Info("ZFS-Cachegrenze angepasst", "bytes", target)
				} else {
					s.log().Warn("ZFS-Cachegrenze nicht bestätigt", "soll", target, "ist", active)
				}
			}
		}
	}
}

// Nur den Modulstandard (0) oder den letzten eigenen Wert ändern. Der Vermerk
// unter /run überlebt einen Dienstneustart, aber keinen Rechnerneustart.
func (s *Service) adjustARC(ctx context.Context, identify func(context.Context) (*disks.Inventory, error), marker string) (uint64, error) {
	path := s.sys(arcParameter)
	before := readTrim(path)
	if s.Dev || before == "" || ctx.Err() != nil {
		return 0, nil
	}
	if before != "0" && before != readTrim(marker) {
		if err := os.Remove(marker); err != nil && !errors.Is(err, os.ErrNotExist) {
			return 0, err
		}
		return 0, nil
	}
	inv, err := identify(ctx)
	if err != nil {
		return 0, err
	}
	if inv == nil || !inv.ZFSAvailable || inv.FailClosed || inv.Container != "" || inv.ZFSDataBytes == 0 {
		return 0, nil
	}
	arc := s.arc()
	minimum, active := arc.minimum, arc.maximum
	target := arcLimit(inv.ZFSDataBytes, s.meminfo()["MemTotal"], minimum)
	if target == 0 || active <= minimum || target == active || (before == "0" && target > active) {
		return 0, nil
	}
	value := strconv.FormatUint(target, 10)
	// Die Inventur kann dauern. Eine zwischenzeitliche manuelle Vorgabe gilt.
	if ctx.Err() != nil || readTrim(path) != before {
		return 0, nil
	}
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_TRUNC, 0)
	if err != nil {
		return 0, err
	}
	_, err = f.WriteString(value + "\n")
	if err = errors.Join(err, f.Close()); err != nil {
		return 0, err
	}
	if readTrim(path) != value {
		return 0, fmt.Errorf("zfs_arc_max hat den Wert %s nicht übernommen", value)
	}
	if err := writeAtomic(marker, []byte(value+"\n"), 0600); err != nil {
		return 0, err
	}
	return target, nil
}
