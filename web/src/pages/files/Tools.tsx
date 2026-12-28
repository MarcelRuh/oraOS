// Werkzeuge für einen Ordner: Größen, große und lange ungenutzte Dateien, Duplikate,
// Vergleich und Mehrfachumbenennen. Gesucht wird erst auf Knopfdruck, denn das
// beschäftigt die Platte. Gelöscht wird hier nie etwas.
import { useEffect, useRef, useState, type ReactNode } from 'react'
import { api, enc, type S } from '../../api/client'
import { usePrefs } from '../../lib/prefs'
import { bytes, dateTime } from '../../lib/format'
import { baseName, parentOf } from '../../lib/fileRoots'
import { Link } from '../../lib/router'
import { Alert, Button, Empty, ErrorText, Loading, Modal, Select, Tabs, TextField } from '../../components/ui'
import { Icon } from '../../components/icons'
import { knownTime, tiles, within, type Comparison, type Duplicates, type FolderItem, type FolderSizes, type LargeFiles, type ToolFile } from './toolData'
import { post, useRun } from './toolRun'
import { RenamePanel } from './RenameMany'

type Tab = 'sizes' | 'large' | 'duplicates' | 'compare' | 'rename'
const MB = 1000 * 1000
const muted = 'text-sm text-stone-600 dark:text-stone-400'
const rows = 'divide-y divide-stone-200 dark:divide-ora-purple/15'

export function ToolsDialog({ path, entries, canWrite, onRenamed, onClose }: {
  path: string
  entries: S['FileEntry'][]
  canWrite: boolean
  onRenamed: () => void
  onClose: () => void
}) {
  const { t } = usePrefs()
  const [tab, setTab] = useState<Tab>('sizes')
  const [pair, setPair] = useState<[string, string]>(['', ''])
  const [busy, setBusy] = useState(false)
  const panels: [Tab, string, ReactNode][] = [
    ['sizes', t('Größen', 'Sizes'), <SizesPanel key="s" root={path} onClose={onClose} />],
    ['large', t('Große Dateien', 'Large files'), <LargePanel key="l" root={path} onClose={onClose} />],
    ['duplicates', t('Duplikate', 'Duplicates'), <DuplicatesPanel key="d" root={path} onClose={onClose} onCompare={(a, b) => { setPair([a, b]); setTab('compare') }} />],
    ['compare', t('Vergleichen', 'Compare'), <ComparePanel key={'c' + pair.join('\n')} pair={pair} files={entries.filter((e) => e.kind === 'file').map((e) => (path === '/' ? '' : path) + '/' + e.name)} />],
    ['rename', t('Umbenennen', 'Rename'), <RenamePanel key="r" folder={path} entries={entries} canWrite={canWrite} onBusy={setBusy} onDone={onRenamed} />],
  ]
  return (
    <Modal open wide onClose={onClose} closeDisabled={busy} title={t('Werkzeuge für diesen Ordner', 'Tools for this folder')}>
      <p className="text-sm font-semibold [overflow-wrap:anywhere]">{path}</p>
      <Tabs<Tab> value={tab} onChange={(next) => !busy && setTab(next)} tabs={panels.map(([id, label]) => ({ id, label }))} />
      {/* Alle Bereiche bleiben stehen, damit ein Wechsel keine Suche wiederholt. */}
      {panels.map(([id, label, panel]) => (
        <section key={id} hidden={tab !== id} aria-label={label} className="space-y-4">
          {panel}
        </section>
      ))}
    </Modal>
  )
}

function Working({ onStop, text }: { onStop: () => void; text: string }) {
  const { t } = usePrefs()
  return (
    <div role="status" className="flex flex-wrap items-center gap-3">
      <Loading />
      <span className={muted}>{text}</span>
      <Button size="sm" onClick={onStop}>{t('Abbrechen', 'Cancel')}</Button>
    </div>
  )
}

/** Was der Durchlauf nicht angesehen hat, gehört zum Ergebnis dazu. */
function Gaps({ skipped, limited }: { skipped: number; limited: boolean }) {
  const { t } = usePrefs()
  if (!skipped && !limited) return null
  return (
    <Alert tone="warn">
      {limited && <p>{t('Der Ordner ist sehr groß, deshalb ist das Ergebnis unvollständig. Ein Unterordner liefert genauere Werte.', 'This folder is very large, so the result is incomplete. A subfolder gives more accurate results.')}</p>}
      {skipped > 0 && <p>{t(`Nicht angesehen: ${skipped} (Verknüpfungen, andere Laufwerke oder ohne Zugriff).`, `Not examined: ${skipped} (links, other drives or no access).`)}</p>}
    </Alert>
  )
}

