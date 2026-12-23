package apps

import (
	"slices"
	"testing"

	"oraos/internal/store"
)

func TestHTTPPort(t *testing.T) {
	s := &Service{}
	ports := map[string]int{"db": 3306, "web": 8081}
	for _, tc := range []struct {
		name string
		app  store.App
		want []int
	}{
		{"Nur Web-Port", store.App{CatalogID: "nextcloud", Ports: ports}, []int{8081}},
		{"Kein HTTP bei TLS", store.App{CatalogID: "aliasvault", Ports: ports}, nil},
		{"Fehlende Zuordnung", store.App{CatalogID: "nextcloud", Ports: map[string]int{"db": 3306}}, nil},
		{"Kein Fallback ohne Katalog", store.App{CatalogID: "unbekannt", Ports: ports}, nil},
		{"Eigene App", store.App{Custom: true, Ports: map[string]int{"a/udp": 1234, "b": 9876, "c": 5432}}, []int{9876, 5432}},
		{"Nur UDP", store.App{Custom: true, Ports: map[string]int{"a/udp": 1234}}, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := s.HTTPPorts(tc.app); !slices.Equal(got, tc.want) {
				t.Errorf("Web-Port = %d, erwartet %d", got, tc.want)
			}
		})
	}
}
