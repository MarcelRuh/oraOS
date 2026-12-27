// Stand eines Downloads aus Job.result.download – nur gemeldete Bytes, keine Schätzung aus dem Gesamtfortschritt.
import type { S } from '../api/client'
import { bytes, duration, rate } from './format'
import type { Lang } from './prefs'

export type JobDownload = { received: number; total: number; bytesPerSecond?: number; etaSeconds?: number }

const amount = (v: unknown): v is number => typeof v === 'number' && Number.isFinite(v) && v >= 0

/** Unbrauchbare Angaben zählen als „kein Download“. */
export function jobDownload(result: S['Job']['result'] | undefined): JobDownload | undefined {
  const d = result?.download as Partial<Record<keyof JobDownload, unknown>> | null | undefined
  if (!d || !amount(d.received) || !amount(d.total) || (!d.received && !d.total)) return undefined
  return {
    received: d.received,
    total: d.total,
    ...(amount(d.bytesPerSecond) && d.bytesPerSecond > 0 && { bytesPerSecond: d.bytesPerSecond }),
    ...(amount(d.etaSeconds) && { etaSeconds: d.etaSeconds }),
  }
}

/** Unter einer Minute in Fünferschritten, damit die Anzeige nicht flackert. */
export function remaining(sec: number, lang: Lang): string {
  if (sec < 60) return `${Math.max(5, Math.ceil(sec / 5) * 5)} ${lang === 'en' ? 's' : 'Sek.'}`
  return duration(Math.ceil(sec / 60) * 60, lang)
}

export type DownloadText = { amount: string; percent?: number; pace: string }

export function downloadText(d: JobDownload, lang: Lang): DownloadText {
  const en = lang === 'en'
  const known = d.total > 0 && d.received <= d.total
  const done = known && d.received === d.total
  const pace = done
    ? []
    : [
        d.bytesPerSecond ? rate(d.bytesPerSecond, lang) : '',
        known && d.etaSeconds !== undefined ? (en ? `about ${remaining(d.etaSeconds, lang)} left` : `noch etwa ${remaining(d.etaSeconds, lang)}`) : '',
      ].filter(Boolean)
  return {
    amount: known ? `${bytes(d.received, lang)} ${en ? 'of' : 'von'} ${bytes(d.total, lang)}` : bytes(d.received, lang),
    ...(known && { percent: Math.floor((d.received / d.total) * 100) }),
    pace: pace.join(' · '),
  }
}
