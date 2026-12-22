import type { S } from '../api/client'

// Die Empfehlung kann Platten freilassen, selbst wenn es eine Option
// desselben Typs für alle Platten gibt (z. B. Zwei- und Dreifachspiegel).
export function poolLayouts({ recommended, options }: S['LayoutChoice'], selected: string[]) {
  const layouts = [
    recommended,
    ...(options ?? []).filter((o) => o.kind !== recommended.kind || o.diskCount !== recommended.diskCount),
  ]
  const choices = []
  for (const layout of layouts) {
    const disks = layout.vdevs.flatMap((v) => v.disks)
    const all = [...disks, ...(layout.unused ?? [])]
    const ids = new Set(all)
    // Jede gewählte Platte muss genau einmal als genutzt oder frei vorkommen.
    if (
      !disks.length ||
      disks.length !== layout.diskCount ||
      all.length !== selected.length ||
      ids.size !== all.length ||
      !selected.every((id) => ids.has(id))
    ) {
      return null
    }
    choices.push({ layout, disks })
  }
  return choices
}

// Wie in layout.Build zählt je Gruppe die kleinste Platte. Die Schätzung
// für die Nutzdaten kommt direkt vom Server, inklusive des ZFS-Abzugs.
export function poolCapacity(layout: S['Layout'], disks: S['Disk'][]) {
  const sizes = new Map(disks.map((disk) => [disk.byId, disk.sizeBytes]))
  let total = 0
  let redundancy = 0
  let unused = 0
  for (const group of layout.vdevs) {
    const n = group.disks.length
    const values = group.disks.map((id) => sizes.get(id) ?? 0)
    const smallest = Math.min(...values)
    if (!n || !smallest) return null
    const copies = { single: 0, mirror: n - 1, raidz1: 1, raidz2: 2 }[group.kind]
    redundancy += smallest * copies
    for (const size of values) {
      total += size
      unused += size - smallest
    }
  }
  const usable = layout.usableBytes
  const reserve = total - usable - redundancy - unused
  if (!(total > 0 && reserve >= 0)) return null
  return { total, usable, redundancy, unused, reserve }
}
