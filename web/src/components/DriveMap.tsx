// Laufwerke nach Zugehörigkeit: je Speicher, System, frei. Antippen erklärt den
// Zustand in Klartext und bietet nur die Schritte an, die dafür etwas bringen.
// Zeigt ausschließlich, was die API meldet. Was sie nicht meldet, steht nicht da.
import { useEffect, useId, useRef, useState, type ReactNode } from 'react'
import type { S } from '../api/client'
import { bytes, percent } from '../lib/format'
import { poolSpace, type Tone } from '../lib/labels'
import { playMotion } from '../lib/motion'
import { usePrefs } from '../lib/prefs'
import { raidLevelLabel, raidState, type RaidArray } from '../lib/raidStorage'
import type { SingleDisk } from '../lib/singleStorage'
import { hasUsableSpace, poolAccessible, poolLayoutLabel } from '../lib/storageOverview'
import { Button, IconButton, KV, cx } from './ui'

type Disk = S['Disk']
type Pool = S['Pool']
type Vdev = S['Vdev']
type T = (de: string, en: string) => string
type Kind = 'hdd' | 'ssd' | 'nvme' | 'usb'

export type Condition = 'ok' | 'spare' | 'errors' | 'failed' | 'missing' | 'offline' | 'system' | 'free' | 'busy' | 'blocked' | 'single' | 'raid'

/** Ein Laufwerk mit allem, was Platten- und Speicherliste zusammen darüber wissen. */
export type Drive = {
  key: string
  name: string
  condition: Condition
  disk?: Disk
  pool?: Pool
  vdev?: Vdev
  single?: SingleDisk
  raid?: RaidArray
  errors: number
}

type Group = { key: string; kind: 'pool' | 'raid' | 'free' | 'system' | 'single' | 'other'; pool?: Pool; drives: Drive[] }

const shortName = (path: string) => path.split('/').pop() ?? path
const wholeDisk = (path: string) =>
  path.replace(/-part\d+$/, '').replace(/^(\/dev\/(?:nvme\d+n\d+|mmcblk\d+))p\d+$/, '$1').replace(/^(\/dev\/[a-z]+)\d+$/, '$1')

/** Die Platte zu einem Gerät im Speicher. Ohne sicheren Treffer lieber keine. */
export function diskOf(vdev: Pick<Vdev, 'path'>, disks: Disk[]): Disk | undefined {
  if (!vdev.path) return undefined
  const path = wholeDisk(vdev.path)
  return disks.find((d) => (d.byId !== '' && d.byId === path) || d.devPath === path)
    ?? disks.find((d) => d.serial.length >= 6 && shortName(path).endsWith('_' + d.serial))
}

function leaves(vdevs: Vdev[] | undefined): Vdev[] {
  return (vdevs ?? []).flatMap((v) => (v.children?.length ? leaves(v.children) : [v]))
}

function memberCondition(v: Vdev, disk: Disk | undefined, spare: boolean): Condition | undefined {
  const state = v.state.toUpperCase()
  if (state === 'OFFLINE') return 'offline'
  if (['UNAVAIL', 'REMOVED'].includes(state)) return disk ? 'failed' : 'missing'
  if (state === 'FAULTED') return 'failed'
  if (!disk) return undefined // läuft, ist nur keiner Platte sicher zuzuordnen
  if (v.readErrors + v.writeErrors + v.checksumErrors > 0 || state === 'DEGRADED') return 'errors'
  return spare ? 'spare' : 'ok'
}

const loose: Record<Disk['role'], Condition> = { available: 'free', system: 'system', in_use: 'busy', blocked: 'blocked' }

