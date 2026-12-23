package vms

import (
	"context"
	"errors"
	"log/slog"
	"os"
	"sort"
	"time"

	"oraos/internal/svc"
)

// /run wird beim Booten geleert. Der Marker liegt absichtlich außerhalb
// des RuntimeDirectory von orad, damit ein Update keine Gäste neu startet.
func (s *Service) Autostart(ctx context.Context) {
	if s.dev {
		return
	}
	go s.releaseAllLive(ctx)
	queue, err := s.bootQueue("/run/oraos-vm-autostart")
	if err != nil {
		slog.Warn("VM-Autostart nicht vorbereitet", "err", err)
		return
	}
	if len(queue) == 0 {
		return
	}
	go func() {
		for _, v := range queue {
			select {
			case <-ctx.Done():
				return
			case <-time.After(time.Duration(v.StartDelay) * time.Second):
			}
			if err := s.action(ctx, svc.System, v.ID, Request{Action: "start"}, true); err != nil {
				slog.Warn("Automatischer VM-Start fehlgeschlagen", "id", v.ID, "err", err)
			}
		}
	}()
}

func (s *Service) bootQueue(marker string) ([]VM, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.probe().Available {
		return nil, nil
	}
	all, err := s.inventory()
	if err != nil {
		return nil, err
	}
	f, err := os.OpenFile(marker, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if errors.Is(err, os.ErrExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if err := f.Close(); err != nil {
		return nil, err
	}
	s.pending = make(map[string]Config)
	var queue []VM
	for _, v := range all {
		if !v.Autostart || v.broken || v.StartDelay < 0 || v.StartDelay > 600 {
			continue
		}
		queue = append(queue, v)
		s.pending[v.ID] = v.Config
	}
	// inventory liefert bei gleicher Priorität bereits die Namensreihenfolge.
	sort.SliceStable(queue, func(i, j int) bool { return queue[i].StartOrder < queue[j].StartOrder })
	return queue, nil
}
