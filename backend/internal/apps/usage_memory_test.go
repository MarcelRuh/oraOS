package apps

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestUsageMemoryFallback(t *testing.T) {
	for _, tc := range []struct {
		name, parent, mem, pidGroup, rollup, want string
		estimated                                 bool
	}{
		{"systemd ohne Speichercontroller", "systemd", "0B / 0B", "", "Pss: 32 kB", "41984", true},
		{"cgroupfs ohne Messwert", "docker", "-- / --", "", "Pss: 32 kB", "41984", true},
		{"Docker hat Vorrang", "systemd", "8KiB / 1GiB", "", "Pss: 32 kB", "9216", false},
		{"Echte Null hat Vorrang", "systemd", "0B / 1GiB", "", "Pss: 32 kB", "1024", false},
		{"Keine Teilsumme bei Lesefehler", "systemd", "0B / 0B", "", "", "-", false},
		{"Keine fremde PID", "systemd", "0B / 0B", "-other", "Pss: 32 kB", "-", false},
		{"Kein RSS statt PSS", "systemd", "0B / 0B", "", "Rss: 42 kB", "-", false},
		{"Kein Überlauf", "systemd", "0B / 0B", "", "Pss: 9007199254740992 kB", "-", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			missing := testContainer{1, "oraos-foo", "running", "5.00%", tc.mem, "7"}
			e, docker := newUsageEnv(t, []testContainer{
				missing, {2, "oraos-foo", "running", "2.50%", "1KiB / 2GiB", "3"},
			}, "foo")
			write := func(name, data string) {
				t.Helper()
				path := e.s.hostPath(name)
				if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(path, []byte(data), 0600); err != nil {
					t.Fatal(err)
				}
			}
			cg := "/system.slice/docker-" + missing.id() + ".scope"
			if tc.parent == "docker" {
				cg = "/docker/" + missing.id()
			}
			write("/sys/fs/cgroup"+cg+"/cgroup.procs", "101\n101\n")
			write("/sys/fs/cgroup"+cg+"/child/cgroup.procs", "102\n")
			write("/proc/101/cgroup", "0::"+cg+"\n")
			write("/proc/101/smaps_rollup", "Rss: 55 kB\nPss:          8 kB\nPss_Anon: 6 kB\n")
			write("/proc/102/cgroup", "0::"+cg+"/child"+tc.pidGroup+"\n")
			if tc.rollup != "" {
				write("/proc/102/smaps_rollup", tc.rollup+"\n")
			}
			items, err := e.s.Usage(t.Context())
			if err != nil || len(items) != 1 {
				t.Fatalf("App-Messung: %v, %v", items, err)
			}
			u := items[0]
			got := "-"
			if u.MemoryBytes != nil {
				got = fmt.Sprint(*u.MemoryBytes)
			}
			if got != tc.want || u.MemoryEstimated != tc.estimated || u.CPUPercent == nil || *u.CPUPercent != 7.5 {
				t.Fatalf("RAM %s, geschätzt %t, CPU %v, erwartet %s, %t und 7.5", got, u.MemoryEstimated, u.CPUPercent, tc.want, tc.estimated)
			}
			if got := strings.Join(docker.calls, " "); got != "ps stats" {
				t.Errorf("unerwartete Docker-Aufrufe %s", got)
			}
		})
	}
}
