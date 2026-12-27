// Laufende App-Installationen für die Startseite: eine Abfrage beim Öffnen, danach
// Ereignisse. Nur solange etwas installiert wird, gleicht ein ruhiger Takt nach.
import { useCallback, useEffect, useRef, useState } from 'react'
import { api, type S } from '../api/client'
import { jobAppId } from './activity'
import { useEvents } from './events'
import { useInterval, type Loaded } from './useApi'

/** percent fehlt, solange der Stand unbekannt ist. */
export type InstallStep = { waiting: boolean; percent?: number }
export type Install = InstallStep & { id: string; app: string }
type Job = S['Job']

function installOf(job: Job, known?: Install): Install | undefined {
  if (job.kind !== 'app.install' || (job.state !== 'queued' && job.state !== 'running')) return undefined
  const app = jobAppId(job) || known?.app
  if (!app) return undefined
  const waiting = job.state === 'queued'
  const measured = !waiting && Number.isFinite(job.progress) && job.progress >= 0
  return { id: job.id, app, waiting, ...(measured && { percent: Math.min(100, Math.floor(job.progress * 100)) }) }
}

/** Übernimmt neue Auftragsstände; ohne sichtbare Änderung bleibt es dieselbe Liste. */
export function withJobs(list: readonly Install[], jobs: readonly Job[]): readonly Install[] {
  let next = list
  for (const job of jobs) {
    const old = next.find((x) => x.id === job.id)
    const now = installOf(job, old)
    if (!now) next = old ? next.filter((x) => x !== old) : next
    else if (!old) next = [...next, now]
    else if (old.waiting !== now.waiting || old.percent !== now.percent) next = next.map((x) => (x === old ? now : x))
  }
  return next
}

/** Gemeinsamer Stand der genannten Apps (ein Ordner kann mehrere enthalten). */
export function installStep(apps: readonly string[], installs: readonly Install[]): InstallStep | undefined {
  if (!apps.length) return undefined
  const steps = apps.map((app) => installs.findLast((x) => x.app === app))
  if (steps.every((x) => x?.waiting)) return { waiting: true }
  let sum = 0
  for (const x of steps) {
    const value = x?.waiting ? 0 : x?.percent
    if (value === undefined) return { waiting: false }
    sum += value
  }
  return { waiting: false, percent: Math.floor(sum / steps.length) }
}

export function useAppInstalls(enabled: boolean, apps: Loaded<{ apps: S['App'][] }>): readonly Install[] {
  const [installs, setInstalls] = useState<readonly Install[]>([])
  const request = useRef<AbortController | null>(null)
  // Ereignisse während einer Abfrage sind neuer als deren Antwort.
  const newer = useRef<Job[]>([])

  const load = useCallback(async () => {
    request.current?.abort()
    const controller = new AbortController()
    request.current = controller
    newer.current = []
    try {
      const { jobs } = await api.get<{ jobs: Job[] }>('/jobs?limit=1&includeActive=true', controller.signal)
      if (!controller.signal.aborted) setInstalls(withJobs(withJobs([], jobs), newer.current))
    } catch {
      // Die Kachel zeigt weiter „Wird installiert“; Ereignisse und der nächste Abgleich holen den Stand nach.
    } finally {
      if (request.current === controller) request.current = null
    }
  }, [])

  useEffect(() => {
    if (!enabled) return
    void load()
    return () => request.current?.abort()
  }, [enabled, load])

  useEvents(['job', 'ws.reconnected'], (m) => {
    if (!enabled) return
    if (m.type === 'ws.reconnected') return void load()
    const job = m.data as Job | undefined
    if (job?.kind !== 'app.install') return
    if (request.current) newer.current.push(job)
    setInstalls((list) => withJobs(list, [job]))
  })

  // Installierende App ohne Auftrag: Wiederherstellung oder ein verpasstes Ende.
  const open = (apps.data?.apps ?? []).some((a) => a.state === 'installing' && !installs.some((x) => x.app === a.id))
  useInterval(
    () => {
      void load()
      if (open) void apps.reload()
    },
    10000,
    enabled && (open || installs.length > 0),
  )
  return installs
}
