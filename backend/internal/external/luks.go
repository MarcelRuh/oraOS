package external

import (
	"context"
	"fmt"
	"golang.org/x/sys/unix"
	"io"
	"oraos/internal/disks"
	"oraos/internal/svc"
	"oraos/internal/sysexec"
	"os"
	"strconv"
	"strings"
)

type LUKSDisk struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Open   bool   `json:"open"`
	volume disks.USBVolume
}
type LUKSView struct {
	Disks     []LUKSDisk `json:"disks"`
	Available bool       `json:"available"`
}

// Restrict management to existing LUKS2 media. No formatting, key-slot
// changes or unattended unlock. The disk ID is stable across reboots.
func luksHeader(dev string) bool {
	var st unix.Stat_t
	if unix.Stat(dev, &st) != nil || st.Mode&unix.S_IFMT != unix.S_IFBLK {
		return false
	}
	f, err := os.Open(dev)
	if err != nil {
		return false
	}
	defer f.Close()
	var h [8]byte
	_, err = io.ReadFull(f, h[:])
	return err == nil && string(h[:]) == "LUKS\xba\xbe\x00\x02"
}

// Verify that the mapper is backed by exactly the selected USB volume.
// A matching path or a user-controlled volume label is insufficient.
func (d LUKSDisk) mapper() (uint64, bool) {
	var st unix.Stat_t
	if unix.Stat("/dev/mapper/"+d.ID, &st) != nil || st.Mode&unix.S_IFMT != unix.S_IFBLK {
		return 0, false
	}
	sys := fmt.Sprintf("/sys/dev/block/%d:%d", unix.Major(st.Rdev), unix.Minor(st.Rdev))
	name, err := os.ReadFile(sys + "/dm/name")
	if err != nil || strings.TrimSpace(string(name)) != d.ID {
		return 0, false
	}
	uuid, err := os.ReadFile(sys + "/dm/uuid")
	if err != nil || !strings.HasPrefix(string(uuid), "CRYPT-LUKS2-") {
		return 0, false
	}
	slaves, err := os.ReadDir(sys + "/slaves")
	if err != nil || len(slaves) != 1 {
		return 0, false
	}
	a, err := os.Stat(d.volume.Device)
	if err != nil {
		return 0, false
	}
	b, err := os.Stat("/dev/" + slaves[0].Name())
	return st.Rdev, err == nil && os.SameFile(a, b)
}

func (s *Service) LUKS(ctx context.Context) (LUKSView, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.listLUKS(ctx)
}
func (s *Service) listLUKS(ctx context.Context) (LUKSView, error) {
	v := LUKSView{Disks: []LUKSDisk{}}
	if s.Disabled || s.MountUSB == nil || s.Scanner == nil || s.Run == nil {
		return v, nil
	}
	if err := unix.Access("/usr/sbin/cryptsetup", unix.X_OK); err != nil {
		return v, nil
	}
	inv, err := s.Scanner.Identify(ctx)
	if err != nil {
		return v, err
	}
	if inv == nil || inv.FailClosed {
		return v, nil
	}
	v.Available = true
	for _, disk := range inv.Disks {
		if !disk.Available() && disk.Role != disks.RoleInUse {
			continue
		}
		for _, vol := range disk.Encrypted {
			if !volumeID.MatchString(vol.ID) || !luksHeader(vol.Device) {
				continue
			}
			d := LUKSDisk{ID: "luks-" + vol.ID[:11] + "-" + vol.ID[11:23], Name: vol.Label, volume: vol}
			_, d.Open = d.mapper()
			if d.Open || disk.Available() {
				v.Disks = append(v.Disks, d)
			}
		}
	}
	return v, nil
}

func (s *Service) ChangeLUKS(ctx context.Context, id, action, key string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.changeLUKS(ctx, id, action, key, 0)
}

func (s *Service) changeLUKS(ctx context.Context, id, action, key string, mount uint64) error {
	reject := svc.Conflict("luks_invalid", "USB-Platte oder Einhängepunkt nicht eindeutig. Bitte die Liste aktualisieren.")
	if (action != "lock" && action != "unlock") || (action == "lock") != (key == "") {
		return reject
	}
	find := func() (LUKSDisk, bool) {
		v, err := s.listLUKS(ctx)
		if err != nil {
			return LUKSDisk{}, false
		}
		var found LUKSDisk
		for _, d := range v.Disks {
			if d.ID == id {
				if found.ID != "" {
					return LUKSDisk{}, false
				}
				found = d
			}
		}
		return found, found.ID != ""
	}
	d, ok := find()
	if !ok || d.Open != (action == "lock") {
		return reject
	}
	e := Entry{ID: id, Path: sysexec.ExternalRoot + id}
	return s.MountUSB(d.volume.Disk, func() error {
		run := func(cmd sysexec.Cmd, opening bool, expected string) bool {
			op := sysexec.WithOp(ctx, "external.luks", func(_ context.Context, c sysexec.Cmd) error {
				if !cmd.Equal(c) {
					return sysexec.ErrNoPermit
				}
				current, ok := find()
				if !ok || current.volume != d.volume || current.Open == opening {
					return sysexec.ErrNoPermit
				}
				mid, err := s.mounted(e)
				if err != nil || mid != expected {
					return sysexec.ErrNoPermit
				}
				if expected != "" {
					dev, ok := d.mapper()
					var st unix.Stat_t
					if !ok || unix.Lstat(e.Path, &st) != nil || st.Dev != dev {
						return sysexec.ErrNoPermit
					}
				}
				return nil
			})
			_, err := s.Run.Run(op, cmd)
			return err == nil
		}
		closeMap := func() bool { cmd, err := sysexec.LUKSClose(id); return err == nil && run(cmd, false, "") }
		mid, err := s.mounted(e)
		if err != nil {
			return reject
		}
		if action == "lock" {
			if mount != 0 && !strings.HasSuffix(mid, "/"+strconv.FormatUint(mount, 10)) {
				return reject
			}
			if mid != "" {
				cmd, err := sysexec.ExternalUnmount(id)
				if err != nil || !run(cmd, false, mid) {
					return svc.Conflict("luks_busy", "Platte in Benutzung oder geändert. Bitte erneut prüfen.")
				}
			}
			if !closeMap() {
				return svc.Conflict("luks_close", "Die Platte konnte nicht gesperrt werden. Bitte vor dem Trennen erneut sperren.")
			}
			return nil
		}
		if mid != "" {
			return reject
		}
		if err = s.prepare(e); err != nil {
			return err
		}
		cmd, err := sysexec.LUKSOpen(d.volume.Device, id, key)
		if err != nil || !run(cmd, true, "") {
			return svc.Conflict("luks_open", "Öffnen fehlgeschlagen. Prüfe Platte und Schlüssel.")
		}
		cmd, err = sysexec.LUKSMount(id)
		if err == nil && run(cmd, false, "") {
			dev, ok := d.mapper()
			var st unix.Stat_t
			if ok && unix.Lstat(e.Path, &st) == nil && st.Dev == dev {
				return nil
			}
		}
		if !closeMap() {
			return svc.Conflict("luks_unknown", "Einhängen unklar. Die Platte ist möglicherweise entsperrt. Bitte erneut prüfen und sperren.")
		}
		return svc.Conflict("luks_fs", "Einhängen fehlgeschlagen. Benötigt wird ein ext4-Dateisystem.")
	})
}
