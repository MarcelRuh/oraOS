// Live-Systemwerte für die ganze Oberfläche: ein Store auf Modulebene, damit
// Verlauf und Herzschlag beim Seitenwechsel erhalten bleiben. Erster Stand per
// API, danach alle 2 s über den Ereignis-Kanal (stats).
import { useSyncExternalStore } from 'react'
import { ApiError, api, errorText, type S } from '../api/client'
import { onEvent } from './events'

export type Stats = S['SystemStats']
export type Sample = { cpu: number; rx: number; tx: number }
export type Level = 'ok' | 'warn' | 'crit'
export type Health = { level: Level; reason?: 'cpu' | 'mem' | 'temp' | 'pool'; pool?: string }
export type PoolState = { name: string; health: string }
export type Live = { s?: Stats; hist: Sample[]; beat: number; health: Health; error: string; pools: PoolState[] }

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

let state: Live = { hist: [], beat: 0, health: { level: 'ok' }, error: '', pools: [] }
const listeners = new Set<() => void>()
let off: (() => void) | null = null
let offPools: (() => void) | null = null
let poolTimer: ReturnType<typeof setInterval> | undefined
let loading = false

function set(next: Partial<Live>) {
  const merged = { ...state, ...next }
  merged.health = health(merged.s, merged.hist, merged.pools)
  state = merged
  for (const l of listeners) l()
}

function push(s: Stats, beat: boolean) {
  set({ s, hist: [...state.hist.slice(-(HISTORY - 1)), sample(s)], beat: beat ? state.beat + 1 : state.beat, error: '' })
}

// Pools lesen (nur Admins dürfen das). Ohne Rechte wird nicht weiter gefragt;
// andere Fehler lassen den letzten Stand stehen.
let poolsDenied = false
function loadPools() {
  if (poolsDenied) return
  api
    .get<{ pools: S['Pool'][] }>('/pools')
    .then((r) => set({ pools: (r.pools ?? []).map((p) => ({ name: p.name, health: p.health })) }))
    .catch((e: unknown) => {
      if (e instanceof ApiError && (e.status === 401 || e.status === 403)) {
        poolsDenied = true
        set({ pools: [] })
      }
    })
}

function start() {
  off = onEvent(['stats'], (m) => push(m.data as Stats, true))
  poolsDenied = false
  loadPools()
  offPools = onEvent(['pool.changed', 'disks.changed', 'ws.open'], loadPools)
  poolTimer = setInterval(loadPools, 60_000)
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
      offPools?.()
      offPools = null
      clearInterval(poolTimer)
    }
  }
}

const snapshot = () => state

// useLiveStats liefert Werte, Verlauf, Herzschlag (zählt bei jeder Messung hoch) und Gesamtzustand.
export function useLiveStats(): Live {
  return useSyncExternalStore(subscribe, snapshot)
}
