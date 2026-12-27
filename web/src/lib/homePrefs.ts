// Vorlieben der Startseite, je Konto. Der Server hält sie für alle Browser bereit;
// lokal gemerkt wirken sie sofort und auch dann, wenn er gerade nicht antwortet.
import { useCallback, useEffect, useSyncExternalStore } from 'react'
import { api, sessionEnd, type S } from '../api/client'
import type { AppSort } from './appSort'
import { onEvent } from './events'

export type HomePrefs = Omit<S['HomePreferences'], 'configured'>
type Field = keyof HomePrefs
/** pending: hier geändert, aber noch nicht beim Server angekommen. */
type Stored = { prefs: HomePrefs; pending: Field[] }

const KEY = 'oraos.homePrefs.'
// Frühere Ablage nur in diesem Browser; ihre Werte gelten beim ersten Mal weiter.
const OLD_SORT = 'oraos.appSort.'
const OLD_STATS = 'oraos.appStats.'
const DEFAULT_SORT: AppSort = { key: 'name', desc: false }
const FIELDS: readonly Field[] = ['count', 'hideStopped', 'favorites', 'stats', 'sort']
export const HOME_DEFAULT: HomePrefs = { count: 3, hideStopped: false, favorites: [], stats: false, sort: 'name:asc' }
/** Auswahl der Vorschau; 0 zeigt alle Apps. */
export const PREVIEW_COUNTS = [3, 5, 10, 0] as const

/** Gespeicherte Sortierung, z. B. „cpuPercent:desc“; Unbekanntes zählt als „nach Name“. */
export function parseSort(v: string | null): AppSort {
  const [key, dir] = (v ?? '').split(':')
  if ((key !== 'name' && key !== 'cpuPercent' && key !== 'memoryBytes') || (dir !== 'asc' && dir !== 'desc')) return DEFAULT_SORT
  return { key, desc: dir === 'desc' }
}

export const sortValue = (s: AppSort): HomePrefs['sort'] => `${s.key}:${s.desc ? 'desc' : 'asc'}`

/** Nur bekannte Werte; Fehlendes oder Unbekanntes kommt aus der Vorgabe. */
export function cleanPrefs(raw: unknown, base: HomePrefs = HOME_DEFAULT): HomePrefs {
  const v = (raw && typeof raw === 'object' ? raw : {}) as Partial<Record<Field, unknown>>
  return {
    count: PREVIEW_COUNTS.find((n) => n === v.count) ?? base.count,
    hideStopped: typeof v.hideStopped === 'boolean' ? v.hideStopped : base.hideStopped,
    favorites: Array.isArray(v.favorites) ? [...new Set(v.favorites.filter((id): id is string => typeof id === 'string' && id !== ''))] : base.favorites,
    stats: typeof v.stats === 'boolean' ? v.stats : base.stats,
    sort: typeof v.sort === 'string' ? sortValue(parseSort(v.sort)) : base.sort,
  }
}

const same = (a: unknown, b: unknown) => JSON.stringify(a) === JSON.stringify(b)
const pick = (from: HomePrefs, fields: readonly Field[]) => Object.fromEntries(fields.map((f) => [f, from[f]])) as Partial<HomePrefs>

/**
 * Stand nach dem Abgleich. Der Server gilt, hier Geändertes geht vor. Kennt er noch
 * nichts, gelten die lokalen Wünsche; eine unberührte Vorgabe wird nicht gesendet,
 * damit sie die Wünsche eines anderen Browsers nicht verdrängt.
 */
export function mergePrefs(server: Partial<S['HomePreferences']>, local: HomePrefs, pending: readonly Field[]): { prefs: HomePrefs; send: boolean } {
  if (server.configured === false) return { prefs: local, send: pending.length > 0 || !same(local, HOME_DEFAULT) }
  const known = cleanPrefs(server)
  const prefs = { ...known, ...pick(local, pending) }
  return { prefs, send: !same(prefs, known) }
}

/* ---------------------------------------------------------------- Ablage */

const listeners = new Set<() => void>()
// Ohne lokalen Speicher gilt die Wahl bis zum Neuladen.
const memory = new Map<string, string>()
const parsed = new Map<string, { raw: string | null; value: Stored }>()

function readRaw(key: string): string | null {
  try {
    return memory.get(key) ?? localStorage.getItem(key)
  } catch {
    return memory.get(key) ?? null
  }
}

/** Erste Vorgabe aus der früheren Ablage. */
function legacy(id: string): HomePrefs {
  return { ...HOME_DEFAULT, sort: sortValue(parseSort(readRaw(OLD_SORT + id))), stats: readRaw(OLD_STATS + id) === '1' }
}

