// Einzellaufwerk: eine einzelne ext4-Platte ohne ZFS und RAID. Sie dient als
// eigene Ablage in „Dateien“ und kann zusätzlich ganz /DATA übernehmen und
// wieder an die Systemplatte zurückgeben.
import type { S } from '../api/client'
import { dataDriveName, rootLabel } from './fileRoots'
import { poolSpace } from './labels'

export type SingleView = S['SingleStorageView']
export type SingleDisk = S['SingleDisk']
export type Room = SingleView['system']
type Root = S['FileRoot']
type T = (de: string, en: string) => string

export const SINGLE_NAME = 'SSD'

/**
 * Freie, eindeutig erkennbare Platten, leere zuerst. Welche mit Daten bleiben
 * gekennzeichnet (hasData). Ist die Systemprüfung unvollständig, gilt keine als frei.
 */
export const eligibleDisks = (inv: Pick<S['Inventory'], 'disks' | 'failClosed'> | undefined) =>
  !inv || inv.failClosed ? [] : inv.disks
    .filter((d) => d.role === 'available' && !!d.serial && !!d.byId && d.sizeBytes > 0)
    .sort((a, b) => Number(a.hasData) - Number(b.hasData))

/** Kennung einer Zustimmung zum Löschen. Sie gilt nur für genau diese Platte mit genau diesem Befund. */
export const wipeKey = (d: S['Disk']) => JSON.stringify([d.byId, d.serial, d.wwn, d.sizeBytes, d.hasData, d.dataHints ?? []])

/** Löschen (wipe) wird nur bei einer Platte mit Daten und passender Zustimmung angefordert. */
export const singlePlan = (d: S['Disk'], name: string, approved: string): { action: 'disk.create'; diskCreate: S['DiskCreateParams'] } => ({
  action: 'disk.create',
  diskCreate: { byId: d.byId, name, ...(d.hasData && approved === wipeKey(d) && { wipe: true }) },
})

/** Dieselbe Regel wie im Server: 1–48 druckbare Zeichen, kein Pfad. */
export function nameProblem(name: string, taken: string[], t: T): string {
  if (!name) return t('Gib einen Namen ein.', 'Enter a name.')
  if ([...name].length > 48) return t('Höchstens 48 Zeichen.', 'At most 48 characters.')
  if (name === '.' || name === '..' || /[/\\]/.test(name)) return t('„/“ und „\\“ gehen im Namen nicht.', '“/” and “\\” cannot be used in the name.')
  if (/[^\P{Z} ]|\p{C}/u.test(name)) return t('Der Name enthält ein unsichtbares Zeichen.', 'The name contains an invisible character.')
  if (taken.some((x) => x.toLowerCase() === name.toLowerCase())) return t('So heißt schon ein Speicher.', 'A storage already has this name.')
  return ''
}

/** Das Laufwerk, auf dem /DATA inzwischen liegt. */
export const dataDrive = (view: SingleView | undefined) => view?.disks.find((d) => d.state === 'active')

export type SingleStage = SingleDisk['state'] | 'offline' | 'returning' | 'return-failed' | 'returned'

/** Stand für die Anzeige. Bis zum geprüften Rückumzug bleibt das Laufwerk „active“, /DATA liegt also weiter dort. */
export function singleStage(d: SingleDisk): SingleStage {
  if (!d.online) return 'offline'
  if (d.state === 'active') return d.returnPending ? 'returning' : d.error ? 'return-failed' : 'active'
  return d.state === 'ready' && d.returned ? 'returned' : d.state
}

/** Wohin /DATA zieht: auf das Laufwerk oder zurück auf die Systemplatte. */
export type Move = 'here' | 'back'

/** Welcher Umzug gerade möglich ist. Ohne Verbindung oder bei einem vorgemerkten Umzug keiner. */
export function moveOffer(d: SingleDisk): Move | undefined {
  const stage = singleStage(d)
  if (stage === 'active' || stage === 'return-failed') return 'back'
  return stage === 'ready' || stage === 'returned' || stage === 'failed' ? 'here' : undefined
}

export const moveRequest = (d: SingleDisk, move: Move): [path: string, body: { byId: string; confirm: string }] =>
  [move === 'back' ? '/storage/single/return' : '/storage/single/migrate', { byId: d.byId, confirm: d.name }]

/** Platz der Systemplatte. /DATA zählt nur, solange es noch dort liegt. */
export function systemRoom(view: SingleView | undefined, root: Root | undefined): Room | undefined {
  if (view?.system.totalBytes) return view.system
  return dataDrive(view) || dataDriveName(root) ? undefined : root
}

/** Name des Speichers „@system“: nach dem Umzug der des Laufwerks. */
export function systemStorage(roots: Root[] | undefined, t: T): string {
  const root = roots?.find((r) => r.kind === 'system')
  return dataDriveName(root) ?? t('Systemplatte', 'System disk')
}

export type HomeDrive = Room & { key: string; name: string; offline: boolean }

/**
 * Startseite: Systemplatte und Einzellaufwerk, jede Platte genau einmal. Nach dem
 * Umzug meldet auch /DATA den Platz des Laufwerks, deshalb gilt der Hauptordner
 * nur als Ersatz, solange die eigentliche Auskunft fehlt.
 */
export function homeDrives(view: SingleView | undefined, roots: Root[] | undefined, t: T): HomeDrive[] {
  if (!view) return (roots ?? []).filter((r) => r.kind === 'system' && r.totalBytes > 0)
    .map((r) => ({ key: 'system', name: dataDriveName(r) ?? rootLabel(r, t), offline: false, totalBytes: r.totalBytes, availableBytes: r.availableBytes }))
  const system = view.system.totalBytes > 0 ? [{ key: 'system', name: t('Systemplatte', 'System disk'), offline: false, ...view.system }] : []
  return [...system, ...view.disks.map((d) => ({
    key: d.byId, name: d.name, offline: !d.online,
    totalBytes: d.online ? d.totalBytes : 0, availableBytes: d.online ? d.availableBytes : 0,
  }))]
}

export function homeTotal(drives: Room[], pools: S['Pool'][]): { size: number; free: number } {
  const total = { size: 0, free: 0 }
  for (const d of drives) { total.size += d.totalBytes; total.free += d.availableBytes }
  for (const p of pools) { const space = poolSpace(p); total.size += space.size; total.free += space.free }
  return total
}
