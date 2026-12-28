// Festplattenübersicht: echte Datenwege als Bild, dazu welche gesuchte Datei auf welcher Platte liegt.
import { useId, useState } from 'react'
import type { S } from '../api/client'
import { Badge, Card } from '../components/ui'
import { Icon } from '../components/icons'
import { driveMap, locate } from '../lib/driveOverview'
import { bytes } from '../lib/format'
import { usePrefs } from '../lib/prefs'

const detail = 'text-xs text-stone-600 dark:text-stone-400'
// Feste Zeilenhöhe: Damit treffen die Linien ihre Kästen ohne Nachmessen.
const ROW = 5.5
const box = 'flex h-full w-full flex-col justify-center rounded-lg border px-2.5 text-left text-xs @xl:text-sm'

export function DriveOverview({ inventory, query }: { inventory: S['SyncInventory']; query: string }) {
  const { t, lang } = usePrefs()
  const [chosen, choose] = useState('')
  const panel = useId()
  const { sources, drives, links } = driveMap(inventory.routes)
  if (!drives.length) return null
  const files = query ? locate(inventory.matches, inventory.routes) : []
  const hits = (id: string) => files.filter(f => f.places.some(p => p.target === id)).length
  const drive = drives.find(d => d.id === chosen)
  const shown = drive ? files.filter(f => f.places.some(p => p.target === drive.id)) : files
  const most = Math.max(1, ...inventory.routes.map(r => r.bytes))
  const rows = Math.max(sources.length, drives.length)
  const when = (ts: number) => ts ? new Date(ts * 1000).toLocaleString(lang) : t('noch nie', 'never')
  const kind = (k: string) => k === 'disk' ? 'USB' : k === 'nas' ? 'NAS' : t('Ordner', 'Folder')
  const middle = (i: number) => i * 100 + 50

  return <Card title={t('Festplattenübersicht', 'Drive overview')}>
    <div className="space-y-4 text-sm wrap-anywhere">
      <p>{t('Links die gesicherten Ordner, rechts die Platten und Ziele. Ein Ziel auswählen, um seinen Inhalt zu sehen.', 'Backed-up folders on the left, drives and targets on the right. Select a target to see what it holds.')}</p>
      <div className="grid grid-cols-[minmax(0,1fr)_2.5rem_minmax(0,1.2fr)] @2xl:grid-cols-[minmax(0,1fr)_8rem_minmax(0,1fr)]">
        <ul aria-label={t('Gesicherte Ordner', 'Backed-up folders')}>{sources.map((source, i) => {
          const active = !drive || links.some(l => l.source === i && drives[l.drive].id === drive.id)
          return <li key={source} style={{ height: ROW + 'rem' }} className="py-1.5">
            <div title={source} className={`${box} ${active ? 'border-fuchsia-700/60 dark:border-fuchsia-300/60' : 'border-stone-400/40'} bg-stone-100/80 dark:bg-white/[0.045]`}><span className="line-clamp-3">{source}</span></div>
          </li>
        })}</ul>
        <svg aria-hidden="true" viewBox={`0 0 100 ${rows * 100}`} preserveAspectRatio="none" style={{ height: rows * ROW + 'rem' }} className="w-full" fill="none" strokeLinecap="round">
          {links.map(l => {
            const active = !drive || drives[l.drive].id === drive.id
            const a = middle(l.source), b = middle(l.drive)
            return <path key={l.source + ':' + l.drive} d={`M3 ${a}C55 ${a} 45 ${b} 97 ${b}`} vectorEffect="non-scaling-stroke" stroke="currentColor" strokeWidth={active ? 2.5 : 1} strokeDasharray={l.online ? undefined : '5 6'}
              className={active && l.online ? 'text-fuchsia-700 dark:text-fuchsia-300' : 'text-stone-500'} />
          })}
        </svg>
        <ul aria-label={t('Platten und Ziele', 'Drives and targets')}>{drives.map(d => {
          const active = d.id === chosen
          return <li key={d.id} style={{ height: ROW + 'rem' }} className="py-1.5">
            <button type="button" aria-pressed={active} aria-controls={panel} title={d.name} onClick={() => choose(active ? '' : d.id)}
              className={`${box} gap-1 focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-brand-500 ${active ? 'border-fuchsia-700 ring-1 ring-fuchsia-700 dark:border-fuchsia-300 dark:ring-fuchsia-300' : 'border-stone-400/60 hover:border-stone-500'} ${d.online ? '' : 'border-dashed'} bg-white dark:bg-white/[0.04]`}>
              <span className="flex items-center gap-1.5 font-semibold"><Icon name="disk" className="size-4 shrink-0" /><span className="line-clamp-2">{d.name}</span></span>
              <span className={detail}>{kind(d.kind)} · {d.online ? 'Online' : 'Offline'}{query && <> · <strong>{hits(d.id)} {hits(d.id) === 1 ? t('Treffer', 'match') : t('Treffer', 'matches')}</strong></>}</span>
            </button>
          </li>
        })}</ul>
      </div>
      <p className={detail}>{t('Durchgezogene Linie: Ziel ist verbunden. Gestrichelt: gerade nicht verbunden.', 'Solid line: target is connected. Dashed: currently not connected.')}</p>

      <section id={panel} aria-label={t('Inhalt der Auswahl', 'Contents of the selection')} className="space-y-3">
        {drive && <>
          <h3 className="flex flex-wrap items-center gap-2 font-semibold">{drive.name} <Badge tone={drive.online ? 'ok' : 'neutral'}>{drive.online ? 'Online' : 'Offline'}</Badge></h3>
          <ul className="grid gap-3 @2xl:grid-cols-2">{drive.routes.map(r => <li key={r.revision + ':' + r.source} className="space-y-1.5 rounded-lg bg-stone-100/80 p-3 dark:bg-white/[0.045]">
            <p className="font-medium">{r.source}</p>
            {r.catalog && r.stamp ? <>
              <p>{r.files.toLocaleString(lang)} {t('Dateien', 'files')} · {bytes(r.bytes, lang)}</p>
              <div className="h-1.5 overflow-hidden rounded-full bg-stone-200 dark:bg-white/10"><div className="h-full bg-fuchsia-700 dark:bg-fuchsia-300" style={{ width: 100 * r.bytes / most + '%' }} /></div>
            </> : <p>{r.catalog ? t('Noch kein Dateikatalog vorhanden. Er entsteht beim nächsten Abgleich.', 'No file catalog yet. The next sync creates it.') : t('Dateikatalog ausgeschaltet. Dateien auf diesem Ziel sind nicht auffindbar.', 'File catalog is off. Files on this target cannot be searched.')}</p>}
            <p className={detail}>{t('Letzte erfolgreiche Sicherung', 'Last successful backup')}: {when(r.success ?? 0)}</p>
          </li>)}</ul>
        </>}
        {query && <>
          <h3 className="font-semibold">{t(`Wo liegt „${query}“?`, `Where is “${query}”?`)}</h3>
          <p role="status" className={detail}>{shown.length} {shown.length === 1 ? t('Datei gefunden', 'file found') : t('Dateien gefunden', 'files found')}</p>
          {inventory.limited && <p className={detail}>{t('Nur die ersten 100 Treffer. Weitere Kopien sind möglich. Für ein vollständiges Bild genauer suchen.', 'Only the first 100 matches. More copies may exist. Narrow your search for the full picture.')}</p>}
          {!shown.length ? <p>{drive ? t('Kein Treffer auf diesem Ziel.', 'No match on this target.') : t('Kein Treffer in den Dateikatalogen.', 'No match in the file catalogs.')}</p>
            : <ul tabIndex={0} aria-label={t('Dateien und ihre Platten', 'Files and their drives')} className="max-h-80 divide-y divide-stone-400/30 overflow-auto pr-2">{shown.map(f => <li key={f.key} className="space-y-1.5 py-2.5">
              <p className="font-medium">{f.path}</p>
              <p className={detail}>{f.plan}</p>
              <ul className="space-y-1">{f.places.map(p => <li key={p.target} className="flex flex-wrap items-center gap-x-2 gap-y-1">
                <Badge tone={p.online ? 'ok' : 'neutral'}>{p.name} · {p.online ? 'Online' : 'Offline'}</Badge>
                <span className={detail}>{bytes(p.bytes, lang)} · {t('Katalog vom', 'Catalog from')} {when(p.stamp)}</span>
              </li>)}</ul>
              {f.differs && <p className="text-amber-800 dark:text-amber-300">{t('Die Platten haben unterschiedliche Fassungen dieser Datei.', 'The drives hold different versions of this file.')}</p>}
            </li>)}</ul>}
        </>}
      </section>
    </div>
  </Card>
}
