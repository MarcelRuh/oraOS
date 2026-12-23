// Dateien: Ordner auf der Systemplatte und den Speicherbereichen durchsuchen,
// hoch- und herunterladen, Ordner anlegen, umbenennen, in den Papierkorb legen.
// Nur für Admins. Was oraOS selbst verwaltet (Einhängepunkte, Datenordner der
// Apps), ist geschützt. Aufbau: Seitenleiste (Orte), Kopfzeile, Inhalt, Fußzeile.
// Vorschau, Freigabelinks und frühere Versionen liegen in files/.
import { useContext, useEffect, useId, useImperativeHandle, useLayoutEffect, type Ref, useMemo, useRef, useState, type DragEvent, type ReactNode } from 'react'
import { api, ApiError, enc, errorText, sessionEnd, upload, type S } from '../api/client'
import { UploadActivity } from '../lib/windowActive'
import { useApi } from '../lib/useApi'
import { usePrefs, type Theme } from '../lib/prefs'
import { Link, LocalNavigation, navigate, useQuery } from '../lib/router'
import { bytes, dateTime } from '../lib/format'
import { Alert, Badge, Button, cx, Empty, ErrorText, IconButton, Input, Loading, Modal, TextField, Toggle } from '../components/ui'
import { Icon, type IconName } from '../components/icons'
import { CountChip, NavButton, NavGroup, NavItem, SplitLayout } from '../components/SideNav'
import { baseName, favLook, favView, join, parentOf, rootFor, rootIcon, rootLabel, storageRoots, type Fav, type Root, type RootsResponse } from '../lib/fileRoots'
import { PreviewDialog } from './files/Preview'
import { LinksDialog, ShareLinkDialog } from './files/ShareLinks'
import { VersionsDialog } from './files/Versions'

type Entry = S['FileEntry']
type TrashItem = S['TrashItem']
type T = (de: string, en: string) => string
type ViewMode = 'grid' | 'list'
type SortMode = 'name' | 'modified' | 'size'

function readOrder(): SortMode {
  try {
    const value = localStorage.getItem('oraos.files.order')
    if (value === 'size' || value === 'modified') return value
  } catch {
    // privater Modus
  }
  return 'name'
}

// Die API liefert Ordner zuerst und innerhalb der Gruppen alphabetisch.
// Bei gleichem Wert bleibt diese Reihenfolge erhalten. Zeiten sind UTC (RFC 3339).
function ordered(entries: Entry[], order: SortMode) {
  if (order === 'name') return entries
  return [...entries].sort((a, b) => {
    if ((a.kind === 'dir') !== (b.kind === 'dir')) return a.kind === 'dir' ? -1 : 1
    if (order === 'size') return a.kind === 'dir' ? 0 : b.size - a.size
    return b.modifiedAt.localeCompare(a.modifiedAt)
  })
}

const hrefFor = (p: string) => '/files?path=' + enc(p)
const downloadUrl = (p: string) => '/api/v1/files/download?path=' + enc(p)
const TRASH_HREF = '/files?view=trash'

type FavToggle = (path: string, on: boolean) => void

const PROTECTED_HINT: [string, string] = [
  'Wird von oraOS verwaltet und kann hier nicht umbenannt oder gelöscht werden.',
  'Managed by oraOS – it cannot be renamed or deleted here.',
]

const count = (n: number, t: T, more = false) => {
  const plus = more ? '+' : ''
  return n === 1 && !more ? t('1 Element', '1 item') : t(`${n.toLocaleString('de-DE')}${plus} Elemente`, `${n.toLocaleString('en-US')}${plus} items`)
}

function readView(): ViewMode {
  try {
    return localStorage.getItem('oraos.files.view') === 'list' ? 'list' : 'grid'
  } catch {
    return 'grid'
  }
}

function saveView(v: ViewMode) {
  try {
    localStorage.setItem('oraos.files.view', v)
  } catch {
    // privater Modus o. ä.
  }
}

type FileTab = { id: number; href: string }

function tabPath(href: string) {
  return new URLSearchParams(href.split('?')[1]).get('path') ?? ''
}

export function FilesPage() {
  const { t } = usePrefs()
  const q = useQuery('path')
  const href = useQuery('view') === 'trash' ? TRASH_HREF : q ? hrefFor(q) : '/files'
  const [tabs, setTabs] = useState<FileTab[]>([{ id: 1, href }])
  const [active, setActive] = useState(1)
  const [split, setSplit] = useState(false)
  const next = useRef(2)
  const side = split ? tabs.find((tab) => tab.id !== active)?.id : undefined
  const enqueue = useRef<Uploads['add']>(null)
  // Auch externe Links und den Verlauf des Browsers im aktiven Tab merken.
  if (tabs.some((tab) => tab.id === active && tab.href !== href)) {
    setTabs(tabs.map((tab) => (tab.id === active ? { ...tab, href } : tab)))
  }

  const select = (tab: FileTab) => {
    setActive(tab.id)
    navigate(tab.href, true)
  }
  const add = (focus: boolean) => {
    const tab = { id: next.current++, href }
    setTabs([...tabs, tab])
    if (focus) select(tab)
  }
  const close = (id: number) => {
    const rest = tabs.filter((tab) => tab.id !== id)
    if (!rest.length) return
    if (id === active) select(rest[0])
    if (rest.length === 1) setSplit(false)
    setTabs(rest)
  }
  const local = (id: number, to: string) => {
    if (id === active || !to.startsWith('/files?')) navigate(to)
    else setTabs((all) => all.map((tab) => (tab.id === id ? { ...tab, href: to } : tab)))
  }

  return (
    <div className="relative flex min-h-0 min-w-0 flex-1 flex-col">
      <div className="flex items-center gap-1 border-b border-stone-200/80 px-2 py-1 dark:border-ora-purple/15">
        <nav className="scroll-thin flex min-w-0 items-center gap-1 overflow-x-auto" aria-label={t('Offene Ordner', 'Open folders')}>
          {tabs.map((tab, i) => {
            const path = tabPath(tab.href)
            const label = tab.href === TRASH_HREF ? t('Papierkorb', 'Trash') : baseName(path) || t('Dateien', 'Files')
            return (
              <div
                key={tab.id}
                className={cx(
                  'flex shrink-0 items-center rounded-lg',
                  active === tab.id && 'bg-brand-500/15 text-brand-700 dark:text-brand-300',
                  side === tab.id && 'bg-stone-500/10',
                )}
              >
                <button
                  type="button"
                  className="max-w-40 truncate px-3 py-2 text-sm font-medium pointer-coarse:min-h-11"
                  title={path || label}
                  aria-pressed={tab.id === active}
                  onClick={(e) => {
                    select(tab)
                    e.currentTarget.scrollIntoView({ block: 'nearest', inline: 'nearest' })
                  }}
                >
                  {label}
                </button>
                {tabs.length > 1 && <IconButton icon="x" label={t(`Tab ${i + 1} schließen`, `Close tab ${i + 1}`)} onClick={() => close(tab.id)} />}
              </div>
            )
          })}
        </nav>
        <IconButton icon="plus" label={t('Neuer Tab', 'New tab')} disabled={tabs.length >= 8} onClick={() => add(true)} />
        <Button
          size="sm"
          className="ml-auto shrink-0"
          aria-pressed={split}
          onClick={() => {
            if (!split && tabs.length === 1) add(false)
            setSplit(!split)
          }}
        >
          {split ? t('Einzelansicht', 'Single view') : t('Ansicht teilen', 'Split view')}
        </Button>
      </div>
      <div className="flex min-h-0 flex-1 flex-col gap-px bg-stone-200/40 md:flex-row dark:bg-ora-purple/5">
        {tabs.map((tab) => (
          <div
            key={tab.id}
            className={cx(
              'min-h-0 min-w-0 flex-1 flex-col',
              tab.id === active || tab.id === side ? 'flex' : 'hidden',
              tab.id === side && 'order-last border-t border-stone-300 md:border-t-0 md:border-l dark:border-ora-purple/30',
            )}
          >
            <LocalNavigation value={(to) => local(tab.id, to)}>
              <FilePane compact={split} q={tabPath(tab.href)} trashMode={tab.href === TRASH_HREF} onAdd={(dir, files) => enqueue.current?.(dir, files)} />
            </LocalNavigation>
          </div>
        ))}
      </div>
      <UploadQueue ref={enqueue} cur={q} />
    </div>
  )
}

// Fortschrittsmeldungen sollen keine großen Dateilisten neu zeichnen.
function UploadQueue({ ref, cur }: { ref: Ref<Uploads['add']>; cur: string }) {
  const uploads = useUploads(updatePanes)
  const report = useContext(UploadActivity)
  useLayoutEffect(() => {
    if (!uploads.busy || !report) return
    report(true)
    return () => report(false)
  }, [report, uploads.busy])
  useImperativeHandle(ref, () => uploads.add)
  return <UploadList uploads={uploads} cur={cur} />
}

function updatePanes(dir?: string) {
  document.dispatchEvent(new CustomEvent('oraos:files-changed', { detail: dir }))
}

