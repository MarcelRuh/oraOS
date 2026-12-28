package files

import (
	"context"
	"crypto/rand"
	"fmt"
	"slices"
	"time"

	"oraos/internal/backupdest"
	"oraos/internal/notify"
)

// Keep evidence with the pinned plan. A preview or failed run is never a copy.
type Destination struct {
	DrillAt      int64  `json:"drillAt,omitempty"`
	DrillFiles   int    `json:"drillFiles,omitempty"`
	PortableHash string `json:"portableHash,omitempty"`
	LastReminder int64  `json:"lastReminder,omitempty"`
	Media        string `json:"media,omitempty"`
	Since        int64  `json:"since,omitempty"`
	Success      int64  `json:"success,omitempty"`
	Overdue      bool   `json:"overdue,omitempty"`
	Target       string `json:"target"`
	Name         string `json:"name"`
	Source       string `json:"source"`
	Copied       int64  `json:"copied"`
	Verified     int64  `json:"verified"`
	Restored     int64  `json:"restored"`
	Seen         int64  `json:"seen"`
	Missing      bool   `json:"missing"`
}

func evidenceFor(c, old syncSettings, now int64) []Destination {
	out := make([]Destination, len(c.Plan.Targets))
	k := 0
	for i, t := range c.Plan.Targets {
		d := Destination{Since: now, Target: t, Name: t, Source: c.Plan.Source}
		if backupdest.External(t) && k < len(c.Disks) {
			d.Name = c.Disks[k]
			k++
			d.Seen = now
		}
		if i < len(old.Evidence) && old.Evidence[i].Target == t && c.Plan.Source == old.Plan.Source && slices.Equal(c.Keys, old.Keys) && slices.Equal(c.Plan.Exclude, old.Plan.Exclude) && c.Plan.Mode == old.Plan.Mode && c.Plan.Spread == old.Plan.Spread {
			prev := old.Evidence[i]
			d.Media = prev.Media
			if c.Plan.Catalog {
				d.DrillAt, d.DrillFiles = prev.DrillAt, prev.DrillFiles
				if c.Plan.Portable {
					d.PortableHash = prev.PortableHash
				}
			}
			d.Copied = prev.Copied
			if prev.Since > 0 {
				d.Since = prev.Since
			}
			d.Success = prev.Success
			d.Overdue = prev.Overdue && old.Plan.WarnDays == c.Plan.WarnDays
			d.Verified = prev.Verified
			d.Restored = prev.Restored
			if d.Name == t {
				d.Name = prev.Name
			}
		}
		out[i] = d
	}
	return out
}

// Split once, in the same commit as the plan save. Thereafter interruption,
// connection, scheduling and preview tokens belong to one disk only.
func rotation(c syncSettings) []syncSettings {
	out := make([]syncSettings, len(c.Plan.Targets))
	for i, t := range c.Plan.Targets {
		part := c
		part.Plan.Rotate = false
		part.Plan.Name = fmt.Sprintf("%s · %c", c.Plan.Name, 'A'+i)
		if c.Plan.Name == "" {
			part.Plan.Name = fmt.Sprintf("USB %c", 'A'+i)
		}
		if i > 0 {
			part.ID = rand.Text()
			part.Plan.Revision = rand.Text()
		}
		part.Plan.Targets = []string{t}
		part.Keys = []string{c.Keys[0], c.Keys[i+1]}
		part.Disks = []string{c.Disks[i]}
		part.Evidence = []Destination{c.Evidence[i]}
		out[i] = part
	}
	return out
}

func (j *SyncJobs) Destinations(ctx context.Context) ([]Destination, error) {
	j.mu.Lock()
	defer j.mu.Unlock()
	if err := j.load(ctx); err != nil {
		return nil, err
	}
	out := slices.Clone(j.cfg.Evidence)
	for _, c := range j.others {
		out = append(out, c.Evidence...)
	}
	return out, nil
}

