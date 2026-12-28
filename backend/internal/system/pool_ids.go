package system

import (
	"context"
	"strconv"
	"time"

	"oraos/internal/sysexec"
	"oraos/internal/zfs"
)

// A missing ZFS module must never prevent an emergency settings export.
func PoolIDs(ctx context.Context, run sysexec.Runner) map[string]string {
	if run == nil {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	res, err := run.Run(ctx, sysexec.ZpoolStatusJSON())
	if err != nil {
		return nil
	}
	return poolIDs(res.Stdout)
}

func validPoolID(s string) bool {
	id, e := strconv.ParseUint(s, 10, 64)
	return e == nil && id > 0 && strconv.FormatUint(id, 10) == s
}

func poolIDs(raw []byte) map[string]string {
	pools, err := zfs.ParseStatus(raw)
	if err != nil || len(pools) > 128 {
		return nil
	}
	ids := make(map[string]string, len(pools))
	for _, p := range pools {
		if p.Name != "" && len(p.Name) <= 255 && validPoolID(p.GUID) {
			ids[p.Name] = p.GUID
		}
	}
	return ids
}
