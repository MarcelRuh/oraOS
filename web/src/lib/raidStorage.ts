// Linux-RAID (mdadm) mit ext4: zusätzliche Wahl für neue Verbünde, ZFS bleibt der Standard.
import type { S } from '../api/client'
import type { Tone } from './labels'

export type RaidView = S['RaidView']
export type RaidArray = RaidView['arrays'][number]
export type RaidLevel = S['RaidCreateParams']['level']
type T = (de: string, en: string) => string

const MAX_DISKS = 32
export const RAID_LEVELS: { level: RaidLevel; min: number }[] = [
  { level: 'raid1', min: 2 }, { level: 'raid5', min: 3 }, { level: 'raid6', min: 4 }, { level: 'raid10', min: 4 },
]

export const raidLevelLabel = (level: RaidLevel) => level.replace('raid', 'RAID ')

/** Aus den freien, eindeutig erkennbaren Platten (eligibleDisks) nur die leeren. Gelöscht wird für RAID nichts. */
export const raidDisks = (eligible: S['Disk'][]) => eligible.filter((d) => !d.hasData)

/** Dieselbe Regel wie im Server. */
export function countProblem(level: RaidLevel, count: number, t: T): string {
  const name = raidLevelLabel(level)
  const { min } = RAID_LEVELS.find((l) => l.level === level)!
  if (level === 'raid1') return count === min ? '' : t(`${name} braucht genau 2 Laufwerke.`, `${name} needs exactly 2 drives.`)
  if (count > MAX_DISKS) return t(`Höchstens ${MAX_DISKS} Laufwerke.`, `At most ${MAX_DISKS} drives.`)
  if (level === 'raid10' && (count < min || count % 2)) return t(`${name} braucht eine gerade Zahl ab 4 Laufwerken.`, `${name} needs an even number of at least 4 drives.`)
  return count >= min ? '' : t(`${name} braucht mindestens ${min} Laufwerke.`, `${name} needs at least ${min} drives.`)
}

/** Nutzbarer Platz: Jede Platte zählt nur so viel wie die kleinste. */
export function raidCapacity(level: RaidLevel, sizes: number[]): number {
  if (!sizes.length) return 0
  const parts = { raid1: 1, raid5: sizes.length - 1, raid6: sizes.length - 2, raid10: Math.floor(sizes.length / 2) }[level]
  return Math.min(...sizes) * Math.max(0, parts)
}

const same = (a: string, b: string) => a.toLowerCase() === b.toLowerCase()

/** Dieselbe Regel wie im Server: 1–31 ASCII-Zeichen, am Anfang ein Buchstabe. */
export function raidNameProblem(name: string, taken: string[], t: T): string {
  if (!name) return t('Gib einen Namen ein.', 'Enter a name.')
  if (!/^[a-zA-Z]/.test(name)) return t('Beginne mit einem Buchstaben von A bis Z.', 'Start with a letter from A to Z.')
  if (!/^[a-zA-Z0-9_-]+$/.test(name)) return t('Nur Buchstaben von A bis Z, Ziffern, „-“ und „_“, keine Leerzeichen oder Umlaute.', 'Only letters from A to Z, digits, “-” and “_”, no spaces or accents.')
  if (name.length > 31) return t('Höchstens 31 Zeichen.', 'At most 31 characters.')
  return taken.some((x) => same(x, name)) ? t('So heißt schon ein Speicher.', 'A storage already has this name.') : ''
}

export function freeRaidName(taken: string[]): string {
  let name = 'RAID'
  for (let i = 2; taken.some((x) => same(x, name)); i++) name = `RAID${i}`
  return name
}

export const raidPlan = (name: string, level: RaidLevel, disks: S['Disk'][]): { action: 'raid.create'; raidCreate: S['RaidCreateParams'] } =>
  ({ action: 'raid.create', raidCreate: { name, level, byIds: disks.map((d) => d.byId) } })

/** Für die Statusanzeige in den Begriffen der Pools. Ein laufender Abgleich ist keine Störung. */
export const raidHealth = (arrays: RaidArray[]) =>
  arrays.map(({ name, state }) => ({ name, health: state === 'degraded' ? 'DEGRADED' : state === 'offline' ? 'UNAVAIL' : 'ONLINE' }))

// Bei einer Routineprüfung bleibt der Zustand des Verbunds maßgeblich.
export function raidSync(action: RaidArray['syncAction'], t: T) {
  switch (action) {
    case 'check': return { short: t('Prüfung', 'Checking'), running: t('Konsistenzprüfung läuft', 'Checking consistency') }
    case 'recover': return { short: t('Wiederaufbau', 'Rebuilding'), running: t('Wiederaufbau läuft', 'Rebuilding') }
    case 'repair': return { short: t('Reparatur', 'Repairing'), running: t('Reparatur läuft', 'Repairing') }
    case 'reshape': return { short: t('Umbau', 'Reshaping'), running: t('RAID wird umgebaut', 'Reshaping array') }
    default: return { short: t('Abgleich', 'Syncing'), running: t('Abgleich läuft', 'Syncing') }
  }
}

export function raidState(a: Pick<RaidArray, 'state' | 'syncAction'>, t: T): { tone: Tone; text: string } {
  switch (a.state) {
    case 'online': return { tone: 'ok', text: t('In Ordnung', 'Healthy') }
    case 'syncing': return { tone: 'info', text: raidSync(a.syncAction, t).short }
    case 'degraded': return { tone: 'warn', text: t('Eingeschränkt', 'Degraded') }
    case 'offline': return { tone: 'crit', text: t('Nicht verbunden', 'Not connected') }
  }
}
