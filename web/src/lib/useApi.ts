import { useCallback, useEffect, useRef, useState } from 'react'
import { api, errorText } from '../api/client'

export type Loaded<T> = {
  data: T | undefined
  error: string
  loading: boolean
  reload: () => Promise<void>
}

// useApi lädt path und hält das Ergebnis; reload() lädt still neu.
export function useApi<T>(path: string | null): Loaded<T> {
  const [data, setData] = useState<T>()
  const [error, setError] = useState('')
  const [loading, setLoading] = useState(path !== null)
  const seq = useRef(0)

  const reload = useCallback(async () => {
    if (path === null) return
    const n = ++seq.current
    try {
      const d = await api.get<T>(path)
      if (n === seq.current) {
        setData(d)
        setError('')
      }
    } catch (e) {
      if (n === seq.current) setError(errorText(e))
    } finally {
      if (n === seq.current) setLoading(false)
    }
  }, [path])

  useEffect(() => {
    // Daten vom Server laden (setState erst nach dem await)
    // eslint-disable-next-line react-hooks/set-state-in-effect
    void reload()
  }, [reload])

  return { data, error, loading, reload }
}

// useInterval ruft fn regelmäßig auf, solange die Seite sichtbar ist.
export function useInterval(fn: () => void, ms: number) {
  const ref = useRef(fn)
  useEffect(() => {
    ref.current = fn
  })
  useEffect(() => {
    const id = window.setInterval(() => {
      if (document.visibilityState === 'visible') ref.current()
    }, ms)
    return () => window.clearInterval(id)
  }, [ms])
}
