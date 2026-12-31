// Laufwerksübersicht, Platzprognose und Ruhezeiten: reine Auswertung ohne Oberfläche.
import type { S } from '../api/client'
import { driveGroups, driveState, type Drive } from '../components/DriveMap'
import type { IconName } from '../components/icons'
import type { Tone } from './labels'
import type { Lang } from './prefs'

type T = (de: string, en: string) => string

export type LookColor = '' | 'violet' | 'blue' | 'teal' | 'rose' | 'sand' | 'slate'
export type LookIcon = '' | 'disk' | 'media' | 'backup' | 'star' | 'camera' | 'folder' | 'image' | 'server' | 'vm' | 'lock'
export type DriveLook = { name: string; color: LookColor; icon: LookIcon }
export type DriveStatus = {
  byId: string
  standby: boolean
  temperatureC?: number
  health?: 'ok' | 'warning' | 'failing' | 'unknown'
  summary?: string
  checkedAt?: string
  wearPercent?: number
  badSectors?: number
  usb?: { mbps: number; slow: boolean; usb3: boolean; hub: boolean }
  look?: DriveLook
}
export type PoolForecast = {
  name: string
  totalBytes: number
  freeBytes: number
  samples: number
  spanDays: number
  state: 'collecting' | 'stable' | 'growing' | 'full'
  days?: number
  reliable: boolean
  points: { at: number; usedBytes: number }[]
}
export type DriveMapData = { disks: DriveStatus[]; pools: PoolForecast[] }

export const NAME_LENGTH = 40
export const plainLook: DriveLook = { name: '', color: '', icon: '' }

export const lookColors = (t: T): { id: LookColor; label: string }[] => [
  { id: '', label: t('Ohne Farbe', 'No colour') },
  { id: 'violet', label: t('Violett', 'Violet') },
  { id: 'blue', label: t('Blau', 'Blue') },
  { id: 'teal', label: t('Petrol', 'Teal') },
  { id: 'rose', label: t('Rosa', 'Rose') },
  { id: 'sand', label: t('Sand', 'Sand') },
  { id: 'slate', label: t('Grau', 'Grey') },
]

export const lookIcons = (t: T): { id: Exclude<LookIcon, ''>; icon: IconName; label: string }[] => [
  { id: 'disk', icon: 'disk', label: t('Festplatte', 'Disk') },
  { id: 'media', icon: 'media', label: t('Medien', 'Media') },
  { id: 'backup', icon: 'backup', label: t('Sicherung', 'Backup') },
  { id: 'star', icon: 'star', label: t('Stern', 'Star') },
  { id: 'camera', icon: 'camera', label: t('Kamera', 'Camera') },
  { id: 'folder', icon: 'folder', label: t('Ordner', 'Folder') },
  { id: 'image', icon: 'image', label: t('Bilder', 'Pictures') },
  { id: 'server', icon: 'server', label: t('Server', 'Server') },
  { id: 'vm', icon: 'vm', label: t('Virtuelle Maschine', 'Virtual machine') },
  { id: 'lock', icon: 'lock', label: t('Schloss', 'Lock') },
]

/** Kennung eines Laufwerks in der Adresse: der Name unter /dev/disk/by-id. */
export const driveId = (byId: string) => byId.split('/').pop() ?? byId

/* ---------------------------------------------------------------- Karte */

export type Tile = { drive: Drive; status?: DriveStatus; name: string }
export type Bay = { key: string; label: string; tiles: Tile[] }
export type Rack = { key: string; kind: 'pool' | 'raid' | 'free' | 'system' | 'single' | 'other'; pool?: S['Pool']; forecast?: PoolForecast; bays: Bay[] }

type Vdev = S['Vdev']
const contains = (v: Vdev, wanted: Vdev): boolean => v === wanted || Boolean(v.children?.some((c) => contains(c, wanted)))

