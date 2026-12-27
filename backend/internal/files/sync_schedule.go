package files

import (
	"context"
	"fmt"
	"os"
	"strings"
	"time"

	"oraos/internal/backupdest"
	"oraos/internal/plans"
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
	for _, target := range p.Targets {
		if !backupdest.External(target) {
			continue
		}
		disk, ok := disks[target]
		if !ok {
			return "", nil
		}
		mount, err := disk.MountID()
		if err != nil {
			return "", err
		}
		id += fmt.Sprintf("/%d", mount)
	}
	return id, nil
}

func (j *SyncJobs) tick(ctx context.Context, now time.Time) error {
	v, err := j.View(ctx)
	if err != nil {
		return err
	}
	p := v.Plan
	if (!p.Daily && !p.OnConnect) || j.Running() {
		return nil
	}
	if j.Folders.Location != nil {
		now = now.In(j.Folders.Location(ctx))
	}
	connection := ""
	if p.OnConnect {
		connection, err = syncConnection(p)
		if err != nil {
			return err
		}
		if connection == "" && j.Reconnect != nil {
			j.mu.Lock()
			disks := j.cfg.Disks
			j.mu.Unlock()
			j.Reconnect(ctx, disks)
			connection, err = syncConnection(p)
			if err != nil {
				return err
			}
		}
	}
	return j.due(ctx, p.Revision, now, connection)
}

func (j *SyncJobs) due(ctx context.Context, revision string, now time.Time, connection string) error {
	j.mu.Lock()
	defer j.mu.Unlock()
	p := j.cfg.Plan
	if p.Revision != revision || j.cancel != nil {
		return nil
	}
	plugged := p.OnConnect && connection != "" && connection != j.cfg.Connection
	day := ""
	if p.Daily && now.Format("15:04") >= p.Time && now.Format("2006-01-02") > j.cfg.Day {
		day = now.Format("2006-01-02")
	}
	if p.OnConnect && connection == "" {
		// Wait until all disks are back, without consuming the daily slot.
		if j.cfg.Connection != "" {
			cfg := j.cfg
			cfg.Connection = ""
			if err := j.Folders.put(ctx, syncKey, cfg); err != nil {
				return err
			}
			j.cfg = cfg
		}
		return nil
	}
	if day == "" && !plugged {
		return nil
	}
	previous := j.cfg.Connection
	j.cfg.Connection = connection
	err := j.start(ctx, plans.Actor{UserName: "system", IP: "-", Admin: true}, "auto", day)
	if err != nil {
		j.cfg.Connection = previous
	}
	return err
}
