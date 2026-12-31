package disks

import (
	"math"

	"oraos/internal/zfs"
)

// zfsDataBytes ist die Rohkapazität aller Datengeräte der importierten Pools:
// Spiegel und Parität zählen mit, Log, Cache, Spare, Special und Dedup nicht.
// Es zählt die Größe genau des Geräts, das ZFS benutzt, also bei einer
// Partition nur diese. Lässt sich ein einziges Datengerät nicht sicher
// zuordnen, ist das Ergebnis 0: Eine Teilsumme sähe wie eine gültige aus.
func (st *scanState) zfsDataBytes() uint64 {
	c := capacity{st: st, devs: map[string]blockDev{}, used: map[string]uint64{}, seen: map[string]bool{}}
	for _, t := range st.tops {
		// zvols, Loop-Geräte usw. liegen selbst auf Platten und zählten doppelt.
		if t.Type != "disk" || hiddenRe.MatchString(t.KName) {
			continue
		}
		c.devs[t.KName] = blockDev{disk: t, size: uint64(t.Size)}
		for _, p := range t.Children {
			if p.Type == "part" {
				c.devs[p.KName] = blockDev{disk: t, size: uint64(p.Size)}
			}
		}
	}
	var total uint64
	for name, p := range st.pools {
		n, ok := c.sum(p.Vdevs)
		if !ok || n > math.MaxUint64-total {
			st.log.Debug("Rohkapazität der ZFS-Pools nicht bestimmbar", "pool", name)
			return 0
		}
		total += n
	}
	return total
}

// blockDev ist eine ganze Platte oder eine Partition direkt darauf.
type blockDev struct {
	disk *node
	size uint64
}

type capacity struct {
	st   *scanState
	devs map[string]blockDev // kname → Gerät
	used map[string]uint64   // kname der Platte → von Pools belegte Bytes
	seen map[string]bool     // kname → schon gezählt
}

func (c *capacity) sum(vdevs []*zfs.Vdev) (total uint64, ok bool) {
	for _, v := range vdevs {
		n, ok := c.vdev(v)
		if !ok || n > math.MaxUint64-total {
			return 0, false
		}
		total += n
	}
	return total, len(vdevs) > 0
}

func (c *capacity) vdev(v *zfs.Vdev) (uint64, bool) {
	if len(v.Children) == 0 {
		return c.leaf(v)
	}
	if v.Type != "replacing" && v.Type != "spare" {
		return c.sum(v.Children)
	}
	// Altes und neues Gerät tragen vorübergehend dieselben Daten.
	var least uint64
	for i, child := range v.Children {
		n, ok := c.vdev(child)
		if !ok {
			return 0, false
		}
		if i == 0 || n < least {
			least = n
		}
	}
	return least, true
}

func (c *capacity) leaf(v *zfs.Vdev) (uint64, bool) {
	// Nur ein geöffnetes Gerät hat einen gültigen Pfad. Fehlt es, kann
	// dahinter inzwischen eine fremde Platte stehen.
	if v.Type != "disk" || v.Path == "" || v.State != "ONLINE" && v.State != "DEGRADED" {
		return 0, false
	}
	k, ok := c.st.kname(v.Path)
	if !ok || c.seen[k] {
		return 0, false
	}
	d, ok := c.devs[k]
	if !ok || d.size == 0 {
		return 0, false
	}
	// Mehr als die Platte fasst: ganze Platte und Partition zugleich belegt
	// oder widersprüchliche Größen.
	used, size := c.used[d.disk.KName], uint64(d.disk.Size)
	if used > size || d.size > size-used {
		return 0, false
	}
	c.seen[k] = true
	c.used[d.disk.KName] = used + d.size
	return d.size, true
}
