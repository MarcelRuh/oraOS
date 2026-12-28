package system

import (
	"bytes"
	"cmp"
	"context"
	"net/netip"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"oraos/internal/svc"
	"oraos/internal/sysexec"
)

type PeerRate struct {
	Address       string  `json:"address"`
	RxBytesPerSec float64 `json:"rxBytesPerSec"`
	TxBytesPerSec float64 `json:"txBytesPerSec"`
}
type PeerRates struct {
	Ready bool       `json:"ready"`
	Peers []PeerRate `json:"peers"`
}
type counters struct{ rx, tx uint64 }
type peerSocket struct {
	addr   netip.Addr
	cookie uint64
}
type peerMeter struct {
	mu     sync.Mutex
	at     time.Time
	last   map[peerSocket]counters
	cached PeerRates
}

// Nur bei aufgeklappter Karte. Ein Messpaar für alle Verwalter, keine Historie.
func (s *Service) PeerRates(ctx context.Context) (PeerRates, error) {
	if s.Dev {
		return PeerRates{true, []PeerRate{}}, nil
	}
	m := &s.peers
	m.mu.Lock()
	defer m.mu.Unlock()
	if time.Since(m.at) < 3*time.Second {
		return m.cached, nil
	}
	if s.Run == nil {
		return PeerRates{}, svc.Unavailable("peers_unavailable", "Netzwerkmessung nicht verfügbar.", nil)
	}
	result, err := s.Run.Run(ctx, sysexec.TCPStats())
	if err != nil {
		return PeerRates{}, svc.Unavailable("peers_unavailable", "Netzwerkmessung nicht verfügbar.", err)
	}
	return m.measure(time.Now(), result.Stdout), nil
}

func (m *peerMeter) measure(now time.Time, input []byte) PeerRates {
	dt := now.Sub(m.at).Seconds()
	out := PeerRates{dt > 0 && dt <= 15, []PeerRate{}}
	sums := map[netip.Addr]counters{}
	next := map[peerSocket]counters{}
	// ss -H -n -t -i -O -e state established: zwei Warteschlangen, lokale
	// Adresse, Gegenstelle, Socket-Cookie und TCP_INFO. Nur tatsächlich
	// bestätigte Bytes zählen. "send" und "pacing_rate" sind Schätzungen.
	for row := range bytes.Lines(input) {
		fields := strings.Fields(string(row))
		if len(fields) < 5 {
			continue
		}
		peer, err := netip.ParseAddrPort(fields[3])
		if err != nil {
			continue
		}
		addr := peer.Addr().Unmap()
		if !addr.IsPrivate() && !addr.IsLinkLocalUnicast() {
			continue
		}
		var cur counters
		var cookie uint64
		for _, f := range fields[4:] {
			k, v, _ := strings.Cut(f, ":")
			switch k {
			case "sk":
				cookie, err = strconv.ParseUint(v, 16, 64)
			case "bytes_acked":
				cur.tx, err = strconv.ParseUint(v, 10, 64)
			case "bytes_received":
				cur.rx, err = strconv.ParseUint(v, 10, 64)
			}
			if err != nil {
				break
			}
		}
		if cookie == 0 || err != nil {
			continue
		}
		key := peerSocket{addr, cookie}
		next[key] = cur
		old, ok := m.last[key]
		if !out.Ready || !ok || cur.rx < old.rx || cur.tx < old.tx || old == cur {
			continue
		}
		sum := sums[addr]
		sum.rx += cur.rx - old.rx
		sum.tx += cur.tx - old.tx
		sums[addr] = sum
	}
	for addr, c := range sums {
		out.Peers = append(out.Peers, PeerRate{addr.String(), float64(c.rx) / dt, float64(c.tx) / dt})
	}
	slices.SortFunc(out.Peers, func(a, b PeerRate) int {
		return cmp.Or(cmp.Compare(b.RxBytesPerSec+b.TxBytesPerSec, a.RxBytesPerSec+a.TxBytesPerSec), cmp.Compare(a.Address, b.Address))
	})
	m.at, m.last, m.cached = now, next, out
	return out
}
