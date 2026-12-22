import { useState } from 'react'
import { enc, type S } from '../api/client'
import { bytes } from '../lib/format'
import { usePrefs } from '../lib/prefs'
import { Link } from '../lib/router'
import { storageTotal } from '../lib/storageOverview'
import { useApi } from '../lib/useApi'
import { DriveRack } from './DriveRack'
import { Icon } from './icons'
import { Button, cx } from './ui'
import './storage.css'

const muted = 'text-stone-600 dark:text-stone-400'
const linkStyle = 'inline-flex size-11 shrink-0 items-center justify-center rounded-md text-stone-600 hover:bg-ora-purple/10 hover:text-ora-purple dark:text-stone-300 dark:hover:text-white'

type Space = { size: number; used: number; free: number }

// Die Zahlen direkt neben der Grafik sind auch ohne Farbe eindeutig.
function Meter({ space, large = false }: { space: Space; large?: boolean }) {
  return (
    <progress
      className={cx('storage-meter', large && 'storage-total')}
      aria-hidden="true"
      max={space.size}
      value={space.used}
    />
  )
}

export function Capacity({ space, raw = false }: { space: Space; raw?: boolean }) {
  const { t, lang } = usePrefs()
  if (!space.size) return <span className={cx('text-sm', muted)}>{t('Größe unbekannt', 'Unknown size')}</span>
  return (
    <div className="min-w-0 space-y-1.5">
      <div className={cx('flex flex-wrap items-baseline gap-x-1 text-xs tabular-nums', muted)}>
        {raw && <span>{t('Brutto', 'Raw')}</span>}
        <span className="font-semibold text-stone-800 dark:text-stone-100">{bytes(space.free, lang)} {t('frei', 'free')}</span>
        <span>{t('von', 'of')} {bytes(space.size, lang)}</span>
      </div>
      <Meter space={space} />
    </div>
  )
}

export function FolderLink({ root }: { root: S['FileRoot'] }) {
  const { t } = usePrefs()
  const name = root.kind === 'system' ? t('Systemplatte', 'System disk') : root.name
  const label = t(`Dateien auf „${name}“ öffnen`, `Open files on “${name}”`)
  return (
    <Link className={linkStyle} to={'/files?path=' + enc(root.path)} title={label} aria-label={label}>
      <Icon name="folder" />
    </Link>
  )
}

export function StorageOverview({ disks, freeCount, pools }: {
  disks: S['Disk'][] | undefined
  freeCount: number
  pools: S['Pool'][]
}) {
  const { t, lang } = usePrefs()
  const space = storageTotal(pools)
  return (
    <section className="ora-panel @container/overview rounded-lg">
      <div className="flex flex-col gap-3 p-4 @min-[50rem]:flex-row @min-[50rem]:items-center @min-[50rem]:justify-between @2xl:px-5">
        <div className="grid shrink-0 grid-cols-[1fr_auto] items-center gap-x-1 @min-[50rem]:block">
          <h2 className="text-lg font-semibold tracking-tight">{t('Laufwerke', 'Drives')}</h2>
          {disks && <p className={cx('col-start-1 row-start-2 text-sm', muted)}>
            {t(`${disks.length} erkannt · ${freeCount} frei`, `${disks.length} detected · ${freeCount} available`)}
          </p>}
          <Link className="col-start-2 row-span-2 row-start-1 inline-flex min-h-11 items-center gap-1 text-sm font-medium text-brand-700 hover:underline dark:text-brand-400" to="/disks">
            {t('SMART & Tests', 'SMART & tests')} <Icon name="arrow" className="size-4" />
          </Link>
        </div>
        {!!disks?.length && <div className="min-w-0 max-w-full @min-[50rem]:w-[36.625rem]"><DriveRack disks={disks} /></div>}
      </div>
      {pools.length > 0 && (
        <div className="space-y-2.5 border-t border-stone-200 p-4 @2xl:px-5 dark:border-ora-purple/20">
          <div className="flex flex-wrap items-baseline justify-between gap-x-3 gap-y-1">
            <h2 className="text-sm font-semibold">{t('Datenspeicher gesamt', 'Total data storage')}</h2>
            {space.size > 0 && <span className="text-sm tabular-nums">
              <strong className="text-lg font-semibold">{bytes(space.free, lang)}</strong> {t('verfügbar', 'available')}
            </span>}
          </div>
          {space.size > 0 && <>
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
      )}
    </section>
  )
}

export function SystemStorage({ root }: { root: S['FileRoot'] }) {
  const { t } = usePrefs()
  const { totalBytes: size, availableBytes: free } = root
  return (
    <section className="ora-panel @container rounded-lg px-4 py-3">
      <div className="grid grid-cols-[1fr_auto] items-center gap-x-2 gap-y-1 @lg:grid-cols-[35%_1fr_auto] @2xl:gap-x-5">
        <h2 className="flex items-center gap-2 text-sm font-semibold"><Icon name="disk" className="size-5 text-sky-700 dark:text-sky-300" />{t('Systemplatte', 'System disk')}</h2>
        <div className="col-start-1 @lg:col-start-2 @lg:row-start-1">
          <Capacity space={{ size, free, used: size - free }} />
        </div>
        <div className="col-start-2 row-span-2 row-start-1 @lg:col-start-3 @lg:row-span-1"><FolderLink root={root} /></div>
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