function FilePane({ q, trashMode, compact, onAdd }: { q:string; trashMode:boolean; compact:boolean; onAdd: Uploads['add'] }) {
  const { t } = usePrefs()
  const goTo = useContext(LocalNavigation) ?? navigate
  const roots = useApi<RootsResponse>('/files/roots')
  const rootList = roots.data?.roots ?? []
  const favs = roots.data?.favorites ?? []
  const cur = trashMode ? '' : q || rootList[0]?.path || ''
  const root = rootFor(cur, rootList)
  const listing = useApi<S['FileListing']>(cur ? '/files?path=' + enc(cur) : null)
  const trash = useApi<S['TrashListing']>('/files/trash')
  const reloadFiles = listing.reload
  const reloadTrash = trash.reload
  useEffect(() => {
    const changed = (event: Event) => {
      const dir = (event as CustomEvent<string>).detail
      if (!dir || dir === cur) void reloadFiles()
      if (!dir) void reloadTrash()
    }
    document.addEventListener('oraos:files-changed', changed)
    return () => document.removeEventListener('oraos:files-changed', changed)
  }, [cur, reloadFiles, reloadTrash])
  const [filter, setFilter] = useState({ path: '', text: '' })
  const [search, setSearch] = useState(false)
  const [dialog, setDialog] = useState<Dialog | null>(null)
  const [drag, setDrag] = useState(false)
  const [note, setNote] = useState('')
  // Dialoge und Hinweise gelten nur für den Ordner, in dem sie entstanden sind.
  const place = trashMode ? TRASH_HREF : cur
  const [shownPlace, setShownPlace] = useState(place)
  if (shownPlace !== place) {
    setShownPlace(place)
    setDialog(null)
    setNote('')
  }
  const [drawer, setDrawer] = useState(false)
  const [order, setOrder] = useState<SortMode>(readOrder)
  const [view, setViewState] = useState<ViewMode>(readView)
  const [favBusy, setFavBusy] = useState('')
  const picker = useRef<HTMLInputElement>(null)

  // Eigener Verlauf für Zurück/Vorwärts (unabhängig von anderen Fenstern)
  const loc = trashMode ? TRASH_HREF : cur ? hrefFor(cur) : ''
  const [trail, setTrail] = useState<{ list: string[]; i: number }>({ list: [], i: -1 })
  if (loc && trail.list[trail.i] !== loc) {
    const list = [...trail.list.slice(0, trail.i + 1), loc].slice(-50)
    setTrail({ list, i: list.length - 1 })
  }
  const go = (d: number) => {
    const i = trail.i + d
    if (i < 0 || i >= trail.list.length) return
    setTrail({ ...trail, i })
    goTo(trail.list[i])
  }

  const setView = (v: ViewMode) => {
    saveView(v)
    setViewState(v)
  }

  const text = filter.path === cur ? filter.text : ''
  const data = listing.data && !listing.error && listing.data.path === cur ? listing.data : undefined
  const entries = useMemo(() => ordered(data?.entries ?? [], order), [data, order])
  const shown = useMemo(() => {
    const query = text.toLocaleLowerCase()
    return query ? entries.filter((entry) => entry.name.toLocaleLowerCase().includes(query)) : entries
  }, [entries, text])
  const home = root?.path ?? rootList[0]?.path
  const favByPath = new Map(favs.map((f) => [f.path, f]))
  const fav = favByPath.get(cur)
  const title = trashMode ? t('Papierkorb', 'Trash') : fav ? favView(fav, rootList, t).label : root && cur === root.path ? rootLabel(root, t) : cur ? baseName(cur) : t('Dateien', 'Files')
  const canWrite = !trashMode && !!data

  // Ordner an die Seitenleiste „Favorisiert“ heften oder davon lösen
  const toggleFav: FavToggle = (path, on) => {
    if (favBusy) return
    setFavBusy(path)
    setNote('')
    api
      .post(on ? '/files/favorites' : '/files/favorites/remove', { path })
      .then(() => roots.reload())
      .catch((e: unknown) => setNote(errorText(e)))
      .finally(() => setFavBusy(''))
  }

  const reloadAll = () => updatePanes()

  const addFiles = (files: File[], skipped = 0) => {
    setNote(skipped > 0 ? t('Ordner lassen sich nicht hochladen – nur einzelne Dateien.', 'Folders cannot be uploaded – only single files.') : '')
    onAdd(cur, files)
  }

  const onDrop = (e: DragEvent<HTMLElement>) => {
    e.preventDefault()
    setDrag(false)
    if (!canWrite) return
    const files: File[] = []
    let skipped = 0
    for (const it of Array.from(e.dataTransfer.items)) {
      if (it.kind !== 'file') continue
      const f = it.getAsFile()
      if (!f || it.webkitGetAsEntry?.()?.isDirectory) skipped++
      else files.push(f)
    }
    addFiles(files, skipped)
  }

  const sidebar = (onNav?: () => void) => (
    <Sidebar
      roots={rootList}
      favs={favs}
      active={trashMode ? 'trash' : cur}
      trashBytes={trash.data?.totalBytes}
      favBusy={favBusy}
      onFav={toggleFav}
      onLinks={() => {
        onNav?.()
        setDialog({ kind: 'links' })
      }}
      onNav={onNav}
      onClose={onNav}
      t={t}
    />
  )

  const pick = () => picker.current?.click()
  // Eine späte Antwort schließt nur ihren eigenen Dialog.
  const closeDialog = () => setDialog((d) => (d === dialog ? null : d))

  return (
    <SplitLayout compact={compact} side={sidebar} drawer={drawer} onDrawerClose={() => setDrawer(false)}>
      <input
        ref={picker}
        type="file"
        multiple
        className="hidden"
        tabIndex={-1}
        aria-hidden="true"
        onChange={(e) => {
          addFiles(Array.from(e.target.files ?? []))
          e.target.value = ''
        }}
      />

      <div className="flex min-w-0 flex-1 flex-col">
        {/* Kopfzeile */}
        <header className="flex shrink-0 flex-wrap items-center gap-x-2 gap-y-1 border-b border-stone-200/80 px-2 py-2 sm:px-3 dark:border-ora-purple/15">
          <IconButton icon="menu" label={t('Orte anzeigen', 'Show places')} className={compact ? '' : 'lg:hidden'} onClick={() => setDrawer(true)} />
          <div className="flex items-center">
            <IconButton icon="back" label={t('Zurück', 'Back')} disabled={trail.i <= 0} onClick={() => go(-1)} />
            <IconButton icon="chevron" label={t('Vorwärts', 'Forward')} disabled={trail.i >= trail.list.length - 1} onClick={() => go(1)} />
          </div>
          <div className="flex min-w-0 flex-1 items-center gap-3 pl-1">
            <h1 className="truncate text-xl font-bold tracking-tight sm:text-2xl">{title}</h1>
            {trashMode
              ? trash.data && <CountChip>{count(trash.data.items.length, t)}</CountChip>
              : data && <CountChip>{count(data.entries.length, t, data.truncated)}</CountChip>}
          </div>
          {trashMode ? (
            <div className="flex items-center gap-1">
              <IconButton icon="refresh" label={t('Neu laden', 'Reload')} onClick={() => void trash.reload()} />
              <Button variant="danger" size="sm" icon="trash" disabled={!trash.data || trash.data.items.length === 0} onClick={() => setDialog({ kind: 'empty' })}>
                {t('Leeren', 'Empty')}
              </Button>
            </div>
          ) : (
            <div className="flex w-full flex-wrap items-center justify-end gap-1 sm:w-auto">
              {cur && <StarButton on={!!fav} name={title} disabled={!data || !!favBusy} onClick={() => toggleFav(cur, !fav)} />}
              {search && data ? (
                <div className="relative w-full max-sm:order-first sm:w-52">
                  <Icon name="search" className="pointer-events-none absolute top-1/2 left-3 size-4 -translate-y-1/2 text-stone-400" />
                  <Input
                    type="search"
                    autoFocus
                    className="min-h-10! pl-9"
                    placeholder={t('Name filtern', 'Filter by name')}
                    aria-label={t('In diesem Ordner suchen', 'Search this folder')}
                    value={text}
                    onChange={(e) => setFilter({ path: cur, text: e.target.value })}
                    onKeyDown={(e) => {
                      if (e.key !== 'Escape') return
                      e.preventDefault()
                      setFilter({ path: cur, text: '' })
                      setSearch(false)
                    }}
                    onBlur={() => !text && setSearch(false)}
                  />
                </div>
              ) : (
                <IconButton icon="search" label={t('In diesem Ordner suchen', 'Search this folder')} disabled={!data || data.entries.length === 0} onClick={() => setSearch(true)} />
              )}
              <IconButton icon="folderPlus" label={t('Neuer Ordner', 'New folder')} disabled={!canWrite} onClick={() => setDialog({ kind: 'mkdir' })} />
              <IconButton icon="refresh" label={t('Neu laden', 'Reload')} disabled={!cur} onClick={reloadAll} />
              <Button variant="primary" size="sm" icon="upload" className="ml-1" disabled={!canWrite} onClick={pick} aria-label={t('Dateien importieren', 'Import files')}>
                <span className="hidden sm:inline">{t('Importieren', 'Import')}</span>
              </Button>
              <ViewOptions view={view} onView={setView} order={order} onOrder={setOrder} t={t} />
            </div>
          )}
        </header>

        {/* Inhalt */}
        <section
          aria-label={trashMode ? t('Papierkorb', 'Trash') : t('Ordnerinhalt', 'Folder contents')}
          className="relative min-h-0 flex-1"
          onDragOver={(e) => {
            if (!canWrite || !e.dataTransfer.types.includes('Files')) return
            e.preventDefault()
            e.dataTransfer.dropEffect = 'copy'
            setDrag(true)
          }}
          onDragLeave={(e) => {
            if (!e.currentTarget.contains(e.relatedTarget as Node | null)) setDrag(false)
          }}
          onDrop={onDrop}
        >
          <div key={loc} className="scroll-thin h-full overflow-y-auto">
            {trashMode ? (
              <TrashView trash={trash} onChanged={reloadAll} onDialog={setDialog} />
            ) : (
              <>
                {roots.loading && <Loading />}
                {roots.error && (
                  <Alert tone="crit" className="m-4">
                    <p>{roots.error}</p>
                    <Button size="sm" onClick={() => void roots.reload()}>{t('Erneut versuchen', 'Try again')}</Button>
                  </Alert>
                )}
                {roots.data && rootList.length === 0 && (
                  <div className="p-4">
                    <Empty icon="folder" title={t('Keine Ordner verfügbar', 'No folders available')}>
                      {t('Lege unter „Speicher“ einen Speicherbereich an.', 'Create a storage pool under “Storage”.')}
                    </Empty>
                  </div>
                )}
                {cur && !data && !listing.error && <Loading />}
                {listing.error && (
                  <div className="space-y-3 p-4">
                    <Alert tone="crit">{listing.error}</Alert>
                    <Button size="sm" icon="refresh" onClick={() => void listing.reload()}>{t('Erneut versuchen', 'Try again')}</Button>
                    {home && cur !== home && (
                      <Button size="sm" icon="back" onClick={() => goTo(hrefFor(home))}>
                        {t('Zum Anfang', 'Back to start')}
                      </Button>
                    )}
                  </div>
                )}
                {(note || data?.truncated) && (
                  <div className="space-y-2 px-4 pt-4">
                    {note && <Alert tone="warn">{note}</Alert>}
                    {data?.truncated && (
                      <Alert tone="warn">
                        {t(
                          `Der Ordner ist sehr groß – angezeigt werden nur die ersten ${data.entries.length.toLocaleString('de-DE')} Einträge.`,
                          `This folder is very large – only the first ${data.entries.length.toLocaleString('en-US')} entries are shown.`,
                        )}
                      </Alert>
                    )}
                  </div>
                )}
                {data && data.entries.length === 0 && <DropHint onPick={pick} t={t} />}
                {data && data.entries.length > 0 && shown.length === 0 && <p className="px-4 py-12 text-center text-sm text-stone-500">{t('Nichts gefunden.', 'Nothing found.')}</p>}
                {data && shown.length > 0 && view === 'grid' && <EntryGrid dir={data.path} entries={shown} favs={favByPath} favBusy={favBusy} onFav={toggleFav} onDialog={setDialog} />}
                {data && shown.length > 0 && view === 'list' && <EntryTable dir={data.path} entries={shown} favs={favByPath} favBusy={favBusy} onFav={toggleFav} onDialog={setDialog} />}
              </>
            )}
          </div>
          {drag && (
            <div className="pointer-events-none absolute inset-2 flex items-center justify-center rounded-xl border-2 border-dashed border-brand-500 bg-white/80 backdrop-blur-sm dark:bg-ink/80">
              <p className="flex items-center gap-2 text-lg font-semibold text-brand-600 dark:text-brand-400">
                <Icon name="upload" className="size-6" />
                {t('Loslassen zum Hochladen', 'Drop to upload')}
              </p>
            </div>
          )}

        </section>

        {/* Fußzeile: Pfad und freier Platz */}
        <footer className="flex min-h-12 shrink-0 items-center gap-1 border-t border-stone-200/80 px-2 py-1 sm:px-3 dark:border-ora-purple/15">
          {trashMode ? (
            <p className="flex min-w-0 items-center gap-2 px-2 text-sm text-stone-600 dark:text-stone-400">
              <Icon name="trash" className="size-4 shrink-0" />
              <span className="truncate">{t('Gelöschtes bleibt hier, bis du den Papierkorb leerst.', 'Deleted items stay here until you empty the trash.')}</span>
            </p>
          ) : (
            cur && <PathBar key={cur} path={cur} root={root} t={t} />
          )}
          {!trashMode && root && <UsageChip root={root} />}
        </footer>
      </div>

      {dialog?.kind === 'mkdir' && <NameDialog mode="mkdir" dir={cur} onClose={closeDialog} onDone={() => updatePanes(cur)} />}
      {dialog?.kind === 'actions' && (
        <ActionsDialog dir={cur} entry={dialog.entry} fav={favByPath.has(join(cur, dialog.entry.name))} favBusy={!!favBusy} onFav={toggleFav} onDialog={setDialog} onClose={closeDialog} />
      )}
      {dialog?.kind === 'rename' && <NameDialog mode="rename" dir={cur} entry={dialog.entry} onClose={closeDialog} onDone={() => updatePanes(cur)} />}
      {dialog?.kind === 'delete' && <DeleteDialog dir={cur} entry={dialog.entry} onClose={closeDialog} onDone={reloadAll} />}
      {dialog?.kind === 'preview' && (
        <PreviewDialog
          path={join(cur, dialog.entry.name)}
          name={dialog.entry.name}
          onShare={() => setDialog({ kind: 'share', entry: dialog.entry })}
          onVersions={() => setDialog({ kind: 'versions', entry: dialog.entry })}
          onClose={closeDialog}
        />
      )}
      {dialog?.kind === 'share' && <ShareLinkDialog path={join(cur, dialog.entry.name)} name={dialog.entry.name} onList={() => setDialog({ kind: 'links' })} onClose={closeDialog} />}
      {dialog?.kind === 'versions' && <VersionsDialog path={join(cur, dialog.entry.name)} name={dialog.entry.name} onRestored={() => updatePanes(cur)} onClose={closeDialog} />}
      {dialog?.kind === 'links' && <LinksDialog onClose={closeDialog} />}
      {dialog?.kind === 'purge' && (
        <ConfirmDialog
          title={t(`„${dialog.item.name}“ endgültig löschen?`, `Delete “${dialog.item.name}” permanently?`)}
          action={t('Endgültig löschen', 'Delete permanently')}
          run={() => api.post('/files/trash/delete', { base: dialog.item.base, id: dialog.item.id })}
          onClose={closeDialog}
          onDone={reloadAll}
        >
          {t('Der Eintrag wird aus dem Papierkorb entfernt und lässt sich danach nicht mehr wiederherstellen.', 'The item is removed from the trash and cannot be restored afterwards.')}
        </ConfirmDialog>
      )}
      {dialog?.kind === 'empty' && (
        <ConfirmDialog
          title={t('Papierkorb leeren?', 'Empty trash?')}
          action={t('Papierkorb leeren', 'Empty trash')}
          run={() => api.post('/files/trash/empty', {})}
          onClose={closeDialog}
          onDone={reloadAll}
        >
          {t('Alles im Papierkorb wird endgültig gelöscht.', 'Everything in the trash will be deleted permanently.')}
        </ConfirmDialog>
      )}
    </SplitLayout>
  )
}