func watchSuccess(d *Destination, days int, online bool, now int64) (changed, warn bool) {
	if days <= 0 || !online {
		return false, false
	}
	if d.Since <= 0 || d.Since > now {
		d.Since = now
		changed = true
	}
	if !d.Overdue && now-max(d.Since, d.Success, d.Copied) >= int64(days)*86400 {
		d.Overdue = true
		return true, true
	}
	return changed, false
}

func observe(d *Destination, days int, online bool, now int64) (changed, warn bool) {
	if online {
		if d.Missing || now-d.Seen >= 3600 || now < d.Seen {
			d.Seen = now
			d.Missing = false
			return true, false
		}
	} else if days > 0 && (d.Seen == 0 || d.Seen > now) {
		d.Seen = now
		return true, false
	} else if days > 0 && d.Seen > 0 && now-d.Seen >= int64(days)*86400 && !d.Missing {
		d.Missing = true
		return true, true
	}
	return false, false
}

func checkReminder(d *Destination, p SyncPlan, online bool, now int64) (bool, bool) {
	changed, warn := observe(d, p.WarnDays, online, now)
	if online || !p.Remind || p.WarnDays <= 0 {
		if d.LastReminder != 0 {
			d.LastReminder = 0
			changed = true
		}
		return changed, warn
	}
	if warn || d.Missing && (d.LastReminder > now || now-d.LastReminder >= int64(p.WarnDays)*86400) {
		d.LastReminder = now
		return true, true
	}
	return changed, false
}

func (j *SyncJobs) watch(ctx context.Context, now time.Time, plans []syncSettings) {
	if !slices.ContainsFunc(plans, func(c syncSettings) bool { return c.Plan.WarnDays > 0 }) {
		return
	}
	j.mu.Lock()
	if j.cancel != nil || now.Before(j.nextWatch) {
		j.mu.Unlock()
		return
	}
	j.nextWatch = now.Add(10 * time.Minute)
	j.mu.Unlock()
	targets, err := backupdest.List()
	if err != nil {
		return
	}
	online := map[string]bool{}
	for _, t := range targets {
		online[t.ID] = true
	}
	j.mu.Lock()
	if j.cancel != nil {
		j.mu.Unlock()
		return
	}
	all := append([]syncSettings{j.cfg}, j.others...)
	changed := false
	var alerts []string
	for i := range all {
		c := &all[i]
		if c.Plan.WarnDays == 0 {
			continue
		}
		c.Evidence = slices.Clone(c.Evidence)
		for k := range c.Evidence {
			d := &c.Evidence[k]
			if !backupdest.External(d.Target) {
				continue
			}
			update, warn := checkReminder(d, c.Plan, online[d.Target], now.Unix())
			saved, stale := watchSuccess(d, c.Plan.WarnDays, online[d.Target], now.Unix())
			changed = changed || update || saved
			if stale {
				alerts = append(alerts, fmt.Sprintf("%s ist angeschlossen, aber seit mindestens %d Tagen ohne erfolgreichen Abgleich (%s).", d.Name, c.Plan.WarnDays, c.Plan.label()))
			}
			if warn && c.Plan.Remind {
				alerts = append(alerts, fmt.Sprintf("Bitte Sicherungsplatte %s anschließen und den Abgleich prüfen (%s).", d.Name, c.Plan.label()))
			} else if warn {
				alerts = append(alerts, fmt.Sprintf("%s fehlt seit mindestens %d Tagen (%s).", d.Name, c.Plan.WarnDays, c.Plan.label()))
			}
		}
	}
	if changed {
		err = j.Folders.put(ctx, syncKey, syncLibrary{all[0], all[1:]})
		if err == nil {
			j.cfg, j.others = all[0], all[1:]
		}
	}
	j.mu.Unlock()
	if err != nil {
		j.Folders.Files.log().Warn("Zielüberwachung", "err", err)
		return
	}
	if j.Folders.Notify != nil {
		for _, msg := range alerts {
			j.Folders.Notify.Notify(ctx, notify.Warning, "Sicherungsziel prüfen", msg, "backup")
		}
	}
}
