// UTC timestamp in the archive name, local calendar in the date picker.
export function archiveTime(name: string) {
  const match = /^oraos-files-(\d{4})(\d\d)(\d\d)-(\d\d)(\d\d)(\d\d)-[0-9a-f]{16}\.tar\.gz(?:\.age)?$/.exec(name)
  if (!match) return undefined
  const [,y,m,d,h,min,s] = match
  const iso = [y,m,d].join('-') + 'T' + [h,min,s].join(':') + '.000Z'
  const date = new Date(iso)
  return Number.isFinite(date.getTime()) && date.toISOString() === iso ? date : undefined
}

export function backupsByDate<T extends {path: string}>(items: T[], day: string) {
  const sorted = items.toSorted((a, b) => b.path.localeCompare(a.path))
  if (!day) return sorted
  const end = new Date(day + 'T00:00:00')
  end.setDate(end.getDate() + 1)
  return sorted.filter(item => {
    const stamp = archiveTime(item.path)
    return stamp && stamp < end
  }).slice(0, 1)
}

export function reclaimable(groups: { paths:string[]; bytes:number }[]) {
  return groups.reduce((sum,g) => sum + Math.max(0, g.paths.length - 1) * g.bytes, 0)
}
