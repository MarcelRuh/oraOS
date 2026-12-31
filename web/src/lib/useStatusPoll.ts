import { useEffect } from 'react'

// Solange ein Vorgang läuft, auch ohne WebSocket bis zum Ergebnis nachsehen:
// jeweils erst nach der vorigen Antwort und nur, solange die Seite sichtbar ist.
export function useStatusPoll(active: boolean, reload: () => Promise<void>, ms = 5000) {
  useEffect(() => {
    if (!active) return
    let stopped = false
    const poll = async () => {
      if (document.visibilityState === 'visible') await reload()
      if (!stopped) timer = window.setTimeout(poll, ms)
    }
    let timer = window.setTimeout(poll, ms)
    return () => {
      stopped = true
      window.clearTimeout(timer)
    }
  }, [active, reload, ms])
}
