// Ressourcen: Sparmodus, freie Kapazität, Startreihenfolge, App-Speicher, Umzug
// und die Übersichten auf Home. Hier stehen nur die Daten der Schnittstelle und
// was sich ohne Oberfläche daraus ableiten lässt.
import type { S } from '../api/client'
import type { Tone } from './labels'

type T = (de: string, en: string) => string

/* ------------------------------------------------------- Sparmodus, Kapazität */

export type SaverReason = 'load' | 'heat' | 'memory'
export type SaverSettings = {
  enabled: boolean
  /** Last je Prozessorkern in Prozent */
  loadPercent: number
  /** °C */
  temperature: number
  /** Mindestens freier Arbeitsspeicher; 0 = automatisch */
  memoryMiB: number
}
export type SaverStatus = SaverSettings & {
  /** Gerade wird Hintergrundarbeit aufgeschoben. */
  active: boolean
  reasons: SaverReason[]
  since: string | null
  /** Bei diesem Gerät sinnvoll (Raspberry Pi oder wenig Arbeitsspeicher) */
  recommended: boolean
  load: number
  celsius: number | null
  freeMiB: number | null
  limitMiB: number
}
export const SAVER_RANGE = { loadPercent: [50, 200], temperature: [50, 95], memoryMiB: [0, 512] } as const

export function saverReason(r: SaverReason, t: T): string {
  if (r === 'heat') return t('das Gerät ist zu warm', 'the device is too hot')
  if (r === 'memory') return t('der Arbeitsspeicher ist knapp', 'memory is low')
  return t('der Prozessor ist ausgelastet', 'the processor is busy')
}

export type Capacity = {
  totalBytes: number
  freeBytes: number
  reserveBytes: number
  usableBytes: number
  cores: number
  loadPercent: number
  celsius: number | null
  small: number
  medium: number
  large: number
  level: 'good' | 'tight' | 'full' | 'unknown'
  limits: SaverReason[]
}
/** So viele zählt der Server höchstens; danach steht „mehr als“. */
const CAPACITY_MAX = 20

export function capacityView(c: Capacity, t: T): { tone: Tone; badge: string; text: string } {
  const n = (v: number) => (v >= CAPACITY_MAX ? t(`mehr als ${CAPACITY_MAX - 1}`, `more than ${CAPACITY_MAX - 1}`) : String(v))
  if (c.level === 'unknown') return { tone: 'neutral', badge: t('Unbekannt', 'Unknown'), text: t('Der freie Arbeitsspeicher ist gerade nicht messbar.', 'Free memory cannot be measured right now.') }
  if (c.level === 'full') return { tone: 'crit', badge: t('Voll', 'Full'), text: t('Zurzeit ist kein Platz für weitere Apps.', 'There is no room for more apps right now.') }
  const text = c.large > 0
    ? t(`Platz für ${n(c.large)} große oder ${n(c.medium)} mittlere Apps`, `Room for ${n(c.large)} large or ${n(c.medium)} medium apps`)
    : c.medium > 0
      ? t(`Platz für ${n(c.medium)} mittlere oder ${n(c.small)} kleine Apps`, `Room for ${n(c.medium)} medium or ${n(c.small)} small apps`)
      : c.small > 0
        ? t(`Platz für ${n(c.small)} kleine ${c.small === 1 ? 'App' : 'Apps'}`, `Room for ${n(c.small)} small ${c.small === 1 ? 'app' : 'apps'}`)
        : t('Für weitere Apps reicht es gerade nicht.', 'Not enough for more apps right now.')
  return c.level === 'good' ? { tone: 'ok', badge: t('Gut', 'Good'), text } : { tone: 'warn', badge: t('Knapp', 'Tight'), text }
}

/* ------------------------------------------------------------ Startreihenfolge */

export type AutostartApp = {
  id: string
  name: string
  /** Kennungen der Apps, die vorher laufen sollen */
  dependencies: string[]
}
export type Autostart = { enabled: boolean; delaySeconds: number; apps: AutostartApp[]; starting: string[] }
export const MAX_DELAY = 300