/** In welchem Verbund des Speichers das Laufwerk steckt, z. B. „Spiegel 2“. */
export function raidOf(d: Pick<Drive, 'pool' | 'vdev'>, t: T): string {
  const { pool, vdev } = d
  if (!pool || !vdev) return ''
  const inside = (list: Vdev[] | undefined) => (list ?? []).find((v) => contains(v, vdev))
  const data = inside(pool.vdevs)
  if (data) {
    const nr = pool.vdevs.length > 1 ? ` ${pool.vdevs.indexOf(data) + 1}` : ''
    if (data.type === 'mirror') return t('Spiegel', 'Mirror') + nr
    if (data.type.startsWith('raidz')) {
      const level = /raidz([123])/.exec(data.name.toLowerCase())?.[1] ?? /raidz([123])/.exec(data.type)?.[1] ?? '1'
      return `RAID-Z${level}` + (nr && ` ·${nr}`)
    }
    if (data.type.startsWith('draid')) return 'dRAID' + nr
    if (data.type === 'replacing' || data.type === 'spare') return t('Austausch läuft', 'Being replaced')
    return t('Ohne Ausfallschutz', 'No redundancy')
  }
  if (inside(pool.spares)) return t('Reserve', 'Spare')
  if (inside(pool.cache)) return t('Lesecache', 'Read cache')
  if (inside(pool.logs)) return t('Schreibprotokoll', 'Write log')
  if (inside(pool.special)) return t('Metadaten', 'Metadata')
  if (inside(pool.dedup)) return t('Deduplizierung', 'Deduplication')
  return ''
}

/** Alle Laufwerke nach Speicher und Verbund sortiert, ergänzt um Messwerte und eigenes Aussehen. */
export function racks(disks: S['Disk'][], pools: S['Pool'][], data: DriveMapData | undefined, t: T): Rack[] {
  const known = new Map((data?.disks ?? []).map((d) => [d.byId, d]))
  return driveGroups(disks, pools).map((group) => {
    const bays: Bay[] = []
    for (const drive of group.drives) {
      const status = drive.disk?.byId ? known.get(drive.disk.byId) : undefined
      const label = raidOf(drive, t)
      const tile: Tile = { drive, status, name: status?.look?.name || drive.disk?.model || drive.name }
      const bay = bays.find((b) => b.label === label)
      if (bay) bay.tiles.push(tile)
      else bays.push({ key: label || 'einzeln', label, tiles: [tile] })
    }
    return { key: group.key, kind: group.kind, pool: group.pool, forecast: group.pool && data?.pools.find((p) => p.name === group.pool?.name), bays }
  })
}

const order: Tone[] = ['neutral', 'info', 'ok', 'warn', 'crit']
type Note = { tone: Tone; text: string }

/** Auffälliges an einem Laufwerk, das Dringendste zuerst. Leer heißt: nichts zu tun. */
export function driveNotes({ drive, status: s }: Pick<Tile, 'drive' | 'status'>, t: T, lang: Lang): Note[] {
  const out: Note[] = []
  if (s?.health === 'failing') out.push({ tone: 'crit', text: t('Das Laufwerk droht auszufallen. Sichere die Daten und tausche es.', 'This drive is about to fail. Back up your data and replace it.') })
  const wear = s?.wearPercent ?? 0
  if (wear >= 80) out.push({
    tone: wear >= 99 ? 'crit' : 'warn',
    text: t(`${wear} % der vorgesehenen Lebensdauer sind verbraucht. Plane einen Austausch ein.`, `${wear}% of the rated life is used. Plan a replacement.`),
  })
  const sectors = s?.badSectors ?? 0
  if (sectors > 0) {
    const n = sectors.toLocaleString(lang === 'en' ? 'en-US' : 'de-DE')
    out.push({
      tone: 'warn',
      text: sectors === 1
        ? t('1 defekter Sektor. Steigt die Zahl, tausche das Laufwerk.', '1 bad sector. Replace the drive if the number grows.')
        : t(`${n} defekte Sektoren. Steigt die Zahl, tausche das Laufwerk.`, `${n} bad sectors. Replace the drive if the number grows.`),
    })
  }
  // Die Zusammenfassung vom Server gibt es nur auf Deutsch, deshalb hier ein eigener Satz.
  if (s?.health === 'warning' && !out.length) out.push({ tone: 'warn', text: t('Die Selbstüberwachung meldet Auffälligkeiten. Öffne die Gesundheit für Einzelheiten.', 'Self-monitoring reports something unusual. Open Health for details.') })
  if (s?.usb?.slow) out.push({ tone: 'warn', text: usbAdvice(s.usb, t) })
  if (['errors', 'failed', 'missing'].includes(drive.condition)) {
    const state = driveState(drive, t)
    out.push({ tone: state.tone, text: state.text })
  }
  return out.sort((a, b) => order.indexOf(b.tone) - order.indexOf(a.tone))
}