export function driveGroups(disks: Disk[], pools: Pool[], single?: SingleDisk, raids: RaidArray[] = []): Group[] {
  const seen = new Set<Disk>()
  const drive = (disk: Disk, condition: Condition, pool?: Pool, vdev?: Vdev): Drive => {
    seen.add(disk)
    return {
      key: disk.byId || disk.devPath,
      name: shortName(disk.devPath) || disk.model || disk.serial,
      condition, disk, pool, vdev,
      errors: vdev ? vdev.readErrors + vdev.writeErrors + vdev.checksumErrors : 0,
    }
  }
  const groups: Group[] = pools.map((pool) => {
    const drives: Drive[] = []
    const spares = leaves(pool.spares)
    for (const v of [...leaves(pool.vdevs), ...leaves(pool.special), ...leaves(pool.dedup), ...leaves(pool.logs), ...leaves(pool.cache), ...spares]) {
      const disk = diskOf(v, disks)
      // Ein einspringendes Reservelaufwerk steht bei ZFS doppelt, hier nur einmal.
      if (disk && seen.has(disk)) continue
      const condition = memberCondition(v, disk, spares.includes(v))
      if (disk) drives.push(drive(disk, condition ?? 'ok', pool, v))
      else if (condition) drives.push({
        key: `${pool.name}/${v.guid || v.name}`, name: shortName(v.path || v.name), condition, pool, vdev: v,
        errors: v.readErrors + v.writeErrors + v.checksumErrors,
      })
    }
    // Von der Plattenliste diesem Speicher zugeordnet, im Aufbau aber nicht gefunden.
    for (const d of disks) if (d.pool === pool.name && !seen.has(d)) drives.push(drive(d, 'ok', pool))
    return { key: 'pool/' + pool.name, kind: 'pool' as const, pool, drives }
  })
  const rest = (kind: 'free' | 'system' | 'other', match: (d: Disk) => boolean) => {
    const drives = disks.filter((d) => !seen.has(d) && match(d)).map((d) => drive(d, loose[d.role] ?? 'blocked'))
    groups.push({ key: kind, kind, drives })
  }
  for (const raid of raids) groups.push({
    key: 'raid/' + raid.name, kind: 'raid',
    drives: raid.members.map((id): Drive => {
      const disk = disks.find((d) => d.byId === id && !seen.has(d))
      return disk ? { ...drive(disk, 'raid'), raid } : { key: `${raid.name}/${id}`, name: shortName(id), condition: 'missing', raid, errors: 0 }
    }),
  })
  const own = single && disks.find((d) => d.byId === single.byId && !seen.has(d))
  if (own) groups.push({ key: 'single', kind: 'single', drives: [{ ...drive(own, 'single'), single }] })
  rest('free', (d) => d.role === 'available')
  rest('system', (d) => d.role === 'system')
  rest('other', () => true)
  return groups.filter((g) => g.drives.length > 0)
}

export const needsAttention = (d: Drive) => ['errors', 'failed', 'missing'].includes(d.condition)

/** Womit sich die Karte von selbst öffnet: erst Ausfälle, dann Laufwerke mit Fehlern. */
export const mostUrgent = (all: Drive[]) => all.find((d) => needsAttention(d) && d.condition !== 'errors') ?? all.find(needsAttention)

function raidMember(d: Drive, raid: RaidArray, t: T): { tone: Tone; short: string; text: string } {
  const { name } = raid
  if (d.condition === 'missing') return { tone: 'crit', short: t('Fehlt', 'Missing'), text: t(`Das Linux-RAID „${name}“ erwartet dieses Laufwerk, findet es aber nicht. Prüfe Kabel und Einschub und sichere deine Daten.`, `Linux RAID “${name}” expects this drive but cannot find it. Check the cable and bay, and back up your data.`) }
  const { tone, text: short } = raidState(raid, t)
  switch (raid.state) {
    case 'online': return { tone, short, text: t(`Gehört zum Linux-RAID „${name}“ und arbeitet normal.`, `Part of Linux RAID “${name}” and working normally.`) }
    case 'syncing': return { tone, short, text: t(`Gehört zum Linux-RAID „${name}“. Der Abgleich läuft, voll geschützt ist es erst danach.`, `Part of Linux RAID “${name}”. It is syncing and fully protected only afterwards.`) }
    case 'degraded': return { tone, short, text: t(`Gehört zum Linux-RAID „${name}“, in dem ein Laufwerk fehlt oder ausgefallen ist. Prüfe die Gesundheit und sichere deine Daten.`, `Part of Linux RAID “${name}”, in which a drive is missing or has failed. Check its health and back up your data.`) }
    case 'offline': return { tone, short, text: t(`Gehört zum Linux-RAID „${name}“, das gerade nicht erreichbar ist. Formatiere es nicht neu.`, `Part of Linux RAID “${name}”, which is currently unavailable. Do not reformat it.`) }
  }
}

