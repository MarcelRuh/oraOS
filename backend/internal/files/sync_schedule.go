package files

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"

	"oraos/internal/backupdest"
	"oraos/internal/plans"
	"oraos/internal/svc"
)

func (j *SyncJobs) Run(ctx context.Context) {
	ticker := time.NewTicker(20 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case now := <-ticker.C:
			if err := j.tick(ctx, now); err != nil {
				j.Folders.Files.log().Error("Zeitplan für Dateisynchronisation", "err", err)
			}
		}
	}
}

func syncConnection(p SyncPlan) (string, error) {
	targets, err := backupdest.List()
	if err != nil {
		return "", err
	}
	disks := map[string]backupdest.Target{}
	for _, t := range targets {
		if t.Kind == "disk" {
			disks[t.ID] = t
		}
	}
	boot, err := os.ReadFile("/proc/sys/kernel/random/boot_id")
	if err != nil {
		return "", err
	}
	id := strings.TrimSpace(string(boot))
	mounted := false
	for _, target := range p.Targets {
		if !backupdest.External(target) {
			continue
		}
		disk, ok := disks[target]
		if !ok && p.Independent {
			id += "/-"
			continue
		}
		mounted = true
		if !ok {
			return "", nil
		}
		mount, err := disk.MountID()
		if err != nil {
			return "", err
		}
		id += fmt.Sprintf("/%d", mount)
	}
	if p.Independent && !mounted {
		return "", nil
	}
	return id, nil
}

func (c *syncSettings) needsTick() bool {
	p := &c.Plan
	return !p.Held && !c.Review && (p.Daily || p.OnConnect || c.Interrupted || p.CheckDays > 0)
}

func (j *SyncJobs) tick(ctx context.Context, now time.Time) error {
	if j.Busy != nil && j.Busy() {
		return nil
	}
	if err := j.cleanup(ctx, now); err != nil {
		j.Folders.Files.log().Warn("Papierkorb", "err", err)
	}
	j.mu.Lock()
	if err := j.load(ctx); err != nil {
		j.mu.Unlock()
		return err
	}
	if j.cancel != nil {
		j.mu.Unlock()
		return nil
	}
	// Manuelle Pläne benötigen keine Zeitberechnung, können aber
	// weiterhin an fehlende Sicherungsplatten erinnern.
	var cfgs []syncSettings
	watch := false
	collect := func(c *syncSettings) {
		watch = watch || c.Plan.WarnDays > 0
		if c.needsTick() {
			cfgs = append(cfgs, *c)
		}
	}
	collect(&j.cfg)
	for i := range j.others {
		collect(&j.others[i])
	}
	j.mu.Unlock()
	if watch {
		j.watch(ctx, now)
	}
	if len(cfgs) == 0 {
		return nil
	}
	if j.Folders.Location != nil {
		now = now.In(j.Folders.Location(ctx))
	}
	var first error
	for _, c := range cfgs {
		if j.Running() {
			break
		}
		if err := j.tickPlan(ctx, now, c); err != nil && first == nil {
			first = err
		}
	}
	return first
}

// The local date of the start is the scheduling key, also after midnight.
func startWindow(now time.Time, start, end string) (time.Time, bool) {
	clock := now.Format("15:04")
	if end == "" {
		return now, clock >= start
	}
	if start < end {
		return now, clock >= start && clock < end
	}
	if clock < end {
		return now.AddDate(0, 0, -1), true
	}
	return now, clock >= start
}

func validWindow(start, end string) bool {
	if end == "" {
		return true
	}
	_, err := time.Parse("15:04", end)
	return len(end) == 5 && start != end && err == nil
}

func (j *SyncJobs) tickPlan(ctx context.Context, now time.Time, c syncSettings) error {
	if !c.needsTick() {
		return nil
	}
	p := c.Plan
	var err error
	connection := ""
	if p.OnConnect {
		connection, err = syncConnection(p)
		if err != nil {
			return err
		}
		if (connection == "" || p.Independent && strings.Contains(connection, "/-")) && j.Reconnect != nil {
			disks := c.Disks
			j.Reconnect(ctx, disks)
			connection, err = syncConnection(p)
			if err != nil {
				return err
			}
		}
	}
	// Mounts can appear after the daemon. Do not consume a pending copy
	// on the first timer tick while its source or target is still absent.
	if c.Interrupted && p.Resume {
		check := p
		if p.Independent {
			if connection == "" {
				return nil
			}
			c.Connection = connection
			available, _, e := c.online()
			if e != nil {
				return e
			}
			check = available.Plan
		}
		roots, err := j.Folders.Files.syncRoots(ctx, check)
		var se *svc.Error
		if err == nil {
			roots.close()
		} else if errors.As(err, &se) && (se.Code == "folder_offline" || se.Code == "sync_offline" || se.Code == "path_not_found") {
			return nil
		}
	}
	return j.due(ctx, p.Revision, now, connection)
}

func (j *SyncJobs) due(ctx context.Context, revision string, now time.Time, connection string) error {
	j.mu.Lock()
	defer j.mu.Unlock()
	if j.cancel != nil {
		return nil
	}
	c := &j.cfg
	if c.Plan.Revision != revision {
		for i := range j.others {
			if j.others[i].Plan.Revision == revision {
				c = &j.others[i]
				break
			}
		}
		if c.Plan.Revision != revision {
			return nil
		}
	}
	p := c.Plan
	plugged := p.OnConnect && connection != "" && connection != c.Connection
	day := ""
	start, inside := startWindow(now, p.Time, p.Until)
	if p.Held || c.Review || j.queued(revision) {
		return nil
	}
	if p.Independent && plugged && !newMount(c.Connection, connection) {
		prev := c.Connection
		c.Connection = connection
		if err := j.store(ctx, j.cfg); err != nil {
			c.Connection = prev
			return err
		}
		plugged = false
	}
	if inside && p.scheduled(start) && start.Format("2006-01-02") > c.Day {
		day = start.Format("2006-01-02")
	}
	if p.OnConnect && connection == "" {
		if c.Connection != "" {
			prev := c.Connection
			c.Connection = ""
			if err := j.store(ctx, j.cfg); err != nil {
				c.Connection = prev
				return err
			}
		}
		return nil
	}
	restart := c.Interrupted && p.Resume && p.Mode == "copy"
	if p.Until != "" && !inside {
		return nil
	}
	verify := day == "" && !plugged && !restart && inside && p.Catalog && p.CheckDays > 0 && c.LastCheck > 0 && now.Unix()-c.LastCheck >= int64(p.CheckDays)*86400
	if verify && (j.status.Phase == "ready" || p.Independent && strings.Contains(connection, "/-")) {
		return nil
	}
	if verify && !p.OnConnect && len(c.Disks) > 0 {
		targets, err := backupdest.List()
		if err != nil {
			return err
		}
		for _, id := range p.Targets {
			if !backupdest.External(id) {
				continue
			}
			found := false
			for _, t := range targets {
				if id == t.ID {
					found = true
					break
				}
			}
			if !found {
				return nil
			}
		}
	}
	if day == "" && !plugged && !restart && !verify {
		return nil
	}
	old := j.cfg
	previous := *c
	*c = old
	j.cfg = previous
	j.cfg.Connection = connection
	action := "auto"
	if verify {
		action = "verify"
	} else if restart {
		action = "restart"
	}
	if err := j.start(ctx, plans.Actor{UserName: "system", IP: "-", Admin: true}, action, day); err != nil {
		*c = previous
		j.cfg = old
		return err
	}
	return nil
}
