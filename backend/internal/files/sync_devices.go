package files

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"golang.org/x/sys/unix"
	"oraos/internal/sysexec"
	"oraos/internal/zfs"
)

// Prefer hardware identifiers. Some USB bridges expose a stable identifier
// only through udev. Do not use a /dev/sdX name, partition or filesystem ID.
func deviceAlias(disk string) string {
	for _, prefix := range []string{"wwn-", "nvme-eui.", "ata-", "usb-"} {
		aliases, _ := filepath.Glob("/dev/disk/by-id/" + prefix + "*")
		for _, link := range aliases {
			if resolved, e := filepath.EvalSymlinks(link); e == nil && resolved == "/dev/"+disk {
				return filepath.Base(link)
			}
		}
	}
	return ""
}

func (x *syncRun) media() []string {
	ids := make([]string, len(x.roots))
	for i, devices := range x.blockDevices() {
		ids[i] = mediaIDs(devices)
	}
	return ids
}

// A mounted ZFS dataset has a virtual dev_t. Map every mounted source
// dataset to its pool and count all member disks as one failure domain.
// Missing or ambiguous information yields an unknown result.
func (x *syncRun) blockDevices() [][]uint64 {
	devices := make([][]uint64, len(x.roots))
	var pools map[string][]uint64
	for i, r := range x.roots {
		if r == nil || r.dir == nil || r.network {
			continue
		}
		var fs unix.Statfs_t
		if unix.Fstatfs(int(r.dir.Fd()), &fs) != nil {
			continue
		}
		dev := devOf(r.dir)
		const zfsSuperMagic = 0x2fc12fc1
		if fs.Type != zfsSuperMagic {
			devices[i] = []uint64{dev}
			// A nested mount may be another view of the same volume.
			// Include its backing disks too, even if they overlap.
			for mount := range r.nested {
				var st unix.Stat_t
				if unix.Stat(mount, &st) != nil {
					devices[i] = nil
					break
				}
				if st.Dev != dev {
					devices[i] = append(devices[i], st.Dev)
				}
			}
			continue
		}
		if pools == nil {
			pools = x.jobs.Folders.Files.poolDevices(x.ctx)
		}
		members := pools[devPair(dev)]
		if len(members) == 0 {
			continue
		}
		devices[i] = append([]uint64(nil), members...)
		for mount := range r.nested {
			var st unix.Stat_t
			if unix.Stat(mount, &st) != nil || len(pools[devPair(st.Dev)]) == 0 {
				devices[i] = nil
				break
			}
			devices[i] = append(devices[i], pools[devPair(st.Dev)]...)
		}
	}
	return devices
}

func devPair(dev uint64) string { return fmt.Sprintf("%d:%d", unix.Major(dev), unix.Minor(dev)) }

func (svc *Service) poolDevices(parent context.Context) map[string][]uint64 {
	out := map[string][]uint64{}
	if svc.PoolStatus == nil {
		return out
	}
	ctx, cancel := context.WithTimeout(parent, 5*time.Second)
	defer cancel()
	res, err := svc.PoolStatus.Run(ctx, sysexec.ZpoolStatusJSON())
	if err != nil {
		return out
	}
	pools, err := zfs.ParseStatus(res.Stdout)
	if err != nil {
		return out
	}
	info, err := os.ReadFile("/proc/self/mountinfo")
	if err != nil {
		return out
	}
	byPool := map[string][]uint64{}
	for name, pool := range pools {
		if pool.State != "ONLINE" {
			continue
		}
		var devices []uint64
		for _, leaf := range pool.LeafPaths() {
			var st unix.Stat_t
			if !strings.HasPrefix(leaf, "/dev/") || filepath.Clean(leaf) != leaf || unix.Stat(leaf, &st) != nil || st.Mode&unix.S_IFMT != unix.S_IFBLK {
				devices = nil
				break
			}
			devices = append(devices, st.Rdev)
		}
		byPool[name] = devices
	}
	return mountedPools(string(info), byPool)
}

func mountedPools(info string, pools map[string][]uint64) map[string][]uint64 {
	out := map[string][]uint64{}
	for _, line := range strings.Split(info, "\n") {
		left, right, ok := strings.Cut(line, " - zfs ")
		if !ok {
			continue
		}
		fields := strings.Fields(left)
		dataset, _, _ := strings.Cut(right, " ")
		name, _, _ := strings.Cut(dataset, "/")
		if len(fields) > 2 && len(pools[name]) > 0 {
			out[fields[2]] = pools[name]
		}
	}
	return out
}