type Dialog = { kind: 'mkdir' | 'empty' | 'links' } | { kind: 'actions' | 'rename' | 'delete' | 'preview' | 'share' | 'versions'; entry: Entry } | { kind: 'purge'; item: TrashItem }

/* ---------------------------------------------------------------- Seitenleiste */

function Sidebar({
  roots,
  favs,
  active,
  trashBytes,
  favBusy,
  onFav,
  onLinks,
  onNav,
  onClose,
  t,
}: {
  roots: Root[]
  favs: Fav[]
  active: string
  trashBytes?: number
  favBusy: string
  onFav: FavToggle
  onLinks: () => void
  onNav?: () => void
  onClose?: () => void
  t: T
}) {
  const { lang } = usePrefs()
  const activeRoot = active === 'trash' ? undefined : rootFor(active, roots)
  return (
    <nav aria-label={t('Orte', 'Places')} className="scroll-thin flex h-full flex-col gap-5 overflow-y-auto px-3 pt-4 pb-6">
      <div className="flex items-center justify-between gap-2 pl-2">
        <h2 className="font-display text-base font-bold tracking-wider">{t('Dateien', 'Files')}</h2>
        <div className="flex items-center gap-1">
          <ThemeSwitch t={t} />
          {onClose && <IconButton icon="x" label={t('Schließen', 'Close')} onClick={onClose} />}
        </div>
      </div>

      <ul className="space-y-0.5">
        <li>
          <NavItem to="/shares" icon="network" tone="text-ora-cyan" label={t('Geteilt', 'Shared')} onNav={onNav} />
        </li>
        <li>
          <NavButton icon="link" tone="text-ora-purple dark:text-[#a98bff]" label={t('Freigabelinks', 'Share links')} onClick={onLinks} />
        </li>
        <li>
          <NavItem
            to={TRASH_HREF}
            icon="trash"
            tone="text-stone-500 dark:text-stone-400"
            label={t('Papierkorb', 'Trash')}
            active={active === 'trash'}
            badge={trashBytes !== undefined ? bytes(trashBytes, lang) : undefined}
            onNav={onNav}
          />
        </li>
      </ul>

      {roots.length > 0 && (
        <NavGroup title={t('Favorisiert', 'Favorites')}>
          {favs.map((f) => {
            const look = favView(f, roots, t)
            return (
              <li key={f.path} className="group/fav relative">
                <NavItem to={hrefFor(f.path)} icon={look.icon} tone={look.tone} label={look.label} active={active === f.path} onNav={onNav} className="pr-10" />
                <button
                  type="button"
                  disabled={!!favBusy}
                  aria-label={t(`„${look.label}“ aus Favoriten entfernen`, `Remove “${look.label}” from favorites`)}
                  title={t('Aus Favoriten entfernen', 'Remove from favorites')}
                  onClick={() => onFav(f.path, false)}
                  className="ora-press absolute top-1/2 right-1.5 grid size-7 -translate-y-1/2 place-items-center rounded-md text-stone-400 opacity-0 transition-opacity group-focus-within/fav:opacity-100 group-hover/fav:opacity-100 hover:bg-stone-200/80 hover:text-red-600 focus-visible:opacity-100 disabled:opacity-40 [@media(hover:none)]:opacity-100 dark:text-stone-500 dark:hover:bg-white/[0.08] dark:hover:text-red-400"
                >
                  <Icon name="x" className="size-4" />
                </button>
              </li>
            )
          })}
          {favs.length === 0 && (
            <li className="flex items-start gap-2 px-2.5 text-xs leading-relaxed text-stone-500 dark:text-stone-400">
              <Icon name="star" className="mt-0.5 size-3.5 shrink-0" />
              {t('Hefte Ordner mit dem Stern oben rechts hier an.', 'Pin folders here with the star in the top bar.')}
            </li>
          )}
        </NavGroup>
      )}

      {roots.length > 0 && (
        <NavGroup title={t('Speicher', 'Storage')}>
          {storageRoots(roots).map((r) => {
            const look = rootIcon[r.kind]
            const on = activeRoot?.path === r.path && !favs.some((f) => f.path === active)
            return (
              <li key={r.path}>
                <NavItem
                  to={hrefFor(r.path)}
                  icon={look.icon}
                  tone={look.tone}
                  label={rootLabel(r, t)}
                  sub={r.totalBytes > 0 ? t(`${bytes(r.availableBytes, lang)} frei`, `${bytes(r.availableBytes, lang)} free`) : undefined}
                  active={on}
                  onNav={onNav}
                />
              </li>
            )
          })}
        </NavGroup>
      )}

      <NavGroup
        title={t('Extern', 'External')}
        action={
          <Link
            to="/disks"
            onClick={onNav}
            aria-label={t('Datenträger verwalten', 'Manage disks')}
            title={t('Datenträger verwalten', 'Manage disks')}
            className="ora-press grid size-7 place-items-center rounded-md text-stone-500 hover:bg-stone-200/70 hover:text-brand-600 dark:text-stone-400 dark:hover:bg-ora-purple/15 dark:hover:text-brand-400"
          >
            <Icon name="plus" className="size-4" />
          </Link>
        }
      >
        <li className="px-2.5 text-xs leading-relaxed text-stone-500 dark:text-stone-400">{t('Weitere Datenträger bindest du unter „Datenträger“ ein.', 'Add more disks under “Disks”.')}</li>
      </NavGroup>
    </nav>
  )
}

function ThemeSwitch({ t }: { t: T }) {
  const { theme, setTheme } = usePrefs()
  const opts: [Theme, IconName, string][] = [
    ['light', 'sun', t('Hell', 'Light')],
    ['dark', 'moon', t('Dunkel', 'Dark')],
    ['system', 'monitor', t('Wie das System', 'System')],
  ]
  return (
    <div role="group" aria-label={t('Farbschema', 'Color scheme')} className="inline-flex rounded-full bg-stone-200/80 p-0.5 ring-1 ring-stone-300/60 dark:bg-white/[0.06] dark:ring-ora-purple/20">
      {opts.map(([v, icon, label]) => (
        <button
          key={v}
          type="button"
          aria-pressed={theme === v}
          aria-label={label}
          title={label}
          onClick={() => setTheme(v)}
          className={cx(
            'grid size-7 place-items-center rounded-full transition-colors',
            theme === v ? 'bg-white text-brand-600 shadow-sm dark:bg-ora-purple/45 dark:text-white dark:shadow-[0_0_10px_rgb(131_56_236/0.6)]' : 'text-stone-500 hover:text-stone-900 dark:text-stone-400 dark:hover:text-white',
          )}
        >
          <Icon name={icon} className="size-3.5" />
        </button>
      ))}
    </div>
  )
}

