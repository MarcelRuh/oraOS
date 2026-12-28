import type { Lang } from './prefs'

const UNITS = ['B', 'KB', 'MB', 'GB', 'TB', 'PB']
const RAM_UNITS = ['B', 'KiB', 'MiB', 'GiB', 'TiB', 'PiB']

function formatBytes(n: number | undefined, lang: Lang, base: number, units: string[]): string {
  if (n === undefined || !Number.isFinite(n)) return '–'
  let v = n
  let i = 0
  while (v >= base && i < units.length - 1) {
    v /= base
    i++
  }
  const digits = v >= 100 || i === 0 ? 0 : 1
  return v.toLocaleString(lang === 'en' ? 'en-US' : 'de-DE', { maximumFractionDigits: digits }) + ' ' + units[i]
}

export function bytes(n: number | undefined, lang: Lang = 'de'): string {
  return formatBytes(n, lang, 1000, UNITS)
}

// Gleiche Einheiten wie bei der RAM-Zuteilung einer VM.
export function ramUsage(n: number | undefined, lang: Lang, estimated = false): string {
  const value = formatBytes(n, lang, 1024, RAM_UNITS)
  return estimated && Number.isFinite(n) ? '≈ ' + value : value
}

/** Deutsch mit Abstand vor dem Prozentzeichen, Englisch ohne. */
export const percentSign = (lang: Lang) => (lang === 'en' ? '%' : ' %')

// 100 % pro Kern. Auch eine sehr kleine Last von echtem Leerlauf unterscheiden.
export function cpuUsage(n: number | undefined, lang: Lang): string {
  if (n === undefined || !Number.isFinite(n)) return '–'
  if (n > 0 && n < 0.1) return (lang === 'de' ? '< 0,1' : '< 0.1') + percentSign(lang)
  return n.toLocaleString(lang, { maximumFractionDigits: 1 }) + percentSign(lang)
}

export function rate(n: number, lang: Lang = 'de'): string {
  return bytes(n, lang) + '/s'
}

export function dateTime(s: string | undefined, lang: Lang = 'de'): string {
  if (!s) return '–'
  const d = new Date(s)
  if (Number.isNaN(d.getTime())) return '–'
  return d.toLocaleString(lang === 'en' ? 'en-GB' : 'de-DE', { dateStyle: 'medium', timeStyle: 'short' })
}

export function duration(sec: number, lang: Lang = 'de'): string {
  const d = Math.floor(sec / 86400)
  const h = Math.floor((sec % 86400) / 3600)
  const m = Math.floor((sec % 3600) / 60)
  if (lang === 'en') {
    if (d > 0) return `${d} d ${h} h`
    if (h > 0) return `${h} h ${m} min`
    return `${m} min`
  }
  if (d > 0) return `${d} ${d === 1 ? 'Tag' : 'Tage'} ${h} Std.`
  if (h > 0) return `${h} Std. ${m} Min.`
  return `${m} Min.`
}

export function percent(v: number, lang: Lang = 'de'): string {
  return Math.round(v).toLocaleString(lang === 'en' ? 'en-US' : 'de-DE') + percentSign(lang)
}

// GB-Eingabe in Bytes (Dezimal, wie Festplattenhersteller).
export function gbToBytes(gb: string): number {
  const v = Number(gb.replace(',', '.'))
  return Number.isFinite(v) && v > 0 ? Math.round(v * 1e9) : 0
}

export function bytesToGb(b: number): string {
  return b > 0 ? String(Math.round((b / 1e9) * 10) / 10) : ''
}
