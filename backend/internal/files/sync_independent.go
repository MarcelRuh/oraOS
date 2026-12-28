package files

import (
	"slices"
	"strings"
)

// A mount snapshot contains a boot ID and one mount ID per target. "-" means
// absent. Never turn a disconnect alone into a new write trigger.
func newMount(previous, current string) bool {
	old, now := strings.Split(previous, "/"), strings.Split(current, "/")
	if old[0] != now[0] || len(old) != len(now) {
		return current != ""
	}
	for i, m := range now[1:] {
		if m != "-" && m != old[i+1] {
			return true
		}
	}
	return false
}

func (c syncSettings) online() (syncSettings, []string, error) {
	if !c.Plan.Independent {
		return c, nil, nil
	}
	slots := strings.Split(c.Connection, "/")
	if slots[0] == "" || len(slots) != 1+len(c.Plan.Targets) || len(c.Keys) != len(slots) {
		return c, nil, syncStale()
	}
	p := c.Plan
	c.Plan.Targets = nil
	c.Plan.Rules = slices.Clone(p.Rules)
	keys := []string{c.Keys[0]}
	var skipped []string
	for i, m := range slots[1:] {
		if m == "" {
			return c, nil, syncStale()
		}
		if m == "-" {
			skipped = append(skipped, p.Targets[i])
			// Rules count the source plus the first N targets in the original order.
			for n, r := range p.Rules {
				if i+1 < r.Copies {
					c.Plan.Rules[n].Copies--
				}
			}
			continue
		}
		c.Plan.Targets = append(c.Plan.Targets, p.Targets[i])
		keys = append(keys, c.Keys[i+1])
	}
	if len(c.Plan.Targets) == 0 {
		return c, nil, offlineErr()
	}
	c.Keys = keys
	return c, skipped, nil
}
