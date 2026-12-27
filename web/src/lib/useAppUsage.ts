import { useEffect, useState, useSyncExternalStore } from 'react'
import { api, errorText, sessionEnd, type S } from '../api/client'
import { useEvents } from './events'
import { clearTrends, recordTrend } from './usageTrend'

type Reading<T> = { items?: T[]; error?: string; next: number }

function subscribe(fn: () => void) {
  document.addEventListener('visibilitychange', fn)
  return () => document.removeEventListener('visibilitychange', fn)
}

const visible = () => document.visibilityState === 'visible'

// Messungen können länger als ein Intervall dauern. Erst nach der Antwort
// die nächste planen, damit die laufende Anfrage nicht immer wieder abbricht.
export function useUsage<T>(path: string, enabled: boolean, interval: number, load?: (maxAge: number) => Promise<T[]>) {
  const tabVisible = useSyncExternalStore(subscribe, visible)
  const active = enabled && tabVisible
  const [reading, setReading] = useState<Reading<T>>({ next: 0 })
  const reload = () => setReading({ next: 0 })

  useEffect(() => {
    if (!active && !reading.next) return
    const controller = new AbortController()
    const { signal } = controller
    const poll = async () => {
      // Bei kurzem Fensterwechsel die aktuelle Messung behalten. Ist sie
      // inzwischen abgelaufen, erst beim Zurückkehren neu messen.
      if (!active) {
        setReading({ next: 0 })
        return
      }
      try {
        const items = load ? await load(interval * 0.6) : ((await api.get<{ items?: T[] }>(path, signal)).items ?? [])
        if (!signal.aborted) setReading({ items, next: Date.now() + interval })
      } catch (e) {
        if (!signal.aborted) setReading({ error: errorText(e), next: Date.now() + interval })
      }
    }
    const timer = window.setTimeout(poll, Math.max(0, reading.next - Date.now()))
    return () => {
      window.clearTimeout(timer)
      controller.abort()
    }
  }, [active, reading, path, interval, load])

  return { ...reading, reload }
}

// Startseite und Widget zeigen dieselben Werte: Eine laufende oder eben erst
// beendete Messung wird geteilt, statt Docker doppelt zu fragen.
const USAGE = '/apps/metrics/usage'
let running: Promise<S['AppUsage'][]> | undefined
let latest: { items: S['AppUsage'][]; at: number } | undefined
let session: AbortSignal | undefined

function measure(maxAge: number): Promise<S['AppUsage'][]> {
  if (session !== sessionEnd()) {
    session = sessionEnd()
    forget()
    clearTrends()
  }
  if (running) return running
  if (latest && Date.now() - latest.at < maxAge) return Promise.resolve(latest.items)
  const request = api.get<{ items?: S['AppUsage'][] }>(USAGE).then(({ items = [] }) => {
    // Nach einer Änderung oder Abmeldung zählt eine ältere Antwort nicht mehr.
    if (running === request) {
      latest = { items, at: Date.now() }
      recordTrend(items)
    }
    return items
  })
  running = request
  const done = () => {
    if (running === request) running = undefined
  }
  request.then(done, done)
  return request
}

function forget() {
  running = undefined
  latest = undefined
}

export function useAppUsage(enabled: boolean, interval = 8000) {
  const { items, error, next, reload } = useUsage<S['AppUsage']>(USAGE, enabled, interval, measure)
  const fresh = () => {
    forget()
    reload()
  }
  useEvents(['apps.changed'], fresh)
  return { items, error, next, reload: fresh }
}
