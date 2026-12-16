// Package events verteilt Ereignisse (Aufträge, Statistik, Änderungen) an
// alle verbundenen Oberflächen. Langsame Empfänger verlieren Nachrichten,
// statt den Rest aufzuhalten.
package events

import (
	"encoding/json"
	"sync"
)

// Message ist eine Nachricht an die Oberfläche: {"type": …, "data": …}.
type Message struct {
	Type string          `json:"type"`
	Data json.RawMessage `json:"data,omitempty"`
}

// Hub verteilt Nachrichten an Abonnenten.
type Hub struct {
	mu   sync.Mutex
	subs map[chan Message]bool
	// AdminOnly sind Typen, die nur Administratoren sehen dürfen.
	adminOnly map[string]bool
	admins    map[chan Message]bool
}

// New erzeugt einen leeren Hub.
func New() *Hub {
	return &Hub{subs: map[chan Message]bool{}, admins: map[chan Message]bool{},
		adminOnly: map[string]bool{"job": true, "disks.changed": true, "pool.changed": true,
			"notification": true, "apps.changed": true, "update": true}}
}

// Publish verteilt eine Nachricht. Daten, die sich nicht als JSON
// darstellen lassen, werden verworfen.
func (h *Hub) Publish(kind string, data any) {
	if h == nil {
		return
	}
	var raw json.RawMessage
	if data != nil {
		b, err := json.Marshal(data)
		if err != nil {
			return
		}
		raw = b
	}
	m := Message{Type: kind, Data: raw}
	h.mu.Lock()
	defer h.mu.Unlock()
	for c := range h.subs {
		if h.adminOnly[kind] && !h.admins[c] {
			continue
		}
		select {
		case c <- m:
		default: // Empfänger zu langsam
		}
	}
}

// Subscribe meldet einen Empfänger an. cancel meldet ihn wieder ab.
func (h *Hub) Subscribe(admin bool) (<-chan Message, func()) {
	c := make(chan Message, 64)
	h.mu.Lock()
	h.subs[c] = true
	if admin {
		h.admins[c] = true
	}
	h.mu.Unlock()
	var once sync.Once
	return c, func() {
		once.Do(func() {
			h.mu.Lock()
			delete(h.subs, c)
			delete(h.admins, c)
			h.mu.Unlock()
		})
	}
}

// Count liefert die Zahl der Abonnenten.
func (h *Hub) Count() int {
	h.mu.Lock()
	defer h.mu.Unlock()
	return len(h.subs)
}
