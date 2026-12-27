// Dateisynchronisation: Daten der Schnittstelle /file-sync und alles, was sich
// ohne Oberfläche daraus ableiten lässt. Es gibt genau einen gespeicherten Plan.
type T = (de: string, en: string) => string

export type Mode = 'copy' | 'mirror' | 'both'
export type Plan = {
  revision: string
  source: string
  /** Lokale Ordner oder Kennungen externer Platten („@backup:…“). */
  targets: string[]
  mode: Mode
  spread: boolean
  daily: boolean
  time: string
  onConnect: boolean
}
export type Phase = 'idle' | 'scanning' | 'ready' | 'copying' | 'paused' | 'done' | 'error' | 'cancelled'
export type Item = { action: 'copy' | 'delete' | 'conflict' | 'mkdir'; path: string; from?: string; to: string }
export type Status = {
  phase: Phase
  token?: string
  message?: string
  current?: string
  started?: string
  finished?: string
  /** Aktionen einschließlich Ordnern, ohne Konflikte. */
  done: number
  total: number
  bytes: number
  transferred: number
  /** Sekunden */
  eta?: number
  copies: number
  deletes: number
  conflicts: number
  /** Nur eine Stichprobe, wenn truncated gesetzt ist. */
  items: Item[]
  truncated: boolean
}
export type SyncView = { plan: Plan; status: Status }
export type Action = 'preview' | 'run' | 'pause' | 'resume' | 'cancel'
export type Drive = { id: string; name: string }

export const MAX_TARGETS = 8
/** Dieser Ordner auf der externen Platte gehört allein der Synchronisation. */
const DRIVE_FOLDER = 'oraos-sync'

export const isActive = (phase?: Phase) => phase === 'scanning' || phase === 'copying' || phase === 'paused'
export const isDrive = (target: string) => target.startsWith('@backup:')

const TIME = /^([01]\d|2[0-3]):[0-5]\d$/
export const DEFAULT_TIME = '03:00'

/** Nur Kombinationen, die der Server annimmt: Was nicht mehr passt, geht aus. */
export function normalize(plan: Plan): Plan {
  return {
    ...plan,
    // Der Server verlangt auch ohne Tagesplan eine gültige Uhrzeit.
    time: plan.daily || TIME.test(plan.time) ? plan.time : DEFAULT_TIME,
    spread: plan.spread && plan.mode === 'copy' && plan.targets.length > 1,
    onConnect: plan.onConnect && plan.targets.some(isDrive),
  }
}

export const samePlan = (a: Plan, b: Plan) =>
  a.revision === b.revision &&
  a.source === b.source &&
  a.targets.length === b.targets.length &&
  a.targets.every((x, i) => x === b.targets[i]) &&
  a.mode === b.mode &&
  a.spread === b.spread &&
  a.daily === b.daily &&
  a.time === b.time &&
  a.onConnect === b.onConnect

const clean = (path: string) => path.trim().replace(/\/+$/, '')
const inside = (a: string, b: string) => (clean(a) + '/').startsWith(clean(b) + '/')
const overlap = (a: string, b: string) => inside(a, b) || inside(b, a)

export type Problem = { field: 'source' | 'targets' | 'time'; text: string }

/** Was vor dem Speichern noch fehlt. Endgültig prüft der Server. */
export function planProblem(plan: Plan, t: T): Problem | undefined {
  const local = plan.targets.filter((x) => !isDrive(x))
  if (!plan.source) return { field: 'source', text: t('Wähle zuerst einen Quellordner.', 'Choose a source folder first.') }
  if (!plan.targets.length) return { field: 'targets', text: t('Füge mindestens ein Ziel hinzu.', 'Add at least one target.') }
  if (plan.targets.length > MAX_TARGETS) return { field: 'targets', text: t(`Höchstens ${MAX_TARGETS} Ziele sind möglich.`, `You can use up to ${MAX_TARGETS} targets.`) }
  if (plan.mode === 'both' && plan.targets.length > 1)
    return { field: 'targets', text: t('„In beide Richtungen“ geht nur mit einem Ziel. Entferne die übrigen.', '“Both ways” only works with one target. Remove the others.') }
  if (local.some((x) => overlap(x, plan.source)))
    return { field: 'targets', text: t('Quelle und Ziel dürfen nicht ineinander liegen.', 'Source and target must not be inside each other.') }
  if (local.some((x, i) => local.some((y, j) => j > i && overlap(x, y))))
    return { field: 'targets', text: t('Die Ziele dürfen nicht ineinander liegen.', 'Targets must not be inside each other.') }
  if (plan.daily && !TIME.test(plan.time)) return { field: 'time', text: t('Gib eine Uhrzeit ein.', 'Enter a time.') }
  return undefined
}

