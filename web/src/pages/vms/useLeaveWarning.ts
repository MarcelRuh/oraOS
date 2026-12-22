// useLeaveWarning fragt nach, bevor der Tab während einer laufenden Anfrage schließt.
import { useEffect } from 'react'

export function useLeaveWarning(active: boolean) {
  useEffect(() => {
    if (!active) return
    const warn = (e: BeforeUnloadEvent) => e.preventDefault()
    window.addEventListener('beforeunload', warn)
    return () => window.removeEventListener('beforeunload', warn)
  }, [active])
}
