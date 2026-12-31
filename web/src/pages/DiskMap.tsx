// Grafische Laufwerksübersicht: Verbund, Temperatur, Zustand, eigenes Aussehen und Platzprognose.
import { useId, useState } from 'react'
import { api, enc, errorText, type S } from '../api/client'
import { DiskLabels } from '../components/DiskLabels'
import { DriveArt, driveLevel, driveState } from '../components/DriveMap'
import { Icon } from '../components/icons'
import { Alert, Badge, Button, Card, KV, Modal, TextField, cx } from '../components/ui'
import { diskCode } from '../lib/diskLabels'
import {
  NAME_LENGTH, driveId, driveNotes, forecastLine, forecastText, lookColors, lookIcons, plainLook, racks, tileState,
  type DriveLook, type DriveMapData, type LookColor, type PoolForecast, type Rack, type Tile,
} from '../lib/diskMap'
import { bytes, dateTime, percent } from '../lib/format'
import type { Tone } from '../lib/labels'
import { usePrefs } from '../lib/prefs'
import { poolLayoutLabel } from '../lib/storageOverview'

/** Platzprognose einer Sicherungsplatte; `days` zählt ab der letzten Messung. */
export type BackupForecast = Omit<PoolForecast, 'state'> & {
  id: string
  kind: string
  online: boolean
  at: number
  state: PoolForecast['state'] | 'unknown'
}

const toneText: Record<Tone, string> = {
  ok: 'text-emerald-700 dark:text-emerald-400',
  info: 'text-sky-700 dark:text-sky-300',
  warn: 'text-amber-800 dark:text-amber-300',
  crit: 'text-red-700 dark:text-red-300',
  neutral: 'text-stone-600 dark:text-stone-400',
}

// Eigene Farben kennzeichnen nur das Symbol. Der Zustand steht immer daneben als Text.
const chip: Record<LookColor, string> = {
  '': 'bg-stone-200 text-stone-700 dark:bg-white/10 dark:text-stone-200',
  violet: 'bg-violet-200 text-violet-900 dark:bg-violet-500/30 dark:text-violet-100',
  blue: 'bg-sky-200 text-sky-900 dark:bg-sky-500/30 dark:text-sky-100',
  teal: 'bg-teal-200 text-teal-900 dark:bg-teal-500/30 dark:text-teal-100',
  rose: 'bg-rose-200 text-rose-900 dark:bg-rose-500/30 dark:text-rose-100',
  sand: 'bg-orange-100 text-orange-950 dark:bg-orange-200/25 dark:text-orange-100',
  slate: 'bg-slate-300 text-slate-900 dark:bg-slate-400/35 dark:text-slate-100',
}

export function DiskMap({ disks, pools, data, error, onHealth, onSaved }: {
  disks: S['Disk'][]
  pools: S['Pool'][]
  data: DriveMapData | undefined
  error?: string
  onHealth: (disk: S['Disk']) => void
  onSaved: () => Promise<void> | void
}) {
  const { t } = usePrefs()
  const detailId = useId()
  const [open, setOpen] = useState<string | null>(null)
  const [edit, setEdit] = useState<Tile | null>(null)
  const [labels, setLabels] = useState(false)
  const list = racks(disks, pools, data, t)
  if (!list.length) return null
  return (
    <Card title={t('Laufwerksübersicht', 'Drive overview')} icon="disk" className="mb-4" actions={<Button size="sm" onClick={() => setLabels(true)}>{t('Etiketten', 'Labels')}</Button>}>
      {error && !data && (
        <p className="mb-3 text-sm text-stone-600 dark:text-stone-300">{t('Temperatur und Zustand sind gerade nicht abrufbar.', 'Temperature and health are currently unavailable.')}</p>
      )}
      <div className="space-y-5">
        {list.map((rack) => {
          const tile = rack.bays.flatMap((b) => b.tiles).find((x) => x.drive.key === open)
          return (
            <section key={rack.key} aria-label={rackName(rack, t)} className="space-y-3">
              <div className="flex flex-wrap items-baseline gap-x-3 gap-y-1">
                <h3 className="font-semibold wrap-anywhere">{rackName(rack, t)}</h3>
                {rack.pool && <span className="text-sm text-stone-600 dark:text-stone-300">{poolLayoutLabel(rack.pool.vdevs, t)}</span>}
              </div>
              <div className="flex flex-wrap gap-3">
                {rack.bays.map((bay) => (
                  <div key={bay.key} role="group" aria-label={bay.label || undefined} className="min-w-0 rounded-xl bg-stone-100/80 p-2 dark:bg-white/[0.04]">
                    {bay.label && <p className="px-1 pb-2 text-sm text-stone-600 dark:text-stone-300">{bay.label}</p>}
                    <div className="flex flex-wrap gap-2">
                      {bay.tiles.map((x) => (
                        <DriveTile key={x.drive.key} tile={x} open={x.drive.key === open} detailId={detailId} onToggle={() => setOpen((k) => (k === x.drive.key ? null : x.drive.key))} />
                      ))}
                    </div>
                  </div>
                ))}
              </div>
              {tile && <Detail id={detailId} tile={tile} raid={rack.bays.find((b) => b.tiles.includes(tile))?.label ?? ''} onHealth={onHealth} onEdit={data ? () => setEdit(tile) : undefined} />}
              {rack.forecast && <Forecast data={rack.forecast} />}
            </section>
          )
        })}
      </div>
      <BackupForecasts className="mt-5" list={(data as (DriveMapData & { backups?: BackupForecast[] }) | undefined)?.backups} />
      {labels && <DiskLabels racks={list} onClose={() => setLabels(false)} />}
      {edit && <LookDialog tile={edit} onClose={() => setEdit(null)} onSaved={onSaved} />}
    </Card>
  )
}

