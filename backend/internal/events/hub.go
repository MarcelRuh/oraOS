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
	subs map[chan Message]bool // Kanal → ist Administrator
}

// New erzeugt einen leeren Hub.
func New() *Hub {
	return &Hub{subs: make(map[chan Message]bool)}
}

// AdminOnly beschränkt auch neue Ereignisse standardmäßig auf die Verwaltung.
// Für alle angemeldeten Konten vorgesehen sind nur Gerätestatistik und der
// Hinweis, die jeweils sichtbaren Freigaben neu abzurufen.
func (m Message) AdminOnly() bool {
	return m.Type != "stats" && m.Type != "shares.changed"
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
	for c, admin := range h.subs {
		if !admin && m.AdminOnly() {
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
	h.subs[c] = admin
	h.mu.Unlock()
	var once sync.Once
	return c, func() {
		once.Do(func() {
			h.mu.Lock()
			delete(h.subs, c)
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
