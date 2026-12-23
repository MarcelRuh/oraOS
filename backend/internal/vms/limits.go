package vms

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"oraos/internal/plans"
	"oraos/internal/svc"
	"oraos/internal/sysexec"
)

// Limits begrenzen die Rechenzeit einer VM. Der Arbeitsspeicher ist bereits
// durch die Größe der VM fest begrenzt; eine zusätzliche Grenze am Dienst
// würde die VM bei Überschreitung hart beenden.
type Limits struct {
	CPULimit    int    `json:"cpuLimit"`    // Prozent eines Kerns, 0 = keine Grenze
	CPUPriority string `json:"cpuPriority"` // "" (normal), "low" oder "high"
}

const (
	minCPULimit = 10      // darunter reagiert ein Gast praktisch nicht mehr
	maxCPULimit = 100_000 // nur gegen unsinnige Werte; der Rechner gibt die echte Obergrenze vor
)

var cpuWeights = map[string]int{"": sysexec.CPUWeightNormal, "low": sysexec.CPUWeightLow, "high": sysexec.CPUWeightHigh}

func (l Limits) valid() bool {
	_, ok := cpuWeights[l.CPUPriority]
	return ok && (l.CPULimit == 0 || (l.CPULimit >= minCPULimit && l.CPULimit <= maxCPULimit))
}

func (c Config) limits() Limits { return Limits{c.CPULimit, c.CPUPriority} }

// SetLimits speichert CPU-Grenze und Priorität. Beides wirkt bei einer
// laufenden VM sofort und wird vor jedem Start erneut gesetzt.
func (s *Service) SetLimits(ctx context.Context, a plans.Actor, id string, l Limits) (VM, error) {
	h := s.probe()
	if !h.Available {
		return VM{}, svc.Unavailable("vm_unavailable", h.Reason, nil)
	}
	if !l.valid() || l.CPULimit > h.MaxCPUs*100 {
		return VM{}, svc.Bad("vm_limits", fmt.Sprintf("Wähle eine CPU-Grenze von %d bis %d Prozent eines Kerns (0 = keine Grenze) und eine gültige Priorität.", minCPULimit, h.MaxCPUs*100))
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.checkSaving(id); err != nil {
		return VM{}, err
	}
	v, err := s.current(ctx, id)
	if err != nil {
		return VM{}, err
	}
	old, next := v.Config, v.Config
	next.CPULimit, next.CPUPriority = l.CPULimit, l.CPUPriority
	if next == old {
		return v, nil
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 35*time.Second)
	defer cancel()
	dir := filepath.Join(s.dir, id)
	err = s.audit(ctx, a, v, "limits", "", func() error {
		if err := config(dir, next); err != nil {
			return err
		}
		err := syncDir(dir)
		if err == nil && v.State != "stopped" && v.State != "failed" {
			err = s.applyLimits(ctx, id, l)
		}
		if err != nil {
			_ = config(dir, old)
			_ = syncDir(dir)
		}
		return err
	})
	if err != nil {
		return VM{}, err
	}
	// Ein noch ausstehender automatischer Start bleibt bestehen; offene
	// Bestätigungen gelten nur für den vorigen Stand.
	_, waiting := s.pending[id]
	s.invalidate(id)
	if waiting {
		s.pending[id] = next
	}
	v.Config = next
	return v, nil
}

func (s *Service) applyLimits(ctx context.Context, id string, l Limits) error {
	cmd, err := sysexec.VMLimits(id, l.CPULimit, cpuWeights[l.CPUPriority])
	if err != nil {
		return svc.Internal("Die CPU-Grenze der VM ist ungültig.", err)
	}
	if _, err := svc.Do(ctx, s.run, "vm.limits", cmd); err != nil {
		return svc.Failed("Die CPU-Grenze konnte nicht gesetzt werden.", err)
	}
	return nil
}

// startLimits setzt die Grenzen vor dem Start. Ohne eigene Grenzen ist das
// nur nötig, wenn seit dem Hochfahren des Rechners schon einmal welche galten.
func (s *Service) startLimits(ctx context.Context, v VM) error {
	l := v.Config.limits()
	if l == (Limits{}) {
		if _, err := os.Lstat(filepath.Join(s.host.control, "oraos-vm@"+v.ID+".service.d")); err != nil {
			return nil
		}
	}
	return s.applyLimits(ctx, v.ID, l)
}