export function driveState(d: Drive, t: T): { tone: Tone; short: string; text: string } {
  const pool = d.pool?.name ?? d.disk?.pool ?? ''
  const reasons = d.disk?.reasons?.join(' · ')
  if (d.raid) return raidMember(d, d.raid, t)
  switch (d.condition) {
    case 'ok':
      return { tone: 'ok', short: t('In Ordnung', 'Healthy'), text: t(`Gehört zum Speicher „${pool}“ und arbeitet normal.`, `Part of storage “${pool}” and working normally.`) }
    case 'spare':
      return { tone: 'info', short: t('Reserve', 'Spare'), text: t(`Steht als Reserve für den Speicher „${pool}“ bereit.`, `Ready as a spare for storage “${pool}”.`) }
    case 'errors':
      return {
        tone: 'warn',
        short: d.errors ? t(`${d.errors} Fehler`, d.errors === 1 ? '1 error' : `${d.errors} errors`) : t('Eingeschränkt', 'Degraded'),
        text: t(`Läuft im Speicher „${pool}“, meldet aber Fehler. Prüfe die Gesundheit und halte ein Ersatzlaufwerk bereit.`, `Running in storage “${pool}” but reporting errors. Check its health and keep a replacement ready.`),
      }
    case 'failed':
      return { tone: 'crit', short: t('Ausgefallen', 'Failed'), text: t(`Der Speicher „${pool}“ kann dieses Laufwerk nicht mehr nutzen. Ersetze es durch ein freies Laufwerk.`, `Storage “${pool}” can no longer use this drive. Replace it with a free drive.`) }
    case 'missing':
      return { tone: 'crit', short: t('Fehlt', 'Missing'), text: t(`Der Speicher „${pool}“ erwartet dieses Laufwerk, findet es aber nicht. Prüfe Kabel und Einschub oder ersetze es.`, `Storage “${pool}” expects this drive but cannot find it. Check the cable and bay, or replace it.`) }
    case 'offline':
      return { tone: 'neutral', short: t('Offline', 'Offline'), text: t(`Ist im Speicher „${pool}“ abgeschaltet und nimmt keine Daten auf.`, `Switched off in storage “${pool}” and not storing any data.`) }
    case 'system':
      return { tone: 'info', short: t('System', 'System'), text: t('Hier läuft oraOS. Das Laufwerk ist geschützt und kann nicht gelöscht werden.', 'oraOS runs from here. The drive is protected and cannot be erased.') }
    case 'free':
      return d.disk?.hasData
        ? {
            tone: 'warn', short: t('Alte Daten', 'Old data'),
            text: t('Frei, enthält aber noch Daten', 'Available, but still contains data') + (d.disk.dataHints?.length ? ` (${d.disk.dataHints.join(', ')})` : '') + t('. Beim Verwenden gehen sie verloren.', '. Using it erases them.'),
          }
        : { tone: 'ok', short: t('Frei', 'Available'), text: t('Unbenutzt. Du kannst damit einen Speicher anlegen oder erweitern.', 'Unused. You can create or expand storage with it.') }
    case 'single':
      return !d.single?.online
        ? { tone: 'crit', short: 'Offline', text: t('Das Einzellaufwerk ist angeschlossen, aber nicht eingebunden. Formatiere es nicht neu.', 'The single drive is attached but not mounted. Do not reformat it.') }
        : { tone: 'ok', short: t('Einzeln', 'Single'), text: d.single.state === 'active'
          ? t('Einzellaufwerk ohne Ausfallschutz. Hier liegen /DATA und deine Apps.', 'Single drive without redundancy. /DATA and your apps are here.')
          : t('Einzellaufwerk ohne Ausfallschutz, als eigene Ablage in „Dateien“.', 'Single drive without redundancy, as separate storage in “Files”.') }
    case 'raid': // steht nur zusammen mit d.raid, siehe oben
    case 'busy':
      return { tone: 'neutral', short: t('In Benutzung', 'In use'), text: reasons || t('Wird bereits anders verwendet.', 'Already used for something else.') }
    case 'blocked':
      return { tone: 'warn', short: t('Gesperrt', 'Blocked'), text: reasons || t('Zur Sicherheit gesperrt.', 'Locked for safety.') }
  }
}

// ---- Zeichnung (44 × 60) ----

type DriveShape = Pick<Disk, 'rotational' | 'transport'>
function kindOf(d: DriveShape | undefined): Kind {
  const bus = d?.transport?.toLowerCase()
  if (bus === 'nvme') return 'nvme'
  if (bus === 'usb') return 'usb'
  return !d || d.rotational ? 'hdd' : 'ssd'
}

