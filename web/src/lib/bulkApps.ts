// Mehrere Apps auf einmal starten, stoppen oder aktualisieren: höchstens zwei
// zugleich, jedes Ergebnis einzeln. Läuft weiter, wenn das Fenster zugeht.
import { useSyncExternalStore } from 'react'
import { api, ApiError, enc, errorText, sessionEnd, type S } from '../api/client'

export type BulkAction = 'start' | 'stop' | 'update'
/** unknown: gestartet, aber der Ausgang ließ sich nicht mehr abfragen. */
export type BulkStep = 'waiting' | 'running' | 'done' | 'failed' | 'unknown' | 'skipped'
export type BulkItem = { id: string; name: string; step: BulkStep; error?: string }
export type BulkRun = { action: BulkAction; items: BulkItem[]; active: boolean; stopping: boolean }

type BulkApp = Pick<S['App'], 'id' | 'name' | 'state'> & { busy?: boolean; updateAvailable?: boolean }

export const BULK_PARALLEL = 2

const isRunning = (a: BulkApp) => a.state === 'running' || a.state === 'partial'

/** Dieselben Bedingungen wie bei den Knöpfen der einzelnen App. */
export function canBulk(a: BulkApp, action: BulkAction): boolean {
  if (a.busy || a.state === 'installing' || a.state === 'removing' || a.state === 'updating') return false
  if (action === 'update') return !!a.updateAvailable
  return action === 'stop' ? isRunning(a) : !isRunning(a)
}

export type StepResult = { step: BulkStep; error?: string }

/** Arbeitet ids der Reihe nach ab, höchstens limit zugleich. Ein Fehler hält die übrigen nicht auf. */
export async function runLimited(ids: string[], limit: number, work: (id: string) => Promise<StepResult>, report: (id: string, r: StepResult) => void, stopped: () => boolean) {
  const queue = [...ids]
  const worker = async () => {
    for (let id = queue.shift(); id !== undefined; id = queue.shift()) {
      if (stopped()) {
        report(id, { step: 'skipped' })
        continue
      }
      report(id, { step: 'running' })
      try {
        report(id, await work(id))
      } catch (e) {
        report(id, { step: 'failed', error: errorText(e) })
      }
    }
  }
  await Promise.all(Array.from({ length: Math.min(limit, ids.length) }, worker))
}

export function bulkCounts(items: BulkItem[]) {
  const count = (step: BulkStep) => items.filter((i) => i.step === step).length
  const done = count('done')
  const failed = count('failed')
  const unknown = count('unknown')
  const skipped = count('skipped')
  return { total: items.length, done, failed, unknown, skipped, finished: done + failed + unknown + skipped }
}

/* ---------------------------------------------------------------- Ablauf */

let run: BulkRun | undefined
const listeners = new Set<() => void>()
const set = (next: BulkRun | undefined) => {
  run = next
  for (const l of listeners) l()
}
const subscribe = (l: () => void) => {
  listeners.add(l)
  return () => void listeners.delete(l)
}
export const useBulkRun = () => useSyncExternalStore(subscribe, () => run, () => run)

const pause = (ms: number, signal: AbortSignal) =>
  new Promise<void>((resolve) => {
    const end = () => {
      clearTimeout(timer)
      signal.removeEventListener('abort', end)
      resolve()
    }
    const timer = setTimeout(end, ms)
    signal.addEventListener('abort', end)
  })

type Timing = { poll: number; wait: number }
const TIMING: Timing = { poll: 1500, wait: 6500 }
const TRIES = 20

async function order(id: string, action: BulkAction, signal: AbortSignal, wait: number): Promise<string> {
  for (let n = 1; ; n++) {
    try {
      return (await api.post<S['JobStarted']>(`/apps/${enc(id)}/actions`, { action })).jobId
    } catch (e) {
      // Der Server nimmt nur etwa zehn Aufträge je Minute an – dann eben warten.
      if (!(e instanceof ApiError) || e.status !== 429 || n >= TRIES || signal.aborted) throw e
      await pause(wait, signal)
    }
  }
}

async function follow(jobId: string, signal: AbortSignal, poll: number): Promise<StepResult> {
  for (let misses = 0; misses < TRIES && !signal.aborted; ) {
    await pause(poll, signal)
    try {
      const job = await api.get<S['Job']>('/jobs/' + enc(jobId), signal)
      misses = 0
      if (job.state === 'done') return { step: 'done' }
      if (job.state === 'failed') return { step: 'failed', error: job.error || job.message }
    } catch (e) {
      if (e instanceof ApiError && e.status === 404) break
      misses++
    }
  }
  return { step: 'unknown' }
}

/** Startet einen Durchlauf. Läuft schon einer, passiert nichts. */
export async function startBulk(action: BulkAction, apps: { id: string; name: string }[], timing = TIMING): Promise<void> {
  if (run?.active || !apps.length) return
  const signal = sessionEnd()
  // Nach einer Abmeldung geht dieser Durchlauf niemanden mehr etwas an.
  signal.addEventListener('abort', () => set(undefined), { once: true })
  set({ action, items: apps.map(({ id, name }) => ({ id, name, step: 'waiting' })), active: true, stopping: false })
  const report = (id: string, r: StepResult) => {
    if (!signal.aborted && run) set({ ...run, items: run.items.map((i) => (i.id === id ? { ...i, error: undefined, ...r } : i)) })
  }
  const work = async (id: string) => follow(await order(id, action, signal, timing.wait), signal, timing.poll)
  await runLimited(apps.map((a) => a.id), BULK_PARALLEL, work, report, () => signal.aborted || !!run?.stopping)
  if (!signal.aborted && run) set({ ...run, active: false, stopping: false })
}

/** Laufende Aufträge gehen zu Ende, wartende beginnen nicht mehr. */
export const stopBulk = () => run?.active && set({ ...run, stopping: true })

export const clearBulk = () => run && !run.active && set(undefined)