function rackName(rack: Rack, t: (de: string, en: string) => string): string {
  switch (rack.kind) {
    case 'pool': return rack.pool?.name ?? ''
    case 'free': return t('Freie Laufwerke', 'Available drives')
    case 'system': return t('System', 'System')
    case 'raid':
    case 'single':
    case 'other': return t('Weitere Laufwerke', 'Other drives')
  }
}

function DriveTile({ tile, open, detailId, onToggle }: { tile: Tile; open: boolean; detailId: string; onToggle: () => void }) {
  const { t, lang } = usePrefs()
  const { drive, status } = tile
  const look = status?.look
  const state = tileState(tile, t, lang)
  const icon = lookIcons(t).find((i) => i.id === look?.icon)?.icon
  return (
    <button
      type="button"
      aria-expanded={open}
      aria-controls={open ? detailId : undefined}
      onClick={onToggle}
      className={cx(
        'ora-press flex w-28 cursor-pointer flex-col items-center gap-1 rounded-lg px-1.5 py-2 text-center text-xs ring-1 transition-colors',
        open
          ? 'bg-ora-purple/10 ring-2 ring-ora-purple dark:bg-ora-purple/20 dark:ring-[#a98bff]'
          : 'bg-white ring-stone-300 hover:bg-stone-50 hover:ring-ora-purple/50 dark:bg-white/[0.03] dark:ring-white/10 dark:hover:bg-white/[0.06] dark:hover:ring-[#a98bff]/60',
      )}
    >
      <span className="relative">
        <DriveArt disk={drive.disk} level={driveLevel(drive)} tone={state.tone} missing={drive.condition === 'missing'} className="h-16 w-auto" />
        {(icon || look?.color) && (
          <span className={cx('absolute -top-1 -right-4 grid size-7 place-items-center rounded-full ring-2 ring-white dark:ring-stone-900', chip[look?.color ?? ''] ?? chip[''])}>
            <Icon name={icon ?? 'disk'} className="size-4" />
          </span>
        )}
      </span>
      <span className="line-clamp-2 w-full text-sm leading-tight font-medium wrap-anywhere">{tile.name}</span>
      <span className={cx('font-medium', toneText[state.tone])}>{state.short}</span>
      <span className="text-stone-600 tabular-nums dark:text-stone-400">
        {status?.standby ? t('Ruht', 'Asleep') : status?.temperatureC !== undefined ? `${status.temperatureC} °C` : t('Keine Temperatur', 'No temperature')}
      </span>
    </button>
  )
}

