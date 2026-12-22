// Laufwerksfeld: jede erkannte Platte als gezeichneter Einschub, Antippen zeigt die Einzelheiten.
// Zeigt nur, was die API meldet – keine Leerplätze, Schachtnummern oder Zustandswerte.
import { useId, useState, type ReactNode } from 'react'
import type { S } from '../api/client'
import { bytes } from '../lib/format'
import { usePrefs } from '../lib/prefs'
import { Alert, Button, KV, Modal, cx } from './ui'

type Disk = S['Disk']
type T = (de: string, en: string) => string

type Kind = 'hdd' | 'ssd' | 'nvme' | 'usbStick' | 'usbCase'
type Use = 'system' | 'pool' | 'busy' | 'free' | 'blocked'

// Farbe für Punkt und Aufkleber; steht nie allein, der Text nennt die Verwendung immer mit.
const useTone: Record<Use, string> = {
  system: 'text-sky-600 dark:text-sky-400',
  pool: 'text-ora-purple dark:text-[#a98bff]',
  busy: 'text-stone-500 dark:text-stone-400',
  free: 'text-emerald-600 dark:text-emerald-400',
  blocked: 'text-amber-600 dark:text-amber-400',
}

// Nach der Breite des Laufwerksfelds gehen. Auch auf einem großen
// Bildschirm kann das Speicherfenster schmal sein.
function visibility(count: number, more: boolean) {
  if (count > 8) return more ? '' : 'hidden'
  // Je 4,25 rem pro Laufwerk und 0,375 rem Abstand.
  if (count === 8) return more ? '@min-[36.625rem]/rack:hidden' : '@max-[36.625rem]/rack:hidden'
  if (count === 7) return more ? '@min-[32rem]/rack:hidden' : '@max-[32rem]/rack:hidden'
  if (count === 6) return more ? '@min-[27.375rem]/rack:hidden' : '@max-[27.375rem]/rack:hidden'
  if (count === 5) return more ? '@min-[22.75rem]/rack:hidden' : '@max-[22.75rem]/rack:hidden'
  if (count === 4) return more ? '@min-[18.125rem]/rack:hidden' : '@max-[18.125rem]/rack:hidden'
  return more ? 'hidden' : ''
}

