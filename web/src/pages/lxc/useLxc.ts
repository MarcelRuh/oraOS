import { useCallback, useEffect, useMemo, useRef, useState } from 'react'
import { api, ApiError, errorText } from '../../api/client'
import { useApi, useInterval } from '../../lib/useApi'
import { usePrefs } from '../../lib/prefs'
import { useLeaveWarning } from '../vms/useLeaveWarning'
import { type Body, doneText, type Failure, type LxcList, normalize, ownerOf, progressText } from './types'

const FAST = 3000
const SLOW = 8000

// Eine Stelle für Liste, laufende Aktion und Fehler. Der Server arbeitet Aktionen nacheinander ab,
// deshalb gibt es auch hier immer nur eine. wanted = LXC wurde schon geöffnet, shown = gerade zu sehen.
export function useLxc(wanted: boolean, shown: boolean) {
  const { t } = usePrefs()
  const { data, error, loading, reload } = useApi<LxcList>(wanted ? '/lxc' : null)
  const list = useMemo(() => (data ? normalize(data) : null), [data])
  const [op, setOp] = useState<Body | null>(null)
  const [failure, setFailure] = useState<Failure | null>(null)
  const [notice, setNotice] = useState('')
  const running = useRef(false)
  const alive = useRef(true)
  const text = useRef(t)
  useEffect(() => {
    text.current = t
  })
  useEffect(() => {
    alive.current = true
    return () => {
      alive.current = false
    }
  }, [])

  const busy = op !== null || (list?.busy ?? false)
  const pending = list?.containers.some(c => c.cpuPending || /^(starting|stopping|freezing|aborting)$/i.test(c.state))
  useInterval(() => void reload(), busy || pending ? FAST : SLOW, wanted && (shown || op !== null))
  useLeaveWarning(op !== null)

  // extra trägt nur die Bestätigung; sie gehört nicht zum gemerkten Auftrag.
  const run = useCallback(async (body: Body, extra?: { confirm: string }): Promise<string | null> => {
    if (running.current) return text.current('Es läuft noch eine andere Aktion. Bitte kurz warten.', 'Another action is still running. Please wait a moment.')
    running.current = true
    setOp(body)
    setFailure(null)
    setNotice('')
    let problem: string | null = null
    try {
      await api.post('/lxc', { ...body, ...extra })
      if (alive.current) setNotice(doneText(body, text.current))
    } catch (e) {
      const code = e instanceof ApiError ? e.code : ''
      problem = errorText(e)
      // Der Dienst antwortet nur auf Deutsch. Die Adresse soll man auch auf Englisch selbst korrigieren können.
      if (code === 'ip') problem = text.current(problem, 'This address cannot be used, most likely because it is already taken. Please enter a different one.')
      if (alive.current) setFailure({ body, owner: ownerOf(body), code, text: problem })
    }
    // Erst den neuen Stand holen, dann die Knöpfe wieder freigeben.
    if (alive.current) await reload()
    running.current = false
    if (alive.current) setOp(null)
    return problem
  }, [reload])

  const dismiss = useCallback(() => setFailure(null), [])
  return { list, error, loading, reload, op, busy, failure, dismiss, notice, run, progress: op ? progressText(op, t) : '' }
}
export type Lxc = ReturnType<typeof useLxc>

// Nach einer Aktion ist der gedrückte Knopf oft weg. Dann geht der Tastaturfokus an das Ergebnis statt verloren.
export function useRefocus(op: Body | null, shown: boolean, ids: (body: Body) => string[]) {
  const last = useRef<Body | null>(null)
  const latest = useRef(ids)
  useEffect(() => {
    latest.current = ids
  })
  useEffect(() => {
    if (op) {
      last.current = op
      return
    }
    const body = last.current
    last.current = null
    if (body && shown) focusFirst(latest.current(body))
  }, [op, shown])
}

export function focusFirst(ids: string[]) {
  if (document.activeElement && document.activeElement !== document.body) return
  for (const id of ids) {
    const el = document.getElementById(id)
    if (el) return el.focus({ preventScroll: true })
  }
}

export const cardId = (name: string) => `lxc-card-${name}`