function usbAdvice(usb: NonNullable<DriveStatus['usb']>, t: T): string {
  const speed = t(`Langsam verbunden (${usb.mbps} Mbit/s).`, `Slow connection (${usb.mbps} Mbit/s).`)
  if (!usb.usb3) return speed + ' ' + t('Das Laufwerk selbst kann vermutlich nur USB 2.', 'The drive itself probably only supports USB 2.')
  return speed + ' ' + (usb.hub
    ? t('Schließe es ohne Hub an einen USB-3-Anschluss an.', 'Connect it to a USB 3 port without the hub.')
    : t('Nutze einen USB-3-Anschluss und ein USB-3-Kabel.', 'Use a USB 3 port and a USB 3 cable.'))
}

/** Kurzer Zustand unter der Kachel. Eine Auffälligkeit geht vor dem Zustand im Speicher. */
export function tileState(tile: Pick<Tile, 'drive' | 'status'>, t: T, lang: Lang): { tone: Tone; short: string } {
  const base = driveState(tile.drive, t)
  if (base.tone === 'crit') return base
  const s = tile.status
  if (s?.health === 'failing') return { tone: 'crit', short: t('Ausfall droht', 'Failing') }
  if ((s?.wearPercent ?? 0) >= 80) return { tone: (s?.wearPercent ?? 0) >= 99 ? 'crit' : 'warn', short: t('Abgenutzt', 'Worn') }
  if (tile.drive.condition === 'errors') return base
  if (s?.usb?.slow) return { tone: 'warn', short: t('USB langsam', 'Slow USB') }
  return driveNotes(tile, t, lang).length ? { tone: 'warn', short: t('Auffällig', 'Check') } : base
}

/** Karte und Übersicht dürfen sich nicht widersprechen: Plakette und Satz berücksichtigen beide die Messwerte. */
export function cardState(tile: Pick<Tile, 'drive' | 'status'>, t: T, lang: Lang): { tone: Tone; short: string; text: string } {
  const base = driveState(tile.drive, t)
  const text = base.tone === 'crit' ? base.text : driveNotes(tile, t, lang)[0]?.text ?? base.text
  const { tone, short } = tileState(tile, t, lang)
  return { tone, short, text }
}

/* ---------------------------------------------------------------- Prognose */

/** Grobe Angabe: Eine Hochrechnung auf den Tag genau wäre vorgetäuscht. */
export function roughTime(days: number, t: T): string {
  if (days < 2) return t('etwa einem Tag', 'about a day')
  if (days < 14) return t(`etwa ${Math.round(days)} Tagen`, `about ${Math.round(days)} days`)
  if (days < 61) return t(`etwa ${Math.round(days / 7)} Wochen`, `about ${Math.round(days / 7)} weeks`)
  if (days < 700) return t(`etwa ${Math.round(days / 30.4)} Monaten`, `about ${Math.round(days / 30.4)} months`)
  const years = Math.round(days / 365)
  return years > 5 ? t('mehr als 5 Jahren', 'more than 5 years') : t(`etwa ${years} Jahren`, `about ${years} years`)
}

