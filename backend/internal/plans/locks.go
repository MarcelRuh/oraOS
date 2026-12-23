package plans

import (
	"errors"
	"sync"
)

// lockTable hält die Sperren je Platte und Pool (Regel 2, Schritt 3).
// orad ist der einzige Prozess, der verändernde Befehle startet; die
// Sperren liegen deshalb im Speicher. Gesperrt wird nie blockierend: Ist
// etwas belegt, lehnt orad ab, statt zu warten.
type lockTable struct {
	mu   sync.Mutex
	held map[string]string // Schlüssel → Plan-ID
}

// tryLock nimmt alle Schlüssel für planID – alle oder keinen.
func (t *lockTable) tryLock(planID string, keys []string) bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.held == nil {
		t.held = map[string]string{}
	}
	for _, k := range keys {
		if _, busy := t.held[k]; busy {
			return false
		}
	}
	for _, k := range keys {
		t.held[k] = planID
	}
	return true
}

// unlock gibt die Schlüssel frei, die planID hält.
func (t *lockTable) unlock(planID string, keys []string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	for _, k := range keys {
		if t.held[k] == planID {
			delete(t.held, k)
		}
	}
}

// anyLocked meldet, ob einer der Schlüssel gerade belegt ist.
func (t *lockTable) anyLocked(keys []string) bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	for _, k := range keys {
		if _, busy := t.held[k]; busy {
			return true
		}
	}
	return false
}

func poolLock(name string) string { return "pool:" + name }

func diskLock(byID string) string { return "disk:" + byID }

// WithLXCPool verhindert, dass zwischen der letzten Prüfung eines
// Löschplans und zpool destroy erstmals Incus-Speicher angelegt wird.
func (s *Service) WithLXCPool(pool string, setup func() error) error {
	keys := []string{poolLock(pool)}
	const owner = "lxc.storage"
	if !s.locks.tryLock(owner, keys) {
		return errors.New("Speicher wird gerade verwendet")
	}
	defer s.locks.unlock(owner, keys)
	return setup()
}

// MountUSB hält dieselbe Plattensperre wie die Pool-Pläne bis zum Ende
// des Einhängens. Die Inventur wird unter der Sperre erneut geprüft.
func (s *Service) MountUSB(byID string, mount func() error) error {
	keys := []string{diskLock(byID)}
	const owner = "external.mount"
	if !s.locks.tryLock(owner, keys) {
		return errors.New("Platte wird gerade verwendet")
	}
	defer s.locks.unlock(owner, keys)
	return mount()
}
