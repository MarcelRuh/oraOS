import type { S } from '../api/client'

// A new channel belongs to each mounted desktop. Byte updates never redraw its windows.
export function uploadChannel() {
  let snapshot = ''
  const listeners = new Set<() => void>()
  return {
    subscribe(fn: () => void) {
      listeners.add(fn)
      return () => { listeners.delete(fn) }
    },
    read: () => snapshot,
    publish(next: string) {
      if (snapshot === next) return
      snapshot = next
      for (const fn of listeners) fn()
    },
  }
}

type Transfer = { state: string; loaded: number; file: { size: number } }
export function transferStatus(items: readonly Transfer[]) {
  const transfers = items.filter(i => i.state !== 'canceled')
  if (!transfers.length) return ''
  let done = 0, bytes = 0, total = 0, errors = 0, paused = 0
  for (const i of transfers) {
    total += i.file.size
    bytes += i.state === 'done' ? i.file.size : Math.min(i.loaded, i.file.size)
    if (i.state === 'done') done++
    if (i.state === 'error') errors++
    if (i.state === 'paused') paused++
  }
  return [done, transfers.length, total ? Math.floor(bytes * 100 / total) : 0, errors, paused].join(',')
}

export function targetFor(kind: string) {
  const key = kind.toLowerCase().split(/[.:-]/)[0]
  if (kind.toLowerCase().includes('backup')) return '/backup'
  switch (key) {
    case 'app': case 'apps': case 'catalog': return '/apps'
    case 'vm': case 'lxc': return '/vms'
    case 'disk': case 'smart': return '/disks'
    case 'pool': case 'zfs': case 'storage': case 'dataset': return '/storage'
    case 'files': case 'file': return '/files'
    case 'share': case 'shares': return '/shares'
    case 'system': return '/system'
    case 'update': return '/system?tab=update'
    default: return '/notifications'
  }
}

export function grouped(list: S['Notification'][]) {
  const groups = new Map<string, S['Notification'][]>()
  for (const entry of list) {
    const key = JSON.stringify([entry.source, entry.level, entry.title])
    const group = groups.get(key)
    if (group) group.push(entry)
    else groups.set(key, [entry])
  }
  return [...groups.values()]
}

export function seenKey(id: number, name: string) {
  return 'oraos.notifySeen.v2.' + JSON.stringify([id, name])
}