function current(id: string): Stored {
  const raw = readRaw(KEY + id)
  const hit = parsed.get(id)
  if (hit && hit.raw === raw) return hit.value
  let data: { prefs?: unknown; pending?: unknown } = {}
  try {
    data = (raw && (JSON.parse(raw) as typeof data)) || {}
  } catch {
    // Unlesbares zählt wie nichts Gespeichertes.
  }
  const value: Stored = {
    prefs: cleanPrefs(data.prefs, legacy(id)),
    pending: Array.isArray(data.pending) ? FIELDS.filter((f) => (data.pending as unknown[]).includes(f)) : [],
  }
  parsed.set(id, { raw, value })
  return value
}

function store(id: string, value: Stored) {
  if (same(current(id), value)) return
  const raw = JSON.stringify(value)
  memory.set(KEY + id, raw)
  try {
    localStorage.setItem(KEY + id, raw)
  } catch {
    // Privater Modus oder voller Speicher
  }
  listeners.forEach((fn) => fn())
}

// Anderer Tab: Dort Geändertes geht der eigenen Merkhilfe vor.
function onStorage(e: StorageEvent) {
  if (e.key === null) memory.clear()
  else if (e.key.startsWith(KEY)) memory.delete(e.key)
  else return
  listeners.forEach((fn) => fn())
}

function subscribe(fn: () => void) {
  if (!listeners.size) window.addEventListener('storage', onStorage)
  listeners.add(fn)
  return () => {
    listeners.delete(fn)
    if (!listeners.size) window.removeEventListener('storage', onStorage)
  }
}

/* ---------------------------------------------------------------- Abgleich */

type Sync = { users: number; busy: boolean; again: boolean; at: number; stop?: () => void }
const syncs = new Map<string, Sync>()
const RECHECK = 15_000

function syncOf(id: string): Sync {
  let s = syncs.get(id)
  if (!s) syncs.set(id, (s = { users: 0, busy: false, again: false, at: 0 }))
  return s
}

// Erst lesen, dann nur Geändertes darüberlegen: So verdrängt ein Browser mit altem
// Stand nicht, was inzwischen anderswo gewählt wurde.
async function sync(id: string) {
  const s = syncOf(id)
  if (s.busy) {
    s.again = true
    return
  }
  s.busy = true
  const end = sessionEnd()
  try {
    do {
      s.again = false
      const server = await api.get<S['HomePreferences']>('/home/preferences', end)
      if (end.aborted) return
      const before = current(id)
      const { prefs, send } = mergePrefs(server, before.prefs, before.pending)
      if (send) await api.put('/home/preferences', prefs)
      if (end.aborted) return
      // Während der Anfrage Geändertes bleibt offen und folgt in der nächsten Runde.
      const now = current(id)
      const pending = now.pending.filter((f) => !before.pending.includes(f) || !same(now.prefs[f], before.prefs[f]))
      store(id, { prefs: { ...prefs, ...pick(now.prefs, pending) }, pending })
      s.at = Date.now()
      if (pending.length) s.again = true
    } while (s.again)
  } catch {
    // Lokal gilt die Wahl weiter. Neuer Versuch bei der nächsten Änderung, nach einer
    // Verbindungspause und bei der Rückkehr in diesen Tab.
  } finally {
    s.busy = false
    s.again = false
  }
}

function connect(id: string) {
  const s = syncOf(id)
  if (++s.users === 1) {
    const back = () => {
      if (document.visibilityState === 'visible' && Date.now() - s.at > RECHECK) void sync(id)
    }
    const off = onEvent(['ws.reconnected'], () => void sync(id))
    document.addEventListener('visibilitychange', back)
    window.addEventListener('focus', back)
    s.stop = () => {
      off()
      document.removeEventListener('visibilitychange', back)
      window.removeEventListener('focus', back)
    }
    void sync(id)
  }
  return () => {
    if (--s.users === 0) s.stop?.()
  }
}

/* ---------------------------------------------------------------- Hooks */

export function useHomePrefs(userId: number | string): [HomePrefs, (change: Partial<HomePrefs>) => void] {
  const id = String(userId)
  const read = () => current(id)
  const { prefs } = useSyncExternalStore(subscribe, read, read)
  useEffect(() => connect(id), [id])
  const set = useCallback(
    (change: Partial<HomePrefs>) => {
      const now = current(id)
      const next = cleanPrefs({ ...now.prefs, ...change })
      const changed = FIELDS.filter((f) => !same(next[f], now.prefs[f]))
      if (!changed.length) return
      store(id, { prefs: next, pending: FIELDS.filter((f) => now.pending.includes(f) || changed.includes(f)) })
      void sync(id)
    },
    [id],
  )
  return [prefs, set]
}

export const toggleFavorite = (favorites: readonly string[], id: string) => (favorites.includes(id) ? favorites.filter((x) => x !== id) : [...favorites, id])
