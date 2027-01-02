// Live-Systemwerte für die ganze Oberfläche: ein Store auf Modulebene, damit
// der Verlauf beim Seitenwechsel erhalten bleibt. Erster Stand per API, danach
// alle 2 s über den Ereignis-Kanal (stats).
import { useMemo, useSyncExternalStore } from 'react'
import { api, errorText, type S } from '../api/client'
import { onEvent, useEvents } from './events'
import { raidHealth } from './raidStorage'
import { useApi, useInterval, type Loaded } from './useApi'
import { useRaid } from './useRaid'

export type Stats = S['SystemStats']
// power fehlt, solange es keinen Messwert gibt. In der Stromkurve ist dort eine Lücke.
export type Sample = { cpu: number; rx: number; tx: number; power?: Stats['power'] }
export type Level = 'ok' | 'warn' | 'crit'
export type Health = { level: Level; reason?: 'cpu' | 'mem' | 'temp' | 'pool'; pool?: string }
export type PoolState = { name: string; health: string }
// offline: Die Verbindung ist unterbrochen, s ist also der letzte bekannte Stand.
type Readings = { s?: Stats; hist: Sample[]; error: string; offline: boolean }
export type Live = Readings & { health: Health }
// states: Pools und Linux-RAID zusammen, für die Statusanzeige.
export type HomePools = Loaded<{ pools: S['Pool'][] }> & { states: PoolState[] }

// so viele Messpunkte zeigen Puls und Netzwerk-Verlauf
export const HISTORY = 40

// virtuelle Netzwerkkarten (Docker, VPN …) zählen nicht mit
const virtualNic = /^(lo|veth|docker|br-|virbr|oraosbr|tap|tun)/
export const nics = (s: Stats) => s.net.filter((n) => !virtualNic.test(n.name))

export function sample(s: Stats): Sample {
  return nics(s).reduce((a, n) => ({ ...a, rx: a.rx + n.rxBytesPerSec, tx: a.tx + n.txBytesPerSec }), { cpu: s.cpuPercent, rx: 0, tx: 0, power: power(s) })
}

export const memPercent = (s: Stats) => (s.memTotalBytes > 0 ? (s.memUsedBytes / s.memTotalBytes) * 100 : 0)

export type Arc = { size: number; max?: number; hit?: number; note?: 'small' | 'over' }

// Der ZFS-Cache, sofern er zum belegten Speicher passt. Sonst undefined: kein ZFS, nur das geladene Modul ohne
// nennenswerten Inhalt oder ein fremder Wert (z. B. der des Hosts im Container). Ab 64 MB zählt er auch auf Systemen,
// auf denen das weniger als 1 % ist. max und hit fehlen bei älteren Daten, hit auch im Leerlauf.
function zfsArc(s: Stats, total: number, used: number): Arc | undefined {
  const size = s.zfsArcBytes ?? 0
  if (!(size > 0 && size >= Math.min(total * 0.01, 64e6) && size <= used)) return undefined
  const limit = s.zfsArcMaxBytes ?? 0
  const max = limit > 0 && limit <= total ? limit : undefined
  const rate = s.zfsArcHitPercent
  const hit = typeof rate === 'number' && rate >= 0 && rate <= 100 ? rate : undefined
  // Im Betrieb pendelt der Cache knapp um seine Grenze. Erst deutlich darüber gibt es etwas zu erklären.
  const note = max === undefined ? undefined : size > max * 1.02 ? 'over' : size < total * 0.01 && size < max / 2 ? 'small' : undefined
  return { size, max, hit, note }
}

// Unter Linux zählt der ZFS-Cache schon zum belegten Speicher. arc ist deshalb ein Teil von used:
// weder dazuzählen noch abziehen, denn ZFS gibt davon nur einen Teil und nicht immer sofort frei.
export function memory(s: Stats) {
  const total = Math.max(0, s.memTotalBytes)
  const used = Math.min(total, Math.max(0, s.memUsedBytes))
  return { total, used, available: total - used, arc: zfsArc(s, total, used), level: grade(memPercent(s), 90, 95) }
}

export function hottest(s: Stats): number | undefined {
  return s.temps.length ? Math.max(...s.temps.map((x) => x.celsius)) : undefined
}

