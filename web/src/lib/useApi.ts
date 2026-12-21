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
      if (!controller.signal.aborted) setResult((previous) => ({ ...previous, error: errorText(e), loading: false }))
    }
  }, [path])

  useEffect(() => {
    activePath.current = path
    void reload()
    return () => {
      activePath.current = null
      request.current?.abort()
    }
  }, [path, reload])

  return { data: result.data, error: result.error, loading: result.loading, reload }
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
