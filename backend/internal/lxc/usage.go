package lxc

import (
	"context"
	"errors"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"oraos/internal/svc"
)

// Usage enthält nur die Angaben für Home und den Aufgabenmanager.
// Fehlende Zähler (auch bei gestoppten Containern) sind keine Nullen.
type Usage struct {
	Name        string   `json:"name"`
	Template    string   `json:"template"`
	Running     bool     `json:"running"`
	State       string   `json:"state"`
	CPUPercent  *float64 `json:"cpuPercent,omitempty"`
	CPUPending  bool     `json:"cpuPending,omitempty"`
	MemoryBytes *int64   `json:"memoryBytes,omitempty"`
	ReadBytes   *uint64  `json:"readBytes,omitempty"`
	WriteBytes  *uint64  `json:"writeBytes,omitempty"`
	RxBytes     *int64   `json:"rxBytes,omitempty"`
	TxBytes     *int64   `json:"txBytes,omitempty"`
}

type cpuSample struct {
	uuid    string
	pid     int
	at      time.Time
	nanos   int64
	percent *float64
}

type cpuSampler struct {
	mu   sync.Mutex
	last map[string]cpuSample
}

const liveGap = 30 * time.Second

// Alle Live-Ansichten teilen die Basismessung. Für den Verlauf bleibt
// unabhängig davon das Intervall zwischen zwei Fünf-Minuten-Proben erhalten.
func (s *cpuSampler) measure(all []instance, now time.Time, maxGap time.Duration) map[string]cpuSample {
	s.mu.Lock()
	defer s.mu.Unlock()
	next := make(map[string]cpuSample, len(all))
	for _, x := range all {
		counter := x.State.CPU.Usage
		if x.Status != "Running" || counter == nil || *counter < 0 {
			continue
		}
		n := cpuSample{uuid: x.Config["volatile.uuid"], pid: x.State.PID, at: now, nanos: *counter}
		old, ok := s.last[x.Name]
		dt := now.Sub(old.at)
		if ok && old.uuid == n.uuid && old.pid == n.pid && n.nanos >= old.nanos && dt <= maxGap {
			if dt < time.Second {
				n = old
			} else {
				percent := 100 * float64(n.nanos-old.nanos) / float64(dt)
				n.percent = &percent
			}
		}
		next[x.Name] = n
	}
	s.last = next
	return next
}

func (s *Service) usage(all []instance, now time.Time) []Container {
	cpus := s.liveCPU.measure(all, now, liveGap)
	out := make([]Container, 0, len(all))
	for _, x := range all {
		c := x.view()
		if c.Running {
			n, ok := cpus[c.Name]
			c.CPUUnavailable = !ok
			c.CPUPending = ok && n.percent == nil
			if n.percent != nil {
				c.CPU = *n.percent
			}
		}
		out = append(out, c)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

func (s *Service) Usage(ctx context.Context) ([]Usage, error) {
	return s.readUsage(ctx, &s.liveCPU, liveGap, true)
}

func (s *Service) HistorySample(ctx context.Context) ([]Usage, error) {
	return s.readUsage(ctx, &s.historyCPU, 6*time.Minute, false)
}

// Kein Auflisten von Sicherungen, Images, Host-Netzen und ZFS-Pools im Messtakt.
func (s *Service) readUsage(ctx context.Context, sampler *cpuSampler, gap time.Duration, counters bool) ([]Usage, error) {
	if s.dev {
		return []Usage{}, nil
	}
	ctx, cancel := context.WithTimeout(ctx, 12*time.Second)
	defer cancel()
	if err := s.project(ctx, false); err != nil {
		if errors.Is(err, missing) {
			return []Usage{}, nil
		}
		return nil, svc.Unavailable("lxc_usage", "LXC-Verbrauch nicht abrufbar. Prüfe den Incus-Dienst und das oraOS-Projekt.", err)
	}
	all, err := s.instances(ctx)
	if err != nil {
		return nil, svc.Unavailable("lxc_usage", "Der LXC-Verbrauch konnte nicht abgerufen werden.", err)
	}
	cpus := sampler.measure(all, time.Now(), gap)
	out := make([]Usage, 0, len(all))
	for _, x := range all {
		u := Usage{Name: x.Name, Template: x.Config["user.oraos.template"], State: x.Status, Running: x.Status == "Running"}
		if u.Running {
			n, ok := cpus[x.Name]
			u.CPUPercent = n.percent
			u.CPUPending = ok && n.percent == nil
			if ram := x.State.Memory.Usage; ram != nil && *ram >= 0 {
				u.MemoryBytes = ram
			}
			if counters {
				u.RxBytes, u.TxBytes = x.networkBytes()
				u.ReadBytes, u.WriteBytes = x.diskBytes()
			}
		}
		out = append(out, u)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, nil
}

// Im Heimnetz hat der Gast neben eth0 noch lan0. Nur die von oraOS
// eingerichteten Karten zählen, kein Loopback oder gastinternes Netzwerk.
func (x instance) networkBytes() (*int64, *int64) {
	var rx, tx int64
	for _, name := range []string{"eth0", "lan0"} {
		if name == "lan0" && x.Devices[name]["nictype"] != "routed" {
			continue
		}
		c := x.State.Network[name].Counters
		if c.Rx == nil || c.Tx == nil || *c.Rx < 0 || *c.Tx < 0 || *c.Rx > math.MaxInt64-rx || *c.Tx > math.MaxInt64-tx {
			return nil, nil
		}
		rx += *c.Rx
		tx += *c.Tx
	}
	return &rx, &tx
}

// Die Payload-Gruppe enthält auch beendete Prozesse und Untergruppen.
// Ohne Block-I/O-Zähler (z. B. auf ZFS) ist der Verbrauch unbekannt.
func (x instance) diskBytes() (*uint64, *uint64) {
	if !nameRE.MatchString(x.Name) {
		return nil, nil
	}
	data, err := os.ReadFile(filepath.Join("/sys/fs/cgroup", "lxc.payload."+project+"_"+x.Name, "io.stat"))
	if err != nil {
		return nil, nil
	}
	return ioBytes(string(data))
}

func ioBytes(data string) (*uint64, *uint64) {
	var read, write uint64
	if strings.TrimSpace(data) == "" {
		return nil, nil
	}
	for line := range strings.SplitSeq(strings.TrimSpace(data), "\n") {
		var haveRead, haveWrite bool
		for field := range strings.FieldsSeq(line) {
			key, value, _ := strings.Cut(field, "=")
			if key != "rbytes" && key != "wbytes" {
				continue
			}
			n, err := strconv.ParseUint(value, 10, 64)
			if err != nil {
				return nil, nil
			}
			if key == "rbytes" {
				if haveRead || n > math.MaxUint64-read {
					return nil, nil
				}
				read += n
				haveRead = true
			} else {
				if haveWrite || n > math.MaxUint64-write {
					return nil, nil
				}
				write += n
				haveWrite = true
			}
		}
		if !haveRead || !haveWrite {
			return nil, nil
		}
	}
	return &read, &write
}
