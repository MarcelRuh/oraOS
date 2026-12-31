package lxc

import (
	"context"
	"strings"

	"oraos/internal/single"
	"oraos/internal/svc"
)

const singlePrefix = "oraos-single-"

// Incus pool names must not contain the colon used in the public storage ID.
func singleID(pool string) string {
	suffix, ok := strings.CutPrefix(pool, singlePrefix)
	if !ok || single.VirtualUUID("single:"+suffix) == "" {
		return ""
	}
	return "single:" + suffix
}

func (s *Service) singleSource(id string, create bool) (string, error) {
	d := s.Single.Current()
	uuid := single.VirtualUUID(id)
	if uuid != "" && d != nil && d.ID == id {
		if dir, err := single.GuestDir(d.Root, "lxc-"+uuid, create); err == nil {
			return dir, nil
		}
	}
	return "", svc.Conflict("lxc_storage", "Die Einzelfestplatte für diesen Container ist nicht verfügbar. Prüfe sie unter „Speicher“.")
}

// Only use our own dir pool and the exact source on the verified disk.
func (s *Service) ensureSingle(ctx context.Context, id string, create bool) error {
	source, err := s.singleSource(id, create)
	if err != nil {
		return err
	}
	return s.ensure(ctx, "storage-pools", singlePrefix+single.VirtualUUID(id), fields{"source": source}, "dir", create)
}
