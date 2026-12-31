import { useId, useLayoutEffect, useRef, useState, type CSSProperties, type ReactNode } from 'react'
import { enc, type S } from '../api/client'
import { rootLabel } from '../lib/fileRoots'
import { bytes, percent } from '../lib/format'
import { usePrefs } from '../lib/prefs'
import { Link } from '../lib/router'
import type { RaidArray } from '../lib/raidStorage'
import type { Room, SingleDisk } from '../lib/singleStorage'
import { storageTotal } from '../lib/storageOverview'
import { useApi } from '../lib/useApi'
import { DriveMap, type DriveActions } from './DriveMap'
import { Icon, type IconName } from './icons'
import { Button, cx } from './ui'
import './storage.css'

const muted = 'text-stone-600 dark:text-stone-400'
const linkStyle = 'inline-flex size-11 shrink-0 items-center justify-center rounded-md text-stone-600 hover:bg-ora-purple/10 hover:text-ora-purple dark:text-stone-300 dark:hover:text-white'

type Space = { size: number; used: number; free: number }

const reducedMotion = () => typeof matchMedia !== 'function' || matchMedia('(prefers-reduced-motion: reduce)').matches

// Ab 80 % wird es knapp, ab 90 % dringend. Der Text daneben sagt es zusätzlich.
const fill = (share: number) => (share >= 0.9 ? 'var(--color-red-500)' : share >= 0.8 ? 'var(--color-amber-500)' : undefined)

// Die Zahlen direkt neben der Grafik sind auch ohne Farbe eindeutig.
function Meter({ space, large = false }: { space: Space; large?: boolean }) {
  const ref = useRef<HTMLProgressElement>(null)
  const share = Math.min(1, Math.max(0, space.used / space.size))
  const seen = useRef(0)
  // Der Balken läuft vom zuletzt gezeigten zum neuen Stand. Die Zahlen gelten sofort.
  useLayoutEffect(() => {
    const el = ref.current
    if (!el) return
    const from = seen.current
    if (reducedMotion() || document.hidden || Math.abs(share - from) < 0.001) {
      el.value = seen.current = share
      return
    }
    el.value = from
    let id = 0
    let start = 0
    const draw = (now: number) => {
      start ||= now
      const p = Math.min(1, (now - start) / 700)
      el.value = seen.current = from + (share - from) * (1 - (1 - p) ** 4)
      if (p < 1) id = requestAnimationFrame(draw)
    }
    id = requestAnimationFrame(draw)
    return () => cancelAnimationFrame(id)
  }, [share])
  return (
    <progress
      ref={ref}
      className={cx('storage-meter', large && 'storage-total')}
      style={fill(share) ? { '--fill': fill(share) } as CSSProperties : undefined}
      aria-hidden="true"
      max={1}
    />
  )
}

export function Capacity({ space, raw = false }: { space: Space; raw?: boolean }) {
  const { t, lang } = usePrefs()
  if (!space.size) return <span className={cx('text-sm', muted)}>{t('Größe unbekannt', 'Unknown size')}</span>
  const share = space.used / space.size
  return (
    <div className="min-w-0 space-y-1.5">
      <div className={cx('flex flex-wrap items-baseline gap-x-1 text-xs tabular-nums', muted)}>
        {raw && <span>{t('Brutto', 'Raw')}</span>}
        <span className="font-semibold text-stone-800 dark:text-stone-100">{bytes(space.free, lang)} {t('frei', 'free')}</span>
        <span>{t('von', 'of')} {bytes(space.size, lang)}</span>
        <span className={cx('ml-auto', share >= 0.9 ? 'font-semibold text-red-700 dark:text-red-300' : share >= 0.8 && 'font-semibold text-amber-800 dark:text-amber-300')}>
          {share >= 0.9 ? t('Fast voll · ', 'Almost full · ') : share >= 0.8 ? t('Wird knapp · ', 'Getting full · ') : ''}{percent(share * 100, lang)}
        </span>
      </div>
      <Meter space={space} />
    </div>
  )
}

export function FolderLink({ root }: { root: Pick<S['FileRoot'], 'kind' | 'name' | 'path'> }) {
  const { t } = usePrefs()
  const name = rootLabel(root, t)
  const label = t(`Dateien auf „${name}“ öffnen`, `Open files on “${name}”`)
  return (
    <Link className={linkStyle} to={'/files?path=' + enc(root.path)} title={label} aria-label={label}>
      <Icon name="folder" />
    </Link>
  )
}

export function StorageOverview({ disks, freeCount, pools, system, single, raids, ...actions }: {
  disks: S['Disk'][] | undefined
  freeCount: number
  pools: S['Pool'][]
  system?: Room
  single?: SingleDisk
  raids?: RaidArray[]
} & DriveActions) {
  const { t } = usePrefs()
  return (
    <section className="ora-panel @container/overview rounded-lg">
      <div className="@container">
        <div className="flex flex-wrap items-center justify-between gap-x-3 px-4 pt-3 pb-2 @2xl:px-5">
          <div className="flex flex-wrap items-baseline gap-x-3">
            <h2 className="text-lg font-semibold tracking-tight">{t('Laufwerke', 'Drives')}</h2>
            {disks && <p className={cx('text-sm', muted)}>
              {t(`${disks.length} erkannt · ${freeCount} frei`, `${disks.length} detected · ${freeCount} available`)}
            </p>}
          </div>
          <Link className="inline-flex min-h-11 items-center gap-1 text-sm font-medium text-brand-700 hover:underline dark:text-brand-400" to="/disks">
            {t('SMART & Tests', 'SMART & tests')} <Icon name="arrow" className="size-4" />
          </Link>
        </div>
        {!!disks?.length && <DriveMap disks={disks} pools={pools} single={single} raids={raids} {...actions}
          system={system && { size: system.totalBytes, used: system.totalBytes - system.availableBytes }} />}
      </div>
    </section>
  )
}

