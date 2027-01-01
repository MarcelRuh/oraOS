package system

import (
	"context"
	"encoding/json"
	"fmt"
	"testing"
	"time"

	"oraos/internal/events"
)

func TestStatsInvalidNumbers(t *testing.T) {
	s := Service{ProcRoot: t.TempDir(), SysRoot: t.TempDir()}
	write(t, s.ProcRoot, "loadavg", "NaN 1e500 0.9")
	write(t, s.SysRoot, "class/hwmon/hwmon0/temp1_input", "NaN")
	write(t, s.SysRoot, "class/thermal/thermal_zone0/temp", "+Inf")
	write(t, s.SysRoot, "class/thermal/thermal_zone1/temp", "42000")
	st := NewSampler(&s).Latest()
	if _, err := json.Marshal(st); err != nil {
		t.Fatal(err)
	}
	if st.Load[0] != 0 || st.Load[1] != 0 || st.Load[2] != 0.9 || len(st.Temps) != 1 || st.Temps[0].Celsius != 42 {
		t.Fatal(st)
	}
}

func TestStatsProcessorAfterDriveSensors(t *testing.T) {
	for _, source := range []string{"thermal", "hwmon"} {
		t.Run(source, func(t *testing.T) {
			s := Service{SysRoot: t.TempDir()}
			write(t, s.SysRoot, "class/hwmon/hwmon0/name", "drivetemp")
			for i := 1; i <= 16; i++ {
				write(t, s.SysRoot, fmt.Sprintf("class/hwmon/hwmon0/temp%d_input", i), "63000")
			}
			if source == "thermal" {
				write(t, s.SysRoot, "class/thermal/thermal_zone0/type", "cpu-thermal")
				write(t, s.SysRoot, "class/thermal/thermal_zone0/temp", "47500")
			} else {
				write(t, s.SysRoot, "class/hwmon/hwmon1/name", "k10temp")
				write(t, s.SysRoot, "class/hwmon/hwmon1/temp1_input", "47500")
			}
			temps := s.temps()
			if v := cpuTemp(temps); len(temps) != 16 || v == nil || *v != 47.5 {
				t.Fatal(temps)
			}
		})
	}
}

func TestStatsPublishReusesFreshSample(t *testing.T) {
	hub := events.New()
	ch, unsubscribe := hub.Subscribe(false)
	defer unsubscribe()
	now := time.Unix(100, 0).UTC()
	s := Service{ProcRoot: t.TempDir(), SysRoot: t.TempDir(), Events: hub, nowFn: func() time.Time { return now }}
	m := NewSampler(&s)
	before := m.Latest()
	now = now.Add(time.Millisecond)
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() { defer close(done); m.Run(ctx, 10*time.Millisecond, hub.Count) }()
	defer func() { cancel(); <-done }()
	select {
	case msg := <-ch:
		var st Stats
		if err := json.Unmarshal(msg.Data, &st); err != nil || !st.At.Equal(before.At) {
			t.Fatalf("Messzeit %v statt %v, Fehler %v", st.At, before.At, err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("Keine Statistik empfangen")
	}
}
