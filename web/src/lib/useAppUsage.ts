import { useEffect, useState, useSyncExternalStore } from 'react'
import { api, errorText, type S } from '../api/client'
import { useEvents } from './events'

type Reading<T> = { items?: T[]; error?: string; next: number }

function subscribe(fn: () => void) {
  document.addEventListener('visibilitychange', fn)
  return () => document.removeEventListener('visibilitychange', fn)
}

const visible = () => document.visibilityState === 'visible'

// Messungen können länger als ein Intervall dauern. Erst nach der Antwort
// die nächste planen, damit die laufende Anfrage nicht immer wieder abbricht.
// key = Feld der Antwort mit der Liste.
export function useUsage<T>(path: string, enabled: boolean, interval: number, key = 'items') {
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
        const items = (await api.get<Record<string, T[] | undefined>>(path, signal))[key] ?? []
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
  }, [active, reading, path, interval, key])

  return { ...reading, reload }
}

export function useAppUsage(enabled: boolean, interval = 8000) {
  const reading = useUsage<S['AppUsage']>('/apps/metrics/usage', enabled, interval)
  useEvents(['apps.changed'], reading.reload)
  return reading
}