/** Verschiebt einen Eintrag um eine Stelle; am Rand bleibt die Liste dieselbe. */
export function moveBy<V>(list: readonly V[], index: number, step: -1 | 1): readonly V[] {
  const to = index + step
  if (index < 0 || index >= list.length || to < 0 || to >= list.length) return list
  const next = [...list]
  ;[next[index], next[to]] = [next[to]!, next[index]!]
  return next
}

/** So viele Voraussetzungen je App nimmt der Server an. */
export const MAX_DEPENDENCIES = 20

/**
 * Apps, die `id` nicht voraussetzen darf: sie selbst und alles, was – auch über
 * Umwege – schon auf sie wartet. Sonst würden Apps gegenseitig aufeinander warten.
 */
export function waitingFor(apps: readonly AutostartApp[], id: string): Set<string> {
  const out = new Set([id])
  for (let size = 0; size !== out.size; ) {
    size = out.size
    for (const a of apps) if (a.dependencies.some((d) => out.has(d))) out.add(a.id)
  }
  return out
}

/** Reihenfolge, in der wirklich gestartet wird: Voraussetzungen rücken wie auf dem Server vor. */
export function startOrder(apps: readonly AutostartApp[]): AutostartApp[] {
  const out: AutostartApp[] = []
  const seen = new Set<string>()
  const visit = (app: AutostartApp) => {
    if (seen.has(app.id)) return
    seen.add(app.id)
    for (const dep of apps) if (app.dependencies.includes(dep.id)) visit(dep)
    out.push(app)
  }
  apps.forEach(visit)
  return out
}

/* ----------------------------------------------------------- Verbrauch im Vergleich */

export type UsageWindow = {
  days: number
  samples: number
  cpuAvg: number | null
  cpuPeak: number | null
  ramAvg: number | null
  ramPeak: number | null
}
export type UsageCompareItem = { id: string; name: string; windows: UsageWindow[] }
export type UsageCompare = { at: number; limited: boolean; items: UsageCompareItem[] }

/**
 * Letzte 24 Stunden gegen den Mittelwert der 30 Tage, in Prozent. Ohne genug
 * Verlauf (Messung alle 5 Minuten, mindestens zwei Tage) gibt es keine Aussage.
 */
export function usageTrend(windows: readonly UsageWindow[], key: 'cpuAvg' | 'ramAvg'): number | null {
  const day = windows.find((w) => w.days === 1)
  const month = windows.find((w) => w.days === 30)
  if (!day || !month || month.samples < 576) return null
  const now = day[key]
  const base = month[key]
  return now === null || base === null || base <= 0 ? null : Math.round((now / base - 1) * 100)
}

/* ------------------------------------------------------------------- Ungenutztes */

export type UnusedImage = { id: string; name: string; tags: string[]; bytes: number | null; created: number }
export type UnusedVolume = { name: string; driver: string; project: string; app: string; appName: string }
export type UnusedData = { id: string; path: string; pool: string; bytes: number | null; changed: number }
export type Unused = {
  dockerAvailable: boolean
  images: UnusedImage[]
  volumes: UnusedVolume[]
  data: UnusedData[]
  imageBytes: number
  dataBytes: number
  limited: boolean
}

/* ----------------------------------------------------------------- App-Speicher */

export type MemoryGrowth = { fromBytes: number; toBytes: number; since: number; samples?: number; bytesPerHour?: number; peakBytes?: number }
export type AppStorage = {
  id: string
  name: string
  pool: string
  dataBytes?: number
  imageBytes?: number
  logBytes?: number
  /** Teile des Images nutzt auch eine andere App. */
  imagesShared: boolean
  memoryGrowth?: MemoryGrowth
}
export type StorageUsage = { at: number; apps: AppStorage[]; imageBytes?: number; unusedImageBytes?: number }