// Nur echte Messwerte: Ein laufendes System braucht nie 0 W, das meldet höchstens ein stehender Zähler.
export function power(s: Stats): Stats['power'] {
  return s.power && s.power.watts >= 0.05 ? s.power : undefined
}

const rank: Record<Level, number> = { ok: 0, warn: 1, crit: 2 }

function grade(v: number | undefined, warn: number, crit: number): Level {
  if (v === undefined) return 'ok'
  if (v >= crit) return 'crit'
  return v >= warn ? 'warn' : 'ok'
}

// Speicher-Pools: eingeschränkt (ein Laufwerk fehlt) ist eine Warnung, ausgefallen kritisch.
function poolLevel(h: string): Level {
  switch (h.toUpperCase()) {
    case 'DEGRADED':
      return 'warn'
    case 'FAULTED':
    case 'UNAVAIL':
    case 'REMOVED':
      return 'crit'
    default:
      return 'ok'
  }
}

// health fasst CPU (Mittel der letzten Messungen), RAM, Temperatur und Speicher-Pools zu einem Zustand zusammen.
// Bei gleicher Stufe gewinnt der Pool – ein fehlendes Laufwerk ist wichtiger als kurze Last.
export function health(s: Stats | undefined, hist: Sample[], pools: PoolState[] = []): Health {
  let worst: Health = { level: 'ok' }
  for (const p of pools) {
    const level = poolLevel(p.health)
    if (rank[level] > rank[worst.level]) worst = { level, reason: 'pool', pool: p.name }
  }
  if (!s) return worst
  const recent = hist.slice(-3)
  const cpu = recent.length ? recent.reduce((a, x) => a + x.cpu, 0) / recent.length : s.cpuPercent
  const checks: [NonNullable<Health['reason']>, Level][] = [
    ['cpu', grade(cpu, 85, 95)],
    ['mem', grade(memPercent(s), 90, 95)],
    ['temp', grade(hottest(s), 80, 90)],
  ]
  let out: Health = worst
  for (const [reason, level] of checks) if (rank[level] > rank[out.level]) out = { level, reason }
  return out
}

let state: Readings = { hist: [], error: '', offline: false }
const listeners = new Set<() => void>()
let off: (() => void) | null = null
let loading = false

// Im versteckten Tab läuft der Verlauf weiter, nur gezeichnet wird nicht.
// Beim Zurückkehren meldet visibilitychange den neuesten Stand nach.
function notify() {
  if (document.visibilityState !== 'visible') return
  for (const l of listeners) l()
}

function set(next: Partial<Readings>) {
  state = { ...state, ...next }
  notify()
}

function push(s: Stats, offline = false) {
  set({ s, hist: [...state.hist.slice(-(HISTORY - 1)), sample(s)], error: '', offline })
}

// Eine Abfrage pro Schreibtisch für die Statusanzeige und die Speicherkarte.
// Bei der ersten Verbindung läuft die Abfrage bereits, nach einem Ausfall nachholen.
export function useHomePools(isAdmin: boolean): HomePools {
  const pools = useApi<{ pools: S['Pool'][] }>(isAdmin ? '/pools' : null)
  const raid = useRaid(isAdmin)
  const reload = () => {
    void pools.reload()
    void raid.reload()
  }
  useEvents(['pool.changed', 'disks.changed', 'ws.reconnected'], reload)
  useInterval(() => {
    void pools.reload()
    if (!raid.data?.arrays.length) void raid.reload()
  }, 60_000)
  return { ...pools, states: [...(pools.data?.pools ?? []), ...raidHealth(raid.data?.arrays ?? [])] }
}

function start() {
  const offStats = onEvent(['stats'], (m) => push(m.data as Stats))
  // Meldet sich nach jedem erfolglosen Versuch erneut. Erst die nächste Messung hebt den Zustand auf.
  const offClosed = onEvent(['ws.closed'], () => {
    if (!state.offline) set({ offline: true })
  })
  document.addEventListener('visibilitychange', notify)
  off = () => {
    offStats()
    offClosed()
    document.removeEventListener('visibilitychange', notify)
  }
  if (state.s || loading) return
  loading = true
  api
    .get<Stats>('/system/stats')
    .then((s) => {
      // Nur eine neue Live-Messung bestätigt, dass der Kanal wieder funktioniert.
      if (!state.s) push(s, state.offline)
    })
    .catch((e: unknown) => set({ error: errorText(e) }))
    .finally(() => {
      loading = false
    })
}

