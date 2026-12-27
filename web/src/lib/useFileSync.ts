import { useRef, useState } from 'react'
import { api, errorText } from '../api/client'
import { isActive, type Action, type Plan, type SyncView } from './fileSync'
import { useApi, useInterval } from './useApi'

const PATH = '/file-sync'
const LIVE = 1500
/** So viele schnelle Abfragen nach einer Aktion: Der Server antwortet, bevor sie wirkt. */
const FOLLOW_UP = 5
/** Danach gilt eine Abfrage als hängengeblieben und darf ersetzt werden. */
const STUCK = 10_000

export type FileSyncState = ReturnType<typeof useFileSync>

// Gemeinsamer Stand für die Sicherungsseite und die Startseite. slow ist der
// Takt in Ruhe – so fallen auch Starte per Zeitplan oder Anschluss auf.
export function useFileSync(slow = 15_000, active = true) {
  const view = useApi<SyncView>(PATH)
  const [hot, setHot] = useState(0)
  const [busy, setBusy] = useState<Action | 'save'>()
  const [error, setError] = useState('')
  const sending = useRef(false)
  const asked = useRef(0)
  const { data, set, reload } = view

  useInterval(() => {
    setHot((n) => Math.max(0, n - 1))
    // Ein neuer Abruf bricht den alten ab: Ein langsamer Server käme sonst nie zu Wort.
    if (sending.current || Date.now() - asked.current < STUCK) return
    asked.current = Date.now()
    void reload().finally(() => { asked.current = 0 })
  }, isActive(data?.status.phase) || hot > 0 ? LIVE : slow, active)

  const send = async (name: Action | 'save', request: () => Promise<SyncView>): Promise<SyncView | undefined> => {
    if (sending.current) return undefined
    sending.current = true
    setBusy(name)
    setError('')
    try {
      const next = await request()
      set(next)
      setHot(FOLLOW_UP)
      return next
    } catch (e) {
      setError(errorText(e))
      // Oft hat sich inzwischen der Plan oder der Lauf geändert.
      await reload()
      return undefined
    } finally {
      sending.current = false
      setBusy(undefined)
    }
  }

  return {
    data,
    loadError: view.error,
    reload,
    busy,
    error,
    clearError: () => setError(''),
    save: (plan: Plan) => send('save', () => api.put<SyncView>(PATH, plan)),
    act: (action: Action, revision: string, token?: string) => send(action, () => api.post<SyncView>(`${PATH}/${action}`, token ? { revision, token } : { revision })),
  }
}
