package system

import (
	"context"
	"os"
	"strconv"
	"strings"
	"time"

	"oraos/internal/sysexec"
)

// DCMI meldet auch Minimum, Maximum und Durchschnitt. Nur den
// Momentanwert einer aktiven Messung übernehmen.
func parseDCMI(output string) float64 {
	var active bool
	var watts float64
	for _, line := range strings.Split(output, "\n") {
		key, value, ok := strings.Cut(strings.ToLower(line), ":")
		if !ok {
			continue
		}
		fields := strings.Fields(value)
		switch strings.Join(strings.Fields(key), " ") {
		case "power reading state is":
			active = len(fields) == 1 && fields[0] == "activated"
		case "instantaneous power reading":
			if len(fields) != 2 || (fields[1] != "watts" && fields[1] != "w") {
				continue
			}
			value, err := strconv.ParseFloat(fields[0], 64)
			if err == nil && value >= 0.05 && value < 100000 {
				watts = value
			}
		}
	}
	if !active {
		return 0
	}
	return watts
}

type dcmiCache struct {
	present bool
	at      time.Time
	watts   float64
}

func (c dcmiCache) add(sensors []PowerSensor, now time.Time) []PowerSensor {
	if !c.present {
		return sensors
	}
	watts := c.watts
	if now.Before(c.at) || now.Sub(c.at) > 40*time.Second {
		watts = 0
	}
	return append(sensors, powerSensor("system", "IPMI / DCMI", watts))
}

// Der optionale lokale Managementcontroller darf den Live-Takt
// auch bei einem Timeout nicht blockieren.
func (m *Sampler) startDCMI(ctx context.Context) {
	if m.S.Dev || m.S.Run == nil || m.S.sys("") != "/sys" {
		return
	}
	for _, path := range []string{"/dev/ipmi0", "/dev/ipmi/0", "/dev/ipmidev/0"} {
		info, err := os.Stat(path)
		if err != nil || info.Mode()&os.ModeCharDevice == 0 {
			continue
		}
		m.mu.Lock()
		m.dcmi.present = true
		m.mu.Unlock()
		if _, err := os.Stat("/usr/bin/ipmitool"); err != nil {
			return
		}
		go m.pollDCMI(ctx, func(ctx context.Context) (string, error) {
			result, err := m.S.Run.Run(ctx, sysexec.DCMIPower())
			return string(result.Stdout), err
		})
		return
	}
}

func (m *Sampler) pollDCMI(ctx context.Context, read func(context.Context) (string, error)) {
	for ctx.Err() == nil {
		sub, cancel := context.WithTimeout(ctx, 4*time.Second)
		data, err := read(sub)
		cancel()
		if ctx.Err() != nil {
			return
		}
		var watts float64
		if err == nil {
			watts = parseDCMI(data)
		}
		m.mu.Lock()
		m.dcmi = dcmiCache{present: true, at: time.Now(), watts: watts}
		m.mu.Unlock()
		delay := 20 * time.Second
		if watts == 0 {
			delay = 5 * time.Minute
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(delay):
		}
	}
}