export const isAutomatic = (plan: Plan) => plan.daily || plan.onConnect
/** Spiegeln löscht am Ziel. Ohne Vorschau darf es nur nach eigener Zustimmung starten. */
export const mirrorsUnattended = (plan: Plan) => plan.mode === 'mirror' && isAutomatic(plan)

/** Prozent nach Datenmenge, sonst nach Anzahl. 100 erst, wenn wirklich alles fertig ist. */
export function percentDone(s: Status): number | undefined {
  const share = s.bytes > 0 ? s.transferred / s.bytes : s.total > 0 ? s.done / s.total : undefined
  if (share === undefined || !Number.isFinite(share)) return undefined
  return Math.min(s.done < s.total ? 99 : 100, Math.max(0, Math.floor(share * 100)))
}

const ORDER: Item['action'][] = ['delete', 'conflict', 'copy', 'mkdir']
/** Löschungen und Konflikte zuerst: Sie dürfen in der Stichprobe nicht untergehen. */
export const byRisk = (items: Item[]) => [...items].sort((a, b) => ORDER.indexOf(a.action) - ORDER.indexOf(b.action))

export const driveFolder = (drive: Drive) => `${clean(drive.name)}/${DRIVE_FOLDER}`

/** Lesbarer Ort. Externe Platten stehen als Kennung im Plan, auch mit Pfad dahinter. */
export function placeName(place: string, drives: Drive[], t: T): string {
  if (!isDrive(place)) return place
  const drive = drives.find((x) => x.id === place) ?? drives.find((x) => place.startsWith(x.id + '/'))
  return drive ? driveFolder(drive) + place.slice(drive.id.length) : t('Externe Platte', 'External drive')
}

export const countFiles = (n: number, t: T) => (n === 1 ? t('1 Datei', '1 file') : t(`${n.toLocaleString('de')} Dateien`, `${n.toLocaleString('en')} files`))

/** Löschen und Überspringen betrifft auch ganze Ordner. */
export const countEntries = (n: number, t: T) => (n === 1 ? t('1 Eintrag', '1 item') : t(`${n.toLocaleString('de')} Einträge`, `${n.toLocaleString('en')} items`))

/** „done“ zählt auch Löschungen und Ordner, deshalb nicht „Dateien“. */
export const countSteps = (s: Status, t: T) =>
  t(`${s.done.toLocaleString('de')} von ${s.total.toLocaleString('de')} Schritten`, `${s.done.toLocaleString('en')} of ${s.total.toLocaleString('en')} steps`)

export function phaseText(phase: Phase, t: T): string {
  switch (phase) {
    case 'idle': return t('Bereit', 'Ready')
    case 'scanning': return t('Dateien werden verglichen …', 'Comparing files …')
    case 'ready': return t('Vorschau fertig', 'Preview ready')
    case 'copying': return t('Dateien werden synchronisiert …', 'Syncing files …')
    case 'paused': return t('Synchronisation pausiert', 'Sync paused')
    case 'done': return t('Synchronisation fertig', 'Sync finished')
    case 'cancelled': return t('Synchronisation abgebrochen', 'Sync cancelled')
    default: return t('Synchronisation fehlgeschlagen', 'Sync failed')
  }
}