/* ---------------------------------------------------------------- Kopf- und Fußzeile */

function ViewOptions({ view, onView, order, onOrder, t }: {
  view: ViewMode
  onView: (v: ViewMode) => void
  order: SortMode
  onOrder: (v: SortMode) => void
  t: T
}) {
  const [open, setOpen] = useState(false)
  const label = t('Ansicht und Sortierung', 'View and sort')
  const options: [SortMode, string][] = [
    ['name', t('Name (A–Z)', 'Name (A–Z)')],
    ['modified', t('Zuletzt geändert', 'Recently modified')],
    ['size', t('Größte Dateien zuerst', 'Largest files first')],
  ]
  const choose = (next: SortMode) => {
    onOrder(next)
    try {
      localStorage.setItem('oraos.files.order', next)
    } catch {
      // Die Einstellung gilt dann nur für dieses Fenster.
    }
    setOpen(false)
  }

  return (
    <>
      <IconButton
        icon="sort"
        label={label}
        aria-haspopup="dialog"
        className={order !== 'name' ? 'bg-ora-purple/10 text-brand-700! dark:text-brand-300!' : undefined}
        onClick={() => setOpen(true)}
      />
      <div className="hidden sm:flex">
        <ViewSwitch value={view} onChange={onView} t={t} />
      </div>
      {open && (
        <Modal open onClose={() => setOpen(false)} title={label}>
          <div role="group" aria-label={t('Ansicht', 'View')} className="flex gap-2">
            {(['grid', 'list'] as const).map((mode) => (
              <Button key={mode} icon={mode} className="flex-1" aria-pressed={mode === view}
                variant={mode === view ? 'primary' : 'secondary'} onClick={() => { onView(mode); setOpen(false) }}>
                {mode === 'grid' ? t('Symbole', 'Icons') : t('Liste', 'List')}
              </Button>
            ))}
          </div>
          <div role="group" aria-label={t('Sortierung', 'Sort order')}>
            {options.map(([value, name]) => (
              <button key={value} type="button" aria-pressed={order === value} onClick={() => choose(value)}
                className="flex min-h-12 w-full items-center justify-between gap-2 rounded-md px-3 text-left text-sm hover:bg-stone-100 aria-pressed:bg-ora-purple/10 aria-pressed:font-semibold dark:hover:bg-white/10">
                {name}
                {order === value && <Icon name="check" className="size-5 shrink-0" />}
              </button>
            ))}
          </div>
          <p className="text-sm text-stone-600 dark:text-stone-300">
            {t('Ordner stehen immer oben. Die Sortierung gilt für alle Ordner in diesem Browser.', 'Folders always come first. The sort order applies to all folders in this browser.')}
          </p>
        </Modal>
      )}
    </>
  )
}

function ViewSwitch({ value, onChange, t }: { value: ViewMode; onChange: (v: ViewMode) => void; t: T }) {
  const opts: [ViewMode, IconName, string][] = [
    ['list', 'list', t('Liste', 'List')],
    ['grid', 'grid', t('Symbole', 'Icons')],
  ]
  return (
    <div role="group" aria-label={t('Ansicht', 'View')} className="ml-1 inline-flex rounded-lg bg-stone-200/80 p-0.5 ring-1 ring-stone-300/60 dark:bg-white/[0.06] dark:ring-ora-purple/20">
      {opts.map(([v, icon, label]) => (
        <button
          key={v}
          type="button"
          aria-pressed={value === v}
          aria-label={label}
          title={label}
          onClick={() => onChange(v)}
          className={cx(
            'grid size-8 place-items-center rounded-md transition-colors pointer-coarse:size-11',
            value === v ? 'bg-white text-brand-600 shadow-sm dark:bg-ora-purple/45 dark:text-white' : 'text-stone-500 hover:text-stone-900 dark:text-stone-400 dark:hover:text-white',
          )}
        >
          <Icon name={icon} className="size-4" />
        </button>
      ))}
    </div>
  )
}

// PathBar zeigt den Pfad als Brotkrumen; der Stift macht daraus ein Eingabefeld.
function PathBar({ path, root, t }: { path: string; root: Root | undefined; t: T }) {
  const goTo = useContext(LocalNavigation) ?? navigate
  const [edit, setEdit] = useState(false)
  const [value, setValue] = useState(path)
  const parts = root ? path.slice(root.path.length).split('/').filter(Boolean) : []
  const items = root ? [{ label: rootLabel(root, t), to: root.path }, ...parts.map((p, i) => ({ label: p, to: join(root.path, parts.slice(0, i + 1).join('/')) }))] : [{ label: path, to: path }]
  return (
    <>
      <IconButton icon="edit" label={edit ? t('Pfadeingabe schließen', 'Close path input') : t('Pfad eingeben', 'Enter path')} aria-pressed={edit} onClick={() => setEdit((v) => !v)} />
      {edit ? (
        <form
          className="min-w-0 flex-1"
          onSubmit={(e) => {
            e.preventDefault()
            const v = value.trim().replace(/\/+$/, '') || '/'
            setEdit(false)
            goTo(hrefFor(v))
          }}
        >
          <Input
            autoFocus
            className="min-h-9! font-mono text-sm!"
            aria-label={t('Pfad', 'Path')}
            value={value}
            onChange={(e) => setValue(e.target.value)}
            onKeyDown={(e) => {
              if (e.key !== 'Escape') return
              e.preventDefault()
              setValue(path)
              setEdit(false)
            }}
            spellCheck={false}
            autoComplete="off"
          />
        </form>
      ) : (
        <nav aria-label={t('Pfad', 'Path')} className="min-w-0 flex-1 overflow-hidden">
          <ol className="flex items-center gap-0.5 text-sm whitespace-nowrap">
            {items.map((it, i) => {
              const last = i === items.length - 1
              return (
                <li key={it.to} className={cx('flex items-center gap-0.5', last ? 'min-w-0' : 'shrink-0')}>
                  <span aria-hidden="true" className="text-stone-400">
                    /
                  </span>
                  {last ? (
                    <span aria-current="page" className="truncate px-1 py-1 font-semibold">
                      {it.label}
                    </span>
                  ) : (
                    <Link to={hrefFor(it.to)} className="max-w-40 truncate rounded-sm px-1 py-1 text-stone-600 hover:bg-stone-200/70 hover:text-brand-600 dark:text-stone-400 dark:hover:bg-ora-purple/12 dark:hover:text-brand-400">
                      {it.label}
                    </Link>
                  )}
                </li>
              )
            })}
          </ol>
        </nav>
      )}
    </>
  )
}

// UsageChip: zehn Punkte als Füllstand plus „frei / gesamt“.
function UsageChip({ root }: { root: Root }) {
  const { t, lang } = usePrefs()
  if (!root.totalBytes) return null
  const used = Math.max(0, root.totalBytes - root.availableBytes)
  const share = used / root.totalBytes
  const lit = Math.min(10, Math.max(used > 0 ? 1 : 0, Math.round(share * 10)))
  const tone = share >= 0.9 ? 'bg-red-500 shadow-[0_0_5px_rgb(255_84_0/0.8)]' : share >= 0.8 ? 'bg-amber-400' : 'bg-brand-500 shadow-[0_0_5px_rgb(255_0_110/0.75)]'
  return (
    <div
      className="ml-auto flex shrink-0 items-center gap-2.5 rounded-full bg-white/80 px-3 py-1.5 text-xs ring-1 ring-stone-200 dark:bg-white/[0.05] dark:ring-ora-purple/20"
      title={t(`${Math.round(share * 100)} % belegt`, `${Math.round(share * 100)}% used`)}
    >
      <span className="hidden gap-[3px] sm:flex" aria-hidden="true">
        {Array.from({ length: 10 }, (_, i) => (
          <span key={i} className={cx('size-1.5 rounded-full', i < lit ? tone : 'bg-stone-300 dark:bg-white/15')} />
        ))}
      </span>
      <span className="whitespace-nowrap tabular-nums">
        <strong className="font-semibold">
          {bytes(root.availableBytes, lang)} {t('verfügbar', 'available')}
        </strong>
        <span className="text-stone-500 dark:text-stone-400"> / {bytes(root.totalBytes, lang)}</span>
      </span>
    </div>
  )
}

/* ---------------------------------------------------------------- Bilder */

const svgId = (id: string) => id.replace(/[^a-zA-Z0-9_-]/g, '')

function FolderArt({ glyph, big }: { glyph?: IconName; big?: boolean }) {
  const id = svgId(useId())
  return (
    <span className={cx('relative block', big ? 'h-28 w-36' : 'h-16 w-20')}>
      <svg viewBox="0 0 64 52" className="size-full drop-shadow-[0_6px_10px_rgb(131_56_236/0.35)]" aria-hidden="true">
        <defs>
          <linearGradient id={id + 'f'} x1="0" y1="0" x2="0" y2="1">
            <stop offset="0" stopColor="#b47cff" />
            <stop offset="1" stopColor="#7b2ff0" />
          </linearGradient>
          <linearGradient id={id + 'h'} x1="0" y1="0" x2="1" y2="0">
            <stop offset="0" stopColor="#ff4d9a" />
            <stop offset="1" stopColor="#b47cff" />
          </linearGradient>
        </defs>
        <path d="M4 9a4 4 0 0 1 4-4h13.6a4 4 0 0 1 3 1.35L28 10h28a4 4 0 0 1 4 4v30a4 4 0 0 1-4 4H8a4 4 0 0 1-4-4z" fill="#5a22b8" />
        <rect x="9" y="13" width="46" height="26" rx="2" fill="#ffffff" fillOpacity="0.92" />
        <path d="M4 19.5a4 4 0 0 1 4-4h48a4 4 0 0 1 4 4V44a4 4 0 0 1-4 4H8a4 4 0 0 1-4-4z" fill={`url(#${id}f)`} />
        <path d="M8 15.5h48a4 4 0 0 1 4 4v.6H4v-.6a4 4 0 0 1 4-4z" fill={`url(#${id}h)`} fillOpacity="0.55" />
      </svg>
      {glyph && <Icon name={glyph} className={cx('absolute left-1/2 -translate-x-1/2 text-white/90', big ? 'bottom-6 size-9' : 'bottom-2.5 size-5')} />}
    </span>
  )
}

