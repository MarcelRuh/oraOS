// Live-Systemwerte für die ganze Oberfläche: ein Store auf Modulebene, damit
// Verlauf und Herzschlag beim Seitenwechsel erhalten bleiben. Erster Stand per
// API, danach alle 2 s über den Ereignis-Kanal (stats).
import { useSyncExternalStore } from 'react'
import { api, errorText, type S } from '../api/client'
import { onEvent, useEvents } from './events'
import { useApi, useInterval, type Loaded } from './useApi'

export type Stats = S['SystemStats']
export type Sample = { cpu: number; rx: number; tx: number }
export type Level = 'ok' | 'warn' | 'crit'
export type Health = { level: Level; reason?: 'cpu' | 'mem' | 'temp' | 'pool'; pool?: string }
export type PoolState = { name: string; health: string }
type Readings = { s?: Stats; hist: Sample[]; beat: number; error: string }
export type Live = Readings & { health: Health }
export type HomePools = Loaded<{ pools: S['Pool'][] }>

// so viele Messpunkte zeigen Puls und Netzwerk-Verlauf
export const HISTORY = 40

// virtuelle Netzwerkkarten (Docker, VPN …) zählen nicht mit
const virtualNic = /^(lo|veth|docker|br-|virbr|tap|tun)/
export const nics = (s: Stats) => s.net.filter((n) => !virtualNic.test(n.name))

export function sample(s: Stats): Sample {
  return nics(s).reduce((a, n) => ({ ...a, rx: a.rx + n.rxBytesPerSec, tx: a.tx + n.txBytesPerSec }), { cpu: s.cpuPercent, rx: 0, tx: 0 })
}

export const memPercent = (s: Stats) => (s.memTotalBytes > 0 ? (s.memUsedBytes / s.memTotalBytes) * 100 : 0)

export function hottest(s: Stats): number | undefined {
  return s.temps.length ? Math.max(...s.temps.map((x) => x.celsius)) : undefined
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

let state: Readings = { hist: [], beat: 0, error: '' }
const listeners = new Set<() => void>()
let off: (() => void) | null = null
let loading = false

function set(next: Partial<Readings>) {
  state = { ...state, ...next }
  for (const l of listeners) l()
}

function push(s: Stats, beat: boolean) {
  set({ s, hist: [...state.hist.slice(-(HISTORY - 1)), sample(s)], beat: beat ? state.beat + 1 : state.beat, error: '' })
}

// Eine Abfrage pro Schreibtisch für die Statusanzeige und die Speicherkarte.
// Bei der ersten Verbindung läuft die Abfrage bereits, nach einem Ausfall nachholen.
export function useHomePools(isAdmin: boolean): HomePools {
  const pools = useApi<{ pools: S['Pool'][] }>(isAdmin ? '/pools' : null)
  useEvents(['pool.changed', 'disks.changed', 'ws.reconnected'], () => void pools.reload())
  useInterval(() => void pools.reload(), 60_000)
  return pools
}

function start() {
  off = onEvent(['stats'], (m) => push(m.data as Stats, true))
  if (state.s || loading) return
  loading = true
  api
    .get<Stats>('/system/stats')
    .then((s) => {
      if (!state.s) push(s, false)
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

// useLiveStats liefert Werte, Verlauf, Herzschlag (zählt bei jeder Messung hoch) und Gesamtzustand.
export function useLiveStats(pools: PoolState[] | undefined): Live {
  const readings = useSyncExternalStore(subscribe, snapshot)
  return { ...readings, health: health(readings.s, readings.hist, pools) }
}
