// Dateisynchronisation: Daten der Schnittstelle /file-sync und alles, was sich
// ohne Oberfläche daraus ableiten lässt. Der aktuelle Plan steht in der Liste an erster Stelle.
import type { S } from '../api/client'

type T = (de: string, en: string) => string

export type Mode = 'copy' | 'mirror' | 'both'
export type Plan = {
  catalog?: boolean
  /** Probewiederherstellung nach erfolgreichen Abgleichen. */
  drill?: boolean
  /** Jede Datei statt weniger Stichproben probeweise wiederherstellen. */
  fullDrill?: boolean
  /** Modus, numerische UID/GID und POSIX-Zugriffs-ACL im Katalog sichern. */
  permissions?: boolean
  /** Unverschlüsselter Prüfsummenkatalog auf jeder externen Platte. */
  portable?: boolean
  /** Fehlende Wechselplatten wiederholt anfordern. */
  remind?: boolean
  reportFolder?: string
  requireEncrypted?: boolean
  replaces?: string
  until?: string
  fixedSpeed?: boolean
  rules?: { folder: string; copies: number }[]
  independent?: boolean
  powerSave?: boolean
  fillOnly?: boolean
  streamMiB?: number
  checkDays?: number
  eject?: boolean
  name?: string
  frequency?: 'daily' | 'weekly' | 'monthly'
  day?: number
  exclude?: string[]
  limitMiB?: number
  trashDays?: number
  quick?: boolean
  held?: boolean
  warnDays?: number
  rotate?: boolean
  resume?: boolean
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
export type Item = { before?: number; after?: number; leftKind?: string; rightKind?: string; action: 'copy' | 'delete' | 'conflict' | 'mkdir'; path: string; from?: string; to: string }
export type Status = {
  rescue?: S['SyncRescue']
  recovered?: string
  autoMiB?: number
  loadReason?: string
  speed?: number
  checking?: boolean
  autoSuspend?: boolean
  skipped?: string[]
  suspicious?: number
  suspiciousPaths?: string[]
  usbWarnings?: {target:string; slow:boolean; errors:number}[]
  ejected?: boolean
  throttled?: boolean
  sameDevice?: boolean
  guarded?: boolean
  continued?: number
  reused?: number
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
export type SyncView = {
  driveNames?: Record<string, string>
  review?: boolean
  dispatching?: boolean
  queueError?: string
  queue?: {id:string; revision:string; name:string; bytes:number; deletes:number}[]
  plans?: Plan[]; plan: Plan; status: Status }
export type Action = 'enqueue' | 'dequeue' | 'promote' | 'demote' | 'dispatch' | 'hold' | 'verify' | 'replace' | 'adopt' | 'new' | 'remove' | 'select' | 'restore' | 'preview' | 'run' | 'pause' | 'resume' | 'cancel'
export type Drive = { id: string; name: string; kind?: string }

export const MAX_TARGETS = 8
/** Dieser Ordner auf der externen Platte gehört allein der Synchronisation. */
const DRIVE_FOLDER = 'oraos-sync'

export const isActive = (phase?: Phase) => phase === 'scanning' || phase === 'copying' || phase === 'paused'
export const isDrive = (target: string) => target.startsWith('@backup:')

const TIME = /^([01]\d|2[0-3]):[0-5]\d$/
export const DEFAULT_TIME = '03:00'

/** Nur Kombinationen, die der Server annimmt: Was nicht mehr passt, geht aus. */
export function normalize(plan: Plan): Plan {
  const multiple = plan.targets.length >= 2 && plan.targets.every(isDrive) && plan.onConnect && !plan.spread && plan.mode === 'copy'
  const eject = plan.eject && ((plan.targets.length === 1 && plan.targets.every(isDrive)) || (multiple && plan.rotate))
  return {
    ...plan,
    ...(plan.eject && !eject ? {eject:false} : {}),
    ...(plan.powerSave && !eject ? {powerSave:false} : {}),
    ...(plan.independent && (!multiple || plan.rotate) ? {independent:false} : {}),
    ...(!plan.catalog && plan.checkDays ? {checkDays:0} : {}),
    ...(plan.drill && !plan.catalog ? {drill:false} : {}),
    ...(plan.fullDrill && !(plan.drill && plan.catalog) ? {fullDrill:false} : {}),
    ...(plan.permissions && !canPermissions(plan) ? {permissions:false} : {}),
    ...(plan.portable && !canPortable(plan) ? {portable:false} : {}),
    ...(plan.remind && !canRemind(plan) ? {remind:false} : {}),
    ...((plan.catalog || plan.eject) && plan.quick ? {quick:false} : {}),
    ...(plan.rotate && (!plan.onConnect || plan.spread || plan.mode !== 'copy' || plan.targets.length < 2 || !plan.targets.every(isDrive)) ? { rotate: false } : {}),
    ...(plan.warnDays && !plan.targets.some(isDrive) ? { warnDays: 0 } : {}),
    ...(plan.mode !== 'copy' && (plan.resume || plan.quick) ? { resume: false, quick: false } : {}),
    // Der Server verlangt auch ohne Tagesplan eine gültige Uhrzeit.
    time: plan.daily || TIME.test(plan.time) ? plan.time : DEFAULT_TIME,
    spread: plan.spread && plan.mode === 'copy' && plan.targets.length > 1,
    onConnect: plan.onConnect && plan.targets.some(isDrive),
  }
}

export const samePlan = (a: Plan, b: Plan) =>
  !!a.catalog === !!b.catalog && !!a.drill === !!b.drill && !!a.portable === !!b.portable && !!a.remind === !!b.remind &&
  !!a.fullDrill === !!b.fullDrill && !!a.permissions === !!b.permissions &&
  !!a.requireEncrypted === !!b.requireEncrypted && (a.reportFolder || '') === (b.reportFolder || '') &&
  !!a.eject === !!b.eject &&
  (a.checkDays || 0) === (b.checkDays || 0) &&
  (a.streamMiB || 0) === (b.streamMiB || 0) &&
  (a.until || '') === (b.until || '') &&
  (a.name || '') === (b.name || '') &&
  (a.frequency || 'daily') === (b.frequency || 'daily') &&
  a.day === b.day &&
  JSON.stringify(a.exclude || []) === JSON.stringify(b.exclude || []) &&
  !!a.powerSave === !!b.powerSave &&
  !!a.independent === !!b.independent &&
  !!a.fillOnly === !!b.fillOnly &&
  (a.rules?.length ?? 0) === (b.rules?.length ?? 0) &&
  (a.rules ?? []).every((r,i) => r.folder === b.rules?.[i]?.folder && r.copies === b.rules[i].copies) &&
  !!a.fixedSpeed === !!b.fixedSpeed &&
  (a.limitMiB || 0) === (b.limitMiB || 0) &&
  (a.trashDays || 30) === (b.trashDays || 30) &&
  !!a.quick === !!b.quick &&
  !!a.rotate === !!b.rotate &&
  (a.warnDays || 0) === (b.warnDays || 0) &&
  !!a.resume === !!b.resume &&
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

/** Der Prüfsummenkatalog braucht Kopieren, den Dateikatalog und nur externe Platten. NAS schließt der Aufrufer aus. */
export const canPortable = (plan: Plan): boolean => !!plan.catalog && plan.mode === 'copy' && plan.targets.length > 0 && plan.targets.every(isDrive)
/** Dateirechte gehören zum Katalog und gelten nur beim Kopieren in eine Richtung. */
export const canPermissions = (plan: Plan): boolean => !!plan.catalog && plan.mode === 'copy'

export const canRemind = (plan: Plan): boolean => !!plan.warnDays && plan.targets.some(isDrive)

/** LUKS lässt sich nur für externe Platten verlangen. NAS schließt der Aufrufer aus. */
export const canEncrypt = (plan: Plan): boolean => plan.targets.length > 0 && plan.targets.every(isDrive)

export type Problem = { field: 'source' | 'targets' | 'time'; text: string }

/** Was vor dem Speichern noch fehlt. Endgültig prüft der Server. */
export function planProblem(plan: Plan, t: T, nas = false): Problem | undefined {
  if (plan.drill && !plan.catalog)
    return {field:'targets', text:t('Für die Probewiederherstellung den Offline-Dateikatalog aktivieren.', 'Enable the offline file catalog for test restores.')}
  if (plan.fullDrill && !plan.drill)
    return {field:'targets', text:t('Für die Probe aller Dateien die automatische Probewiederherstellung aktivieren.', 'Enable automatic test restores to test all files.')}
  if (plan.permissions && !canPermissions(plan))
    return {field:'targets', text:t('Dateirechte lassen sich nur mit „Kopieren“ und dem Offline-Dateikatalog sichern.', 'Saving file permissions needs Copy and the offline file catalog.')}
  if (plan.portable && !canPortable(plan))
    return {field:'targets', text:t('Der Prüfsummenkatalog braucht „Kopieren“, den Offline-Dateikatalog und ausschließlich externe Platten.', 'The checksum catalog needs Copy, the offline file catalog and external drives only.')}
  if (plan.remind && !canRemind(plan))
    return {field:'targets', text:t('Für Erinnerungen eine externe Platte wählen und die Warnfrist setzen.', 'Choose an external drive and set the warning period for reminders.')}
  if ((plan.powerSave && !plan.eject) || (plan.independent && (!plan.onConnect || plan.rotate || plan.spread || plan.mode !== 'copy' || plan.targets.length < 2 || !plan.targets.every(isDrive))))
    return {field:'targets', text:t('USB-Optionen und gewählte Ziele prüfen.', 'Check USB options and targets.')}
  if (plan.fillOnly && (!plan.onConnect || plan.mode !== 'copy' || plan.spread))
    return {field:'targets', text:t('Zum Nachsichern „Kopieren“ und den Start beim Anschließen aktivieren, ohne Verteilung.', 'To fill gaps, enable Copy and start on connection without spreading files.')}
  const rules = plan.rules ?? []
  if (rules.length && (!plan.catalog || plan.mode !== 'copy' || plan.spread || plan.rotate || rules.length>32 ||
    new Set(rules.map(r=>r.folder)).size !== rules.length ||
    rules.some(r=>r.copies<2 || r.copies>plan.targets.length+1 || !Number.isInteger(r.copies) || r.folder.trim()!==r.folder || r.folder.includes('\\') || new TextEncoder().encode(r.folder).length>512 || (r.folder!=='.' && r.folder.split('/').some(s=>!s || s==='.' || s==='..')))))
    return {field:'targets', text:t('Regeln prüfen. Jeder relative Ordner braucht einen eindeutigen Namen und genug Ziele. Kopieren mit Katalog aktivieren, Verteilung und Rotation ausschalten.', 'Check rules. Use unique relative folders and enough targets. Enable Copy and the catalog without spreading or rotation.')}
  const local = plan.targets.filter((x) => !isDrive(x))
  if (plan.until && (!TIME.test(plan.until) || plan.until === plan.time)) return { field:'time', text:t('Das Ende des Startfensters muss sich vom Beginn unterscheiden.', 'The start window must end at a different time.') }
  if ([plan.streamMiB || 0,plan.checkDays || 0,plan.limitMiB || 0, plan.trashDays || 0].some(n => !Number.isInteger(n) || n < 0) || (plan.streamMiB || 0)>4096 || (plan.checkDays || 0)>365 || (plan.limitMiB || 0) > 4096 || (plan.trashDays || 0) > 365)
    return { field: 'targets', text: t('Ganze Zahlen bis 4096 MiB/s und 365 Tage eingeben.', 'Use whole numbers up to 4096 MiB/s and 365 days.') }
  if (!plan.source) return { field: 'source', text: t('Wähle zuerst einen Quellordner.', 'Choose a source folder first.') }
  if (!plan.targets.length) return { field: 'targets', text: t('Füge mindestens ein Ziel hinzu.', 'Add at least one target.') }
  if (plan.targets.length > MAX_TARGETS) return { field: 'targets', text: t(`Höchstens ${MAX_TARGETS} Ziele sind möglich.`, `You can use up to ${MAX_TARGETS} targets.`) }
  if (plan.mode === 'both' && plan.targets.length > 1)
    return { field: 'targets', text: t('„In beide Richtungen“ geht nur mit einem Ziel. Entferne die übrigen.', '“Both ways” only works with one target. Remove the others.') }
  if (local.some((x) => overlap(x, plan.source)))
    return { field: 'targets', text: t('Quelle und Ziel dürfen nicht ineinander liegen.', 'Source and target must not be inside each other.') }
  // Schutz nie still abschalten: Der Schalter bleibt an, bis er bewusst ausgeschaltet wird.
  if (plan.requireEncrypted && (nas || !canEncrypt(plan)))
    return { field: 'targets', text: t('„Nur verschlüsselte Platten“ geht ausschließlich mit externen USB-Platten. Andere Ziele entfernen oder die Option ausschalten.', '“Encrypted drives only” works with external USB drives only. Remove other targets or turn the option off.') }
  if (plan.reportFolder && (!plan.reportFolder.startsWith('/') || [plan.source, ...local].some((x) => overlap(x, plan.reportFolder!))))
    return { field: 'targets', text: t('Der Ordner für den Notfallbericht muss getrennt von Quelle und Zielen liegen.', 'The emergency report folder must be separate from the source and all targets.') }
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

/** Kopfzeile einer Klappgruppe: Sie nennt, was darin eingeschaltet ist. */
export function groupTitle(title: string, active: (string | false | undefined)[]): string {
  const on = active.filter((x): x is string => !!x)
  return on.length ? `${title} · ${on.join(', ')}` : title
}
