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

export function targetFor(kind: string, title?: string) {
  // Ältere Meldungen kennen nur Quelle und Titel. Ziele bleiben feste, interne Routen.
  if (kind === 'backup' && title === 'Dateisynchronisation') return '/backup?tab=sync'
  if (kind === 'system') {
    if (title === 'Unterbrechungsfreie Stromversorgung' || title === 'Automatisches Ausschalten fehlgeschlagen') return '/system?tab=energy'
    if (title === 'Systemdienst ausgefallen' || title === 'Raspberry Pi') return '/system?tab=diagnostics'
    if (title === 'Hintergrundaufgaben warten') return '/tasks'
  }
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

const words = (value: unknown) => (typeof value === 'string' ? value.trim() : '')

/** Der Befund eines gescheiterten App-Auftrags. Ältere und andere Aufträge haben keinen. */
export function jobIssue(job: { state: string; error?: string; result?: unknown }): S['AppIssue'] | undefined {
  if (job.state !== 'failed') return
  const raw = (job.result as { issue?: unknown } | null | undefined)?.issue as Partial<Record<keyof S['AppIssue'], unknown>> | null | undefined
  const [code, title, detail, hint] = [raw?.code, raw?.title, raw?.detail, raw?.hint].map(words)
  if (!code || code === 'ok' || !title || !detail) return
  const container = words(raw?.container)
  // Die freigegebene Auftragsmeldung kann eine konkrete fehlerhafte Einstellung nennen.
  const reason = words(job.error)
  const extra = ['config', 'architecture', 'docker', 'unknown'].includes(code) && reason &&
    reason !== title + '. ' + hint && reason !== detail + ' ' + hint && !detail.includes(reason)
    ? ' ' + reason : ''
  return {
    code: code as S['AppIssue']['code'],
    title, titleEn: words(raw?.titleEn) || title,
    detail: detail + extra, detailEn: (words(raw?.detailEn) || detail) + extra,
    hint, hintEn: words(raw?.hintEn) || hint,
    ...(container && { container }),
    ...(typeof raw?.exitCode === 'number' && { exitCode: raw.exitCode }),
  }
}

export function jobAppId(job: { result?: unknown }) {
  return words((job.result as { appId?: unknown } | null | undefined)?.appId)
}

/** Beendete Aufträge: die neuesten drei, dazu ältere Fehler mit Befund – je App nur der neueste. */
export function recentJobs<J extends { state: string; result?: unknown }>(jobs: readonly J[]): J[] {
  const known = new Set<string>()
  return jobs.filter(j => j.state === 'done' || j.state === 'failed').filter((j, i) => {
    if (!jobIssue(j)) return i < 3
    const app = jobAppId(j)
    const repeated = !!app && known.has(app)
    known.add(app)
    return i < 3 || !repeated
  })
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
