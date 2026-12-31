package system

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"testing/synctest"
	"time"

	"oraos/internal/disks"
	"oraos/internal/fakesys"
	"oraos/internal/sysexec"
)

func TestARCLimit(t *testing.T) {
	const tb, gib = 1_000_000_000_000, 1 << 30
	for _, tt := range []struct {
		name                    string
		raw, ram, minimum, want uint64
	}{
		{"4x4 TB RAIDZ1 einschließlich Parität", 4 * 4_000_787_030_016, 67157037056, 2098657408, 16 * gib},
		{"Partitionen knapp unter 4 TB", 4 * (4*tb - 10_000_000), 64 * gib, 2 * gib, 16 * gib},
		{"kleiner Pool", 250_000_000_000, 8 * gib, gib / 4, gib},
		{"kleiner Pool mit hohem ARC-Minimum", tb, 128 * gib, 4 * gib, 5 * gib},
		{"höchstens halber RAM", 16 * tb, 8 * gib, gib / 4, 4 * gib},
		{"wenig RAM", 16 * tb, gib, gib / 8, gib / 2},
		{"kein Pool", 0, 64 * gib, 2 * gib, 0},
		{"kein RAM-Wert", 16 * tb, 0, gib, 0},
		{"kein ARC-Minimum", 16 * tb, 64 * gib, 0, 0},
		{"kein Spielraum", 16 * tb, 8 * gib, 4 * gib, 0},
		{"kein Überlauf", ^uint64(0), 64 * gib, gib, 32 * gib},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if got := arcLimit(tt.raw, tt.ram, tt.minimum); got != tt.want {
				t.Fatalf("Grenze %d, erwartet %d", got, tt.want)
			}
		})
	}
}

// Nachbau von procfs, sysfs und /run. Der echte ZFS-Treiber bleibt unberührt.
func arcFixture(t *testing.T) (*Service, string) {
	t.Helper()
	root := t.TempDir()
	s := &Service{SysRoot: filepath.Join(root, "sys"), ProcRoot: filepath.Join(root, "proc")}
	write(t, s.SysRoot, arcParameter, "0\n")
	write(t, s.ProcRoot, "meminfo", "MemTotal: 65583044 kB\n")
	write(t, s.ProcRoot, "spl/kstat/zfs/arcstats", "c_min 4 2098657408\nc_max 4 66083295232\nsize 4 60600000000\n")
	return s, filepath.Join(root, "arc-max")
}

func TestARCFromRAIDZ(t *testing.T) {
	// Vier 4-TB-Platten neben einer unabhängigen Systemplatte.
	ds := []*fakesys.Disk{fakesys.New().Disk("/dev/sda")}
	var ids []sysexec.ByID
	for i := 1; i <= 4; i++ {
		d := &fakesys.Disk{Kernel: fmt.Sprintf("/dev/sd%c", 'a'+i), MajMin: fmt.Sprintf("8:%d", 16*i), Serial: fmt.Sprintf("ARC%04d", i), Model: "WD40", Size: fakesys.Size4TB}
		ds = append(ds, d)
		ids = append(ids, sysexec.ByID(d.ByID()))
	}
	fake := fakesys.NewWith(ds...)
	cmd, err := sysexec.ZpoolCreate("tank", []sysexec.Vdev{{Kind: sysexec.VdevRaidZ1, Disks: ids}}, sysexec.CreateOptions{Ashift: 12})
	if err != nil {
		t.Fatal(err)
	}
	ctx := sysexec.WithPermit(t.Context(), sysexec.Permit{PlanID: "fake", Check: func(context.Context, sysexec.Cmd) error { return nil }})
	if _, err := fake.Run(ctx, cmd); err != nil {
		t.Fatal(err)
	}
	s, marker := arcFixture(t)
	got, err := s.adjustARC(t.Context(), fake.Scanner(false).Identify, marker)
	if err != nil || got != 16<<30 || readTrim(s.sys(arcParameter)) != "17179869184" || readTrim(marker) != "17179869184" {
		t.Fatalf("4×4 TB → %d, err=%v", got, err)
	}
	if size, _, _ := s.arc(); size != 60600000000 {
		t.Fatal("Tatsächliche Belegung muss unabhängig von der Grenze bleiben")
	}
}