const keyOf = (d: Disk) => d.byId || d.devPath
const nameOf = (d: Disk) => d.devPath.replace(/^\/dev\//, '') || d.model || d.serial

function kindOf(d: Disk): Kind {
  const tran = d.transport?.toLowerCase()
  if (tran === 'nvme') return 'nvme'
  if (tran === 'usb') return d.removable ? 'usbStick' : 'usbCase'
  return d.rotational ? 'hdd' : 'ssd'
}

function driveUsage(d: Disk): Use {
  switch (d.role) {
    case 'system':
      return 'system'
    case 'available':
      return 'free'
    case 'in_use':
      return d.pool ? 'pool' : 'busy'
    default:
      return 'blocked'
  }
}

function shortUsage(u: Use, t: T): string {
  switch (u) {
    case 'system':
      return t('System', 'System')
    case 'pool':
      return t('Im Pool', 'In pool')
    case 'busy':
      return t('Belegt', 'In use')
    case 'free':
      return t('Frei', 'Free')
    case 'blocked':
      return t('Gesperrt', 'Blocked')
  }
}

function longUsage(d: Disk, u: Use, t: T): string {
  switch (u) {
    case 'system':
      return t('Systemplatte', 'System disk')
    case 'pool':
      return t(`Im Pool „${d.pool}“`, `In pool “${d.pool}”`)
    case 'busy':
      return t('In Benutzung', 'In use')
    case 'free':
      return t('Frei', 'Available')
    case 'blocked':
      return t('Gesperrt', 'Blocked')
  }
}

// USB-Sticks melden sich oft fälschlich als drehend – dort steht nur der Anschluss.
function typeOf(d: Disk, t: T): string {
  const tran = d.transport?.toUpperCase()
  if (kindOf(d) === 'usbStick') return t('USB, wechselbar', 'USB, removable')
  return [d.rotational ? 'HDD' : 'SSD', tran].filter(Boolean).join(', ')
}

// ---- Zeichnungen (44 × 60) ----

const metal = 'fill-stone-200 stroke-stone-500 dark:fill-stone-700 dark:stroke-stone-500'
const metalLight = 'fill-stone-50 stroke-stone-400 dark:fill-stone-600 dark:stroke-stone-500'
const dark = 'fill-stone-700 stroke-stone-800 dark:fill-stone-800 dark:stroke-stone-500'
const line = 'fill-none stroke-stone-400 dark:stroke-stone-500'
const hole = 'fill-stone-500 stroke-none dark:fill-stone-900'
const gold = 'fill-amber-500 stroke-none dark:fill-amber-400'

/** Aufkleber in der Farbe der Verwendung (currentColor), mit angedeuteten Textzeilen. */
function Sticker({ x, y, w, h }: { x: number; y: number; w: number; h: number }) {
  return (
    <>
      <rect x={x} y={y} width={w} height={h} rx={1} className="fill-white stroke-none dark:fill-stone-950" />
      <rect x={x} y={y} width={w} height={h} rx={1} fill="currentColor" fillOpacity={0.28} stroke="currentColor" />
      <path d={`M${x + 2.5} ${y + 3.5}h${w - 5}M${x + 2.5} ${y + 6.5}h${(w - 5) * 0.6}`} fill="none" stroke="currentColor" />
    </>
  )
}

const drawings: Record<Kind, ReactNode> = {
  hdd: (
    <>
      <rect x={3.5} y={2.5} width={37} height={55} rx={3} className={metal} />
      <path d="M6.5 5.5h.01M37.5 5.5h.01M6.5 54.5h.01M37.5 54.5h.01" strokeWidth={2} className="fill-none stroke-stone-500 dark:stroke-stone-400" />
      <circle cx={22} cy={21} r={14.5} className={metalLight} />
      <circle cx={22} cy={21} r={10} className={line} strokeOpacity={0.55} />
      <circle cx={22} cy={21} r={4} className={metal} />
      <circle cx={22} cy={21} r={1.25} className={hole} />
      <path d="M31.6 40.5 25.5 27l1.6-.9 8.3 12.6z" className={dark} />
      <circle cx={33.5} cy={40} r={3.25} className={metal} />
      <circle cx={33.5} cy={40} r={1} className={hole} />
      <Sticker x={9.5} y={41.5} w={19} h={10} />
    </>
  ),
  ssd: (
    <>
      <path d="M11.5 51.5h21v4.5h-21z" className={dark} />
      <path d="M14 56v-2.5M16.5 56v-2.5M19 56v-2.5M23.5 56v-2.5M26 56v-2.5M28.5 56v-2.5M31 56v-2.5" className="fill-none stroke-amber-500 dark:stroke-amber-400" />
      <rect x={5.5} y={4.5} width={33} height={47} rx={3} className={metal} />
      <rect x={8.5} y={7.5} width={27} height={41} rx={1.5} className={metalLight} />
      <Sticker x={11.5} y={10.5} w={21} h={16} />
      <path d="M12 41.5h9M12 44.5h5" className={line} />
    </>
  ),
  nvme: (
    <>
      <path d="M15.5 1.5h4a2.5 2.5 0 0 0 5 0h4a1 1 0 0 1 1 1v53h-4.5v-2.5h-2v2.5h-8.5v-53a1 1 0 0 1 1-1z" className={dark} />
      <path d="M16 52.5h5.5v3H16zM25.5 52.5h3v3h-3z" className={gold} />
      <Sticker x={16.5} y={7.5} w={11} h={27} />
      <rect x={17.5} y={38.5} width={9} height={9} rx={0.75} className="fill-stone-500 stroke-stone-400 dark:fill-stone-700 dark:stroke-stone-400" />
      <path d="M20 41h.01" strokeWidth={1.5} className="fill-none stroke-stone-200" />
    </>
  ),
  usbStick: (
    <>
      <rect x={15.5} y={3.5} width={13} height={15} rx={0.75} className={metalLight} />
      <path d="M18 8h2.5v3H18zM23.5 8H26v3h-2.5z" className={hole} />
      <rect x={12.5} y={17.5} width={19} height={39} rx={3.5} className={metal} />
      <Sticker x={15.5} y={22.5} w={13} h={18} />
      <circle cx={22} cy={50} r={2.5} className="fill-white stroke-stone-500 dark:fill-stone-950" />
    </>
  ),
  usbCase: (
    <>
      <path d="M22 45v6" strokeWidth={2.5} className="fill-none stroke-stone-600 dark:stroke-stone-400" />
      <rect x={18.5} y={50.5} width={7} height={7} rx={0.75} className={metalLight} />
      <path d="M20.5 53h1v2h-1zM22.5 53h1v2h-1z" className={hole} />
      <rect x={5.5} y={2.5} width={33} height={43} rx={5} className={metal} />
      <rect x={8.5} y={5.5} width={27} height={37} rx={2.5} className={line} strokeOpacity={0.6} />
      <Sticker x={12.5} y={10.5} w={19} h={13} />
      <path d="M22 38v-9M22 35.5l-3-2v-1.5M22 34l3-2v-1.5" className="fill-none stroke-stone-500 dark:stroke-stone-400" />
    </>
  ),
}

function DriveArt({ kind, use, className }: { kind: Kind; use: Use; className?: string }) {
  return (
    <svg viewBox="0 0 44 60" aria-hidden="true" strokeLinecap="round" strokeLinejoin="round" className={cx('shrink-0', useTone[use], className)}>
      {drawings[kind]}
    </svg>
  )
}

function Dot({ use }: { use: Use }) {
  return <span aria-hidden="true" className={cx('size-1.5 shrink-0 rounded-full bg-current', useTone[use])} />
}

// ---- Einschub ----

function Bay({ disk, className, onOpen }: { disk: Disk; className?: string; onOpen: () => void }) {
  const { t, lang } = usePrefs()
  const use = driveUsage(disk)
  const name = nameOf(disk)
  const role = use === 'pool' && disk.pool ? disk.pool : shortUsage(use, t)
  const size = disk.sizeBytes > 0 ? bytes(disk.sizeBytes, lang) : t('Unbekannt', 'Unknown')
  return (
    <li className={className}>
      <button
        type="button"
        aria-haspopup="dialog"
        aria-label={`${name}, ${size}, ${longUsage(disk, use, t)}, ${typeOf(disk, t)}`}
        title={longUsage(disk, use, t)}
        onClick={onOpen}
        className="ora-press group flex w-17 flex-col items-center rounded-lg bg-white px-1 py-1.5 text-[0.6875rem]/4 text-stone-600 ring-1 ring-stone-300 hover:bg-stone-50 hover:ring-ora-purple/50 dark:bg-white/[0.03] dark:text-stone-400 dark:ring-ora-purple/25 dark:hover:bg-ora-purple/12 dark:hover:ring-ora-purple/70"
      >
        <span className="max-w-full truncate font-mono font-medium text-stone-900 dark:text-stone-100">{name}</span>
        <span className="my-1 transition-transform duration-200 ease-ora group-hover:-translate-y-0.5 motion-reduce:transition-none motion-reduce:group-hover:translate-y-0">
          <DriveArt kind={kindOf(disk)} use={use} className="block h-15 w-11" />
        </span>
        <span className="max-w-full truncate tabular-nums">{size}</span>
        <span className="flex max-w-full items-center gap-1 font-medium text-stone-800 dark:text-stone-200">
          <Dot use={use} />
          <span className="truncate">{role}</span>
        </span>
      </button>
    </li>
  )
}

// ---- Einzelheiten ----

function Lines({ items }: { items: string[] }) {
  return (
    <ul role="list" className="space-y-1">
      {items.map((text) => (
        <li key={text}>{text}</li>
      ))}
    </ul>
  )
}

function DriveDetails({ disk }: { disk: Disk }) {
  const { t, lang } = usePrefs()
  const use = driveUsage(disk)
  const reasons = disk.reasons ?? []
  const hints = disk.dataHints ?? []
  const missing = t('Nicht gemeldet', 'Not reported')
  const items: [string, ReactNode][] = [
    [t('Modell', 'Model'), disk.model || t('Unbekanntes Modell', 'Unknown model')],
    [t('Typ', 'Type'), typeOf(disk, t)],
    [t('Größe', 'Size'), disk.sizeBytes > 0 ? bytes(disk.sizeBytes, lang) : missing],
    [t('Seriennummer', 'Serial number'), disk.serial ? <span className="font-mono break-all select-all">{disk.serial}</span> : missing],
    [
      t('Verwendung', 'Usage'),
      <span className="inline-flex max-w-full items-center gap-2">
        <Dot use={use} />
        <span className="min-w-0 break-words">{longUsage(disk, use, t)}</span>
      </span>,
    ],
  ]
  if (use !== 'blocked' && reasons.length > 0) items.push([t('Hinweis', 'Note'), <Lines items={reasons} />])
  return (
    <>
      <div className="flex items-start gap-5">
        <DriveArt kind={kindOf(disk)} use={use} className="h-20 w-auto" />
        <div className="min-w-0 flex-1">
          <KV items={items} />
        </div>
      </div>
      {use === 'blocked' && (
        <Alert tone="warn" title={t('Dieses Laufwerk ist gesperrt', 'This drive is blocked')}>
          {reasons.length > 0 ? <Lines items={reasons} /> : null}
        </Alert>
      )}
      {use === 'free' && disk.hasData && (
        <Alert tone="warn" title={t('Enthält alte Daten', 'Contains old data')}>
          {hints.length > 0 ? <Lines items={hints} /> : null}
        </Alert>
      )}
    </>
  )
}

// ---- Feld ----

export function DriveRack({ disks }: { disks: Disk[] }) {
  const { t } = usePrefs()
  const listId = useId()
  const [expanded, setExpanded] = useState(false)
  const [selected, setSelected] = useState<string | null>(null)

  // Immer den aktuellen Stand zeigen; wird die Platte abgezogen, schließt das Fenster.
  const disk = selected === null ? undefined : disks.find((d) => keyOf(d) === selected)
  if (selected !== null && !disk) setSelected(null)

  return (
    <div className="@container/rack min-w-0">
      <ul id={listId} role="list" aria-label={t('Laufwerke', 'Drives')} className="flex flex-wrap gap-1.5 @min-[50rem]/overview:justify-end">
        {disks.map((d, i) => (
          <Bay
            key={keyOf(d)}
            disk={d}
            className={expanded ? undefined : visibility(i + 1, false)}
            onOpen={() => setSelected(keyOf(d))}
          />
        ))}
      </ul>
      {disks.length > 3 && (
        <Button
          variant="ghost"
          size="sm"
          aria-expanded={expanded}
          aria-controls={listId}
          onClick={() => setExpanded((v) => !v)}
          className={cx('mt-2 @min-[50rem]/overview:ml-auto', !expanded && visibility(disks.length, true))}
        >
          {expanded ? t('Weniger anzeigen', 'Show fewer') : t(`Alle ${disks.length} anzeigen`, `Show all ${disks.length}`)}
        </Button>
      )}
      <Modal open={disk !== undefined} onClose={() => setSelected(null)} title={disk ? t(`Laufwerk ${nameOf(disk)}`, `Drive ${nameOf(disk)}`) : ''}>
        {disk && <DriveDetails disk={disk} />}
      </Modal>
    </div>
  )
}
