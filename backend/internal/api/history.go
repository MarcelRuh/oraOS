package api

import (
	"context"
	"net/http"
	"strconv"
	"time"

	"oraos/internal/svc"
	"oraos/internal/system"
)

func (s *Server) handleHistory(w http.ResponseWriter, r *http.Request) {
	if s.System == nil || s.System.History == nil {
		unavailable(w)
		return
	}
	q := r.URL.Query()
	days, err := strconv.Atoi(q.Get("days"))
	if err != nil || (days != 1 && days != 7 && days != 30) {
		s.writeErr(w, r, svc.Bad("days", "Wähle einen Tag, eine Woche oder 30 Tage."))
		return
	}
	src := q.Get("source")
	if src == "" {
		src = "host"
	}
	v, err := s.System.History.Series(r.Context(), s.Now(), days, src)
	if err != nil {
		s.writeErr(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, v)
}

func ramBytes[T int64 | uint64](b *T) *float64 {
	if b == nil {
		return nil
	}
	f := float64(*b)
	return &f
}
func (s *Server) recordUsage(ctx context.Context) {
	ctx, cancel := context.WithTimeout(ctx, 45*time.Second)
	defer cancel()
	st := s.Sampler.Latest()
	values := []system.Measurement{system.HostMeasurement(st)}
	// Die vorhandenen Sampler teilen Messungen mit dem Aufgabenmanager.
	if s.Apps != nil {
		apps, err := s.Apps.Usage(ctx)
		if err == nil {
			for _, a := range apps {
				values = append(values, system.Measurement{Source: "app:" + a.ID, Name: a.Name, CPU: a.CPUPercent, RAM: ramBytes(a.MemoryBytes)})
			}
		}
	}
	if s.VMs != nil {
		list, err := s.VMs.HistorySample(ctx)
		if err == nil {
			for _, v := range list.Items {
				m := system.Measurement{Source: "vm:" + v.ID, Name: v.Name}
				if v.Usage != nil {
					m.CPU = v.Usage.CPUPercent
					m.RAM = ramBytes(v.Usage.MemoryBytes)
				}
				values = append(values, m)
			}
		}
	}
	if err := s.System.History.Record(ctx, st.At, values); err != nil && ctx.Err() == nil {
		s.log.Warn("Statistik nicht gespeichert", "err", err)
	}
}

func (s *Server) RunHistory(ctx context.Context) {
	if s.System.History == nil {
		return
	}
	defer s.System.History.Close()
	// Ersten Messpunkt erst nach der CPU-Basismessung erfassen.
	t := time.NewTimer(5 * time.Second)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			s.recordUsage(ctx)
			t.Reset(time.Until(time.Now().Truncate(5 * time.Minute).Add(5 * time.Minute)))
		}
	}
}