func TestARCReconfigure(t *testing.T) {
	s, marker := arcFixture(t)
	inv := &disks.Inventory{ZFSAvailable: true, ZFSDataBytes: 16e12}
	scans := 0
	identify := func(context.Context) (*disks.Inventory, error) { scans++; return inv, nil }
	apply := func(want uint64, active uint64) {
		t.Helper()
		got, err := s.adjustARC(t.Context(), identify, marker)
		if got != want || err != nil || readTrim(s.sys(arcParameter)) != strconv.FormatUint(active, 10) {
			t.Fatalf("Änderung %d statt %d, Parameter %s, err=%v", got, want, readTrim(s.sys(arcParameter)), err)
		}
		// Bestätigung des effektiven Werts im simulierten Kernel.
		write(t, s.ProcRoot, "spl/kstat/zfs/arcstats", fmt.Sprintf("c_min 4 2098657408\nc_max 4 %d\nsize 4 60600000000\n", active))
	}
	apply(16<<30, 16<<30)
	apply(0, 16<<30)
	s = &Service{SysRoot: s.SysRoot, ProcRoot: s.ProcRoot}
	inv.ZFSDataBytes = 24e12
	apply(24<<30, 24<<30)
	inv.ZFSDataBytes = 0
	apply(0, 24<<30)
	inv.ZFSDataBytes = 8e12
	apply(8<<30, 8<<30)
	// Eine manuelle Grenze hat auch dann Vorrang, wenn sie höher ist.
	write(t, s.SysRoot, arcParameter, "21474836480\n")
	before := scans
	apply(0, 20<<30)
	if _, err := os.Stat(marker); !os.IsNotExist(err) || scans != before {
		t.Fatal("Manuelle Grenze nicht erkannt")
	}
	// Ohne Vermerk gilt auch der frühere Wert als manuell gesetzt.
	write(t, s.SysRoot, arcParameter, "8589934592\n")
	inv.ZFSDataBytes = 16e12
	apply(0, 8<<30)
}

func TestARCGuards(t *testing.T) {
	for _, name := range []string{"dev", "container", "failClosed", "kein ZFS", "kein Modul", "min fehlt", "RAM fehlt", "kleinere Grenze", "manuell während Scan", "abgebrochen"} {
		t.Run(name, func(t *testing.T) {
			s, marker := arcFixture(t)
			inv := &disks.Inventory{ZFSAvailable: true, ZFSDataBytes: 16e12}
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			want := "0"
			switch name {
			case "dev":
				s.Dev = true
			case "container":
				inv.Container = "lxc"
			case "failClosed":
				inv.FailClosed = true
			case "kein ZFS":
				inv.ZFSAvailable = false
			case "kein Modul":
				if err := os.Remove(s.sys(arcParameter)); err != nil {
					t.Fatal(err)
				}
				want = ""
			case "min fehlt":
				write(t, s.ProcRoot, "spl/kstat/zfs/arcstats", "c_max 4 66083295232\n")
			case "RAM fehlt":
				write(t, s.ProcRoot, "meminfo", "")
			case "kleinere Grenze":
				write(t, s.ProcRoot, "spl/kstat/zfs/arcstats", "c_min 4 2098657408\nc_max 4 4294967296\n")
			}
			got, err := s.adjustARC(ctx, func(context.Context) (*disks.Inventory, error) {
				switch name {
				case "dev", "kein Modul":
					t.Fatal("unnötige Inventur")
				case "manuell während Scan":
					want = "4294967296"
					write(t, s.SysRoot, arcParameter, want)
				case "abgebrochen":
					cancel()
				}
				return inv, nil
			}, marker)
			if err != nil || got != 0 || readTrim(s.sys(arcParameter)) != want || readTrim(marker) != "" {
				t.Fatalf("%v: %d, %v", name, got, err)
			}
		})
	}
}

func TestARCEvents(t *testing.T) {
	s, _ := arcFixture(t)
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		changes := make(chan struct{}, 1)
		calls := 0
		go s.RunARC(ctx, func(context.Context) (*disks.Inventory, error) {
			calls++
			return &disks.Inventory{}, nil
		}, changes)
		time.Sleep(time.Second)
		synctest.Wait()
		if calls != 1 {
			t.Fatal("beim Start", calls)
		}
		for range 4 {
			changes <- struct{}{}
			time.Sleep(100 * time.Millisecond)
		}
		time.Sleep(10 * time.Minute)
		synctest.Wait()
		if calls != 2 {
			t.Fatal("nach Ereignissen", calls)
		}
	})
}
