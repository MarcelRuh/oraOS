package events

import "testing"

type countedPayload struct{ calls int }

func (p *countedPayload) MarshalJSON() ([]byte, error) {
	p.calls++
	return []byte("1"), nil
}

func TestPublishSkipsUnusedJSON(t *testing.T) {
	h := New()
	p := &countedPayload{}
	check := func(kind string, want int) {
		t.Helper()
		h.Publish(kind, p)
		if p.calls != want {
			t.Fatalf("%s: %d JSON encodings, want %d", kind, p.calls, want)
		}
	}
	check("stats", 0)
	_, cancelUser := h.Subscribe(false)
	defer cancelUser()
	check("job", 0)
	check("stats", 1)
	_, cancelFirst := h.Subscribe(true)
	_, cancelSecond := h.Subscribe(true)
	check("job", 2)
	cancelFirst()
	cancelFirst()
	check("job", 3)
	cancelSecond()
	check("job", 3)
	check("shares.changed", 4)
}

func TestEventVisibility(t *testing.T) {
	h := New()
	user, cancelUser := h.Subscribe(false)
	defer cancelUser()
	admin, cancelAdmin := h.Subscribe(true)
	defer cancelAdmin()

	for _, kind := range []string{"backups", "file-sync.changed", "network", "webports", "updateSchedule", "apps.updates",
		"job", "disks.changed", "pool.changed", "notification", "apps.changed", "update", "unknown",
		"shares.changed", "stats"} {
		h.Publish(kind, nil)
		for _, sub := range []struct {
			name string
			ch   <-chan Message
			want bool
		}{
			{"Administrator", admin, true},
			{"Benutzer", user, kind == "shares.changed" || kind == "stats"},
		} {
			select {
			case m := <-sub.ch:
				if !sub.want || m.Type != kind {
					t.Fatalf("%s empfängt unerwartet %q", sub.name, m.Type)
				}
			default:
				if sub.want {
					t.Fatalf("%s fehlt %q", sub.name, kind)
				}
			}
		}
	}
}

func TestSlowSubscriberAndCancellation(t *testing.T) {
	h := New()
	slow, stop := h.Subscribe(true)
	fast, done := h.Subscribe(false)
	defer done()
	for range cap(slow) + 1 {
		h.Publish("job", nil)
	}
	h.Publish("stats", nil)
	select {
	case m := <-fast:
		if m.Type != "stats" {
			t.Fatal(m.Type)
		}
	default:
		t.Fatal("langsamer Empfänger blockiert andere")
	}
	stop()
	stop()
	if h.Count() != 1 {
		t.Fatalf("%d Abonnenten", h.Count())
	}
}