// USB-Sticks melden sich oft fälschlich als drehend, dort zählt nur der Anschluss.
function typeText(d: Disk, t: T): string {
  if (d.transport?.toLowerCase() === 'usb' && d.removable) return t('USB, wechselbar', 'USB, removable')
  return [d.rotational ? 'HDD' : 'SSD', d.transport?.toUpperCase()].filter(Boolean).join(' · ')
}

const toneColor: Record<Tone, string> = {
  ok: 'text-emerald-600 dark:text-emerald-400',
  info: 'text-sky-600 dark:text-sky-400',
  warn: 'text-amber-600 dark:text-amber-400',
  crit: 'text-red-700 dark:text-red-400',
  neutral: 'text-stone-500 dark:text-stone-400',
}
const windows: Record<Kind, [x: number, y: number, w: number, h: number]> = {
  hdd: [8, 7, 28, 46], ssd: [8, 8, 28, 40], nvme: [16, 7, 12, 42], usb: [13, 21, 18, 31],
}
const body = 'fill-stone-100 stroke-stone-400 dark:fill-stone-800 dark:stroke-stone-500'
const detail = 'fill-none stroke-stone-400 dark:stroke-stone-500'

/** Gehäuse mit Füllstand: level 0–1 ist die Belegung des Speichers, zu dem das Laufwerk gehört. */
export function DriveArt({ disk, level, tone = 'neutral', missing = false, className }: {
  disk?: DriveShape
  level?: number
  tone?: Tone
  missing?: boolean
  className?: string
}) {
  const clip = useId()
  const kind = kindOf(disk)
  const [x, y, w, h] = windows[kind]
  const crowded = level !== undefined && level >= 0.9
  if (missing) return (
    <svg viewBox="0 0 44 60" aria-hidden="true" className={cx('shrink-0', toneColor[tone], className)}>
      <rect x={4} y={3} width={36} height={54} rx={5} fill="none" stroke="currentColor" strokeWidth={1.5} strokeDasharray="4 3.5" />
      <path d="m17 25 10 10m0-10L17 35" fill="none" stroke="currentColor" strokeWidth={2} strokeLinecap="round" />
    </svg>
  )
  return (
    <svg viewBox="0 0 44 60" aria-hidden="true" strokeLinecap="round" strokeLinejoin="round" className={cx('shrink-0', className)}>
      {kind === 'hdd' && <rect x={3.5} y={2.5} width={37} height={55} rx={4} className={body} />}
      {kind === 'ssd' && <><path d="M12.5 52v4.5h19V52" className={body} /><rect x={3.5} y={3.5} width={37} height={49} rx={4} className={body} /></>}
      {kind === 'nvme' && <path d="M13.5 2.5h6a2.5 2.5 0 0 0 5 0h6v55h-17z" className={body} />}
      {kind === 'usb' && <><rect x={15.5} y={2.5} width={13} height={14} rx={1} className={body} /><rect x={8.5} y={16.5} width={27} height={41} rx={4.5} className={body} /></>}
      <clipPath id={clip}><rect x={x} y={y} width={w} height={h} rx={2.5} /></clipPath>
      <rect x={x} y={y} width={w} height={h} rx={2.5} className="fill-white stroke-none dark:fill-stone-950" />
      {level !== undefined && (
        <g clipPath={`url(#${clip})`}>
          <rect
            x={x} y={y} width={w} height={h}
            className={cx(
              'origin-bottom ease-ora [transform-box:fill-box] motion-safe:transition-transform motion-safe:duration-700 motion-safe:starting:scale-y-0',
              crowded ? 'fill-red-500/60 dark:fill-red-400/60' : level >= 0.8 ? 'fill-amber-500/60 dark:fill-amber-400/60' : 'fill-ora-purple/45 dark:fill-[#a98bff]/60',
            )}
            style={{ transform: `scaleY(${Math.min(1, Math.max(0, level))})` }}
          />
        </g>
      )}
      {kind === 'hdd' && <><circle cx={22} cy={24} r={11.5} className={detail} /><circle cx={22} cy={24} r={2.5} className={detail} /><path d="M32 45 25 31" className={detail} strokeWidth={2} /></>}
      {kind === 'ssd' && <path d="M13 15h11M13 19h7" className={detail} />}
      {kind === 'nvme' && <path d="M19 13h6v9h-6zM19 27h6v9h-6z" className={detail} />}
      {kind === 'usb' && <path d="M19.5 6.5v4M24.5 6.5v4" className={detail} />}
      <circle cx={x + w - 4} cy={y + h - 4} r={2} className={toneColor[tone]} fill="currentColor" stroke="none" />
    </svg>
  )
}

