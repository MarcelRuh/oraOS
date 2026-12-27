// Betreuung einer App: Zeitplan für Updates, Warnschwellen, Rückkehr nach einem
// missglückten Update und Empfehlungen für kleine Geräte. Nur Logik, keine Oberfläche.
import type { S } from '../api/client'

export type AppCare = S['AppCare']
export type AppCareState = S['AppCareState']
type T = (de: string, en: string) => string

export const CARE_DEFAULT: AppCare = { time: '', days: [], cpu: 0, ramMiB: 0, rollback: false, autoRestart: false }
export const DAYS: readonly [string, string][] = [
  ['Mo', 'Mon'],
  ['Di', 'Tue'],
  ['Mi', 'Wed'],
  ['Do', 'Thu'],
  ['Fr', 'Fri'],
  ['Sa', 'Sat'],
  ['So', 'Sun'],
]

export const validTime = (v: string) => v === '' || /^([01]\d|2[0-3]):[0-5]\d$/.test(v)

/** Nur die Felder des Speicherns; alle sieben Tage heißen „täglich“. */
export function careBody(c: AppCare): AppCare {
  const days = [...new Set(c.days)].filter((d) => Number.isInteger(d) && d >= 1 && d <= 7).sort((a, b) => a - b)
  return { time: c.time, days: days.length === 7 ? [] : days, cpu: c.cpu, ramMiB: c.ramMiB, rollback: c.rollback, autoRestart: c.autoRestart ?? false }
}

export function sameCare(a: AppCare, b: AppCare): boolean {
  return JSON.stringify(careBody(a)) === JSON.stringify(careBody(b))
}

export function scheduleText(c: AppCare, t: T): string {
  const { days } = careBody(c)
  const when = days.length ? days.map((d) => t(...DAYS[d - 1]!)).join(', ') : t('täglich', 'daily')
  return c.time ? t(`${when} um ${c.time} Uhr`, `${when} at ${c.time}`) : t(`${when} bei der Prüfung`, `${when} during the check`)
}

/** Gesetzte Schwellen in einer Zeile; leer, wenn es keine gibt. */
export function thresholdText(c: AppCare | undefined, t: T): string {
  if (!c) return ''
  return [c.cpu > 0 && t(`CPU ab ${c.cpu} %`, `CPU from ${c.cpu}%`), c.ramMiB > 0 && t(`RAM ab ${c.ramMiB} MiB`, `RAM from ${c.ramMiB} MiB`)].filter(Boolean).join(' · ')
}

export type Tone = 'ok' | 'warn' | 'crit' | 'info' | 'neutral'

/** Ergebnis der Erreichbarkeitsprüfung; unbekannte Angaben bleiben ohne Anzeige. */
export function careStatus(status: string | undefined, t: T): { tone: Tone; text: string } | undefined {
  switch (status) {
    case 'healthy':
      return { tone: 'ok', text: t('Erreichbar', 'Reachable') }
    case 'starting':
      return { tone: 'info', text: t('Startet noch', 'Still starting') }
    case 'unreachable':
      return { tone: 'crit', text: t('Nicht erreichbar', 'Unreachable') }
    case 'unhealthy':
      return { tone: 'crit', text: t('Meldet eine Störung', 'Reports a problem') }
    case 'restarting':
      return { tone: 'warn', text: t('Startet immer wieder neu', 'Keeps restarting') }
    default:
      return undefined
  }
}

const MiB = 1024 * 1024
// Bis 8 GB RAM lohnen sich Grenzen besonders; Geräte melden etwas weniger als die Nennmenge.
const SMALL_RAM_MIB = 8.5 * 1024
const round = (mib: number) => Math.max(128, Math.ceil(mib / 128) * 128)

export type Advice = { id: string; tone: 'info' | 'warn'; de: string; en: string; memoryMiB?: number }

/**
 * Empfehlungen aus dem Arbeitsspeicher des Geräts, dem gemessenen Verbrauch und
 * den gesetzten Grenzen. Ohne Angabe zum Gerät gibt es keine.
 */
export function careAdvice({
  care,
  limits,
  usage,
  containers = 1,
}: {
  care: AppCareState | undefined
  limits?: { cpuLimit: number; memoryMiB: number }
  usage?: { cpuPercent?: number; memoryBytes?: number }
  containers?: number
}): Advice[] {
  const total = care?.ramTotalMiB ?? 0
  if (!care || !(total > 0) || (!care.pi && total > SMALL_RAM_MIB)) return []
  const out: Advice[] = []
  const used = usage?.memoryBytes === undefined ? undefined : usage.memoryBytes / MiB
  // Grenzen gelten je Container; der Verbrauch ist die Summe der ganzen App.
  const limit = limits?.memoryMiB ?? 0
  const allowed = limit * Math.max(1, containers)
  const gib = (mib: number, lang: string) => (mib / 1024).toLocaleString(lang, { maximumFractionDigits: 1 }) + ' GiB'
  if (used !== undefined && used > total * 0.5)
    out.push({
      id: 'heavy',
      tone: 'warn',
      de: `Die App belegt mehr als die Hälfte der ${gib(total, 'de')} Arbeitsspeicher. Lass daneben nur wenig laufen oder nutze ein Gerät mit mehr Speicher.`,
      en: `The app uses more than half of the ${gib(total, 'en')} of memory. Run little else alongside it, or use a device with more memory.`,
    })
  if (!limit && containers === 1 && used !== undefined && used > 0) {
    const memoryMiB = Math.min(round(used * 1.5), Math.floor((total * 0.75) / 128) * 128)
    if (memoryMiB > used)
      out.push({
        id: 'limit',
        tone: 'info',
        memoryMiB,
        de: `Ohne RAM-Grenze kann diese App andere verdrängen. Nach dem jetzigen Verbrauch passen etwa ${memoryMiB} MiB.`,
        en: `Without a memory limit this app can crowd out others. Based on current usage, about ${memoryMiB} MiB would fit.`,
      })
  }
  if (limit && containers === 1 && used !== undefined && used > limit * 0.9)
    out.push({
      id: 'tight',
      tone: 'warn',
      ...(round(limit * 1.5) <= total * 0.75 && { memoryMiB: round(limit * 1.5) }),
      de: 'Die RAM-Grenze ist fast erreicht. Darüber beendet das System die App.',
      en: 'The memory limit is almost reached. Beyond it, the system stops the app.',
    })
  if (allowed > total * 0.75)
    out.push({
      id: 'wide',
      tone: 'warn',
      de: `Die RAM-Grenzen erlauben zusammen ${allowed} MiB. Dem System und anderen Apps bleibt dann zu wenig von ${gib(total, 'de')}.`,
      en: `Together the memory limits allow ${allowed} MiB. That leaves too little of ${gib(total, 'en')} for the system and other apps.`,
    })
  if (usage?.cpuPercent !== undefined && usage.cpuPercent >= 150 && !limits?.cpuLimit)
    out.push({
      id: 'cpu',
      tone: 'info',
      de: 'Die App lastet gerade mehr als einen Kern aus. Eine CPU-Grenze oder niedrige Priorität hält das Gerät bedienbar.',
      en: 'The app is using more than one core right now. A CPU limit or low priority keeps the device responsive.',
    })
  if (care.pi)
    out.push({
      id: 'pi',
      tone: 'info',
      de: 'Raspberry Pi: Lege App-Daten möglichst auf eine SSD statt auf die SD-Karte und plane große Updates in ruhige Zeiten.',
      en: 'Raspberry Pi: keep app data on an SSD rather than the SD card if you can, and schedule large updates for quiet hours.',
    })
  return out
}
