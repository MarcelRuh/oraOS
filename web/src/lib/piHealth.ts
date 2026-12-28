// Raspberry Pi: Welche Werte auffallen und was dagegen hilft.
import type { S } from '../api/client'
import type { IconName } from '../components/icons'
import { bytes, rate } from './format'

export type PiStatus = S['PiStatus']
type T = (de: string, en: string) => string
type Advice = NonNullable<PiStatus['advice']>[number]
export type PiTip = { id: Advice; title: string; text: string }

const TIPS: Record<Advice, { title: [string, string]; text: [string, string] }> = {
  power: {
    title: ['Stromversorgung zu schwach', 'Power supply too weak'],
    text: [
      'Verwende das offizielle Netzteil deines Pi und ein kurzes, kräftiges Kabel. Festplatten ohne eigenes Netzteil gehören an einen USB-Hub mit Stromanschluss.',
      'Use the official power supply for your Pi and a short, sturdy cable. Connect drives without their own power supply to a powered USB hub.',
    ],
  },
  heat: {
    title: ['Der Prozessor ist zu warm oder gebremst', 'The processor is too hot or slowed down'],
    text: [
      'Stell den Pi frei auf und gib ihm einen Kühlkörper oder Lüfter. Bis er abkühlt, laufen Apps langsamer.',
      'Give the Pi some space and a heat sink or fan. Apps run slower until it cools down.',
    ],
  },
  memory: {
    title: ['Arbeitsspeicher wird knapp', 'Memory is running low'],
    text: ['Stoppe Apps, die du gerade nicht brauchst, oder gib großen Apps eine Speichergrenze.', 'Stop apps you do not need right now, or set a memory limit for large apps.'],
  },
  swap: {
    title: ['Viel Speicher ist ausgelagert', 'A lot of memory is swapped out'],
    text: [
      'Der Arbeitsspeicher reicht für die laufenden Apps nicht aus. Das bremst den Pi und kann die SD-Karte abnutzen. Weniger Apps gleichzeitig helfen.',
      'There is not enough memory for the running apps. This slows the Pi down and can wear out the SD card. Running fewer apps at once helps.',
    ],
  },
  sd: {
    title: ['SD-Karte in Verwendung', 'SD card in use'],
    text: [
      'SD-Karten nutzen sich durch häufiges Schreiben ab. Lege App-Daten besser auf eine SSD oder Festplatte und sichere regelmäßig.',
      'SD cards wear out with frequent writing. Keep app data on an SSD or hard disk and back up regularly.',
    ],
  },
  sdBusy: {
    title: ['Auf die SD-Karte wird viel geschrieben', 'The SD card is being written to heavily'],
    text: [
      'Das verkürzt ihre Lebensdauer. Verlege App-Daten auf eine SSD oder Festplatte und prüfe, ob deine Sicherung aktuell ist.',
      'This shortens its life. Move app data to an SSD or hard disk and check that your backup is up to date.',
    ],
  },
}

/** Tipps in der Reihenfolge des Servers. Unbekannte Codes neuerer Versionen entfallen. */
export function piTips(p: PiStatus | undefined, t: T): PiTip[] {
  if (!p?.pi) return []
  return (p.advice ?? []).filter((id) => Object.hasOwn(TIPS, id)).map((id) => ({ id, title: t(...TIPS[id].title), text: t(...TIPS[id].text) }))
}

/** Nur was jetzt stört, gehört auf die Startseite – eine SD-Karte allein nicht. */
export const piProblems = (p: PiStatus | undefined, t: T): PiTip[] => piTips(p, t).filter((x) => x.id !== 'sd')

export type PiRow = { id: string; icon: IconName; label: string; text: string; bad: boolean; known: boolean }

const num = (v: number | undefined): v is number => typeof v === 'number' && Number.isFinite(v)
const MIB = 1 << 20

export function piRows(p: PiStatus, t: T, lang: 'de' | 'en'): PiRow[] {
  const none = t('nicht verfügbar', 'not available')
  const row = (id: string, icon: IconName, label: string, text: string | undefined, bad?: boolean): PiRow => ({ id, icon, label, text: text ?? none, bad: !!bad, known: text !== undefined })
  const flag = (v: boolean | undefined, yes: string, no: string) => (v === undefined ? undefined : v ? yes : no)
  const share = (part: number | undefined, whole: number | undefined, text: (a: string, b: string) => string) => (num(part) && num(whole) ? text(bytes(part * MIB, lang), bytes(whole * MIB, lang)) : undefined)
  const degrees = num(p.temperatureC) ? `${new Intl.NumberFormat(lang, { maximumFractionDigits: 1 }).format(p.temperatureC)} °C` : undefined
  return [
    row('power', 'power', t('Stromversorgung', 'Power supply'), flag(p.undervoltage, t('Unterspannung', 'Undervoltage'), t('In Ordnung', 'OK')), p.undervoltage),
    row('speed', 'cpu', t('Prozessortakt', 'Processor speed'),
      // Im Leerlauf taktet der Pi von selbst herunter, deshalb nur „aktuell“.
      [flag(p.throttled, t('Gebremst', 'Slowed down'), t('Volle Leistung', 'Full speed')),
        num(p.frequencyMHz) && p.frequencyMHz! > 0 ? `${t('aktuell', 'currently')} ${new Intl.NumberFormat(lang, { maximumFractionDigits: 0 }).format(p.frequencyMHz!)} MHz` : undefined].filter(Boolean).join(' · ') || undefined,
      p.throttled),
    row('temperature', 'temperature', t('Temperatur', 'Temperature'), degrees ?? flag(p.hot, t('Zu warm', 'Too hot'), t('In Ordnung', 'OK')), p.hot),
    row('memory', 'memory', t('Arbeitsspeicher', 'Memory'), share(p.availableMiB, p.totalMiB, (a, b) => t(`${a} von ${b} frei`, `${a} of ${b} free`)) ?? flag(p.lowMemory, t('Knapp', 'Low'), t('In Ordnung', 'OK')), p.lowMemory),
    row('swap', 'restore', t('Auslagerung (Swap)', 'Swap'), p.swapTotalMiB === 0 ? t('Nicht eingerichtet', 'Not set up') : (share(p.swapUsedMiB, p.swapTotalMiB, (a, b) => t(`${a} von ${b} belegt`, `${a} of ${b} used`)) ?? flag(p.highSwap, t('Hoch', 'High'), t('In Ordnung', 'OK'))), p.highSwap),
    row('sd', 'disk', t('SD-Karte', 'SD card'), p.sdCard && num(p.sdWriteBps) ? t(`Schreibt ${rate(p.sdWriteBps, lang)}`, `Writing ${rate(p.sdWriteBps, lang)}`) : flag(p.sdCard, t('Vorhanden, Schreibrate wird gemessen', 'Present, measuring write rate'), t('Keine', 'None')), p.advice?.includes('sdBusy')),
  ]
}