const usedShare = (space: { size: number; used: number } | undefined) => (space?.size ? space.used / space.size : undefined)

/** Belegung des zugehörigen Speichers als Anteil, sonst nichts. */
export function driveLevel(d: Drive, system?: { size: number; used: number }): number | undefined {
  if (d.condition === 'system') return usedShare(system)
  if (d.single) return usedShare({ size: d.single.totalBytes, used: d.single.totalBytes - d.single.availableBytes })
  if (d.raid) return d.condition === 'missing' || d.raid.state === 'offline' ? undefined : usedShare({ size: d.raid.totalBytes, used: d.raid.totalBytes - d.raid.availableBytes })
  if (!d.pool || !poolAccessible(d.pool) || !['ok', 'errors'].includes(d.condition)) return undefined
  return usedShare(poolSpace(hasUsableSpace(d.pool) ? d.pool : { ...d.pool, usableBytes: 0 }))
}

// ---- Karte ----

const FEW = 12

/** Auch bei vielen Laufwerken bleiben auffällige immer sichtbar. */
export function shownDrives(all: Drive[], keep: string | null): Set<string> {
  const first = all.filter((d) => needsAttention(d) || d.key === keep)
  return new Set([...first, ...all.filter((d) => !first.includes(d))].slice(0, Math.max(FEW, first.length)).map((d) => d.key))
}

function Bay({ drive, level, open, panel, onToggle }: { drive: Drive; level?: number; open: boolean; panel: string; onToggle: () => void }) {
  const { t, lang } = usePrefs()
  const state = driveState(drive, t)
  const size = drive.disk?.sizeBytes ? bytes(drive.disk.sizeBytes, lang) : ''
  return (
    <button
      type="button"
      data-drive={drive.key}
      aria-expanded={open}
      aria-controls={open ? panel : undefined}
      aria-description={state.text}
      onClick={onToggle}
      className={cx(
        'ora-press group flex w-20 cursor-pointer flex-col items-center rounded-lg px-1 py-2 text-xs ring-1 transition-colors',
        open
          ? 'bg-ora-purple/10 ring-2 ring-ora-purple dark:bg-ora-purple/20 dark:ring-[#a98bff]'
          : 'bg-white ring-stone-300 hover:bg-stone-50 hover:ring-ora-purple/50 dark:bg-white/[0.03] dark:ring-white/10 dark:hover:bg-white/[0.06] dark:hover:ring-[#a98bff]/60',
      )}
    >
      <span className="max-w-full truncate font-mono font-medium text-stone-900 dark:text-stone-100">{drive.name}</span>
      <DriveArt disk={drive.disk} level={level} tone={state.tone} missing={drive.condition === 'missing'}
        className="my-1 h-14 w-auto transition-transform duration-200 ease-ora motion-safe:group-hover:-translate-y-0.5" />
      <span className="h-4 max-w-full truncate text-stone-600 tabular-nums dark:text-stone-400">{size}</span>
      <span className={cx('max-w-full truncate font-medium', state.tone === 'crit' ? 'text-red-700 dark:text-red-300' : state.tone === 'warn' ? 'text-amber-800 dark:text-amber-300' : 'text-stone-800 dark:text-stone-200')}>{state.short}</span>
    </button>
  )
}

export type DriveActions = {
  onHealth?: (disk: Disk) => void
  onReplace?: (pool: Pool) => void
  onExpand?: (pool: Pool) => void
  onCreate?: () => void
  onSingle?: () => void
}

