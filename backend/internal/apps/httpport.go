package apps

import "oraos/internal/store"

// HTTPPorts liefert bei Katalog-Apps ausschließlich den HTTP-Webport.
// Bei eigenen Apps wählt der Verwalter den Webport aus den TCP-Ports.
func (s *Service) HTTPPorts(a store.App) []int {
	if a.Custom {
		var ports []int
		for _, k := range sortedKeys(a.Ports) {
			if protoOf(k) == "tcp" {
				ports = append(ports, a.Ports[k])
			}
		}
		return ports
	}
	cat, err := s.catalog()
	if err != nil {
		return nil
	}
	m, ok := cat.Get(a.CatalogID)
	if !ok || m.Web == nil || m.Web.HTTPS {
		return nil
	}
	for _, p := range m.Ports {
		if p.Protocol == "tcp" && m.Web.Port == p.Name {
			if port := a.Ports[portKey(p)]; port > 0 {
				return []int{port}
			}
		}
	}
	return nil
}
