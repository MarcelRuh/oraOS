package mdraid

import (
	"errors"
	"fmt"
	"math"
	"os"
	"strconv"
	"strings"

	"golang.org/x/sys/unix"
	"oraos/internal/safeopen"
	"oraos/internal/sysexec"
)

func block(path string) (uint64, bool) {
	var st unix.Stat_t
	err := unix.Stat(path, &st)
	return uint64(st.Rdev), err == nil && st.Mode&unix.S_IFMT == unix.S_IFBLK
}
func devno(d uint64) string { return fmt.Sprintf("%d:%d", unix.Major(d), unix.Minor(d)) }
func attr(path string) string {
	data, _ := os.ReadFile(path)
	return strings.TrimSpace(string(data))
}
func arrayState(degraded, missing int, action string) string {
	// mdadm may start RAID5 with all disks attached and one rebuilding.
	if missing > 0 || degraded > 0 && !(degraded == 1 && action == "recover") {
		return "degraded"
	}
	if activeSync(action) {
		return "syncing"
	}
	return "online"
}

func activeSync(action string) bool {
	switch action {
	case "recover", "resync", "reshape", "check", "repair":
		return true
	}
	return false
}

// A consistency check does not imply a failed disk. Report the operation
// separately from array health, even if progress is not available yet.
func (a *Array) readSync(md, action string) {
	a.SyncAction, a.SyncPercent, a.SyncBytesPerSecond = "", nil, 0
	if !activeSync(action) {
		return
	}
	a.SyncAction = action
	done, total, ok := strings.Cut(attr(md+"sync_completed"), "/")
	if !ok {
		return
	}
	n, errN := strconv.ParseUint(strings.TrimSpace(done), 10, 64)
	d, errD := strconv.ParseUint(strings.TrimSpace(total), 10, 64)
	if errN != nil || errD != nil || d == 0 || n > d {
		return
	}
	a.SyncPercent = new(100 * (float64(n) / float64(d)))
	// Linux md reports a rolling average in KiB/s.
	if rate, err := strconv.ParseUint(attr(md+"sync_speed"), 10, 64); err == nil && rate <= math.MaxUint64/1024 {
		a.SyncBytesPerSecond = rate * 1024
	}
}

var errIdentity = errors.New("RAID oder zugehörige Laufwerke nicht eindeutig erkannt")

// Resolve the generated md UUID and compare the kernel's actual members by
// block device number. During creation a missing or additional disk is fatal.
func (c Config) device(a *Array, fresh bool) (uint64, error) {
	path := sysexec.MDPath(c.ID)
	dev, ok := block(path)
	if !ok {
		return 0, errIdentity
	}
	sys := "/sys/dev/block/" + devno(dev)
	md := sys + "/md/"
	if attr(md+"level") != c.Level || attr(md+"raid_disks") != strconv.Itoa(len(c.ByIDs)) ||
		attr(md+"uuid") != c.ID {
		return 0, errIdentity
	}
	degraded, e := strconv.Atoi(attr(md + "degraded"))
	if e != nil || degraded < 0 {
		return 0, errIdentity
	}
	slaves, e := os.ReadDir(sys + "/slaves")
	if e != nil || len(slaves) == 0 || len(slaves) > len(c.ByIDs) {
		return 0, errIdentity
	}
	missing := len(c.ByIDs) - len(slaves)
	if fresh && missing != 0 || missing > degraded {
		return 0, errIdentity
	}
	expected := map[string]bool{}
	for _, id := range c.ByIDs {
		d, ok := block(id)
		if ok {
			expected[devno(d)] = true
		}
	}
	for _, s := range slaves {
		id := attr(sys + "/slaves/" + s.Name() + "/dev")
		if !expected[id] {
			return 0, errIdentity
		}
		delete(expected, id)
	}
	action := attr(md + "sync_action")
	state := arrayState(degraded, missing, action)
	if fresh {
		if state == "degraded" || attr(sys+"/ro") != "0" {
			return 0, errIdentity
		}
		return dev, nil
	}
	fs, ok := block("/dev/disk/by-uuid/" + c.FSID)
	if !ok || fs != dev {
		return 0, errIdentity
	}
	if a != nil {
		a.State = state
		a.readSync(md, action)
	}
	return dev, nil
}

func (c Config) mounted(a *Array, dev uint64) bool {
	path := root + "/" + c.ID
	fd, e := unix.Open(path, unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if e != nil {
		return false
	}
	defer unix.Close(fd)
	var st unix.Stat_t
	var fs unix.Statfs_t
	if unix.Fstat(fd, &st) != nil || uint64(st.Dev) != dev || unix.Fstatfs(fd, &fs) != nil || fs.Type != unix.EXT4_SUPER_MAGIC || fs.Bsize <= 0 {
		return false
	}
	id, e := safeopen.MountID(fd)
	if e != nil || id == 0 {
		return false
	}
	if a != nil {
		a.Path = path
		a.MountID = id
		a.TotalBytes = fs.Blocks * uint64(fs.Bsize)
		a.AvailableBytes = fs.Bavail * uint64(fs.Bsize)
	}
	return true
}

func (c Config) Attach() error {
	dev, err := c.device(nil, false)
	if err != nil {
		return err
	}
	path := root + "/" + c.ID
	for _, p := range []string{root, path} {
		if err := os.Mkdir(p, 0700); err != nil && !errors.Is(err, os.ErrExist) {
			return err
		}
		fi, e := os.Lstat(p)
		if e != nil || !fi.IsDir() {
			return errIdentity
		}
	}
	if c.mounted(nil, dev) {
		return nil
	}
	// Do not cover existing files or another (even empty) mount.
	parent, e := os.Open(root)
	if e != nil {
		return e
	}
	defer parent.Close()
	dir, e := os.Open(path)
	if e != nil {
		return e
	}
	defer dir.Close()
	base, e := safeopen.MountID(int(parent.Fd()))
	if e != nil {
		return e
	}
	id, e := safeopen.MountID(int(dir.Fd()))
	if e != nil || base != id {
		return errIdentity
	}
	if entries, e := os.ReadDir(path); e != nil || len(entries) != 0 {
		return errors.New("RAID-Zielordner ist nicht leer")
	}
	if err := unix.Mount(sysexec.MDPath(c.ID), path, "ext4", unix.MS_NOSUID|unix.MS_NODEV, ""); err != nil {
		return err
	}
	if !c.mounted(nil, dev) {
		return errIdentity
	}
	return nil
}