function Explain({ drive, level, pools, id, onClose, actions }: {
  drive: Drive
  level?: number
  pools: Pool[]
  id: string
  onClose: () => void
  actions: DriveActions
}) {
  const { t, lang } = usePrefs()
  const ref = useRef<HTMLElement>(null)
  const { disk, pool, raid, condition } = drive
  const state = driveState(drive, t)
  // Beim Wechsel zwischen zwei Laufwerken zeigt die Bewegung, dass der Text neu ist.
  useEffect(() => {
    const el = ref.current
    if (el) playMotion(el, 'drive-details', [{ opacity: 0.35, transform: 'translateY(-6px)' }, { opacity: 1, transform: 'none' }], 240)
  }, [drive.key])
  const missing = t('Nicht gemeldet', 'Not reported')
  const items: [string, ReactNode][] = disk
    ? [
        [t('Modell', 'Model'), disk.model || t('Unbekanntes Modell', 'Unknown model')],
        [t('Typ', 'Type'), typeText(disk, t)],
        [t('Größe', 'Size'), disk.sizeBytes ? bytes(disk.sizeBytes, lang) : missing],
        [t('Seriennummer', 'Serial number'), disk.serial ? <span className="font-mono break-all select-all">{disk.serial}</span> : missing],
      ]
    : [[t('Kennung', 'Identifier'), <span className="font-mono break-all select-all">{drive.name}</span>]]
  if (pool) items.push([t('Aufbau', 'Layout'), poolLayoutLabel(pool.vdevs, t)])
  if (raid) items.push([t('Aufbau', 'Layout'), `${raidLevelLabel(raid.level)} · ext4`])
  if (drive.errors > 0 && drive.vdev) items.push([
    t('Gemeldete Fehler', 'Reported errors'),
    t(`Lesen ${drive.vdev.readErrors} · Schreiben ${drive.vdev.writeErrors} · Prüfsumme ${drive.vdev.checksumErrors}`, `Read ${drive.vdev.readErrors} · Write ${drive.vdev.writeErrors} · Checksum ${drive.vdev.checksumErrors}`),
  ])
  if (level !== undefined) items.push([pool || raid ? t('Speicher belegt', 'Storage used') : t('Belegt', 'Used'), percent(level * 100, lang)])
  // Während einer Wiederherstellung lehnt ZFS einen weiteren Tausch ab.
  const rebuilding = pool?.scan?.state === 'scanning' && pool.scan.function === 'resilver'
  const expandable = condition === 'free' && disk?.byId ? pools.filter(poolAccessible).slice(0, 3) : []
  return (
    <section ref={ref} id={id} aria-labelledby={id + '-title'} className="space-y-3 border-t border-stone-200 px-4 py-3 @2xl:px-5 dark:border-ora-purple/20">
      <div className="flex items-start gap-3">
        <div className="min-w-0 flex-1" role="status">
          <h3 id={id + '-title'} className="flex flex-wrap items-baseline gap-x-2 font-semibold">
            <span className="wrap-anywhere">{t(`Laufwerk ${drive.name}`, `Drive ${drive.name}`)}</span>
            <span className={cx('text-sm font-medium', state.tone === 'neutral' ? 'text-stone-600 dark:text-stone-300' : state.tone === 'ok' ? 'text-emerald-700 dark:text-emerald-400' : state.tone === 'info' ? 'text-sky-700 dark:text-sky-300' : state.tone === 'warn' ? 'text-amber-800 dark:text-amber-300' : 'text-red-700 dark:text-red-300')}>{state.short}</span>
          </h3>
          <p className="mt-1 max-w-prose text-sm text-stone-700 dark:text-stone-300">{state.text}</p>
        </div>
        <IconButton icon="x" label={t('Einzelheiten schließen', 'Close details')} onClick={onClose} />
      </div>
      <KV items={items} />
      <div className="flex flex-wrap gap-2">
        {pool && actions.onReplace && needsAttention(drive) && (
          <Button size="sm" variant={condition === 'errors' ? 'secondary' : 'primary'} icon="refresh" className="pointer-coarse:min-h-11" disabled={rebuilding} onClick={() => actions.onReplace?.(pool)}>
            {rebuilding ? t('Wird wiederhergestellt', 'Rebuilding') : t('Laufwerk ersetzen', 'Replace drive')}
          </Button>
        )}
        {disk?.byId && actions.onHealth && (
          <Button size="sm" icon="shield" className="pointer-coarse:min-h-11" onClick={() => actions.onHealth?.(disk)}>{t('Gesundheit prüfen', 'Check health')}</Button>
        )}
        {condition === 'free' && disk?.byId && actions.onCreate && (
          <Button size="sm" icon="plus" className="pointer-coarse:min-h-11" onClick={actions.onCreate}>{t('Speicher anlegen', 'Create storage')}</Button>
        )}
        {condition === 'free' && disk?.byId && disk.serial && actions.onSingle && (
          <Button size="sm" icon="disk" className="pointer-coarse:min-h-11" onClick={actions.onSingle}>{t('Einzellaufwerk einrichten', 'Set up single drive')}</Button>
        )}
        {actions.onExpand && expandable.map((p) => (
          <Button key={p.name} size="sm" icon="plus" className="pointer-coarse:min-h-11" onClick={() => actions.onExpand?.(p)}>{t(`„${p.name}“ erweitern`, `Expand “${p.name}”`)}</Button>
        ))}
      </div>
    </section>
  )
}