/** Überschrift der ZFS-Speicher. Bei nur einem Speicher steht sein Platz schon in der Zeile darunter. */
export function PoolTotal({ pools }: { pools: S['Pool'][] }) {
  const { t, lang } = usePrefs()
  const space = storageTotal(pools)
  const total = pools.length > 1
  return (
    <div className="space-y-2.5 px-4 py-3 @2xl:px-5">
      <div className="flex flex-wrap items-baseline justify-between gap-x-3 gap-y-1">
        <h3 className="text-sm font-semibold">{total ? t('Datenspeicher gesamt', 'Total data storage') : t('Datenspeicher', 'Data pool')}</h3>
        {total && space.size > 0 && <span className="text-sm tabular-nums">
          <strong className="text-lg font-semibold">{bytes(space.free, lang)}</strong> {t('verfügbar', 'available')}
        </span>}
      </div>
      {total && space.size > 0 && <>
        <Meter space={space} large />
        <div className={cx('flex flex-wrap justify-between gap-x-3 gap-y-1 text-xs tabular-nums', muted)}>
          <span className="inline-flex items-center gap-1.5">
            <span aria-hidden="true" className="size-2 rounded-xs bg-ora-purple dark:bg-violet-400" />
            {bytes(space.used, lang)} {t('belegt', 'used')}
          </span>
          <span>{bytes(space.size, lang)} {t('nutzbar', 'usable')}</span>
        </div>
      </>}
      {space.omitted > 0 && <p className="text-xs text-amber-800 dark:text-amber-300">
        {space.size === 0
          ? t('Nutzbarer Platz unbekannt.', 'Usable capacity unknown.')
          : t('Offline-Speicher und Speicher ohne bekannte Nutzgröße sind nicht mitgezählt.', 'Offline pools and pools with unknown usable capacity are excluded.')}
      </p>}
    </div>
  )
}

/** Eine Möglichkeit unter „Speicher einrichten“: was es ist, daneben der Knopf dazu. */
export function SetupCard({ icon, title, children, action, ...rest }: { icon: IconName; title: string; children: ReactNode; action: ReactNode; 'data-single'?: string }) {
  const id = useId()
  return (
    <section aria-labelledby={id} className="ora-panel @container rounded-lg px-4 py-3" {...rest}>
      <div className="flex h-full flex-col items-start gap-3 @lg:flex-row @lg:items-center">
        <div className="min-w-0 flex-1">
          <h3 id={id} className="flex items-center gap-2 text-sm font-semibold"><Icon name={icon} className="size-5 shrink-0 text-ora-green" />{title}</h3>
          <div className={cx('mt-1 space-y-1 text-sm', muted)}>{children}</div>
        </div>
        {action}
      </div>
    </section>
  )
}

/** Ohne root liegt /DATA nicht mehr hier, dann gibt es auf der Systemplatte keinen Ordner zu öffnen. */
export function SystemStorage({ room, root }: { room: Room; root?: S['FileRoot'] }) {
  const { t } = usePrefs()
  const { totalBytes: size, availableBytes: free } = room
  return (
    <section className="ora-panel @container rounded-lg px-4 py-3">
      <div className="grid grid-cols-[1fr_auto] items-center gap-x-2 gap-y-1 @lg:grid-cols-[35%_1fr_auto] @2xl:gap-x-5">
        <h3 className="flex items-center gap-2 text-sm font-semibold"><Icon name="disk" className="size-5 text-sky-700 dark:text-sky-300" />{t('Systemplatte', 'System disk')}</h3>
        <div className="col-start-1 @lg:col-start-2 @lg:row-start-1">
          <Capacity space={{ size, free, used: size - free }} />
        </div>
        {root && <div className="col-start-2 row-span-2 row-start-1 @lg:col-start-3 @lg:row-span-1"><FolderLink root={root} /></div>}
      </div>
    </section>
  )
}

export function TrashStorage() {
  const { t, lang } = usePrefs()
  // Der Papierkorb kann sehr viele Dateien enthalten. Erst auf Wunsch zählen.
  const [requested, setRequested] = useState(false)
  const trash = useApi<S['TrashListing']>(requested ? '/files/trash' : null)
  return (
    <section className="ora-panel flex flex-wrap items-center gap-x-2 rounded-lg px-4 py-2">
      <h2 className="mr-auto flex items-center gap-2 text-sm font-semibold">
        <Icon name="trash" className={cx('size-5', muted)} />{t('Papierkorb', 'Trash')}
      </h2>
      <div className="flex flex-wrap items-center gap-x-2">
        <span className={cx('text-sm tabular-nums', muted)} role="status">
          {trash.data && (trash.data.truncated ? t('mindestens ', 'at least ') : '') + bytes(trash.data.totalBytes, lang)}
          {trash.error && t('Größe unbekannt', 'Size unknown')}
        </span>
        {!trash.data && <Button variant="ghost" size="sm" busy={trash.loading}
          onClick={() => requested ? void trash.reload() : setRequested(true)}>
          {trash.error ? t('Erneut versuchen', 'Try again') : t('Größe anzeigen', 'Show size')}
        </Button>}
        <Link to="/files?view=trash" className={linkStyle} aria-label={t('Papierkorb öffnen', 'Open trash')} title={t('Papierkorb öffnen', 'Open trash')}>
          <Icon name="folder" />
        </Link>
      </div>
    </section>
  )
}