function subscribe(fn: () => void) {
  listeners.add(fn)
  if (listeners.size === 1) start()
  return () => {
    listeners.delete(fn)
    if (listeners.size === 0) {
      off?.()
      off = null
    }
  }
}

const snapshot = () => state
const paused = () => () => {}

export type Energy = 'eco' | 'balanced' | 'live'

function readEnergy(): Energy {
  try {
    const value = localStorage.getItem('oraos.energy')
    if (value === 'eco' || value === 'live') return value
  } catch {
    // Im privaten Modus gilt die Wahl bis zum Neuladen.
  }
  return 'balanced'
}

let energy = readEnergy()
export const getEnergy = () => energy
function watchEnergy(fn: () => void) {
  document.addEventListener('oraos:energy', fn)
  return () => document.removeEventListener('oraos:energy', fn)
}

export function useEnergy() {
  return useSyncExternalStore(watchEnergy, getEnergy)
}

export function setEnergy(value: Energy) {
  energy = value
  try {
    localStorage.setItem('oraos.energy', value)
  } catch {
    // Ohne lokalen Speicher funktioniert die Auswahl ebenfalls.
  }
  document.dispatchEvent(new Event('oraos:energy'))
}

// Beide Home-Kurven gemeinsam zeichnen. Kein zusätzlicher Timer,
// alle Punkte bleiben im Verlauf, der Aufgabenmanager bleibt live.
const homeListeners = new Set<() => void>()
let homeState = state
let stopHome: (() => void) | undefined
const homeSnapshot = () => (homeListeners.size ? homeState : state)

function watchHome() {
  let lastInput = Date.now()
  let skipped = 0
  homeState = state
  const draw = () => {
    if (homeState === state) return
    homeState = state
    skipped = 0
    for (const fn of homeListeners) fn()
  }
  const wake = (event: Event) => {
    if (energy === 'eco' && event.type !== 'visibilitychange' && event.type !== 'oraos:energy') return
    if (document.visibilityState !== 'visible') return
    lastInput = Date.now()
    draw()
  }
  const events = ['pointermove', 'pointerdown', 'keydown', 'wheel', 'visibilitychange', 'oraos:energy']
  for (const type of events) document.addEventListener(type, wake, { passive: true })
  const stop = subscribe(() => {
    const stride = energy === 'eco' ? 10 : energy === 'balanced' && Date.now() - lastInput >= 30_000 ? 5 : 1
    if (homeState.s && state.s && !state.error && !homeState.error && homeState.offline === state.offline && ++skipped < stride) {
      // Warnungen und Entwarnungen nie verzögern. Pooländerungen kommen separat per Props.
      const prev = health(homeState.s, homeState.hist)
      const next = health(state.s, state.hist)
      if (prev.level === next.level && prev.reason === next.reason) return
    }
    draw()
  })
  return () => {
    stop()
    for (const type of events) document.removeEventListener(type, wake)
  }
}

function subscribeHome(fn: () => void) {
  homeListeners.add(fn)
  if (homeListeners.size === 1) stopHome = watchHome()
  return () => {
    homeListeners.delete(fn)
    if (!homeListeners.size) {
      stopHome?.()
      stopHome = undefined
    }
  }
}

// Verdeckte Fenster lesen beim Einblenden sofort den aktuellen Stand.
// Die Statusleiste hält den gemeinsamen Verlauf auch in der Zwischenzeit aktuell.
export function useLiveStats(pools: PoolState[] | undefined, active = true, mode: 'live' | 'home' = 'live'): Live {
  const listen = mode === 'home' ? subscribeHome : subscribe
  const readings = useSyncExternalStore(active ? listen : paused, mode === 'home' ? homeSnapshot : snapshot)
  return { ...readings, health: health(readings.s, readings.hist, pools) }
}

// useLiveHealth liefert nur den Gesamtzustand und rendert erst, wenn er sich ändert.
// Als Text verglichen, weil health jedes Mal ein neues Objekt baut. Ohne Messung: undefined.
export function useLiveHealth(pools: PoolState[] | undefined): Health | undefined {
  const key = useSyncExternalStore(subscribe, () => (state.s && !state.offline ? JSON.stringify(health(state.s, state.hist, pools)) : ''))
  return useMemo(() => (key ? (JSON.parse(key) as Health) : undefined), [key])
}
