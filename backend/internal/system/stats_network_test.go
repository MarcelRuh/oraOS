package system

import (
	"fmt"
	"os"
	"strings"
	"testing"
)

func BenchmarkContainerNetwork(b *testing.B) {
	dir := b.TempDir()
	s := Service{ProcRoot: dir}
	if err := os.Mkdir(dir+"/net", 0700); err != nil {
		b.Fatal(err)
	}
	var data strings.Builder
	const counts = ": 1000 2 0 0 0 0 0 0 3000 2 0 0 0 0 0 0\n"
	data.WriteString(" eth0" + counts)
	for i := range 100 {
		fmt.Fprintf(&data, "veth%04d%s", i, counts)
	}
	if err := os.WriteFile(dir+"/net/dev", []byte(data.String()), 0600); err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	for b.Loop() {
		if n := s.readNet(); len(n) != 1 || n["eth0"].tx != 3000 {
			b.Fatal(n)
		}
	}
}

func TestNetworkCounters(t *testing.T) {
	dir := t.TempDir()
	s := Service{ProcRoot: dir}
	write(t, dir, "net/dev", "    eth0: 123 0 0 0 0 0 0 0 456 1\n veth12: 8 0 0 0 0 0 0 0 9 2\n  br-lan: 4 0 0 0 0 0 0 0 5 0\n\teth1: 0 0 0 0 0 0 0 0 0\n eth2: 15 0\n eth3: -1 0 0 0 0 0 0 0 44\n")
	got := s.readNet()
	if len(got) != 2 || got["eth0"] != (netSample{rx: 123, tx: 456}) {
		t.Fatal(got)
	}
	if _, ok := got["eth1"]; !ok {
		t.Fatalf("missing zero counters: %v", got)
	}
}

func TestOnlyVisibleAddresses(t *testing.T) {
	if addrs := ifAddrs(nil); addrs != nil {
		t.Errorf("addresses without devices: %v", addrs)
	}
	if addrs := ifAddrs(map[string]netSample{"no-such-interface-in-test": {}}); len(addrs) != 0 {
		t.Errorf("unrelated device addresses: %v", addrs)
	}
}