type FileKind = 'image' | 'video' | 'audio' | 'archive' | 'doc' | 'code' | 'other'

const KINDS: [FileKind, string[]][] = [
  ['image', ['jpg', 'jpeg', 'png', 'gif', 'webp', 'svg', 'heic', 'heif', 'bmp', 'tif', 'tiff', 'avif', 'raw', 'dng', 'cr2', 'nef']],
  ['video', ['mp4', 'mkv', 'mov', 'avi', 'webm', 'm4v', 'wmv', 'ts', 'm2ts']],
  ['audio', ['mp3', 'flac', 'wav', 'ogg', 'm4a', 'aac', 'opus', 'wma']],
  ['archive', ['zip', 'tar', 'gz', 'tgz', '7z', 'rar', 'xz', 'bz2', 'zst', 'iso', 'img', 'deb']],
  ['doc', ['pdf', 'doc', 'docx', 'odt', 'txt', 'md', 'rtf', 'xls', 'xlsx', 'ods', 'csv', 'ppt', 'pptx', 'odp', 'epub']],
  ['code', ['json', 'yaml', 'yml', 'toml', 'xml', 'html', 'css', 'js', 'mjs', 'go', 'py', 'sh', 'conf', 'ini', 'env', 'log', 'sql']],
]

const extOf = (name: string) => {
  const i = name.lastIndexOf('.')
  return i > 0 && i < name.length - 1 ? name.slice(i + 1).toLowerCase() : ''
}

const kindOf = (ext: string): FileKind => KINDS.find(([, exts]) => exts.includes(ext))?.[0] ?? 'other'

const kindTone: Record<FileKind, { pill: string; icon: string }> = {
  image: { pill: 'bg-brand-500 text-white', icon: 'text-brand-500' },
  video: { pill: 'bg-ora-orange text-white', icon: 'text-ora-orange' },
  audio: { pill: 'bg-ora-yellow text-stone-950', icon: 'text-amber-500 dark:text-ora-yellow' },
  archive: { pill: 'bg-ora-purple text-white', icon: 'text-ora-purple dark:text-[#a98bff]' },
  doc: { pill: 'bg-ora-cyan text-stone-950', icon: 'text-ora-cyan' },
  code: { pill: 'bg-ora-green text-stone-950', icon: 'text-emerald-600 dark:text-ora-green' },
  other: { pill: 'bg-stone-500 text-white', icon: 'text-stone-500 dark:text-stone-400' },
}

function FileArt({ name }: { name: string }) {
  const ext = extOf(name)
  const tone = kindTone[kindOf(ext)]
  return (
    <span className="relative block h-16 w-14">
      <svg viewBox="0 0 48 60" className="size-full drop-shadow-[0_4px_8px_rgb(10_10_15/0.18)]" aria-hidden="true">
        <path d="M7 2h24l15 15v36a5 5 0 0 1-5 5H7a5 5 0 0 1-5-5V7a5 5 0 0 1 5-5z" strokeWidth="1" className="fill-white stroke-stone-300 dark:fill-[#1d1934] dark:stroke-ora-purple/40" />
        <path d="M31 2v10a5 5 0 0 0 5 5h10" strokeWidth="1" className="fill-stone-100 stroke-stone-300 dark:fill-[#2b2549] dark:stroke-ora-purple/40" />
        <path d="M10 28h22M10 34h28M10 40h18" strokeWidth="2.2" strokeLinecap="round" className="stroke-stone-200 dark:stroke-white/10" />
      </svg>
      {ext && (
        <span aria-hidden="true" className={cx('absolute bottom-2 left-1/2 max-w-[92%] -translate-x-1/2 truncate rounded px-1.5 py-px font-mono text-[0.6rem] leading-4 font-bold uppercase', tone.pill)}>
          {ext.slice(0, 5)}
        </span>
      )}
    </span>
  )
}

// DropHint: leerer Ordner – Ablagefläche mit „Importieren“.
function DropHint({ onPick, t }: { onPick: () => void; t: T }) {
  return (
    <div className="flex min-h-full flex-col items-center justify-center gap-3 px-6 py-12 text-center">
      <span className="relative mb-2">
        <FolderArt big />
        <span className="ora-fill-3 absolute -right-2 -bottom-2 grid size-12 place-items-center rounded-full text-white shadow-[0_0_18px_rgb(255_0_110/0.55)] ring-4 ring-stone-100 dark:ring-[#100d1c]">
          <Icon name="up" className="size-6" strokeWidth={2.2} />
        </span>
      </span>
      <p className="text-lg font-semibold">{t('Zum Hochladen hier hinziehen', 'Drag files here to upload')}</p>
      <p className="text-sm text-stone-500 dark:text-stone-400">{t('oder', 'or')}</p>
      <Button variant="primary" icon="upload" onClick={onPick}>
        {t('Importieren', 'Import')}
      </Button>
    </div>
  )
}

/* ---------------------------------------------------------------- Einträge */

const kindText = (e: Entry, t: T) => (e.kind === 'dir' ? t('Ordner', 'Folder') : e.kind === 'file' ? t('Datei', 'File') : t('Sonderdatei', 'Special file'))

const smallBtn =
  'ora-press grid size-8 place-items-center rounded-md bg-white/95 text-stone-600 shadow-sm ring-1 ring-stone-200 hover:text-brand-600 dark:bg-[#1b1730]/95 dark:text-stone-300 dark:ring-ora-purple/30 dark:hover:text-brand-400'

type EntryProps = { dir: string; entries: Entry[]; favs: Map<string, Fav>; favBusy: string; onFav: FavToggle; onDialog: (d: Dialog) => void }

function EntryGrid({ dir, entries, favs, favBusy, onFav, onDialog }: EntryProps) {
  const { t, lang } = usePrefs()
  return (
    <ul className="grid grid-cols-[repeat(auto-fill,minmax(7.5rem,1fr))] gap-1.5 p-3 sm:p-4">
      {entries.map((e) => {
        const p = join(dir, e.name)
        const fav = favs.get(p)
        const meta = e.kind === 'file' ? bytes(e.size, lang) : kindText(e, t)
        const body = (
          <>
            {e.kind === 'dir' ? <FolderArt glyph={fav?.key ? favLook[fav.key].icon : undefined} /> : <FileArt name={e.name} />}
            <span className="line-clamp-2 w-full text-sm leading-snug font-medium break-words">{e.name}</span>
            <span className="text-xs text-stone-500 dark:text-stone-400">{meta}</span>
          </>
        )
        const cls =
          'flex h-full flex-col items-center gap-1.5 rounded-xl px-2 pt-3 pb-2.5 text-center transition-colors hover:bg-white/80 hover:shadow-sm dark:hover:bg-white/[0.05] focus-visible:outline-2 focus-visible:outline-brand-500'
        return (
          <li key={e.name} className="group relative">
            {e.kind === 'dir' ? (
              <Link to={hrefFor(p)} className={cls} title={e.name}>
                {body}
              </Link>
            ) : e.kind === 'file' ? (
              <a href={downloadUrl(p)} download={e.name} className={cls} title={t(`„${e.name}“ herunterladen`, `Download “${e.name}”`)}>
                {body}
              </a>
            ) : (
              <div className={cx(cls, 'text-stone-500')} title={kindText(e, t)}>
                {body}
              </div>
            )}
            {(e.link || e.kind === 'dir') && (
              <div className="absolute top-1.5 left-1.5 flex items-center gap-1">
                {e.link && (
                  <span title={t('Verknüpfung', 'Link')} className="grid size-6 place-items-center rounded-full bg-white/90 text-stone-500 shadow-sm dark:bg-[#1b1730] dark:text-stone-300">
                    <Icon name="link" className="size-3.5" />
                    <span className="sr-only">{t('Verknüpfung', 'Link')}</span>
                  </span>
                )}
                {fav ? (
                  <StarButton small on name={e.name} disabled={!!favBusy} onClick={() => onFav(p, false)} />
                ) : (
                  e.kind === 'dir' && (
                    // Auf Touch-Geräten bleibt die Kachel ruhig: dort heftet der Stern oben in der Leiste an.
                    <div className="opacity-0 transition-opacity group-focus-within:opacity-100 group-hover:opacity-100 [@media(hover:none)]:hidden">
                      <StarButton small on={false} name={e.name} disabled={!!favBusy} onClick={() => onFav(p, true)} />
                    </div>
                  )
                )}
              </div>
            )}
            <div className="absolute top-1.5 right-1.5 flex items-center gap-1">
              {e.kind === 'file' && (
                <div className="opacity-0 transition-opacity group-focus-within:opacity-100 group-hover:opacity-100 [@media(hover:none)]:hidden">
                  <button type="button" className={smallBtn} aria-label={t(`Aktionen für „${e.name}“`, `Actions for “${e.name}”`)} title={t('Vorschau, Link, Versionen …', 'Preview, link, versions …')} aria-haspopup="dialog" onClick={() => onDialog({ kind: 'actions', entry: e })}>
                    <Icon name="more" className="size-4" />
                  </button>
                </div>
              )}
              {!e.protected && (
                <div className="flex gap-1 opacity-0 transition-opacity group-focus-within:opacity-100 group-hover:opacity-100 [@media(hover:none)]:hidden">
                  {/* Bei Dateien steckt Umbenennen im Aktionsblatt, sonst wird die Kachel zu voll. */}
                  {e.kind !== 'file' && (
                    <button type="button" className={smallBtn} aria-label={t(`„${e.name}“ umbenennen`, `Rename “${e.name}”`)} title={t('Umbenennen', 'Rename')} onClick={() => onDialog({ kind: 'rename', entry: e })}>
                      <Icon name="edit" className="size-4" />
                    </button>
                  )}
                  <button
                    type="button"
                    className={cx(smallBtn, 'hover:text-red-600! dark:hover:text-red-400!')}
                    aria-label={t(`„${e.name}“ löschen`, `Delete “${e.name}”`)}
                    title={t('Löschen', 'Delete')}
                    onClick={() => onDialog({ kind: 'delete', entry: e })}
                  >
                    <Icon name="trash" className="size-4" />
                  </button>
                </div>
              )}
              {/* Touch: ein ruhiger ⋯-Knopf statt zwei Dauer-Knöpfen; alles Weitere im Aktionsblatt. */}
              {(!e.protected || e.kind !== 'other') && (
                <div className="hidden [@media(hover:none)]:block">
                  <button type="button" className="-m-1.5 grid size-11 place-items-center" aria-label={t(`Aktionen für „${e.name}“`, `Actions for “${e.name}”`)} aria-haspopup="dialog" onClick={() => onDialog({ kind: 'actions', entry: e })}>
                    <span className={smallBtn}><Icon name="more" className="size-4" /></span>
                  </button>
                </div>
              )}
              {e.protected && (
                <span title={t(...PROTECTED_HINT)} className="grid size-6 place-items-center rounded-full bg-white/90 text-amber-600 shadow-sm dark:bg-[#1b1730] dark:text-amber-300">
                  <Icon name="lock" className="size-3.5" />
                  <span className="sr-only">{t('Geschützt', 'Protected')}</span>
                </span>
              )}
            </div>
          </li>
        )
      })}
    </ul>
  )
}

