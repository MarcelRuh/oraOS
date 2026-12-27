package apps

import (
	"context"
	"encoding/json"
	"math"
	"strings"
	"sync"
	"time"

	"oraos/internal/svc"
	"oraos/internal/sysexec"
)

type downloadKey struct{}
type download struct {
	Received int64   `json:"received"`
	Total    int64   `json:"total"`
	Speed    float64 `json:"bytesPerSecond,omitempty"`
	ETA      int64   `json:"etaSeconds,omitempty"`
}
type downloadMeter struct {
	mu       sync.Mutex
	layers   map[string]download
	last     time.Time
	prev     download
	fraction float64
	emit     func(float64, download)
}

// Summiere eindeutige Schichten. Extrahieren zählt nicht noch einmal.
// Die Zahl der Schichten kann im Laufe des Downloads wachsen.
func (m *downloadMeter) layer(id string, current, total int64, done bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if id == "" || len(id) > 256 {
		return
	}
	l, known := m.layers[id]
	if !known && len(m.layers) >= 4096 {
		return
	}
	if done {
		if !known || l.Received == l.Total {
			return
		}
		current, total = l.Total, l.Total
	}
	if total <= 0 || total > 1<<42 || current < 0 || current > total {
		return
	}
	if m.layers == nil {
		m.layers = map[string]download{}
	}
	m.layers[id] = download{Received: max(l.Received, current), Total: max(l.Total, total)}
	now := time.Now()
	elapsed := now.Sub(m.last).Seconds()
	if elapsed < 0.6 && (current < total || m.prev.Received == m.prev.Total) {
		return
	}
	var d download
	for _, l := range m.layers {
		d.Received += l.Received
		d.Total += l.Total
	}
	// Compose meldet kleine Schichten oft gleich als vollständig, bevor
	// große bekannt sind. Erst eine offene Schicht erlaubt eine Schätzung.
	if d.Received == d.Total {
		if m.prev.Received == m.prev.Total {
			return
		}
		m.prev, m.last = d, now
		m.emit(m.fraction, d)
		return
	}
	if elapsed < 0.6 {
		return
	}
	if !m.last.IsZero() && d.Received > m.prev.Received {
		d.Speed = float64(d.Received-m.prev.Received) / elapsed
		if m.prev.Speed > 0 {
			d.Speed = (m.prev.Speed + d.Speed) / 2
		}
		d.ETA = int64(math.Ceil(float64(d.Total-d.Received) / d.Speed))
	}
	m.last, m.prev = now, d
	m.fraction = max(m.fraction, 0.25+0.55*float64(d.Received)/float64(d.Total))
	m.emit(m.fraction, d)
}

func (s *Service) downloadContext(ctx context.Context, id, job string) context.Context {
	m := &downloadMeter{emit: func(p float64, d download) {
		raw, _ := json.Marshal(map[string]any{"appId": id, "download": d})
		msg := "App wird heruntergeladen …"
		if d.Received == d.Total {
			msg = "App wird entpackt …"
		}
		if err := s.Store.InstallProgress(ctx, job, p, msg, raw); err == nil {
			s.notifyJob(job)
		}
	}}
	return context.WithValue(ctx, downloadKey{}, m)
}

func (s *Service) pull(ctx context.Context, op string, p sysexec.ComposeProject, quiet sysexec.Cmd) error {
	m, _ := ctx.Value(downloadKey{}).(*downloadMeter)
	if _, real := s.Run.(*sysexec.Exec); real && m != nil {
		for _, builder := range []func(sysexec.ComposeProject) (sysexec.Cmd, error){sysexec.ComposePullProgress, sysexec.ComposePullPlain} {
			cmd, err := builder(p)
			if err != nil {
				return err
			}
			res, err := svc.Do(sysexec.WithLayerProgress(ctx, m.layer), s.Run, op, cmd)
			msg := strings.ToLower(string(res.Stderr))
			if err == nil || !strings.Contains(msg, "progress") || !(strings.Contains(msg, "unknown flag") || strings.Contains(msg, "invalid") || strings.Contains(msg, "unsupported")) {
				return err
			}
		}
	}
	_, err := svc.Do(ctx, s.Run, op, quiet)
	return err
}