export const storageSum = (a: AppStorage): number => (a.dataBytes ?? 0) + (a.imageBytes ?? 0) + (a.logBytes ?? 0)
/** Größte zuerst; gleich große nach Name, damit nichts springt. */
export const byStorage = (apps: readonly AppStorage[]): AppStorage[] =>
  [...apps].sort((a, b) => storageSum(b) - storageSum(a) || a.name.localeCompare(b.name))

/* ----------------------------------------------------------------------- Umzug */

export type MoveBlocked = 'own_folder' | 'data_missing' | 'app_files_missing'
export type MoveProblem = 'offline' | 'space' | 'occupied'
export type MoveTarget = { pool: string; freeBytes?: number; problem?: MoveProblem }
export type MovePlan = { pool: string; dataBytes?: number; blocked?: MoveBlocked; targets: MoveTarget[] }

export function moveBlocked(b: MoveBlocked, t: T): string {
  if (b === 'own_folder') return t(
    'Diese App nutzt einen selbst gewählten Ordner innerhalb ihres App-Ordners. Stelle ihn zuerst unter „Bearbeiten“ zurück.',
    'This app uses a custom folder inside its app folder. Reset it under “Edit” first.',
  )
  if (b === 'data_missing') return t('Der Ordner der App fehlt. Ist die Platte angeschlossen?', 'The app folder is missing. Is the drive connected?')
  return t('Die Einrichtungsdateien der App fehlen. Repariere die App zuerst.', 'The app’s setup files are missing. Repair the app first.')
}

export function moveProblem(p: MoveProblem, t: T): string {
  if (p === 'offline') return t('nicht verbunden', 'not connected')
  if (p === 'space') return t('zu wenig Platz', 'not enough space')
  return t('dort liegt schon ein Ordner dieser App', 'a folder of this app already exists there')
}

/* --------------------------------------------------------------- Dateien finden */

export type FileHit = { path: string; name: string; kind: string; link: boolean; size: number; modifiedAt: string; protected: boolean }
export type FileHits = { items: FileHit[]; truncated: boolean }
/** Kürzer wäre fast jede Datei ein Treffer. */
export const FILE_QUERY_MIN = 3

export const parentOf = (path: string): string => path.replace(/\/[^/]*$/, '') || '/'
/** Ordner öffnen sich selbst, bei Dateien der Ordner, in dem sie liegen. */
export const hitLink = (hit: Pick<FileHit, 'path' | 'kind'>): string =>
  `/files?path=${encodeURIComponent(hit.kind === 'dir' ? hit.path : parentOf(hit.path))}`

/* ------------------------------------------------------------- Sicherungsampel */

/** Älter als das gilt eine Prüfung nicht mehr als aktuell (die Prüfung läuft höchstens monatlich). */
const CHECK_FRESH = 35 * 24 * 3600
export type BackupLight = { tone: 'ok' | 'warn' | 'crit'; failed: number; good: number; newest: number }

/**
 * Rot: Eine Sicherung ist beschädigt oder die letzte Prüfung ist gescheitert.
 * Gelb: Es wurde noch nichts oder lange nichts geprüft. Grün: alles geprüft und in Ordnung.
 */
export function backupLight(b: Pick<S['BackupChecks'], 'last' | 'checks'>, now: number): BackupLight {
  const failed = b.checks.filter((c) => !c.ok).length
  const good = b.checks.length - failed
  const newest = b.checks.reduce((max, c) => Math.max(max, c.checkedAt), 0)
  if (failed > 0 || b.last?.error || (b.last?.failed ?? 0) > 0) return { tone: 'crit', failed, good, newest }
  return { tone: good === 0 || now - newest > CHECK_FRESH ? 'warn' : 'ok', failed, good, newest }
}

/* ---------------------------------------------------------------- Übertragungen */

/** Zeile aus dem Kanal der Uploads („done,total,percent,errors,paused“); leer = keine. */
export function uploadRow(snapshot: string): { left: number; percent: number; paused: number; errors: number } | null {
  if (!snapshot) return null
  const [done = 0, total = 0, percent = 0, errors = 0, paused = 0] = snapshot.split(',').map(Number)
  const left = total - done - errors
  return left > 0 ? { left, percent, paused, errors } : null
}