function Detail({ id, tile, raid, onHealth, onEdit }: { id: string; tile: Tile; raid: string; onHealth: (disk: S['Disk']) => void; onEdit?: () => void }) {
  const { t, lang } = usePrefs()
  const { drive, status } = tile
  const disk = drive.disk
  const notes = driveNotes(tile, t, lang)
  const rows: [string, string][] = []
  if (disk) rows.push([t('Laufwerk', 'Drive'), [disk.model, bytes(disk.sizeBytes, lang), disk.devPath.replace('/dev/', '')].filter(Boolean).join(' · ')])
  if (disk?.byId) rows.push([t('Kurzkennung (Etikett)', 'Short ID (label)'), diskCode(disk.byId)])
  if (drive.pool) rows.push([t('Speicher', 'Storage'), [drive.pool.name, raid].filter(Boolean).join(' · ')])
  if (status?.temperatureC !== undefined) rows.push([t('Temperatur', 'Temperature'), `${status.temperatureC} °C` + (status.standby ? t(' (vor dem Ruhezustand)', ' (before standby)') : '')])
  if (status?.wearPercent !== undefined) rows.push([t('Abnutzung', 'Wear'), percent(status.wearPercent, lang)])
  if (status?.badSectors !== undefined) rows.push([t('Defekte Sektoren', 'Bad sectors'), status.badSectors.toLocaleString(lang === 'en' ? 'en-US' : 'de-DE')])
  if (status?.usb) rows.push(['USB', `${status.usb.mbps.toLocaleString(lang === 'en' ? 'en-US' : 'de-DE')} Mbit/s`])
  if (status?.checkedAt) rows.push([t('Zuletzt geprüft', 'Last checked'), dateTime(status.checkedAt, lang)])
  return (
    <div id={id} className="space-y-3 rounded-xl p-3 ring-1 ring-ora-purple/40 sm:p-4 dark:ring-[#a98bff]/40">
      <div className="flex flex-wrap items-center gap-2">
        <h4 className="min-w-0 font-semibold wrap-anywhere">{tile.name}</h4>
        <Badge tone={tileState(tile, t, lang).tone}>{tileState(tile, t, lang).short}</Badge>
      </div>
      {notes.length
        ? notes.map((n) => <Alert key={n.text} tone={n.tone === 'crit' ? 'crit' : 'warn'}>{n.text}</Alert>)
        : <p className="text-sm text-stone-700 dark:text-stone-300">{driveState(drive, t).text}</p>}
      {rows.length > 0 && <KV items={rows} />}
      {disk?.byId && (
        <div className="flex flex-wrap gap-2">
          <Button size="sm" icon="shield" onClick={() => onHealth(disk)}>{t('Gesundheit', 'Health')}</Button>
          {onEdit && <Button size="sm" icon="edit" onClick={onEdit}>{t('Name und Aussehen', 'Name and look')}</Button>}
        </div>
      )}
    </div>
  )
}

export function Forecast({ data }: { data: PoolForecast }) {
  const { t, lang } = usePrefs()
  const { tone, text, hint } = forecastText(data, t)
  const line = forecastLine(data)
  return (
    <div className="flex flex-wrap items-center gap-x-4 gap-y-2 text-sm">
      {line && (
        <svg viewBox="0 0 100 24" preserveAspectRatio="none" aria-hidden="true" className="h-10 w-40 max-w-full rounded-md bg-stone-100 text-ora-purple dark:bg-white/[0.04] dark:text-[#a98bff]">
          <polygon points={`0,24 ${line} 100,24`} fill="currentColor" className="opacity-15" />
          <polyline points={line} fill="none" stroke="currentColor" strokeWidth="1.5" strokeLinejoin="round" vectorEffect="non-scaling-stroke" />
        </svg>
      )}
      <div className="min-w-0 flex-1 basis-56">
        <p className={cx('font-medium', tone === 'ok' || tone === 'neutral' ? undefined : toneText[tone])}>{text}</p>
        <p className="text-stone-600 dark:text-stone-300">
          {t(`${bytes(data.freeBytes, lang)} von ${bytes(data.totalBytes, lang)} frei.`, `${bytes(data.freeBytes, lang)} of ${bytes(data.totalBytes, lang)} free.`)}
          {hint && ' ' + hint}
        </p>
      </div>
    </div>
  )
}

/** Sicherungsplatten mit Prognose. Nie gemessene Platten bekommen keine Zahlen. */
export function BackupForecasts({ list, className }: { list?: BackupForecast[]; className?: string }) {
  const { t, lang } = usePrefs()
  if (!list?.length) return null
  return (
    <section aria-label={t('Sicherungsplatten', 'Backup drives')} className={cx('space-y-3', className)}>
      <h3 className="font-semibold">{t('Wann sind die Sicherungsplatten voll?', 'When will the backup drives be full?')}</h3>
      <ul className="space-y-4">
        {list.map((f) => (
          <li key={f.id} className="min-w-0 space-y-1.5">
            <div className="flex flex-wrap items-center gap-2">
              <span className="min-w-0 font-medium wrap-anywhere">{f.name}</span>
              <Badge tone={f.online ? 'ok' : 'neutral'}>{f.online ? t('Verbunden', 'Connected') : t('Nicht verbunden', 'Not connected')}</Badge>
            </div>
            {f.state === 'unknown' || !f.at ? (
              <p className="text-sm text-stone-600 dark:text-stone-300">{t('Noch nicht gemessen. Verbinde die Platte, damit oraOS den Platz erfassen kann.', 'Not measured yet. Connect the drive so oraOS can record its space.')}</p>
            ) : (
              <>
                <Forecast data={{ ...f, state: f.state }} />
                <p className="text-sm text-stone-600 dark:text-stone-300">{t('Zuletzt gemessen: ', 'Last measured: ')}{dateTime(new Date(f.at * 1000).toISOString(), lang)}</p>
              </>
            )}
          </li>
        ))}
      </ul>
    </section>
  )
}