export function forecastText(f: PoolForecast, t: T): { tone: Tone; text: string; hint?: string } {
  const days = (n: number) => t(n === 1 ? '1 Tag' : `${n} Tagen`, n === 1 ? '1 day' : `${n} days`)
  if (f.state === 'full') return { tone: 'crit', text: t('Der Speicher ist voll.', 'The storage is full.') }
  if (f.state === 'collecting') return { tone: 'neutral', text: t('Prognose folgt, sobald genug Messwerte vorliegen.', 'A forecast follows once there are enough readings.') }
  const hint = f.reliable ? undefined : t(`Noch ungenau: Messwerte aus ${days(f.spanDays)}.`, `Still rough: readings from ${days(f.spanDays)}.`)
  if (f.state === 'stable' || f.days === undefined) return { tone: 'ok', text: t('Der Verbrauch wächst zurzeit nicht.', 'Usage is not growing at the moment.'), hint }
  return {
    tone: f.days < 14 ? 'crit' : f.days < 60 ? 'warn' : 'ok',
    text: t(`Voraussichtlich voll in ${roughTime(f.days, t)}.`, `Expected to be full in ${roughTime(f.days, t)}.`),
    hint,
  }
}

/** Messreihe als Linie in 100 × 24, waagerecht nach der Zeit und senkrecht bis zur Kapazität. */
export function forecastLine(f: Pick<PoolForecast, 'points' | 'totalBytes'>): string {
  const { points, totalBytes } = f
  const start = points[0]?.at ?? 0
  const span = (points.at(-1)?.at ?? 0) - start
  if (points.length < 2 || span <= 0 || totalBytes <= 0) return ''
  const n = (v: number) => String(Math.round(v * 10) / 10)
  return points.map((p) => `${n(((p.at - start) / span) * 100)},${n(24 - Math.min(1, Math.max(0, p.usedBytes / totalBytes)) * 24)}`).join(' ')
}

/* ---------------------------------------------------------------- Ruhezeiten */

export type SleepPlan = {
  id: string
  name: string
  days: number[]
  from: string
  to: string
  minutes: 0 | 10 | 20 | 30 | 60
  disks: string[]
  enabled: boolean
}

export const newPlan = (disks: string[]): SleepPlan => ({ id: '', name: '', days: [1, 2, 3, 4, 5, 6, 0], from: '23:00', to: '07:00', minutes: 10, disks, enabled: true })

/** Wochentage ab Montag; der Server zählt ab Sonntag = 0. */
export const weekdays = (t: T): { id: number; short: string; long: string }[] => [
  { id: 1, short: t('Mo', 'Mon'), long: t('Montag', 'Monday') },
  { id: 2, short: t('Di', 'Tue'), long: t('Dienstag', 'Tuesday') },
  { id: 3, short: t('Mi', 'Wed'), long: t('Mittwoch', 'Wednesday') },
  { id: 4, short: t('Do', 'Thu'), long: t('Donnerstag', 'Thursday') },
  { id: 5, short: t('Fr', 'Fri'), long: t('Freitag', 'Friday') },
  { id: 6, short: t('Sa', 'Sat'), long: t('Samstag', 'Saturday') },
  { id: 0, short: t('So', 'Sun'), long: t('Sonntag', 'Sunday') },
]

export function planDays(days: number[], t: T): string {
  const has = weekdays(t).filter((d) => days.includes(d.id))
  const key = has.map((d) => d.id).join('')
  if (has.length === 7) return t('Täglich', 'Every day')
  if (key === '12345') return t('Montag bis Freitag', 'Monday to Friday')
  if (key === '60') return t('Am Wochenende', 'Weekends')
  return has.map((d) => d.short).join(', ')
}

export function planTime(p: Pick<SleepPlan, 'from' | 'to'>, t: T): string {
  if (p.from === p.to) return t(`ab ${p.from}, 24 Stunden`, `from ${p.from}, 24 hours`)
  return `${p.from}–${p.to}` + (p.to < p.from ? t(' am Folgetag', ' the next day') : '')
}

export const planRule = (minutes: number, t: T) =>
  minutes ? t(`Ruhezustand nach ${minutes} Minuten`, `Standby after ${minutes} minutes`) : t('Wach lassen', 'Keep awake')