function FileRow({ file, root, onClose, children }: { file: ToolFile; root: string; onClose: () => void; children?: ReactNode }) {
  const { t } = usePrefs()
  const shown = within(file.path, root)
  return (
    <li className="flex flex-wrap items-center gap-x-4 gap-y-1 py-2.5">
      <div className="min-w-0 grow basis-56 text-sm">
        <p className="font-medium [overflow-wrap:anywhere]">{baseName(file.path)}</p>
        <Link
          to={'/files?path=' + enc(parentOf(file.path))}
          onClick={onClose}
          title={t('Ordner öffnen', 'Open folder')}
          className="text-xs text-stone-600 underline-offset-2 [overflow-wrap:anywhere] hover:underline dark:text-stone-400"
        >
          {shown.includes('/') ? parentOf(shown) : t('in diesem Ordner', 'in this folder')}
        </Link>
      </div>
      {children}
    </li>
  )
}

/* -------------------------------------------------------------------- Größen */

const MAP_RATIO = 2

function SizesPanel({ root, onClose }: { root: string; onClose: () => void }) {
  const { t, lang } = usePrefs()
  const { data, error, busy, run, stop } = useRun<FolderSizes>()
  const [path, setPath] = useState(root)
  const start = (next: string) => {
    setPath(next)
    void run((signal) => api.get<FolderSizes>('/files/tools/sizes?path=' + enc(next), signal))
  }
  const big = data?.items.filter((i) => i.bytes > 0) ?? []
  const map = [...big.map((i) => ({ item: i as FolderItem | undefined, bytes: i.bytes })), ...(data && data.restBytes > 0 ? [{ item: undefined, bytes: data.restBytes }] : [])]
    .sort((a, b) => b.bytes - a.bytes)
  const boxes = tiles(map.map((m) => m.bytes), MAP_RATIO)
  const share = (n: number) => (data && data.bytes > 0 ? (n / data.bytes) * 100 : 0)
  const restName = data ? t(`${data.restCount} weitere`, `${data.restCount} more`) : ''

  return (
    <>
      <p className={muted}>{t('Zeigt, welche Ordner und Dateien am meisten Platz brauchen – samt allen Unterordnern.', 'Shows which folders and files take the most space, including all subfolders.')}</p>
      <div className="flex flex-wrap items-center gap-2">
        <Button size="sm" variant={data ? 'secondary' : 'primary'} icon="storage" disabled={busy} onClick={() => start(path)}>
          {data ? t('Neu messen', 'Measure again') : t('Größen messen', 'Measure sizes')}
        </Button>
        {path !== root && (
          <Button size="sm" icon="up" disabled={busy} onClick={() => start(parentOf(path))}>
            {t('Übergeordneter Ordner', 'Parent folder')}
          </Button>
        )}
        {path !== root && <span className="min-w-0 text-sm font-medium [overflow-wrap:anywhere]">{within(path, root)}</span>}
      </div>
      {busy && <Working onStop={stop} text={t('Größen werden ermittelt …', 'Measuring sizes…')} />}
      <ErrorText error={error} />
      {data && (
        <>
          <p role="status" className="text-sm font-semibold tabular-nums">
            {t(`${bytes(data.bytes, lang)} in ${data.files.toLocaleString(lang)} Dateien`, `${bytes(data.bytes, lang)} in ${data.files.toLocaleString(lang)} files`)}
          </p>
          <Gaps skipped={data.skipped} limited={data.limited} />
          {data.items.length === 0 && <Empty icon="folder" title={t('Dieser Ordner ist leer', 'This folder is empty')} />}
          {/* Die Fläche ist nur ein Bild; dieselben Angaben stehen bedienbar in der Liste darunter. */}
          {boxes.length > 0 && (
            <div aria-hidden="true" data-map="" className="relative w-full overflow-hidden rounded-lg" style={{ aspectRatio: MAP_RATIO }}>
              {boxes.map((b, i) => {
                const { item, bytes: size } = map[i]!
                const name = item?.name ?? restName
                return (
                  <div
                    key={item?.path ?? ''}
                    title={`${name} · ${bytes(size, lang)}`}
                    onClick={item?.folder ? () => start(item.path) : undefined}
                    className={'absolute overflow-hidden border border-white p-1 text-xs leading-tight text-white dark:border-stone-900 ' + (item?.folder ? 'cursor-pointer bg-brand-600 hover:bg-brand-700' : 'bg-stone-500 dark:bg-stone-600')}
                    style={{ left: b.x + '%', top: b.y + '%', width: b.w + '%', height: b.h + '%' }}
                  >
                    {b.w > 12 && b.h > 12 && <span className="block truncate">{name}</span>}
                    {b.w > 12 && b.h > 24 && <span className="block truncate opacity-90">{bytes(size, lang)}</span>}
                  </div>
                )
              })}
            </div>
          )}
          {data.items.length > 0 && (
            <ul className={rows} aria-label={t('Größte Einträge', 'Largest items')}>
              {data.items.map((i) => (
                <li key={i.path} className="py-2 text-sm">
                  <div className="flex items-center gap-2">
                    <Icon name={i.folder ? 'folder' : 'file'} className="size-4 shrink-0 text-stone-500 dark:text-stone-400" />
                    {i.folder ? (
                      <button type="button" disabled={busy} className="min-w-0 text-left font-medium [overflow-wrap:anywhere] hover:underline" onClick={() => start(i.path)}>
                        {i.name}
                      </button>
                    ) : (
                      <span className="min-w-0 [overflow-wrap:anywhere]">{i.name}</span>
                    )}
                    <span className="ml-auto shrink-0 tabular-nums">{bytes(i.bytes, lang)}</span>
                  </div>
                  <div className="mt-1.5 h-1.5 overflow-hidden rounded-full bg-stone-200 dark:bg-white/10" aria-hidden="true">
                    <div className="h-full rounded-full bg-brand-600 dark:bg-brand-400" style={{ width: share(i.bytes) + '%' }} />
                  </div>
                </li>
              ))}
              {data.restCount > 0 && <li className="flex justify-between gap-2 py-2 text-sm"><span>{restName}</span><span className="tabular-nums">{bytes(data.restBytes, lang)}</span></li>}
            </ul>
          )}
          {data.path !== root && (
            <Link to={'/files?path=' + enc(data.path)} onClick={onClose} className="text-sm font-semibold underline">
              {t('Diesen Ordner im Dateimanager öffnen', 'Open this folder in the file manager')}
            </Link>
          )}
        </>
      )}
    </>
  )
}