const iconLink =
  'ora-press inline-flex size-10 items-center justify-center rounded-md text-stone-600 hover:bg-stone-200/70 hover:text-brand-600 dark:text-stone-300 dark:hover:bg-ora-purple/12 dark:hover:text-brand-400'

// StarButton heftet einen Ordner an „Favorisiert“ oder löst ihn wieder;
// ein gefüllter Stern zeigt, dass er schon dort steht.
function StarButton({ on, name, small, disabled, onClick }: { on: boolean; name: string; small?: boolean; disabled?: boolean; onClick: () => void }) {
  const { t } = usePrefs()
  return (
    <button
      type="button"
      disabled={disabled}
      onClick={onClick}
      aria-label={on ? t(`„${name}“ aus Favoriten entfernen`, `Remove “${name}” from favorites`) : t(`„${name}“ zu Favoriten hinzufügen`, `Add “${name}” to favorites`)}
      title={on ? t('Aus Favoriten entfernen', 'Remove from favorites') : t('Zu Favoriten hinzufügen', 'Add to favorites')}
      className={cx(small ? smallBtn : iconLink, 'disabled:opacity-40', on && 'text-amber-500! hover:text-amber-600! dark:text-amber-300! dark:hover:text-amber-200!')}
    >
      <Icon name="star" fill={on ? 'currentColor' : 'none'} className={small ? 'size-4' : 'size-5'} />
    </button>
  )
}

function EntryTable({ dir, entries, favs, favBusy, onFav, onDialog }: EntryProps) {
  const { t, lang } = usePrefs()
  return (
    <table className="w-full text-sm">
      <thead className="sr-only sm:not-sr-only">
        <tr className="text-left text-xs font-semibold tracking-wide text-stone-500 uppercase">
          <th scope="col" className="sticky top-0 z-10 bg-stone-100/95 py-2.5 pr-3 pl-4 backdrop-blur dark:bg-[#0e0b19]/95">
            {t('Name', 'Name')}
          </th>
          <th scope="col" className="sticky top-0 z-10 hidden bg-stone-100/95 px-3 py-2.5 text-right backdrop-blur sm:table-cell dark:bg-[#0e0b19]/95">
            {t('Größe', 'Size')}
          </th>
          <th scope="col" className="sticky top-0 z-10 hidden bg-stone-100/95 px-3 py-2.5 backdrop-blur md:table-cell dark:bg-[#0e0b19]/95">
            {t('Geändert', 'Modified')}
          </th>
          <th scope="col" className="sticky top-0 z-10 bg-stone-100/95 py-2.5 pr-3 pl-3 text-right backdrop-blur dark:bg-[#0e0b19]/95">
            <span className="sr-only">{t('Aktionen', 'Actions')}</span>
          </th>
        </tr>
      </thead>
      <tbody>
        {entries.map((e) => {
          const p = join(dir, e.name)
          const size = e.kind === 'file' ? bytes(e.size, lang) : ''
          const when = dateTime(e.modifiedAt, lang)
          const fav = favs.get(p)
          const look = fav?.key ? favLook[fav.key] : undefined
          const icon: IconName = e.kind === 'dir' ? (look?.icon ?? 'folder') : 'file'
          const tone = e.kind === 'dir' ? (look?.tone ?? 'text-ora-purple dark:text-[#a98bff]') : e.kind === 'file' ? kindTone[kindOf(extOf(e.name))].icon : 'text-stone-400'
          return (
            <tr key={e.name} className="border-t border-stone-200/70 hover:bg-white/70 dark:border-ora-purple/10 dark:hover:bg-white/[0.04]">
              <td className="relative w-full max-w-0 py-1.5 pr-3 pl-4">
                <div className="flex min-w-0 items-center gap-3">
                  <Icon name={icon} aria-label={kindText(e, t)} role="img" aria-hidden={undefined} className={cx('size-5 shrink-0', tone)} />
                  <div className="min-w-0">
                    <div className="flex min-w-0 items-center gap-2">
                      {e.kind === 'dir' ? (
                        <Link to={hrefFor(p)} className="truncate font-medium pointer-coarse:after:absolute pointer-coarse:after:inset-0 hover:text-brand-600 hover:underline dark:hover:text-brand-400">
                          {e.name}
                        </Link>
                      ) : e.kind === 'file' ? (
                        <a href={downloadUrl(p)} download={e.name} className="truncate pointer-coarse:after:absolute pointer-coarse:after:inset-0 hover:text-brand-600 hover:underline dark:hover:text-brand-400">
                          {e.name}
                        </a>
                      ) : (
                        <span className="truncate text-stone-500">{e.name}</span>
                      )}
                      {e.link && (
                        <span title={t('Verknüpfung', 'Link')} className="shrink-0 text-stone-400">
                          <Icon name="link" className="size-4" />
                          <span className="sr-only">{t('Verknüpfung', 'Link')}</span>
                        </span>
                      )}
                      {e.protected && (
                        <span title={t(...PROTECTED_HINT)} className="shrink-0">
                          <Badge>
                            <Icon name="lock" className="size-3" />
                            {t('Geschützt', 'Protected')}
                          </Badge>
                        </span>
                      )}
                    </div>
                    <p className="truncate text-xs text-stone-500 sm:hidden">{[size, when].filter(Boolean).join(' · ')}</p>
                  </div>
                </div>
              </td>
              <td className="hidden px-3 py-1.5 text-right whitespace-nowrap text-stone-600 tabular-nums sm:table-cell dark:text-stone-400">{size || '–'}</td>
              <td className="hidden px-3 py-1.5 whitespace-nowrap text-stone-600 md:table-cell dark:text-stone-400">{when}</td>
              <td className="py-1 pr-2 pl-3 text-right whitespace-nowrap">
                {(!e.protected || e.kind !== 'other') && (
                  <IconButton icon="more" className="sm:hidden" label={t(`Aktionen für „${e.name}“`, `Actions for “${e.name}”`)}
                    aria-haspopup="dialog" onClick={() => onDialog({ kind: 'actions', entry: e })} />
                )}
                <div className="hidden sm:inline-flex">
                  {e.kind === 'file' && (
                    <IconButton icon="more" label={t(`Aktionen für „${e.name}“`, `Actions for “${e.name}”`)} title={t('Vorschau, Link, Versionen …', 'Preview, link, versions …')} aria-haspopup="dialog" onClick={() => onDialog({ kind: 'actions', entry: e })} />
                  )}
                  {e.kind === 'dir' && <StarButton on={!!fav} name={e.name} disabled={!!favBusy} onClick={() => onFav(p, !fav)} />}
                  {e.kind === 'file' && (
                    <a href={downloadUrl(p)} download={e.name} className={iconLink} aria-label={t(`„${e.name}“ herunterladen`, `Download “${e.name}”`)} title={t('Herunterladen', 'Download')}>
                      <Icon name="download" />
                    </a>
                  )}
                  {!e.protected && (
                    <>
                      <IconButton icon="edit" label={t(`„${e.name}“ umbenennen`, `Rename “${e.name}”`)} onClick={() => onDialog({ kind: 'rename', entry: e })} />
                      <IconButton
                        icon="trash"
                        label={t(`„${e.name}“ löschen`, `Delete “${e.name}”`)}
                        className="hover:text-red-600! dark:hover:text-red-400!"
                        onClick={() => onDialog({ kind: 'delete', entry: e })}
                      />
                    </>
                  )}
                </div>
              </td>
            </tr>
          )
        })}
      </tbody>
    </table>
  )
}

/* ---------------------------------------------------------------- Papierkorb */

function TrashView({ trash, onChanged, onDialog }: { trash: ReturnType<typeof useApi<S['TrashListing']>>; onChanged: () => void; onDialog: (d: Dialog) => void }) {
  const { t, lang } = usePrefs()
  const [busy, setBusy] = useState('')
  const [err, setErr] = useState('')
  const [restored, setRestored] = useState('')
  const restore = async (it: TrashItem) => {
    setBusy(it.base + it.id)
    setErr('')
    setRestored('')
    try {
      const r = await api.post<{ path: string }>('/files/trash/restore', { base: it.base, id: it.id })
      setRestored(r.path)
      onChanged()
    } catch (e) {
      setErr(errorText(e))
    } finally {
      setBusy('')
    }
  }
  if (trash.loading) return <Loading />
  const failed = trash.error && (
    <div className="space-y-3 px-4 pt-4">
      <Alert tone="crit">{trash.error}</Alert>
      <Button size="sm" icon="refresh" onClick={() => void trash.reload()}>{t('Erneut versuchen', 'Try again')}</Button>
    </div>
  )
  if (!trash.data) return failed
  const items = trash.data.items
  return (
    <div>
      {failed}
      {(err || restored || trash.data.truncated) && (
        <div className="space-y-2 px-4 pt-4">
          <ErrorText error={err} />
          {restored && (
            <Alert tone="ok">
              {t(`„${baseName(restored)}“ ist wieder da.`, `“${baseName(restored)}” has been restored.`)}{' '}
              <Link to={hrefFor(parentOf(restored))} className="font-semibold underline">
                {t('Ordner öffnen', 'Open folder')}
              </Link>
            </Alert>
          )}
          {trash.data.truncated && <Alert tone="warn">{t('Sehr viele Einträge – die Gesamtgröße ist nur geschätzt.', 'Very many items – the total size is only an estimate.')}</Alert>}
        </div>
      )}
      {items.length === 0 ? (
        <div className="flex min-h-[50vh] flex-col items-center justify-center gap-3 px-6 py-12 text-center">
          <span className="grid size-20 place-items-center rounded-full bg-stone-200/70 text-stone-400 dark:bg-white/[0.05] dark:text-stone-500">
            <Icon name="trash" className="size-10" strokeWidth={1.4} />
          </span>
          <p className="text-lg font-semibold">{t('Der Papierkorb ist leer', 'The trash is empty')}</p>
          <p className="max-w-sm text-sm text-stone-500 dark:text-stone-400">{t('Was du in „Dateien“ löschst, landet zuerst hier und lässt sich wiederherstellen.', 'What you delete in “Files” lands here first and can be restored.')}</p>
        </div>
      ) : (
        <ul className="divide-y divide-stone-200/70 dark:divide-ora-purple/10">
          {items.map((it) => (
            <li key={it.base + it.id} className="flex items-center gap-3 px-4 py-2 hover:bg-white/60 dark:hover:bg-white/[0.03]">
              <Icon name={it.kind === 'dir' ? 'folder' : 'file'} className={cx('size-6 shrink-0', it.kind === 'dir' ? 'text-ora-purple dark:text-[#a98bff]' : kindTone[kindOf(extOf(it.name))].icon)} />
              <div className="min-w-0 flex-1">
                <p className="truncate font-medium">{it.name}</p>
                <p className="truncate text-xs text-stone-500 dark:text-stone-400">
                  {t('aus', 'from')} <span className="font-mono">{parentOf(it.path)}</span> · {dateTime(it.deletedAt, lang)}
                  {it.kind === 'file' || it.size > 0 ? ` · ${bytes(it.size, lang)}` : ''}
                </p>
              </div>
              <Button size="sm" icon="undo" busy={busy === it.base + it.id} disabled={!!busy} onClick={() => void restore(it)}>
                <span className="hidden sm:inline">{t('Wiederherstellen', 'Restore')}</span>
                <span className="sr-only sm:hidden">{t(`„${it.name}“ wiederherstellen`, `Restore “${it.name}”`)}</span>
              </Button>
              <IconButton icon="trash" label={t(`„${it.name}“ endgültig löschen`, `Delete “${it.name}” permanently`)} className="hover:text-red-600! dark:hover:text-red-400!" disabled={!!busy} onClick={() => onDialog({ kind: 'purge', item: it })} />
            </li>
          ))}
        </ul>
      )}
    </div>
  )
}

