package api

import (
	"context"
	"net/http"
	"net/url"
	"strconv"
	"time"

	"oraos/internal/apps"
	"oraos/internal/svc"
	"oraos/internal/system"
)

func powerQuery(r *http.Request) (days int, scope string, ok bool) {
	q, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil || len(q["days"]) > 1 || len(q["scope"]) > 1 {
		return 0, "", false
	}
	days = 1
	if q.Has("days") {
		switch q.Get("days") {
		case "1":
			days = 1
		case "7":
			days = 7
		case "30":
			days = 30
		default:
			return 0, "", false
		}
	}
	if q.Has("scope") {
		scope = q.Get("scope")
		switch scope {
		case "system", "platform", "cpu":
		default:
			return 0, "", false
		}
	}
	return days, scope, true
}

func (s *Server) handlePowerHistory(w http.ResponseWriter, r *http.Request) {
	if s.System == nil || s.System.History == nil {
		unavailable(w)
		return
	}
	days, scope, ok := powerQuery(r)
	if !ok {
		s.writeErr(w, r, svc.Bad("power_query", "Wähle einen gültigen Messbereich und Zeitraum."))
		return
	}
	loc, err := time.LoadLocation(s.System.Timezone(r.Context()))
	if err != nil {
		loc = time.Local
	}
	series, err := s.System.History.PowerHistory(r.Context(), s.Now().In(loc), days, scope)
	if err != nil {
		s.writeErr(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, series)
}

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
	// Auch bei langsamen Diensten Zeit für das Speichern der übrigen Quellen lassen.
	sampleCtx, stop := context.WithTimeout(ctx, 40*time.Second)
	defer stop()
	// Der Cache kann noch aus dem vorigen Fünf-Minuten-Intervall stammen.
	// Alle Quellen gehören zum Zeitpunkt dieses Durchlaufs.
	at := s.Now()
	st := s.Sampler.Latest()
	values := []system.Measurement{system.HostMeasurement(st)}
	// Apps teilen die Messung mit dem Aufgabenmanager. VMs und LXC erfassen eigene Intervalle.
	if s.Apps != nil {
		apps, err := s.Apps.Usage(sampleCtx)
		if err == nil {
			for _, a := range apps {
				values = append(values, system.Measurement{Source: "app:" + a.ID, Name: a.Name, CPU: a.CPUPercent, RAM: ramBytes(a.MemoryBytes)})
			}
		}
	}
	if s.VMs != nil {
		list, err := s.VMs.HistorySample(sampleCtx)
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
	if s.LXC != nil {
		if items, err := s.LXC.HistorySample(sampleCtx); err == nil {
			for _, c := range items {
				values = append(values, system.Measurement{
					Source: "lxc:" + c.Name, Name: c.Name, CPU: c.CPUPercent, RAM: ramBytes(c.MemoryBytes),
				})
			}
		}
	}
	if err := s.System.History.Record(ctx, at, values); err != nil && ctx.Err() == nil {
		s.log.Warn("Statistik nicht gespeichert", "err", err)
	}
}

func (s *Server) RunHistory(ctx context.Context) {
	if s.System.History == nil {
		return
	}
	defer s.System.History.Close()
	s.Sampler.SetPowerHistory(s.System.History)
	defer s.Sampler.SetPowerHistory(nil)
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

func (s *Server) handleAppMetrics(w http.ResponseWriter, r *http.Request) {
	if !s.appsReady(w) {
		return
	}
	id := r.PathValue("id")
	v, err := s.Apps.Metrics(r.Context(), id)
	if err != nil {
		s.writeErr(w, r, err)
		return
	}
	var summary system.UsageSummary
	if s.System != nil && s.System.History != nil {
		summary, err = s.System.History.Summary(r.Context(), s.Now(), "app:"+id)
		if err != nil {
			s.writeErr(w, r, err)
			return
		}
	}
	writeJSON(w, http.StatusOK, struct {
		apps.Metrics
		system.UsageSummary
	}{v, summary})
}

func (s *Server) handlePi(w http.ResponseWriter, r *http.Request) {
	if s.System == nil {
		unavailable(w)
		return
	}
	writeJSON(w, http.StatusOK, s.System.PiStatus())
}