export function DriveMap({ disks, pools, system, single, raids, ...actions }: { disks: Disk[]; pools: Pool[]; system?: { size: number; used: number }; single?: SingleDisk; raids?: RaidArray[] } & DriveActions) {
  const { t, lang } = usePrefs()
  const id = useId()
  const listId = useId()
  const box = useRef<HTMLDivElement>(null)
  // undefined: noch nichts gewählt. Dann erklärt sich das dringendste Laufwerk von selbst.
  const [picked, setPicked] = useState<string | null>()
  const [all, setAll] = useState(false)
  const groups = driveGroups(disks, pools, single, raids)
  const drives = groups.flatMap((g) => g.drives)
  const current = picked === undefined ? mostUrgent(drives) : drives.find((d) => d.key === picked)
  const shown = shownDrives(drives, current?.key ?? null)

  // Auf schmalen Bildschirmen liegt die Erklärung sonst oft unter dem Rand.
  useEffect(() => {
    if (picked) box.current?.querySelector('section')?.scrollIntoView?.({ block: 'nearest', behavior: matchMedia('(prefers-reduced-motion: reduce)').matches ? 'auto' : 'smooth' })
  }, [picked])

  const close = () => {
    const button = [...(box.current?.querySelectorAll<HTMLElement>('[data-drive]') ?? [])].find((el) => el.dataset.drive === current?.key)
    setPicked(null)
    button?.focus()
  }

  return (
    <div ref={box} onKeyDown={(e) => {
      if (e.key === 'Escape' && current) { e.stopPropagation(); close() }
    }}>
      <div id={listId} className="flex flex-wrap gap-x-6 gap-y-4 px-4 pb-4 @2xl:px-5">
        {groups.map((g) => {
          const visible = all ? g.drives : g.drives.filter((d) => shown.has(d.key))
          if (!visible.length) return null
          const raid = g.drives[0]?.raid
          const title = g.pool?.name ?? raid?.name ?? g.drives[0]?.single?.name ?? (g.kind === 'free' ? t('Frei', 'Available') : g.kind === 'system' ? t('System', 'System') : t('Andere', 'Other'))
          const scan = g.pool?.scan?.state === 'scanning' ? g.pool.scan : undefined
          return (
            <div key={g.key} role="group" aria-label={g.pool || raid ? t(`Speicher ${title}`, `Storage ${title}`) : title} className="min-w-0">
              <p className="mb-1.5 flex max-w-full flex-wrap items-baseline gap-x-2 text-sm">
                <span className="font-semibold wrap-anywhere">{title}</span>
                <span className="text-xs text-stone-600 tabular-nums dark:text-stone-400">
                  {scan
                    ? `${scan.function === 'scrub' ? t('Prüfung', 'Check') : t('Wiederherstellung', 'Rebuild')} ${percent(Math.floor(scan.progress * 100), lang)}`
                    : g.pool ? poolLayoutLabel(g.pool.vdevs, t) : raid && raidLevelLabel(raid.level)}
                </span>
              </p>
              <ul role="list" className="flex flex-wrap gap-1.5">
                {visible.map((d) => (
                  <li key={d.key}>
                    <Bay drive={d} level={driveLevel(d, system)} open={d.key === current?.key} panel={id}
                      onToggle={() => setPicked(d.key === current?.key ? null : d.key)} />
                  </li>
                ))}
              </ul>
            </div>
          )
        })}
      </div>
      {drives.length > FEW && (
        <Button variant="ghost" size="sm" className="mx-3 mb-3 pointer-coarse:min-h-11" aria-expanded={all} aria-controls={listId} onClick={() => setAll(!all)}>
          {all ? t('Weniger anzeigen', 'Show fewer') : t(`Alle ${drives.length} anzeigen`, `Show all ${drives.length}`)}
        </Button>
      )}
      {current && <Explain id={id} drive={current} level={driveLevel(current, system)} pools={pools} onClose={close} actions={actions} />}
    </div>
  )
}