/* ---------------------------------------------------------------- Dialoge */

function NameDialog({ mode, dir, entry, onClose, onDone }: { mode: 'mkdir' | 'rename'; dir: string; entry?: Entry; onClose: () => void; onDone: () => void }) {
  const { t } = usePrefs()
  const [name, setName] = useState(entry?.name ?? '')
  const [busy, setBusy] = useState(false)
  const [err, setErr] = useState('')
  const clean = name.trim()
  const bad = clean.includes('/') ? t('Der Name darf keinen Schrägstrich (/) enthalten.', 'The name must not contain a slash (/).') : ''
  const run = async () => {
    if (!clean || bad || (entry && clean === entry.name)) return
    setBusy(true)
    setErr('')
    try {
      if (mode === 'mkdir') await api.post('/files/folder', { path: dir, name: clean })
      else if (entry) await api.post('/files/rename', { path: join(dir, entry.name), name: clean })
      onDone()
      onClose()
    } catch (e) {
      setErr(errorText(e))
    } finally {
      setBusy(false)
    }
  }
  return (
    <Modal
      open
      onClose={onClose}
      closeDisabled={busy}
      title={mode === 'mkdir' ? t('Neuer Ordner', 'New folder') : t(`„${entry?.name ?? ''}“ umbenennen`, `Rename “${entry?.name ?? ''}”`)}
      footer={
        <>
          <Button disabled={busy} onClick={onClose}>{t('Abbrechen', 'Cancel')}</Button>
          <Button variant="primary" type="submit" form="files-name" busy={busy} disabled={!clean || !!bad || (!!entry && clean === entry.name)}>
            {mode === 'mkdir' ? t('Anlegen', 'Create') : t('Umbenennen', 'Rename')}
          </Button>
        </>
      }
    >
      <form
        id="files-name"
        onSubmit={(e) => {
          e.preventDefault()
          void run()
        }}
      >
        <TextField label={t('Name', 'Name')} value={name} onChange={(e) => setName(e.target.value)} error={bad} data-autofocus required maxLength={255} autoComplete="off" spellCheck={false} />
      </form>
      <ErrorText error={err} />
    </Modal>
  )
}

// ActionsDialog: Aktionsblatt für Touch-Geräte. Große Ziele (min. 48 px),
// gefährliche Aktion zuletzt und farblich abgesetzt.
function ActionsDialog({ dir, entry, fav, favBusy, onFav, onDialog, onClose }: { dir: string; entry: Entry; fav: boolean; favBusy: boolean; onFav: FavToggle; onDialog: (d: Dialog) => void; onClose: () => void }) {
  const { t } = usePrefs()
  const p = join(dir, entry.name)
  const row =
    'ora-press flex min-h-12 w-full items-center gap-3 rounded-md px-3 text-left text-[15px] font-medium text-stone-800 hover:bg-stone-100 focus-visible:outline-2 focus-visible:outline-brand-500 disabled:opacity-40 dark:text-stone-100 dark:hover:bg-white/[0.06]'
  return (
    <Modal open onClose={onClose} title={t('Aktionen', 'Actions')}>
      <p className="text-sm font-semibold [overflow-wrap:anywhere]">{entry.name}</p>
      <ul className="-mx-2 -my-2 space-y-0.5">
        {entry.kind === 'dir' && (
          <li>
            <Link to={hrefFor(p)} className={row} onClick={onClose}>
              <Icon name="folder" className="size-5 text-stone-500 dark:text-stone-400" />
              {t('Öffnen', 'Open')}
            </Link>
          </li>
        )}
        {entry.kind === 'file' && (
          <>
            <li>
              <button type="button" className={row} onClick={() => onDialog({ kind: 'preview', entry })}>
                <Icon name="image" className="size-5 text-stone-500 dark:text-stone-400" />
                {t('Vorschau', 'Preview')}
              </button>
            </li>
            <li>
              <a href={downloadUrl(p)} download={entry.name} className={row} onClick={onClose}>
                <Icon name="download" className="size-5 text-stone-500 dark:text-stone-400" />
                {t('Herunterladen', 'Download')}
              </a>
            </li>
            <li>
              <button type="button" className={row} onClick={() => onDialog({ kind: 'share', entry })}>
                <Icon name="link" className="size-5 text-stone-500 dark:text-stone-400" />
                {t('Link teilen', 'Share link')}
              </button>
            </li>
            <li>
              <button type="button" className={row} onClick={() => onDialog({ kind: 'versions', entry })}>
                <Icon name="undo" className="size-5 text-stone-500 dark:text-stone-400" />
                {t('Frühere Versionen', 'Earlier versions')}
              </button>
            </li>
          </>
        )}
        {entry.kind === 'dir' && (
          <li>
            <button
              type="button"
              className={row}
              disabled={favBusy}
              onClick={() => {
                onFav(p, !fav)
                onClose()
              }}
            >
              <Icon name="star" fill={fav ? 'currentColor' : 'none'} className={cx('size-5', fav ? 'text-amber-500 dark:text-amber-300' : 'text-stone-500 dark:text-stone-400')} />
              {fav ? t('Aus Favoriten entfernen', 'Remove from favorites') : t('Zu Favoriten hinzufügen', 'Add to favorites')}
            </button>
          </li>
        )}
        {!entry.protected && (
          <>
            <li>
              <button type="button" className={row} onClick={() => onDialog({ kind: 'rename', entry })}>
                <Icon name="edit" className="size-5 text-stone-500 dark:text-stone-400" />
                {t('Umbenennen', 'Rename')}
              </button>
            </li>
            <li className="mt-1 border-t border-stone-200 pt-1 dark:border-ora-purple/15">
              <button type="button" className={cx(row, 'text-red-700! dark:text-red-300!')} onClick={() => onDialog({ kind: 'delete', entry })}>
                <Icon name="trash" className="size-5" />
                {t('Löschen …', 'Delete …')}
              </button>
            </li>
          </>
        )}
      </ul>
      {entry.protected && (
        <p className="flex items-start gap-2 text-sm text-stone-600 dark:text-stone-400">
          <Icon name="lock" className="mt-0.5 size-4 shrink-0 text-amber-600 dark:text-amber-300" />
          {t(...PROTECTED_HINT)}
        </p>
      )}
    </Modal>
  )
}

// DeleteDialog: standardmäßig in den Papierkorb. Liegt der Eintrag auf einem
// Dateisystem ohne Papierkorb (409 no_trash), bleibt nur endgültig löschen.
function DeleteDialog({ dir, entry, onClose, onDone }: { dir: string; entry: Entry; onClose: () => void; onDone: () => void }) {
  const { t } = usePrefs()
  const [busy, setBusy] = useState(false)
  const [err, setErr] = useState('')
  const [permanent, setPermanent] = useState(false)
  const [noTrash, setNoTrash] = useState('')
  const hard = permanent || !!noTrash
  const run = async () => {
    setBusy(true)
    setErr('')
    try {
      await api.post('/files/delete', hard ? { path: join(dir, entry.name), permanent: true } : { path: join(dir, entry.name) })
      onDone()
      onClose()
    } catch (e) {
      if (e instanceof ApiError && e.code === 'no_trash') setNoTrash(e.message)
      else setErr(errorText(e))
    } finally {
      setBusy(false)
    }
  }
  const what = entry.link
    ? hard
      ? t('Nur die Verknüpfung wird entfernt, das Ziel bleibt erhalten.', 'Only the link is removed, its target is kept.')
      : t('Nur die Verknüpfung kommt in den Papierkorb, das Ziel bleibt, wo es ist.', 'Only the link goes to the trash, its target stays where it is.')
    : hard
      ? entry.kind === 'dir'
        ? t('Der Ordner und alles, was darin liegt, wird endgültig gelöscht.', 'The folder and everything in it will be deleted permanently.')
        : t('Die Datei wird endgültig gelöscht.', 'The file will be deleted permanently.')
      : t('Du kannst den Eintrag später im Papierkorb wiederherstellen.', 'You can restore it from the trash later.')
  return (
    <Modal
      open
      onClose={onClose}
      closeDisabled={busy}
      title={hard ? t(`„${entry.name}“ endgültig löschen?`, `Delete “${entry.name}” permanently?`) : t(`„${entry.name}“ in den Papierkorb?`, `Move “${entry.name}” to the trash?`)}
      footer={
        <>
          <Button disabled={busy} onClick={onClose}>{t('Abbrechen', 'Cancel')}</Button>
          <Button variant={hard ? 'danger' : 'primary'} icon="trash" busy={busy} onClick={() => void run()}>
            {hard ? t('Endgültig löschen', 'Delete permanently') : t('In den Papierkorb', 'Move to trash')}
          </Button>
        </>
      }
    >
      {noTrash && <Alert tone="warn">{noTrash}</Alert>}
      <p>{what}</p>
      {!noTrash && (
        <Toggle
          checked={permanent}
          onChange={setPermanent}
          label={t('Sofort endgültig löschen', 'Delete permanently right away')}
          hint={t('Überspringt den Papierkorb. Wiederherstellen geht dann nur noch aus einem Sicherungspunkt.', 'Skips the trash. Restoring is then only possible from a snapshot.')}
        />
      )}
      <ErrorText error={err} />
    </Modal>
  )
}

