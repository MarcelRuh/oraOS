package vms

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"golang.org/x/sys/unix"
	"oraos/internal/plans"
	"oraos/internal/svc"
)

var (
	vmID          = regexp.MustCompile("^[0-9a-f]{16}$")
	interfaceName = regexp.MustCompile("^[a-zA-Z0-9][a-zA-Z0-9_.-]{0,14}$")
)

func macAddress(id string) string {
	return fmt.Sprintf("52:54:00:%s:%s:%s", id[:2], id[2:4], id[4:6])
}

// Nur eigenständige Ethernet-Geräte, keine WLAN-, Docker- oder Bridge-Ports.
func wired(name string) bool {
	if !interfaceName.MatchString(name) {
		return false
	}
	base := filepath.Join("/sys/class/net", name)
	kind, err := os.ReadFile(filepath.Join(base, "type"))
	if err != nil || strings.TrimSpace(string(kind)) != "1" {
		return false
	}
	if _, err := os.Stat(filepath.Join(base, "device")); err != nil {
		return false
	}
	for _, part := range []string{"wireless", "phy80211", "master"} {
		if _, err := os.Lstat(filepath.Join(base, part)); !errors.Is(err, os.ErrNotExist) {
			return false
		}
	}
	return true
}

func lanInterfaces() []string {
	names := []string{}
	all, _ := net.Interfaces()
	for _, iface := range all {
		if wired(iface.Name) {
			names = append(names, iface.Name)
		}
	}
	sort.Strings(names)
	return names
}

type Edit struct {
	Name       string  `json:"name"`
	CPUs       int     `json:"cpus"`
	Memory     int     `json:"memoryMiB"`
	Disk       int     `json:"diskGiB"`
	Autostart  *bool   `json:"autostart"`
	StartOrder *int    `json:"startOrder"`
	StartDelay *int    `json:"startDelay"`
	LAN        *string `json:"lanInterface"`
}

func (s *Service) Edit(ctx context.Context, a plans.Actor, id string, e Edit) (VM, error) {
	if e.Autostart == nil || e.StartOrder == nil || e.StartDelay == nil || e.LAN == nil {
		return VM{}, svc.Bad("vm_edit", "Die Angaben zu Autostart und Netzwerk fehlen.")
	}
	if !s.create.TryLock() {
		return VM{}, busy()
	}
	defer s.create.Unlock()
	v, err := s.beginBackup(ctx, id)
	if err != nil {
		return VM{}, err
	}
	defer s.endSaving()
	h := s.probe()
	c := v.Config
	c.Name, c.CPUs, c.Memory, c.Disk = e.Name, e.CPUs, e.Memory, e.Disk
	c.Autostart, c.StartOrder, c.StartDelay, c.LAN = *e.Autostart, *e.StartOrder, *e.StartDelay, *e.LAN
	if err := c.validate(h); err != nil {
		return VM{}, err
	}
	if c.Disk < v.Disk {
		return VM{}, svc.Bad("vm_shrink", "Die virtuelle Platte kann nur vergrößert werden.")
	}
	all, err := s.inventory()
	if err != nil {
		return VM{}, err
	}
	for _, other := range all {
		if other.ID != id && strings.EqualFold(other.Name, c.Name) {
			return VM{}, svc.Conflict("vm_exists", "Dieser Name wird bereits verwendet.")
		}
	}
	_, free, err := s.storage(v.Storage, h.Free, false)
	if err != nil {
		return VM{}, err
	}
	if c.Disk > v.Disk && free < uint64(c.Disk-v.Disk)*gib+reserve {
		return VM{}, noRoom()
	}
	dir := filepath.Join(s.dir, id)
	err = s.audit(ctx, a, v, "edit", "", func() error {
		if err := ctx.Err(); err != nil {
			return err
		}
		if c.Disk > v.Disk {
			if err := grow(dir, v.Disk, c); err != nil {
				return err
			}
		} else if err := config(dir, c); err != nil {
			return err
		}
		s.mu.Lock()
		s.invalidate(id)
		s.mu.Unlock()
		return syncDir(dir)
	})
	if err != nil {
		return VM{}, err
	}
	v.Config = c
	return v, nil
}

// Vor dem Vergrößern die beabsichtigte Konfiguration dauerhaft ablegen.
// Zunächst Blöcke reservieren, ohne die sichtbare Plattengröße zu ändern.
func grow(dir string, old int, c Config) error {
	f, err := os.OpenFile(filepath.Join(dir, "disk.raw"), os.O_RDWR|unix.O_NOFOLLOW, 0)
	if err != nil {
		return err
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil {
		return err
	}
	if !fi.Mode().IsRegular() || fi.Size() != int64(old)*gib {
		return svc.Conflict("vm_disk", "Die virtuelle Platte hat nicht die erwartete Größe.")
	}
	b, err := json.Marshal(c)
	if err != nil {
		return err
	}
	if err = save(dir, "grow.json", b); err != nil {
		return err
	}
	if err = syncDir(dir); err != nil {
		return err
	}
	err = unix.Fallocate(int(f.Fd()), unix.FALLOC_FL_KEEP_SIZE, fi.Size(), int64(c.Disk-old)*gib)
	if err == nil {
		err = f.Truncate(int64(c.Disk) * gib)
	}
	if err == nil {
		fi, err = f.Stat()
		if err == nil && fi.Size() != int64(c.Disk)*gib {
			err = svc.Conflict("vm_disk", "Die virtuelle Platte hat nicht die erwartete Größe.")
		}
	}
	// Auch bei Platzmangel die ungenutzte Reservierung sofort freigeben.
	if finishErr := finishGrowth(dir); finishErr != nil {
		return finishErr
	}
	if errors.Is(err, unix.ENOSPC) || errors.Is(err, unix.EDQUOT) {
		return noRoom()
	}
	return err
}

func finishGrowth(dir string) error {
	pending := filepath.Join(dir, "grow.json")
	b, err := os.ReadFile(pending)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	var c Config
	if err = json.Unmarshal(b, &c); err != nil {
		return err
	}
	live := filepath.Join(dir, "config.json")
	b, err = os.ReadFile(live)
	if err != nil {
		return err
	}
	var old Config
	if err := json.Unmarshal(b, &old); err != nil {
		return err
	}
	f, err := os.OpenFile(filepath.Join(dir, "disk.raw"), os.O_RDWR|unix.O_NOFOLLOW, 0)
	if err != nil {
		return err
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil {
		return err
	}
	before, after := int64(old.Disk)*gib, int64(c.Disk)*gib
	if !fi.Mode().IsRegular() || old.Disk < 1 || c.Disk <= old.Disk || c.Disk > 2048 || fi.Size() < before || fi.Size() > after {
		return svc.Conflict("vm_disk", "Die virtuelle Platte hat nicht die erwartete Größe.")
	}
	// Nur den noch nie für den Gast freigegebenen Bereich zurücknehmen.
	// Auch bei unveränderter Länge können hinter dem Ende Blöcke belegt sein.
	if fi.Size() < after {
		if err := f.Truncate(before); err != nil {
			return err
		}
	}
	if err := f.Sync(); err != nil {
		return err
	}
	if fi.Size() == after {
		err = os.Rename(pending, live)
	} else {
		err = os.Remove(pending)
	}
	if err != nil {
		return err
	}
	return syncDir(dir)
}
