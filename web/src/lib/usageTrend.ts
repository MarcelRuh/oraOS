// Kleine Verbrauchskurven: die letzten Messungen je App. Sie stehen nur im
// Arbeitsspeicher dieser Seite; der lange Verlauf kommt vom Server.
import { useSyncExternalStore } from 'react'
import type { S } from '../api/client'

export type Trend = { cpu: readonly number[]; ram: readonly number[] }
export type Trends = ReadonlyMap<string, Trend>

/** So viele Messungen zeigt eine Kurve höchstens. */
export const TREND_LENGTH = 30
// Nach einer längeren Pause (Tab im Hintergrund) würde die Kurve eine Lücke verschweigen.
const PAUSE = 90_000

const add = (list: readonly number[], v: number | undefined) => (v === undefined || !Number.isFinite(v) ? list : [...list, v].slice(-TREND_LENGTH))

/** Nur gemessene Apps behalten; gestoppte und entfernte beginnen später neu. */
export function pushTrend(old: Trends, items: readonly S['AppUsage'][]): Trends {
  const next = new Map<string, Trend>()
  for (const app of items) {
    if (app.state === 'stopped') continue
    const known = old.get(app.id)
    const trend = { cpu: add(known?.cpu ?? [], app.cpuPercent), ram: add(known?.ram ?? [], app.memoryBytes) }
    if (trend.cpu.length || trend.ram.length) next.set(app.id, trend)
  }
  return next
}

let trends: Trends = new Map()
let last = 0
const listeners = new Set<() => void>()

export function recordTrend(items: readonly S['AppUsage'][], now = Date.now()) {
  trends = pushTrend(now - last > PAUSE ? new Map() : trends, items)
  last = now
  listeners.forEach((fn) => fn())
}

export function clearTrends() {
  trends = new Map()
  last = 0
  listeners.forEach((fn) => fn())
}

const subscribe = (fn: () => void) => {
  listeners.add(fn)
  return () => void listeners.delete(fn)
}

export const useTrends = () => useSyncExternalStore(subscribe, () => trends)

/**
 * Linie im Feld 100 × 24, neueste Messung rechts. floor verhindert, dass
 * Rauschen im Leerlauf wie eine hohe Last aussieht.
 */
export function trendPoints(values: readonly number[], floor: number): string {
  if (values.length < 2) return ''
  const max = Math.max(floor, ...values)
  const step = 100 / (TREND_LENGTH - 1)
  const start = 100 - (values.length - 1) * step
  return values.map((v, i) => `${(start + i * step).toFixed(1)},${(22 - (Math.max(0, v) / max) * 20).toFixed(1)}`).join(' ')
}
