// Durchläufe der Dateiwerkzeuge: erst auf Knopfdruck und jederzeit abbrechbar.
import { useEffect, useRef, useState } from 'react'
import { api, errorText } from '../../api/client'

/** Ein Durchlauf auf Knopfdruck. Ein neuer Start oder das Schließen bricht den alten ab. */
export function useRun<R>() {
  const [state, setState] = useState<{ data?: R; error: string; busy: boolean }>({ error: '', busy: false })
  const running = useRef<AbortController | null>(null)
  useEffect(() => () => running.current?.abort(), [])
  const run = async (work: (signal: AbortSignal) => Promise<R>) => {
    running.current?.abort()
    const mine = new AbortController()
    running.current = mine
    setState({ error: '', busy: true })
    try {
      const data = await work(mine.signal)
      if (!mine.signal.aborted) setState({ data, error: '', busy: false })
    } catch (e) {
      if (!mine.signal.aborted) setState({ error: errorText(e), busy: false })
    }
  }
  const stop = () => {
    running.current?.abort()
    setState({ error: '', busy: false })
  }
  return { ...state, run, stop }
}

/** Wie api.post, aber abbrechbar. */
export async function post<R>(path: string, body: object, signal: AbortSignal): Promise<R> {
  return (await (await api.raw('POST', path, body, true, signal)).json()) as R
}
