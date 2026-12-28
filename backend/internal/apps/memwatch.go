package apps

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"strings"
	"sync"
	"time"
)

const (
	memInterval = 5 * time.Minute
	memSamples  = 72 // 6 Stunden
	// Nach dem Start füllen Apps ihre Zwischenspeicher; das ist kein Anstieg.
	memWarmup = 6
	memNeeded = 24 // mindestens 2 Stunden Beobachtung
	memGrowth = 256 << 20
)

// MemoryGrowth beschreibt einen ungewöhnlichen, anhaltenden RAM-Anstieg.
type MemoryGrowth struct {
	Samples      int     `json:"samples"`
	PeakBytes    int64   `json:"peakBytes"`
	BytesPerHour float64 `json:"bytesPerHour"`
	FromBytes    int64   `json:"fromBytes"`
	ToBytes      int64   `json:"toBytes"`
	Since        int64   `json:"since"`
}

type memTrack struct {
	identity string
	skip     int
	at       []int64
	bytes    []int64
	noticed  int64 // Stand der letzten Meldung
	growth   *MemoryGrowth
}

type memWatch struct {
	mu   sync.Mutex
	last time.Time
	apps map[string]*memTrack
}

type memNotice struct {
	id string
	g  MemoryGrowth
}

// feed übernimmt höchstens alle fünf Minuten eine ohnehin vorhandene Messung.
// Es löst nie selbst eine Docker-Abfrage aus.
func (w *memWatch) feed(now time.Time, snap usageSnapshot) (notices []memNotice) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if d := now.Sub(w.last); d >= 0 && d < memInterval-15*time.Second {
		return nil
	} else if d < 0 || d > 4*memInterval {
		w.apps = nil // Lücke oder Zeitsprung: neu beobachten.
	}
	w.last = now
	if w.apps == nil {
		w.apps = map[string]*memTrack{}
	}
	maps.DeleteFunc(w.apps, func(id string, _ *memTrack) bool { _, ok := snap[id]; return !ok })
	for id, m := range snap {
		identity := strings.Join(m.runningIDs, ",")
		t := w.apps[id]
		if t == nil || t.identity != identity {
			t = &memTrack{identity: identity, skip: memWarmup}
			w.apps[id] = t
		}
		if len(t.at) > 0 && now.Unix()-t.at[len(t.at)-1] > int64(4*memInterval/time.Second) {
			t.at, t.bytes, t.growth, t.noticed = nil, nil, nil, 0
		}
		if m.mem == nil || identity == "" {
			continue
		}
		if t.skip > 0 {
			t.skip--
			continue
		}
		if len(t.bytes) == memSamples {
			t.at, t.bytes = slices.Delete(t.at, 0, 1), slices.Delete(t.bytes, 0, 1)
		}
		t.at, t.bytes = append(t.at, now.Unix()), append(t.bytes, *m.mem)
		if t.growth = growing(t.at, t.bytes); t.growth == nil {
			continue
		}
		// Erneut nur melden, wenn der Verbrauch noch einmal deutlich steigt.
		if t.growth.ToBytes >= t.noticed+t.noticed/2 {
			t.noticed = t.growth.ToBytes
			notices = append(notices, memNotice{id, *t.growth})
		}
	}
	return notices
}

// growing vergleicht die Mittelwerte (Median) dreier gleich langer Abschnitte.
// Einzelne Spitzen und ein einmaliger Sprung gelten nicht als Anstieg.
func growing(at, bytes []int64) *MemoryGrowth {
	if len(bytes) < memNeeded {
		return nil
	}
	n := len(bytes) / 3
	a, b, c := median(bytes[:n]), median(bytes[n:2*n]), median(bytes[2*n:])
	rise := func(from, to int64) bool { return to-from >= from/10 }
	if !rise(a, b) || !rise(b, c) || c-a < memGrowth || c < a+a/2 {
		return nil
	}
	// Use the elapsed time between the centers of the two median windows.
	// Polling can be delayed, especially under load.
	elapsed := at[2*n+(len(at)-2*n)/2] - at[n/2]
	if elapsed <= 0 {
		return nil
	}
	return &MemoryGrowth{FromBytes: a, ToBytes: c, Since: at[0], Samples: len(bytes), PeakBytes: slices.Max(bytes), BytesPerHour: float64(c-a) * 3600 / float64(elapsed)}
}

func median(v []int64) int64 {
	v = slices.Sorted(slices.Values(v))
	return v[len(v)/2]
}

func (w *memWatch) growth(id string) *MemoryGrowth {
	w.mu.Lock()
	defer w.mu.Unlock()
	if t := w.apps[id]; t != nil {
		return t.growth
	}
	return nil
}

func (s *Service) watchMemory(ctx context.Context, snap usageSnapshot) {
	for _, n := range s.mem.feed(s.now(), snap) {
		app, err := s.Store.AppByID(ctx, n.id)
		if err != nil {
			continue
		}
		hours := max(1, int((s.now().Unix()-n.g.Since+1800)/3600))
		s.notify(ctx, "warning", "RAM-Verbrauch steigt ungewöhnlich", fmt.Sprintf(
			"%s belegt jetzt etwa %d MiB statt %d MiB vor %d Stunden. Ein Neustart der App gibt den Speicher meist frei. Ein RAM-Limit schützt die anderen Apps.",
			app.Name, n.g.ToBytes>>20, n.g.FromBytes>>20, hours))
	}
}
