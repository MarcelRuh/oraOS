import type { S } from '../api/client'

type Pool = S['Pool']
type T = (de: string, en: string) => string

export function poolAccessible(p: Pool) {
  return ['ONLINE', 'DEGRADED'].includes(p.health.toUpperCase())
}

export function hasUsableSpace(p: Pool): p is Pool & { usableBytes: number; usableFreeBytes: number } {
  return !!p.usableBytes && p.usableFreeBytes !== undefined && p.usableFreeBytes <= p.usableBytes
}

// Nur tatsächlich nutzbaren Platz zählen. Bei fehlendem Wurzel-Dataset wäre
// die Rohgröße (z. B. inklusive RAID-Z-Parität) hier irreführend.
export function storageTotal(pools: Pool[]) {
  let size = 0
  let free = 0
  let omitted = 0
  for (const p of pools) {
    if (!poolAccessible(p) || !hasUsableSpace(p)) {
      omitted++
      continue
    }
    size += p.usableBytes
    free += p.usableFreeBytes
  }
  return { size, free, used: size - free, omitted }
}

// Nur Daten-vdevs bestimmen den Aufbau. Auch importierte oder gemischte
// Pools dürfen nicht versehentlich als ein einziger RAID-Typ erscheinen.
export function poolLayoutLabel(vdevs: Pool['vdevs'], t: T): string {
  if (!vdevs.length) return 'ZFS'
  const types = new Set(vdevs.map((v) => {
    if (v.type === 'raidz') return v.name.toLowerCase().replace(/-\d+$/, '').replace(/^raidz$/, 'raidz1')
    return v.type
  }))
  if (types.size > 1) return t('Gemischt', 'Mixed')
  if (types.has('mirror')) return vdevs.length === 1 ? 'RAID 1' : t('Spiegelverbund', 'Striped mirrors')
  if (types.has('disk')) return vdevs.length === 1 ? t('Einzelplatte', 'Single disk') : 'Stripe'
  const raid = types.has('raidz1') ? 'RAID-Z1' : types.has('raidz2') ? 'RAID-Z2' : types.has('raidz3') ? 'RAID-Z3' : 'ZFS'
  return vdevs.length > 1 ? `${vdevs.length} × ${raid}` : raid
}