/* ------------------------------------------------------------- Große Dateien */

function LargePanel({ root, onClose }: { root: string; onClose: () => void }) {
  const { t, lang } = usePrefs()
  const { data, error, busy, run, stop } = useRun<LargeFiles>()
  const [min, setMin] = useState(100 * MB)
  const [days, setDays] = useState(0)
  return (
    <>
      <p className={muted}>{t('Findet große Dateien und solche, die lange niemand geöffnet hat – samt allen Unterordnern.', 'Finds large files and files nobody has opened for a long time, including all subfolders.')}</p>
      <form
        className="flex flex-wrap items-end gap-3 text-sm"
        onSubmit={(e) => {
          e.preventDefault()
          void run((signal) => api.get<LargeFiles>(`/files/tools/large?path=${enc(root)}&minBytes=${min}&days=${days}`, signal))
        }}
      >
        <label className="min-w-0 flex-1 basis-36">
          {t('Mindestgröße', 'Minimum size')}
          <Select value={min} onChange={(e) => setMin(Number(e.target.value))}>
            <option value={0}>{t('egal', 'any')}</option>
            {[10, 100, 1000, 10000].map((n) => <option key={n} value={n * MB}>{bytes(n * MB, lang)}</option>)}
          </Select>
        </label>
        <label className="min-w-0 flex-1 basis-36">
          {t('Nicht genutzt seit', 'Not used for')}
          <Select value={days} onChange={(e) => setDays(Number(e.target.value))}>
            <option value={0}>{t('egal', 'any time')}</option>
            <option value={90}>{t('3 Monaten', '3 months')}</option>
            <option value={180}>{t('6 Monaten', '6 months')}</option>
            <option value={365}>{t('1 Jahr', '1 year')}</option>
            <option value={730}>{t('2 Jahren', '2 years')}</option>
          </Select>
        </label>
        <Button type="submit" variant="primary" icon="search" disabled={busy}>{t('Suchen', 'Search')}</Button>
      </form>
      {busy && <Working onStop={stop} text={t('Dateien werden gesucht …', 'Searching files…')} />}
      <ErrorText error={error} />
      {data && (
        <>
          <Gaps skipped={data.skipped} limited={data.limited} />
          {data.count === 0 ? (
            <Empty icon="search" title={t('Keine passende Datei gefunden', 'No matching file found')} />
          ) : (
            <p role="status" className="text-sm font-semibold tabular-nums">
              {t(`${data.count.toLocaleString(lang)} ${data.count === 1 ? 'Datei' : 'Dateien'}, zusammen ${bytes(data.bytes, lang)}`, `${data.count.toLocaleString(lang)} ${data.count === 1 ? 'file' : 'files'}, ${bytes(data.bytes, lang)} in total`)}
              {data.count > data.items.length && t(` – die größten ${data.items.length} davon:`, ` – the largest ${data.items.length}:`)}
            </p>
          )}
          <p className={muted}>
            {data.accessTimes
              ? t('„Genutzt“ ist der letzte Zugriff, auf etwa einen Tag genau. Auch Sicherungen und Virenscans zählen als Zugriff.', '“Used” is the last access, accurate to about a day. Backups and virus scans also count as access.')
              : t('Dieser Speicher merkt sich keine Zugriffe. Es zählt die letzte Änderung – eine Datei kann also trotzdem gelesen worden sein.', 'This storage does not record access. The last change counts, so a file may still have been read.')}
          </p>
          <ul className={rows}>
            {data.items.map((f) => (
              <FileRow key={f.path} file={f} root={root} onClose={onClose}>
                <span className="text-xs text-stone-600 dark:text-stone-400">
                  {(data.accessTimes ? t('genutzt ', 'used ') : t('geändert ', 'changed ')) + (knownTime(f.used) ? dateTime(f.used, lang) : '–')}
                </span>
                <span className="text-sm font-semibold tabular-nums">{bytes(f.bytes, lang)}</span>
              </FileRow>
            ))}
          </ul>
        </>
      )}
    </>
  )
}

