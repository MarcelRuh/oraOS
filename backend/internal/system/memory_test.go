package system

import (
	"encoding/json"
	"fmt"
	"os"
	"reflect"
	"slices"
	"strings"
	"testing"
)

func BenchmarkMemoryPolling(b *testing.B) {
	root := b.TempDir()
	s := Service{ProcRoot: root}
	if err := os.MkdirAll(root+"/spl/kstat/zfs", 0700); err != nil {
		b.Fatal(err)
	}
	var mi, arc strings.Builder
	mi.WriteString("MemTotal: 8388608 kB\nMemFree: 102400 kB\nMemAvailable: 3145728 kB\n")
	arc.WriteString("hits 4 84492\nmisses 4 1527\n")
	for i := range 50 {
		if i == 12 {
			mi.WriteString("SwapTotal: 1048576 kB\nSwapFree: 524288 kB\n")
		}
		fmt.Fprintf(&mi, "Other%d:       1234 kB\n", i)
		if i == 20 {
			arc.WriteString("c_min 4 268435456\nc_max 4 4294967296\nsize 4 1073741824\n")
		}
		fmt.Fprintf(&arc, "other_hits_%d 4 1234\n", i)
	}
	for path, body := range map[string]string{"meminfo": mi.String(), "spl/kstat/zfs/arcstats": arc.String()} {
		if err := os.WriteFile(root+"/"+path, []byte(body), 0600); err != nil {
			b.Fatal(err)
		}
	}
	b.ReportAllocs()
	for b.Loop() {
		mi := s.meminfo()
		size := s.arc().size
		if mi["SwapFree"] != 524288*1024 || size != 1073741824 {
			b.Fatal("incomplete sample")
		}
	}
}

func TestARCStatsInterval(t *testing.T) {
	s, _, _, _ := newService(t)
	sampler := NewSampler(s)
	for _, tc := range []struct {
		name, input string
		want        *float64
	}{
		{"baseline", "hits 4 1000\nmisses 4 2", nil},
		{"one third", "misses 4 4\nhits 4 1001", new(33.3)},
		{"idle", "hits 4 1001\nmisses 4 4", nil},
		{"miss only", "hits 4 1001\nmisses 4 5", new(0.0)},
		{"hit only", "hits 4 1002\nmisses 4 5", new(100.0)},
		{"reset", "hits 4 0\nmisses 4 6", nil},
		{"zero baseline", "hits 4 3\nmisses 4 7", new(75.0)},
		{"bad", "hits 4 4\nmisses 4 x", nil},
		{"recovered", "hits 4 5\nmisses 4 10", nil},
		{"partial", "demand_data_hits 4 5\nmisses 4 12", nil},
		{"second reset", "hits 4 0\nmisses 4 0", nil},
		{"full width", "hits 4 18446744073709551615\nmisses 4 18446744073709551615", new(50.0)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			write(t, s.ProcRoot, "spl/kstat/zfs/arcstats", tc.input+"\nc_min 4 64\nc_max 4 768\nsize 4 1024\n")
			data, err := json.Marshal(sampler.Sample())
			if err != nil {
				t.Fatal(err)
			}
			var result map[string]any
			if err = json.Unmarshal(data, &result); err != nil {
				t.Fatal(err)
			}
			if result["zfsArcBytes"] != 1024.0 || result["zfsArcMaxBytes"] != 768.0 {
				t.Errorf("size/limit: %s", data)
			}
			v, ok := result["zfsArcHitPercent"]
			if (tc.want == nil && ok) || (tc.want != nil && v != *tc.want) {
				t.Errorf("interval: %s", data)
			}
		})
	}
}

func TestPressureARCHeadroom(t *testing.T) {
	root := t.TempDir()
	s := Service{ProcRoot: root, SysRoot: root}
	for _, tc := range []struct {
		name, avail, arc string
		want             uint64
	}{
		{"complete", "MemAvailable: 4 kB", "size 4 2048\nc_min 4 1024", 4608},
		{"no headroom", "MemAvailable: 0 kB", "size 4 2048\nc_min 4 1024", 0},
		{"no minimum", "MemAvailable: 4 kB", "size 4 2048", 4096},
		{"impossible size", "MemAvailable: 4 kB", "size 4 16384\nc_min 4 1024", 4096},
		{"no available", "", "size 4 2048\nc_min 4 1024", 0},
		{"invalid available", "MemAvailable: 12 kB", "size 4 2048\nc_min 4 1024", 0},
		{"overlapping", "MemAvailable: 7 kB", "size 4 2048\nc_min 4 1024", 7168},
	} {
		t.Run(tc.name, func(t *testing.T) {
			write(t, root, "meminfo", "MemTotal: 8 kB\n"+tc.avail+"\n")
			write(t, root, "spl/kstat/zfs/arcstats", tc.arc+"\n")
			if got := s.pressure().free; got != tc.want {
				t.Errorf("free %d, want %d", got, tc.want)
			}
		})
	}
}

func TestMeminfoFields(t *testing.T) {
	root := t.TempDir()
	s := Service{ProcRoot: root}
	write(t, root, "meminfo", "Other: 123 kB\nMemTotal: 18446744073709551615 kB\nSwapFree: 1 MB\nMemAvailable:\t123 kB\nSwapTotal: 0 kB\n")
	if got := s.meminfo(); !reflect.DeepEqual(got, map[string]uint64{"MemAvailable": 123 * 1024, "SwapTotal": 0}) {
		t.Errorf("%v", got)
	}
}

func TestARCUnderMemoryPressure(t *testing.T) {
	root := t.TempDir()
	s := Service{ProcRoot: root, SysRoot: root}
	write(t, root, "meminfo", "MemTotal: 4194304 kB\nMemAvailable: 131072 kB\n")
	write(t, root, "spl/kstat/zfs/arcstats", "size 4 1610612736\nc_min 4 536870912\nc_max 4 2147483648\n")
	opts := SaverOptions{MemoryMiB: 256, LoadPercent: 85, Temperature: 75}
	for _, tc := range []struct {
		name, psi string
		short     bool
	}{
		{"not supported", "", false},
		{"only some", "some avg10=12.41 avg60=4.21 total=123\nfull avg10=0.00 avg60=0.32 total=99", false},
		{"full", "some avg10=12.41 avg60=4.21 total=123\nfull avg10=0.05 avg60=0.00 total=99", true},
		{"different order", "full avg60=0.10 avg10=1.30 total=33", true},
		{"invalid", "full avg10=bad", false},
		{"recovered", "full avg10=0.00 avg60=0.12 total=53", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			write(t, root, "pressure/memory", tc.psi)
			p := s.pressure()
			blocked := slices.Contains(p.reasons(opts, 0), "memory")
			if blocked != tc.short || (s.Capacity().FreeBytes == 128<<20) != tc.short {
				t.Fatalf("free=%d blocked=%t", p.free, blocked)
			}
		})
	}
}