function LookDialog({ tile, onClose, onSaved }: { tile: Tile; onClose: () => void; onSaved: () => Promise<void> | void }) {
  const { t } = usePrefs()
  const [look, setLook] = useState<DriveLook>(tile.status?.look ?? plainLook)
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')
  const group = useId()
  const byId = tile.drive.disk?.byId ?? ''

  async function save(next: DriveLook) {
    setBusy(true)
    setError('')
    try {
      await api.put<DriveLook>(`/storage/drive-map/${enc(driveId(byId))}`, { ...next, name: next.name.trim() })
      await onSaved()
      onClose()
    } catch (e) {
      setError(errorText(e))
      setBusy(false)
    }
  }
  const pick = 'relative grid min-h-11 min-w-11 cursor-pointer place-items-center rounded-lg ring-1 ring-stone-300 has-checked:ring-2 has-checked:ring-ora-purple has-focus-visible:outline-2 has-focus-visible:outline-offset-2 has-focus-visible:outline-ora-purple dark:ring-white/15 dark:has-checked:ring-[#a98bff]'
  return (
    <Modal
      open
      onClose={onClose}
      closeDisabled={busy}
      title={t('Name und Aussehen', 'Name and look')}
      footer={
        <>
          {tile.status?.look && <Button variant="ghost" className="mr-auto" disabled={busy} onClick={() => void save(plainLook)}>{t('Zurücksetzen', 'Reset')}</Button>}
          <Button disabled={busy} onClick={onClose}>{t('Abbrechen', 'Cancel')}</Button>
          <Button type="submit" form={group + 'form'} variant="primary" busy={busy}>{t('Speichern', 'Save')}</Button>
        </>
      }
    >
      <form id={group + 'form'} className="space-y-5" onSubmit={(e) => { e.preventDefault(); if (!busy) void save(look) }}>
        <TextField
          label={t('Eigener Name', 'Custom name')}
          hint={t('Nur die Anzeige ändert sich, das Laufwerk bleibt unberührt.', 'Only the display changes; the drive is not touched.')}
          value={look.name}
          maxLength={NAME_LENGTH}
          placeholder={tile.drive.disk?.model || tile.drive.name}
          onChange={(e) => setLook({ ...look, name: e.target.value })}
        />
        <fieldset>
          <legend className="mb-2 text-sm font-medium">{t('Farbe', 'Colour')}</legend>
          <div className="flex flex-wrap gap-2">
            {lookColors(t).map((c) => (
              <label key={c.id} title={c.label} className={pick}>
                <input type="radio" name={group + 'color'} className="sr-only" checked={look.color === c.id} onChange={() => setLook({ ...look, color: c.id })} />
                <span className={cx('grid size-7 place-items-center rounded-full', chip[c.id])}>{look.color === c.id && <Icon name="check" className="size-4" />}</span>
                <span className="sr-only">{c.label}</span>
              </label>
            ))}
          </div>
        </fieldset>
        <fieldset>
          <legend className="mb-2 text-sm font-medium">{t('Symbol', 'Icon')}</legend>
          <div className="flex flex-wrap gap-2">
            <label className={cx(pick, 'px-3 text-sm')}>
              <input type="radio" name={group + 'icon'} className="sr-only" checked={look.icon === ''} onChange={() => setLook({ ...look, icon: '' })} />
              {t('Ohne', 'None')}
            </label>
            {lookIcons(t).map((i) => (
              <label key={i.id} title={i.label} className={pick}>
                <input type="radio" name={group + 'icon'} className="sr-only" checked={look.icon === i.id} onChange={() => setLook({ ...look, icon: i.id })} />
                <Icon name={i.icon} className="size-5" />
                <span className="sr-only">{i.label}</span>
              </label>
            ))}
          </div>
        </fieldset>
        {error && <Alert tone="crit">{error}</Alert>}
      </form>
    </Modal>
  )
}