function ConfirmDialog({ title, action, children, run, onClose, onDone }: { title: string; action: string; children: ReactNode; run: () => Promise<unknown>; onClose: () => void; onDone: () => void }) {
  const { t } = usePrefs()
  const [busy, setBusy] = useState(false)
  const [err, setErr] = useState('')
  const go = async () => {
    setBusy(true)
    setErr('')
    try {
      await run()
      onDone()
      onClose()
    } catch (e) {
      setErr(errorText(e))
    } finally {
      setBusy(false)
    }
  }
  return (
    <Modal
      open
      onClose={onClose}
      closeDisabled={busy}
      title={title}
      footer={
        <>
          <Button disabled={busy} onClick={onClose}>{t('Abbrechen', 'Cancel')}</Button>
          <Button variant="danger" icon="trash" busy={busy} onClick={() => void go()}>
            {action}
          </Button>
        </>
      }
    >
      <p>{children}</p>
      <ErrorText error={err} />
    </Modal>
  )
}

/* ---------------------------------------------------------------- Hochladen */

// Große Dateien in Abschnitten senden. Eine kurze Unterbrechung verliert
// damit höchstens die noch nicht beim Server angekommenen Bytes.
const chunkSize = 8 * 1024 * 1024

function chunkURL(it: UploadItem) {
  return '/files/chunk?' + new URLSearchParams({ id: it.token, path: it.dir, name: it.file.name, size: String(it.file.size) })
}

function discard(it: UploadItem) {
  if (it.file.size > chunkSize) void api.post(chunkURL(it) + '&op=cancel').catch(() => undefined)
}

async function sendFile(it: UploadItem, progress: (loaded: number) => void) {
  const { signal } = it.ctrl
  if (it.file.size <= chunkSize) {
    const form = new FormData()
    form.append('file', it.file, it.file.name)
    const result = await upload<{ files: { path: string }[] }>('/files/upload?path=' + enc(it.dir), form, progress, signal)
    return result.files[0]?.path ?? ''
  }
  type Part = { offset: number; path?: string }
  const url = chunkURL(it)
  let part = await api.post<Part>(url + '&op=status')
  progress(part.offset)
  while (part.offset < it.file.size) {
    const start = part.offset
    const blob = it.file.slice(start, start + chunkSize, 'application/octet-stream')
    part = await upload<Part>(url + '&offset=' + start, blob, (n) => progress(start + n), signal)
    if (part.offset !== start + blob.size) throw new Error('Ungültiger Upload-Stand.')
  }
  if (!part.path) throw new Error('Datei noch nicht bestätigt.')
  return part.path
}

type UploadState = 'paused' | 'wait' | 'run' | 'done' | 'error' | 'canceled'

type UploadItem = {
  token: string
  id: number
  dir: string
  file: File
  loaded: number
  state: UploadState
  error?: string
  savedAs?: string
  ctrl: AbortController
}

type Uploads = ReturnType<typeof useUploads>

// Nach dem Abmelden darf nichts unter dem nächsten Konto weiterladen.
function uploadControl() {
  const ctrl = new AbortController()
  sessionEnd().addEventListener('abort', () => ctrl.abort('session'), { once: true, signal: ctrl.signal })
  return ctrl
}

function useUploads(onUploaded: (dir: string) => void) {
  const [items, setItems] = useState<UploadItem[]>([])
  const pending = useRef<UploadItem[]>([])
  const running = useRef(false)
  const seq = useRef(0)
  const done = useRef(onUploaded)
  useEffect(() => {
    done.current = onUploaded
  })

  const update = (id: number, patch: Partial<UploadItem>) => setItems((xs) => xs.map((x) => (x.id === id ? { ...x, ...patch } : x)))

  const pump = async () => {
    if (running.current) return
    running.current = true
    try {
      for (let it = pending.current.shift(); it; it = pending.current.shift()) {
        if (it.ctrl.signal.aborted) continue
        const id = it.id
        update(id, { state: 'run' })
        try {
          const saved = await sendFile(it, (loaded) => update(id, { loaded }))
          const savedName = saved.slice(saved.lastIndexOf('/') + 1)
          update(id, { state: 'done', loaded: it.file.size, savedAs: savedName && savedName !== it.file.name ? savedName : undefined })
          done.current(it.dir)
        } catch (e) {
          if (it.ctrl.signal.aborted) {
            const { reason } = it.ctrl.signal
            const paused = reason === 'pause'
            if (!paused && reason !== 'session') discard(it)
            update(id, { state: paused ? 'paused' : 'canceled' })
          } else update(id, { state: 'error', error: errorText(e) })
        }
      }
    } finally {
      running.current = false
    }
  }

  const add = (dir: string, files: File[]) => {
    if (!dir || files.length === 0) return
    const fresh: UploadItem[] = files.map((file) => ({
      id: ++seq.current,
      token: Array.from(crypto.getRandomValues(new Uint8Array(16)), (x) => x.toString(16).padStart(2, '0')).join(''),
      dir,
      file,
      loaded: 0,
      state: 'wait',
      ctrl: uploadControl(),
    }))
    pending.current.push(...fresh)
    setItems((xs) => [...xs, ...fresh])
    void pump()
  }

  const cancel = (it: UploadItem) => {
    it.ctrl.abort()
    if (it.state !== 'run') {
      discard(it)
      update(it.id, { state: 'canceled', error: undefined })
    }
  }

  const resume = (it: UploadItem) => {
    const fresh: UploadItem = { ...it, state: 'wait', error: undefined, ctrl: uploadControl() }
    pending.current.push(fresh)
    update(it.id, fresh)
    void pump()
  }

  const clear = () => {
    for (const it of items) if (it.state === 'error') discard(it)
    setItems([])
  }

  const busy = items.some((x) => x.state === 'wait' || x.state === 'run' || x.state === 'paused')
  useEffect(() => {
    if (!busy) return
    const warn = (e: BeforeUnloadEvent) => e.preventDefault()
    window.addEventListener('beforeunload', warn)
    return () => window.removeEventListener('beforeunload', warn)
  }, [busy])

  return { items, add, cancel, resume, clear, busy }
}

// UploadList schwebt unten rechts über dem Inhalt.
function UploadList({ uploads, cur }: { uploads: Uploads; cur: string }) {
  const { t, lang } = usePrefs()
  if (uploads.items.length === 0) return null
  const status = (it: UploadItem): ReactNode => {
    switch (it.state) {
      case 'paused':
        return t('Pausiert', 'Paused')
      case 'wait':
        return t('Wartet', 'Waiting')
      case 'run':
        return `${bytes(it.loaded, lang)} / ${bytes(it.file.size, lang)}`
      case 'done':
        return <span className="text-emerald-700 dark:text-emerald-300">{t('Fertig', 'Done')}</span>
      case 'canceled':
        return t('Abgebrochen', 'Canceled')
      case 'error':
        return <span className="text-red-700 dark:text-red-300">{t('Fehler', 'Failed')}</span>
    }
  }
  return (
    <section
      aria-label={t('Hochladen', 'Uploads')}
      className="glass-strong absolute right-3 bottom-3 left-3 z-20 max-h-[60%] animate-fade-in overflow-hidden rounded-xl ring-1 ring-stone-200 sm:left-auto sm:w-96 dark:ring-ora-purple/30"
    >
      <div className="ora-fill-3 h-0.5" aria-hidden="true" />
      <div className="flex items-center justify-between gap-3 px-4 pt-3 pb-2">
        <h2 className="flex items-center gap-2 text-sm font-semibold">
          <Icon name="upload" className="size-4 text-brand-600 dark:text-brand-400" />
          {t('Hochladen', 'Uploads')}
        </h2>
        {!uploads.busy && <IconButton icon="x" label={t('Liste schließen', 'Close list')} onClick={uploads.clear} />}
      </div>
      <ul className="scroll-thin max-h-64 space-y-3 overflow-y-auto px-4 pb-4" aria-live="polite">
        {uploads.items.map((it) => (
          <li key={it.id} className="flex items-center gap-3">
            <Icon name="file" className={cx('size-5 shrink-0', kindTone[kindOf(extOf(it.file.name))].icon)} />
            <div className="min-w-0 flex-1">
              <div className="flex items-baseline justify-between gap-3 text-sm">
                <span className="truncate">{it.file.name}</span>
                <span className="shrink-0 text-xs text-stone-500 tabular-nums">{status(it)}</span>
              </div>
              {(it.state === 'run' || it.state === 'wait') && (
                <progress className="bar mt-1.5" value={it.loaded} max={Math.max(it.file.size, 1)} aria-label={it.file.name} />
              )}
              {it.dir !== cur && <p className="truncate text-xs text-stone-500">{t(`nach ${it.dir}`, `to ${it.dir}`)}</p>}
              {it.savedAs && (
                <p className="truncate text-xs text-stone-500">
                  {t(`Gespeichert als „${it.savedAs}“ (Name war schon vergeben)`, `Saved as “${it.savedAs}” (name was taken)`)}
                </p>
              )}
              {it.state === 'paused' && (
                <p className="text-xs">{t('Bis zu 30 Minuten fortsetzbar. Fenster offen lassen.', 'Resume within 30 minutes. Keep this window open.')}</p>
              )}
              {it.error && <p className="text-xs text-red-700 dark:text-red-300">{it.error}</p>}
            </div>
            {it.file.size > chunkSize && it.state === 'run' && (
              <Button size="sm" onClick={() => it.ctrl.abort('pause')}>
                {t('Pause', 'Pause')}
              </Button>
            )}
            {(it.state === 'paused' || (it.file.size > chunkSize && it.state === 'error')) && (
              <IconButton icon="play" label={t('Fortsetzen', 'Resume')} onClick={() => uploads.resume(it)} />
            )}
            {(it.state === 'run' || it.state === 'wait' || it.state === 'paused') && (
              <IconButton icon="x" label={t(`„${it.file.name}“ abbrechen`, `Cancel “${it.file.name}”`)} onClick={() => uploads.cancel(it)} />
            )}
          </li>
        ))}
      </ul>
    </section>
  )
}
