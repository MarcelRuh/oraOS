package system

import (
	"oraos/internal/sysexec"
	"testing"
	"time"
)

func TestPeerRates(t *testing.T) {
	if cmd := sysexec.TCPStats(); cmd.Class() != sysexec.ReadOnly || cmd.HasStdin() {
		t.Fatal(cmd)
	}
	now := time.Now()
	var m peerMeter
	first := []byte("0 0 10.1.1.1:445 10.1.1.3:123 sk:3 bytes_received:1000000\n0 0 [::ffff:10.1.1.1]:443 [::ffff:10.1.1.3]:456 sk:5 bytes_acked:4\n0 0 [fd00::1]:443 [fd00::2]:345 sk:41\n0 0 10.1.1.1:443 10.1.1.9:32 sk:1 bytes_acked:8\n")
	extra := "0 0 127.0.0.1:123 127.0.0.1:12 sk:a\n0 0 10.1.1.1:443 198.51.100.1:923 sk:b\n"
	if m.measure(now, append(first, extra...)).Ready || len(m.last) != 4 {
		t.Fatal("wrong hosts or cold start")
	}
	second := []byte("0 0 10.1.1.1:445 10.1.1.3:123 sk:3 bytes_received:1004000\n0 0 [::ffff:10.1.1.1]:443 [::ffff:10.1.1.3]:456 sk:5 bytes_received:500 bytes_acked:204\n0 0 [fd00::1]:443 [fd00::2]:345 sk:41 bytes_acked:200\n0 0 10.1.1.1:443 10.1.1.9:32 sk:1 bytes_acked:1\n0 0 10.1.1.1:123 10.1.1.2:312 sk:22 bytes_received:88000\n")
	out := m.measure(now.Add(5*time.Second), second)
	if !out.Ready || len(out.Peers) != 2 || out.Peers[0] != (PeerRate{"10.1.1.3", 900, 40}) || out.Peers[1] != (PeerRate{"fd00::2", 0, 40}) {
		t.Fatalf("%+v", out)
	}
	if m.measure(now.Add(time.Minute), second).Ready {
		t.Fatal("stale")
	}
}