/* ---------------------------------------------------------------- Duplikate */

function DuplicatesPanel({ root, onClose, onCompare }: { root: string; onClose: () => void; onCompare: (a: string, b: string) => void }) {
  const { t, lang } = usePrefs()
  const { data, error, busy, run, stop } = useRun<Duplicates>()
  const [min, setMin] = useState(MB)
  return (
    <>
      <p className={muted}>{t('Findet Dateien mit genau gleichem Inhalt, auch bei anderem Namen. oraOS löscht nichts davon.', 'Finds files with exactly the same content, even under different names. oraOS deletes none of them.')}</p>
      <form
        className="flex flex-wrap items-end gap-3 text-sm"
        onSubmit={(e) => {
          e.preventDefault()
          void run((signal) => post<Duplicates>('/files/tools/duplicates', { path: root, minBytes: min }, signal))
        }}
      >
        <label className="min-w-0 flex-1 basis-36">
          {t('Mindestgröße', 'Minimum size')}
          <Select value={min} onChange={(e) => setMin(Number(e.target.value))}>
            <option value={1}>{t('alle Dateien', 'all files')}</option>
            {[1, 10, 100].map((n) => <option key={n} value={n * MB}>{bytes(n * MB, lang)}</option>)}
          </Select>
        </label>
        <Button type="submit" variant="primary" icon="search" disabled={busy}>{t('Duplikate suchen', 'Find duplicates')}</Button>
      </form>
      {busy && <Working onStop={stop} text={t('Inhalte werden verglichen, das kann einige Minuten dauern …', 'Comparing contents, this can take several minutes…')} />}
      <ErrorText error={error} />
      {data && (
        <>
          <Gaps skipped={data.skipped} limited={data.limited} />
          {data.groups.length === 0 ? (
            <Empty icon="check" title={t('Keine Duplikate gefunden', 'No duplicates found')} />
          ) : (
            <p role="status" className="text-sm font-semibold tabular-nums">
              {t(`Mehrfach belegt: ${bytes(data.wasted, lang)}`, `Taken up by copies: ${bytes(data.wasted, lang)}`)}
            </p>
          )}
          {data.groups.map((g) => (
            <section key={g.files[0]!.path} className="rounded-xl px-3 pt-2 ring-1 ring-stone-200/90 dark:ring-white/[0.07]">
              <h3 className="text-sm font-semibold tabular-nums">{t(`${g.count} gleiche Dateien mit je ${bytes(g.bytes, lang)}`, `${g.count} identical files of ${bytes(g.bytes, lang)} each`)}</h3>
              <ul className={rows}>
                {g.files.map((f, i) => (
                  <FileRow key={f.path} file={f} root={root} onClose={onClose}>
                    <span className="text-xs text-stone-600 dark:text-stone-400">{t('geändert ', 'changed ') + (knownTime(f.modified) ? dateTime(f.modified, lang) : '–')}</span>
                    {i > 0 && (
                      <Button size="sm" aria-label={t(`${f.path} mit der ältesten Datei vergleichen`, `Compare ${f.path} with the oldest file`)} onClick={() => onCompare(g.files[0]!.path, f.path)}>
                        {t('Vergleichen', 'Compare')}
                      </Button>
                    )}
                  </FileRow>
                ))}
              </ul>
              {g.count > g.files.length && <p className="pb-2 text-xs text-stone-600 dark:text-stone-400">{t(`und ${g.count - g.files.length} weitere`, `and ${g.count - g.files.length} more`)}</p>}
            </section>
          ))}
        </>
      )}
    </>
  )
}

