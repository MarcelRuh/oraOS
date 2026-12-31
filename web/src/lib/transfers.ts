// Tempo und Restzeit laufender Übertragungen. Beides stammt nur aus gemeldeten Bytes
// oder Fortschritten; reicht das nicht für eine Aussage, bleibt die Angabe weg.
import { useEffect, useRef, useState } from 'react'
import type { S } from '../api/client'
import { downloadText, jobDownload, remaining, type JobDownload } from './download'
import { copyStatus, type CopyStatus } from './fileCopy'
import type { Status } from './fileSync'
import type { Lang } from './prefs'

type Limits = { window: number; span: number; steps: number }
const BYTES: Limits = { window: 10_000, span: 1_500, steps: 2 }
// Aufträge melden sich seltener und oft in Sprüngen: länger zusehen, bevor eine Restzeit erscheint.
const PROGRESS: Limits = { window: 120_000, span: 10_000, steps: 4 }
/** Längere Restzeiten sind bei stockender Übertragung reine Fantasie. */
const LONGEST = 30 * 86_400

/** Durchschnitt über das letzte Zeitfenster; ein Stillstand senkt ihn und löscht ihn schließlich. */
export function speedMeter({ window, span, steps }: Limits = BYTES) {
  let samples: { at: number; value: number }[] = []
  return {
    reset() { samples = [] },
    add(value: number, at = Date.now()) {
      const last = samples.at(-1)
      if (last && value < last.value) samples = []
      if (last?.value !== value) samples.push({ at, value })
      while (samples.length > 1 && samples[1].at <= at - window) samples.shift()
    },
    /** Einheiten je Sekunde */
    rate(at = Date.now()): number | undefined {
      while (samples.length > 1 && samples[1].at <= at - window) samples.shift()
      const last = samples.at(-1)
      if (!last || samples.length < steps) return undefined
      const took = at - Math.max(samples[0].at, at - window)
      return took >= span ? ((last.value - samples[0].value) * 1000) / took : undefined
    },
  }
}

type Rates = Record<string, number | undefined>

/** Misst mit jedem neuen Stand von `source` mit. `read` muss außerhalb der Komponente stehen. */
function useRates<V>(source: V | undefined, read: (source: V) => Record<string, number>, limits: Limits): Rates {
  const meters = useRef(new Map<string, ReturnType<typeof speedMeter>>())
  const [rates, setRates] = useState<Rates>({})
  useEffect(() => {
    if (!source) return
    const values = read(source)
    const known = meters.current
    for (const key of known.keys()) if (!(key in values)) known.delete(key)
    const next = Object.entries(values).map(([key, value]) => {
      const meter = known.get(key) ?? speedMeter(limits)
      known.set(key, meter)
      meter.add(value)
      return [key, meter.rate()] as const
    })
    setRates((old) => (next.length || Object.keys(old).length ? Object.fromEntries(next) : old))
  }, [source, read, limits])
  return rates
}

type Jobs = { jobs: S['Job'][] }
// Kopieraufträge melden Bytes, alle anderen nur ihren Fortschritt.
const jobProgress = ({ jobs }: Jobs) => Object.fromEntries(jobs.filter((j) => j.state === 'running' && !copyStatus(j)).map((j) => [j.id, j.progress]))
const copyBytes = ({ jobs }: Jobs) => Object.fromEntries(jobs.flatMap((j) => {
  const copy = j.state === 'running' && copyStatus(j)
  return copy && copy.phase === 'copying' ? [[j.id, copy.bytes]] : []
}))
const syncBytes = ({ status }: { status: Status }): Record<string, number> => (status.phase === 'copying' ? { [status.started ?? '']: status.transferred } : {})

/** Je Auftrag Bytes je Sekunde beim Kopieren, sonst Fortschritt je Sekunde. */
export function useJobRates(data: Jobs | undefined): Rates {
  const progress = useRates(data, jobProgress, PROGRESS)
  const copied = useRates(data, copyBytes, BYTES)
  return { ...progress, ...copied }
}
export const useSyncRate = (data: { status: Status } | undefined) => useRates(data, syncBytes, BYTES)[data?.status.started ?? '']

const timed = (left: number, rate: number | undefined) => (rate && left / rate < LONGEST ? { bytesPerSecond: rate, etaSeconds: left / rate } : rate ? { bytesPerSecond: rate } : {})

/* ---------------------------------------------------------------- Uploads */

type Upload = { state: string; loaded: number; file: { size: number } }

/** Anhang für den Stand aus transferStatus(): gesendete und alle Bytes, offener Rest, Bytes je Sekunde. */
export function uploadBytes(items: readonly Upload[], rate?: number): string {
  let sent = 0, total = 0, left = 0
  for (const { state, loaded, file } of items) {
    if (state === 'canceled') continue
    const done = state === 'done' ? file.size : Math.min(loaded, file.size)
    sent += done
    total += file.size
    // Angehaltene und gescheiterte Dateien laufen nicht weiter, zählen also nicht zur Restzeit.
    if (state === 'wait' || state === 'run') left += file.size - done
  }
  return [sent, total, left, Math.round(rate ?? 0)].join(',')
}

export function uploadPace(snapshot: string): JobDownload | undefined {
  const [sent, total, left, rate] = snapshot.split(',').slice(5).map(Number)
  if (!total || rate === undefined) return undefined
  return { received: sent, total, ...timed(left, rate) }
}

/* ---------------------------------------------------------------- Dateiabgleich und Aufträge */

/** Der Server kennt Tempo und Restzeit am besten; sonst zählen die gemessenen Bytes. */
export function syncPace(status: Status, measured?: number): JobDownload | undefined {
  if (status.phase !== 'copying' && status.phase !== 'paused') return undefined
  if (!(status.bytes > 0)) return undefined
  const received = Math.min(status.transferred, status.bytes)
  if (status.phase === 'paused') return { received, total: status.bytes }
  return {
    received,
    total: status.bytes,
    ...timed(status.bytes - received, status.speed || measured),
    ...(status.eta !== undefined && status.eta > 0 && { etaSeconds: status.eta }),
  }
}

export function paceText(d: JobDownload | undefined, lang: Lang): string {
  if (!d) return ''
  const { amount, pace } = downloadText(d, lang)
  return [amount, pace].filter(Boolean).join(' · ')
}

/** Beim Vorbereiten steht der Umfang noch nicht fest, bei einer offenen Frage ruht das Kopieren, beim Abbrechen wird aufgeräumt. */
const copyPace = ({ phase, bytes: received, totalBytes: total }: CopyStatus, rate: number | undefined): JobDownload | undefined =>
  phase === 'scanning' || phase === 'stopping' || !(total > 0) ? undefined : { received, total, ...(phase === 'copying' && timed(Math.max(0, total - received), rate)) }

/** Downloads und Kopien mit Bytes und Tempo, sonst die Restzeit aus dem beobachteten Fortschritt. */
export function jobPace(job: Pick<S['Job'], 'kind' | 'state' | 'progress' | 'result'>, rate: number | undefined, lang: Lang): string {
  if (job.state !== 'running') return ''
  const copy = copyStatus(job)
  if (copy) return paceText(copyPace(copy, rate), lang)
  const download = jobDownload(job.result)
  if (download) return paceText(download, lang)
  const { etaSeconds } = timed(1 - job.progress, rate) as { etaSeconds?: number }
  if (!etaSeconds || job.progress >= 1) return ''
  return lang === 'en' ? `about ${remaining(etaSeconds, lang)} left` : `noch etwa ${remaining(etaSeconds, lang)}`
}
