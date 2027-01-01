import { useCallback, useEffect, useRef, useState } from 'react'
import { api, errorText } from '../api/client'

export type Loaded<T> = {
  data: T | undefined
  error: string
  loading: boolean
  reload: () => Promise<void>
  set: (data: T) => void
}

// useApi lädt path und hält das Ergebnis; reload() lädt still neu, set()
// übernimmt die Antwort eines Speicherns.
export function useApi<T>(path: string | null): Loaded<T> {
  const [result, setResult] = useState<{ path: string | null; data?: T; error: string; loading: boolean }>({ path, error: '', loading: path !== null })
  if (result.path !== path) setResult({ path, error: '', loading: path !== null })

  const activePath = useRef<string | null>(null)
  const request = useRef<AbortController | null>(null)

  const reload = useCallback(async () => {
    if (path === null || activePath.current !== path) return
    request.current?.abort()
    const controller = new AbortController()
    request.current = controller
    try {
      const data = await api.get<T>(path, controller.signal)
      if (!controller.signal.aborted) setResult({ path, data, error: '', loading: false })
    } catch (e) {
      // Kurz nach einem Wechsel gehört der Stand schon zur neuen Adresse, der Fehler nicht.
      if (!controller.signal.aborted) setResult((previous) => (previous.path === path ? { ...previous, error: errorText(e), loading: false } : previous))
    }
  }, [path])

  const set = useCallback((data: T) => {
    if (activePath.current !== path) return
    request.current?.abort() // eine laufende Abfrage wäre älter
    setResult({ path, data, error: '', loading: false })
  }, [path])

  useEffect(() => {
    activePath.current = path
    void reload()
    return () => {
      activePath.current = null
      request.current?.abort()
    }
  }, [path, reload])

  return { data: result.data, error: result.error, loading: result.loading, reload, set }
}

// useInterval ruft fn alle ms auf, solange der Tab sichtbar und active wahr ist.
// Sonst läuft gar kein Timer. Eine Pause verschiebt die Frist nicht: Ist sie bei
// der Rückkehr abgelaufen, folgt sofort genau ein Aufruf, sonst erst, wenn er fällig ist.
// Gibt fn ein Promise zurück, wartet der Takt darauf, höchstens STUCK lang: reload bricht
// die laufende Anfrage ab, ein langsamer Server käme sonst nie zu Wort.
const STUCK = 10_000
export function useInterval(fn: () => void | Promise<unknown>, ms: number, active = true) {
  const ref = useRef(fn)
  const due = useRef(0)
  const running = useRef<{ since: number } | null>(null)
  useEffect(() => {
    ref.current = fn
  })
  // Nur ein neuer Takt beginnt von vorn.
  useEffect(() => {
    due.current = Date.now() + ms
  }, [ms])
  useEffect(() => {
    if (!active) return
    let timer = 0
    const tick = () => {
      due.current = Date.now() + ms
      schedule()
      if (running.current && Date.now() - running.current.since < STUCK) return
      const result = ref.current()
      if (!(result instanceof Promise)) return
      const run = { since: Date.now() }
      running.current = run
      void result.finally(() => {
        if (running.current === run) running.current = null
      }).catch((error) => console.error('useInterval', error))
    }
    const schedule = () => {
      window.clearTimeout(timer)
      if (document.visibilityState !== 'visible') return
      // Auch wenn die Uhr zurückgestellt wurde, höchstens einen Takt warten.
      timer = window.setTimeout(tick, Math.min(ms, Math.max(0, due.current - Date.now())))
    }
    schedule()
    document.addEventListener('visibilitychange', schedule)
    return () => {
      window.clearTimeout(timer)
      document.removeEventListener('visibilitychange', schedule)
    }
  }, [ms, active])
}