/* --------------------------------------------------------------- Vergleichen */

function ComparePanel({ pair, files }: { pair: [string, string]; files: string[] }) {
  const { t, lang } = usePrefs()
  const { data, error, busy, run, stop } = useRun<Comparison>()
  const [a, setA] = useState(pair[0])
  const [b, setB] = useState(pair[1])
  const start = (x: string, y: string) => void run((signal) => post<Comparison>('/files/tools/compare', { a: x.trim(), b: y.trim() }, signal))
  // Aus der Liste der Duplikate kommen beide Pfade schon mit.
  const first = useRef(start)
  useEffect(() => {
    if (pair[0] && pair[1]) first.current(pair[0], pair[1])
  }, [pair])
  const field = (label: string, value: string, set: (v: string) => void) => (
    <TextField label={label} list="files-tools-paths" autoComplete="off" spellCheck={false} placeholder="/…" value={value} onChange={(e) => set(e.target.value)} />
  )
  return (
    <>
      <p className={muted}>{t('Vergleicht den Inhalt zweier Dateien Byte für Byte. Bei Textdateien siehst du die erste abweichende Zeile.', 'Compares the content of two files byte by byte. For text files you see the first line that differs.')}</p>
      <form className="space-y-3" onSubmit={(e) => { e.preventDefault(); start(a, b) }}>
        {field(t('Erste Datei', 'First file'), a, setA)}
        {field(t('Zweite Datei', 'Second file'), b, setB)}
        <datalist id="files-tools-paths">{files.map((f) => <option key={f} value={f} />)}</datalist>
        <Button type="submit" variant="primary" disabled={busy || !a.trim() || !b.trim()}>{t('Vergleichen', 'Compare')}</Button>
      </form>
      {busy && <Working onStop={stop} text={t('Dateien werden verglichen …', 'Comparing files…')} />}
      <ErrorText error={error} />
      {data && (
        <div className="space-y-3">
          <Alert tone={data.equal ? 'ok' : 'warn'} title={data.sameFile ? t('Das ist dieselbe Datei.', 'This is the same file.') : data.equal ? t('Der Inhalt ist gleich.', 'The content is identical.') : t('Der Inhalt ist verschieden.', 'The content differs.')}>
            {data.sameFile && <p>{t('Beide Pfade zeigen auf denselben Inhalt auf der Platte. Eine Löschung spart hier keinen Platz.', 'Both paths point to the same content on the drive. Deleting one frees no space.')}</p>}
            {data.firstDifference !== null && (
              <p>
                {t(`Erste Abweichung nach ${data.firstDifference.toLocaleString(lang)} Bytes`, `First difference after ${data.firstDifference.toLocaleString(lang)} bytes`)}
                {data.line ? t(`, in Zeile ${data.line}.`, `, on line ${data.line}.`) : '.'}
              </p>
            )}
          </Alert>
          <dl className="grid gap-3 sm:grid-cols-2">
            {([['A', data.a, data.textA], ['B', data.b, data.textB]] as const).map(([side, f, text]) => (
              <div key={side} className="min-w-0 rounded-xl bg-stone-100/80 px-3 py-2.5 text-sm dark:bg-white/[0.05]">
                <dt className="font-medium [overflow-wrap:anywhere]">{f.path}</dt>
                <dd className="text-xs text-stone-600 tabular-nums dark:text-stone-400">{bytes(f.bytes, lang)} · {knownTime(f.modified) ? dateTime(f.modified, lang) : '–'}</dd>
                {!!data.line && <dd><pre className="mt-2 text-xs whitespace-pre-wrap [overflow-wrap:anywhere]">{text || t('(leere Zeile)', '(empty line)')}</pre></dd>}
              </div>
            ))}
          </dl>
        </div>
      )}
    </>
  )
}
