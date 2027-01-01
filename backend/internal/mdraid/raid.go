// Package mdraid handles only data arrays created and registered by oraOS.
// Debian's mdadm udev rules assemble devices. Never assemble or format on boot.
package mdraid

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"oraos/internal/sysexec"
)

const ConfigDir = "/var/lib/oraos-raid"
const root = "/srv/oraos-raid"

// IsArrayPath identifies the reserved mount tree even if an array is
// currently unavailable. It does not imply the array is mounted.
func IsArrayPath(p string) bool {
	p = filepath.Clean(p)
	return p == root || strings.HasPrefix(p, root+"/")
}

type Params struct {
	Name  string   `json:"name"`
	Level string   `json:"level"`
	ByIDs []string `json:"byIds"`
}
type Config struct {
	Params
	ID   string `json:"id"`
	FSID string `json:"fsid"`
}
type Manager struct{ Dir string }

type View struct {
	Available bool    `json:"available"`
	Arrays    []Array `json:"arrays"`
}
type Array struct {
	Name               string   `json:"name"`
	Level              string   `json:"level"`
	State              string   `json:"state"`
	Members            []string `json:"members"`
	TotalBytes         uint64   `json:"totalBytes"`
	AvailableBytes     uint64   `json:"availableBytes"`
	SyncAction         string   `json:"syncAction,omitempty"`
	SyncBytesPerSecond uint64   `json:"syncBytesPerSecond,omitempty"`
	SyncPercent        *float64 `json:"syncPercent,omitempty"`
	Path               string   `json:"-"`
	MountID            uint64   `json:"-"`
}

var validName = regexp.MustCompile("^[a-zA-Z][a-zA-Z0-9_-]{0,30}$")

func (c Config) Commands() ([]sysexec.Cmd, error) {
	if !validName.MatchString(c.Name) || c.ID == c.FSID {
		return nil, errors.New("ungültiger RAID-Name oder Kennung")
	}
	create, err := sysexec.MDCreate(c.ID, c.Level, c.ByIDs)
	if err != nil {
		return nil, err
	}
	format, err := sysexec.Mke2fsMD(c.ID, c.FSID)
	if err != nil {
		return nil, err
	}
	return []sysexec.Cmd{create, sysexec.UdevSettle(), format, sysexec.UdevSettle()}, nil
}

func (m *Manager) configs() ([]Config, error) {
	if m == nil {
		return nil, nil
	}
	entries, err := os.ReadDir(m.Dir)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var out []Config
	for _, f := range entries {
		if !strings.HasSuffix(f.Name(), ".json") {
			continue
		}
		var c Config
		b, e := os.ReadFile(filepath.Join(m.Dir, f.Name()))
		if e != nil {
			return nil, e
		}
		if !f.Type().IsRegular() || json.Unmarshal(b, &c) != nil || c.ID+".json" != f.Name() {
			return nil, errors.New("fehlerhafte RAID-Konfiguration")
		}
		if _, err := c.Commands(); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, nil
}
func (m *Manager) CheckFree(c Config) error {
	if m == nil {
		return errors.New("Linux-RAID ist nicht verfügbar")
	}
	configs, err := m.configs()
	if err != nil {
		return err
	}
	for _, old := range configs {
		if strings.EqualFold(old.Name, c.Name) || old.ID == c.ID || old.FSID == c.FSID {
			return errors.New("Dieser RAID-Name ist bereits vergeben.")
		}
		for _, id := range c.ByIDs {
			if slices.Contains(old.ByIDs, id) {
				return errors.New("Eine Platte gehört bereits zu einem RAID.")
			}
		}
	}
	cmds, err := c.Commands()
	if err != nil {
		return err
	}
	for _, p := range []string{cmds[0].Args()[1], sysexec.MDPath(c.ID), "/dev/disk/by-uuid/" + c.FSID, root + "/" + c.ID} {
		if _, err := os.Lstat(p); !errors.Is(err, os.ErrNotExist) {
			return errors.New("Die RAID-Kennung ist bereits belegt oder nicht prüfbar.")
		}
	}
	return nil
}

// Keep the identity even if mkfs fails. Never retry a destructive step after restart.
func (m *Manager) record(c Config) error {
	if err := os.MkdirAll(m.Dir, 0700); err != nil {
		return err
	}
	d, err := os.Open(m.Dir)
	if err != nil {
		return err
	}
	defer d.Close()
	f, err := os.CreateTemp(m.Dir, ".array-")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	err = json.NewEncoder(f).Encode(c)
	if err == nil {
		err = f.Sync()
	}
	if e := f.Close(); err == nil {
		err = e
	}
	if err != nil {
		return err
	}
	if err := os.Link(f.Name(), filepath.Join(m.Dir, c.ID+".json")); err != nil {
		return err
	}
	return d.Sync()
}

func (m *Manager) BeforeFormat(c Config) error {
	if _, err := c.device(nil, true); err != nil {
		return err
	}
	return m.record(c)
}

func (m *Manager) Status() (View, error) {
	v := View{Available: m != nil, Arrays: []Array{}}
	configs, err := m.configs()
	if err != nil {
		return v, err
	}
	for _, c := range configs {
		a := Array{Name: c.Name, Level: c.Level, Members: c.ByIDs, State: "offline"}
		offline := a
		if dev, e := c.device(&a, false); e != nil || !c.mounted(&a, dev) {
			a = offline
		}
		v.Arrays = append(v.Arrays, a)
	}
	return v, nil
}

func (m *Manager) Restore(ctx context.Context, log *slog.Logger) {
	configs, err := m.configs()
	if err != nil {
		log.Error("RAID-Konfiguration nicht lesbar", "err", err)
		return
	}
	// Capture only the configurations present at daemon startup.
	for attempt := 0; len(configs) > 0; attempt++ {
		pending := configs[:0]
		for _, c := range configs {
			if ctx.Err() != nil {
				return
			}
			if err := c.Attach(); err != nil {
				if attempt >= 30 {
					log.Warn("RAID bleibt offline", "name", c.Name, "err", fmt.Sprint(err))
					continue
				}
				pending = append(pending, c)
			}
		}
		configs = pending
		if len(configs) > 0 {
			select {
			case <-ctx.Done():
				return
			case <-time.After(2 * time.Second):
			}
		}
	}
}
