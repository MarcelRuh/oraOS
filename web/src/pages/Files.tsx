// Dateien: Ordner auf der Systemplatte und den Speicherbereichen durchsuchen,
// hoch- und herunterladen, Ordner anlegen, umbenennen, löschen. Nur für Admins.
// Was oraOS selbst verwaltet (Einhängepunkte, Datenordner der Apps), ist geschützt.
import { useEffect, useRef, useState, type DragEvent, type ReactNode } from 'react'
import { api, ApiError, enc, errorText, upload, type S } from '../api/client'
import { useApi } from '../lib/useApi'
import { usePrefs } from '../lib/prefs'
import { Link, navigate, useQuery } from '../lib/router'
import { bytes, dateTime } from '../lib/format'
import { Alert, Badge, Button, cx, Empty, ErrorText, IconButton, Input, Loading, Modal, PageHeader, Select, TextField } from '../components/ui'
import { Icon, type IconName } from '../components/icons'

type Entry = S['FileEntry']
type Root = S['FileRoot']
type T = (de: string, en: string) => string

const join = (dir: string, name: string) => (dir.endsWith('/') ? dir + name : dir + '/' + name)
const parentOf = (p: string) => p.slice(0, Math.max(p.lastIndexOf('/'), 1))
const hrefFor = (p: string) => '/files?path=' + enc(p)
const downloadUrl = (p: string) => '/api/v1/files/download?path=' + enc(p)

const inside = (p: string, root: string) => p === root || p.startsWith(root.endsWith('/') ? root : root + '/')

function rootFor(p: string, roots: Root[]): Root | undefined {
  let best: Root | undefined
  for (const r of roots) if (inside(p, r.path) && (!best || r.path.length > best.path.length)) best = r
  return best
}

function rootLabel(r: Root, t: T): string {
  if (r.kind === 'system') return t('Systemplatte', 'System disk')
  if (r.kind === 'legacy') return t('App-Daten (oraOS 0.3)', 'App data (oraOS 0.3)')
  return r.name
}

const rootIcon: Record<Root['kind'], IconName> = { system: 'disk', legacy: 'apps', pool: 'storage' }

const PROTECTED_HINT: [string, string] = [
  'Wird von oraOS verwaltet und kann hier nicht umbenannt oder gelöscht werden.',
  'Managed by oraOS – it cannot be renamed or deleted here.',
]

export function FilesPage() {
  const { t } = usePrefs()
  const roots = useApi<{ roots: Root[] }>('/files/roots')
  const rootList = roots.data?.roots ?? []
  const q = useQuery('path')
  const cur = q || rootList[0]?.path || ''
  const root = rootFor(cur, rootList)
  const listing = useApi<S['FileListing']>(cur ? '/files?path=' + enc(cur) : null)
  const reloadRef = useRef(listing.reload)
  useEffect(() => {
    reloadRef.current = listing.reload
  })
  const uploads = useUploads(() => void reloadRef.current())
  const [filter, setFilter] = useState({ path: '', text: '' })
  const [dialog, setDialog] = useState<Dialog | null>(null)
  const [drag, setDrag] = useState(false)
  const [note, setNote] = useState('')
  const picker = useRef<HTMLInputElement>(null)

  const text = filter.path === cur ? filter.text : ''
  const data = listing.data && !listing.error ? listing.data : undefined
  const shown = (data?.entries ?? []).filter((e) => !text || e.name.toLocaleLowerCase().includes(text.toLocaleLowerCase()))
  const atRoot = !root || cur === root.path
  const home = root?.path ?? rootList[0]?.path

  const addFiles = (files: File[], skipped = 0) => {
    setNote(skipped > 0 ? t('Ordner lassen sich nicht hochladen – nur einzelne Dateien.', 'Folders cannot be uploaded – only single files.') : '')
    uploads.add(cur, files)
  }

  const onDrop = (e: DragEvent<HTMLElement>) => {
    e.preventDefault()
    setDrag(false)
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

  return (
    <>
      <PageHeader
        title={t('Dateien', 'Files')}
        subtitle={t('Ordner durchsuchen, Dateien hoch- und herunterladen.', 'Browse folders, upload and download files.')}
        actions={
          cur &&
          !listing.error && (
            <>
              <Button icon="folderPlus" onClick={() => setDialog({ kind: 'mkdir' })}>
                {t('Neuer Ordner', 'New folder')}
              </Button>
              <Button variant="primary" icon="upload" onClick={() => picker.current?.click()}>
                {t('Hochladen', 'Upload')}
              </Button>
            </>
          )
        }
      />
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
      {roots.loading && <Loading />}
      {roots.error && <Alert tone="crit">{roots.error}</Alert>}
      {roots.data && rootList.length === 0 && (
        <Empty icon="folder" title={t('Keine Ordner verfügbar', 'No folders available')}>
          {t('Lege unter „Speicher“ einen Speicherbereich an.', 'Create a storage pool under “Storage”.')}
        </Empty>
      )}
      {rootList.length > 0 && (
        <div className="grid gap-4 lg:grid-cols-[15rem_minmax(0,1fr)]">
          <Places roots={rootList} active={root} t={t} />
          <div className="min-w-0 space-y-4">
            <Select className="lg:hidden" aria-label={t('Ort', 'Location')} value={root?.path ?? ''} onChange={(e) => navigate(hrefFor(e.target.value))}>
              {!root && <option value="">–</option>}
              {rootList.map((r) => (
                <option key={r.path} value={r.path}>
                  {rootLabel(r, t)}
                </option>
              ))}
            </Select>
            <section
              aria-label={t('Ordnerinhalt', 'Folder contents')}
              className={cx('ora-panel relative overflow-hidden rounded-lg', drag && 'ring-2 ring-brand-500')}
              onDragOver={(e) => {
                if (!cur || listing.error || !e.dataTransfer.types.includes('Files')) return
                e.preventDefault()
                e.dataTransfer.dropEffect = 'copy'
                setDrag(true)
              }}
              onDragLeave={(e) => {
                if (!e.currentTarget.contains(e.relatedTarget as Node | null)) setDrag(false)
              }}
              onDrop={onDrop}
            >
              <div className="flex flex-wrap items-center gap-2 border-b border-stone-200 px-3 py-2 dark:border-ora-purple/15">
                <IconButton icon="up" label={t('Eine Ebene höher', 'Up one level')} disabled={atRoot} onClick={() => navigate(hrefFor(parentOf(cur)))} />
                <IconButton icon="refresh" label={t('Neu laden', 'Reload')} onClick={() => void listing.reload()} />
                <Crumbs path={cur} root={root} t={t} />
                {data && data.entries.length > 0 && (
                  <div className="relative ml-auto w-full sm:w-56">
                    <Icon name="search" className="pointer-events-none absolute top-1/2 left-3 size-4 -translate-y-1/2 text-stone-400" />
                    <Input
                      type="search"
                      className="min-h-9! pl-9"
                      placeholder={t('Name filtern', 'Filter by name')}
                      aria-label={t('In diesem Ordner suchen', 'Search this folder')}
                      value={text}
                      onChange={(e) => setFilter({ path: cur, text: e.target.value })}
                    />
                  </div>
                )}
              </div>
              {listing.loading && <Loading />}
              {listing.error && (
                <div className="space-y-3 p-4">
                  <Alert tone="crit">{listing.error}</Alert>
                  {home && cur !== home && (
                    <Button size="sm" icon="back" onClick={() => navigate(hrefFor(home))}>
                      {t('Zum Anfang', 'Back to start')}
                    </Button>
                  )}
                </div>
              )}
              {data?.truncated && (
                <Alert tone="warn" className="m-3">
                  {t(
                    `Der Ordner ist sehr groß – angezeigt werden nur die ersten ${data.entries.length.toLocaleString('de-DE')} Einträge.`,
                    `This folder is very large – only the first ${data.entries.length.toLocaleString('en-US')} entries are shown.`,
                  )}
                </Alert>
              )}
              {data && data.entries.length === 0 && (
                <div className="p-4">
                  <Empty icon="folder" title={t('Dieser Ordner ist leer', 'This folder is empty')}>
                    {t('Ziehe Dateien hierher oder nutze „Hochladen“.', 'Drop files here or use “Upload”.')}
                  </Empty>
                </div>
              )}
              {data && data.entries.length > 0 && shown.length === 0 && <p className="px-4 py-8 text-center text-sm text-stone-500">{t('Nichts gefunden.', 'Nothing found.')}</p>}
              {data && shown.length > 0 && <EntryTable dir={data.path} entries={shown} onDialog={setDialog} />}
              {drag && (
                <div className="pointer-events-none absolute inset-0 flex items-center justify-center bg-white/75 backdrop-blur-sm dark:bg-ink/80">
                  <p className="flex items-center gap-2 text-lg font-semibold text-brand-600 dark:text-brand-400">
                    <Icon name="upload" className="size-6" />
                    {t('Loslassen zum Hochladen', 'Drop to upload')}
                  </p>
                </div>
              )}
            </section>
            {note && <Alert tone="warn">{note}</Alert>}
            <UploadList uploads={uploads} cur={cur} />
          </div>
        </div>
      )}
      {dialog?.kind === 'mkdir' && <NameDialog mode="mkdir" dir={cur} onClose={() => setDialog(null)} onDone={() => void listing.reload()} />}
      {dialog?.kind === 'rename' && <NameDialog mode="rename" dir={cur} entry={dialog.entry} onClose={() => setDialog(null)} onDone={() => void listing.reload()} />}
      {dialog?.kind === 'delete' && <DeleteDialog dir={cur} entry={dialog.entry} onClose={() => setDialog(null)} onDone={() => void listing.reload()} />}
    </>
  )
}

type Dialog = { kind: 'mkdir' } | { kind: 'rename'; entry: Entry } | { kind: 'delete'; entry: Entry }

function Places({ roots, active, t }: { roots: Root[]; active: Root | undefined; t: T }) {
  return (
    <nav aria-label={t('Orte', 'Locations')} className="ora-panel hidden self-start rounded-lg p-2 lg:block">
      <p className="px-3 pt-2 pb-1 text-xs font-semibold tracking-wide text-stone-500 uppercase">{t('Orte', 'Locations')}</p>
      <ul className="space-y-0.5">
        {roots.map((r) => {
          const on = active?.path === r.path
          return (
            <li key={r.path}>
              <Link
                to={hrefFor(r.path)}
                aria-current={on ? 'page' : undefined}
                className={cx(
                  'flex min-h-10 items-center gap-3 rounded-md px-3 text-sm',
                  on ? 'bg-brand-500/10 font-semibold text-brand-700 dark:bg-ora-purple/20 dark:text-white' : 'text-stone-700 hover:bg-stone-200/70 dark:text-stone-300 dark:hover:bg-ora-purple/12',
                )}
              >
                <Icon name={rootIcon[r.kind]} className={cx('size-5 shrink-0', on && 'text-brand-600 dark:text-brand-400')} />
                <span className="min-w-0 truncate">{rootLabel(r, t)}</span>
              </Link>
            </li>
          )
        })}
      </ul>
    </nav>
  )
}

function Crumbs({ path, root, t }: { path: string; root: Root | undefined; t: T }) {
  if (!root) return <span className="truncate font-mono text-sm">{path}</span>
  const parts = path.slice(root.path.length).split('/').filter(Boolean)
  const items = [{ label: rootLabel(root, t), to: root.path }, ...parts.map((p, i) => ({ label: p, to: join(root.path, parts.slice(0, i + 1).join('/')) }))]
  return (
    <nav aria-label={t('Pfad', 'Path')} className="min-w-0 flex-1">
      <ol className="flex flex-wrap items-center gap-0.5 text-sm">
        {items.map((it, i) => {
          const last = i === items.length - 1
          return (
            <li key={it.to} className="flex min-w-0 items-center gap-0.5">
              {i > 0 && <Icon name="chevron" className="size-4 shrink-0 text-stone-400" />}
              {last ? (
                <span aria-current="page" className="truncate px-1.5 py-1 font-semibold">
                  {it.label}
                </span>
              ) : (
                <Link to={hrefFor(it.to)} className="truncate rounded-sm px-1.5 py-1 text-stone-600 hover:bg-stone-200/70 hover:text-brand-600 dark:text-stone-400 dark:hover:bg-ora-purple/12 dark:hover:text-brand-400">
                  {it.label}
                </Link>
              )}
            </li>
          )
        })}
      </ol>
    </nav>
  )
}

const iconLink =
  'ora-press inline-flex size-10 items-center justify-center rounded-md text-stone-600 hover:bg-stone-200/70 hover:text-brand-600 dark:text-stone-300 dark:hover:bg-ora-purple/12 dark:hover:text-brand-400'

function EntryTable({ dir, entries, onDialog }: { dir: string; entries: Entry[]; onDialog: (d: Dialog) => void }) {
  const { t, lang } = usePrefs()
  return (
    <table className="w-full text-sm">
      <thead className="sr-only sm:not-sr-only">
        <tr className="text-left text-xs font-semibold tracking-wide text-stone-500 uppercase">
          <th scope="col" className="py-2 pr-3 pl-4">
            {t('Name', 'Name')}
          </th>
          <th scope="col" className="hidden px-3 py-2 text-right sm:table-cell">
            {t('Größe', 'Size')}
          </th>
          <th scope="col" className="hidden px-3 py-2 md:table-cell">
            {t('Geändert', 'Modified')}
          </th>
          <th scope="col" className="py-2 pr-3 pl-3 text-right">
            <span className="sr-only">{t('Aktionen', 'Actions')}</span>
          </th>
        </tr>
      </thead>
      <tbody>
        {entries.map((e) => {
          const p = join(dir, e.name)
          const size = e.kind === 'file' ? bytes(e.size, lang) : ''
          const when = dateTime(e.modifiedAt, lang)
          const kindText = e.kind === 'dir' ? t('Ordner', 'Folder') : e.kind === 'file' ? t('Datei', 'File') : t('Sonderdatei', 'Special file')
          return (
            <tr key={e.name} className="border-t border-stone-200/80 hover:bg-stone-100/70 dark:border-ora-purple/10 dark:hover:bg-ora-purple/[0.06]">
              <td className="w-full max-w-0 py-1.5 pr-3 pl-4">
                <div className="flex min-w-0 items-center gap-3">
                  <Icon
                    name={e.kind === 'dir' ? 'folder' : 'file'}
                    aria-label={kindText}
                    role="img"
                    aria-hidden={undefined}
                    className={cx('size-5 shrink-0', e.kind === 'dir' ? 'text-amber-500 dark:text-amber-300' : e.kind === 'file' ? 'text-ora-purple dark:text-[#a98bff]' : 'text-stone-400')}
                  />
                  <div className="min-w-0">
                    <div className="flex min-w-0 items-center gap-2">
                      {e.kind === 'dir' ? (
                        <Link to={hrefFor(p)} className="truncate font-medium hover:text-brand-600 hover:underline dark:hover:text-brand-400">
                          {e.name}
                        </Link>
                      ) : e.kind === 'file' ? (
                        <a href={downloadUrl(p)} download={e.name} className="truncate hover:text-brand-600 hover:underline dark:hover:text-brand-400">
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
                <div className="inline-flex">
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
      title={mode === 'mkdir' ? t('Neuer Ordner', 'New folder') : t(`„${entry?.name ?? ''}“ umbenennen`, `Rename “${entry?.name ?? ''}”`)}
      footer={
        <>
          <Button onClick={onClose}>{t('Abbrechen', 'Cancel')}</Button>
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
        <TextField label={t('Name', 'Name')} value={name} onChange={(e) => setName(e.target.value)} error={bad} autoFocus required maxLength={255} autoComplete="off" spellCheck={false} />
      </form>
      <ErrorText error={err} />
    </Modal>
  )
}

function DeleteDialog({ dir, entry, onClose, onDone }: { dir: string; entry: Entry; onClose: () => void; onDone: () => void }) {
  const { t } = usePrefs()
  const [busy, setBusy] = useState(false)
  const [err, setErr] = useState('')
  const run = async () => {
    setBusy(true)
    setErr('')
    try {
      await api.post('/files/delete', { path: join(dir, entry.name) })
      onDone()
      onClose()
    } catch (e) {
      setErr(errorText(e))
    } finally {
      setBusy(false)
    }
  }
  const what = entry.link
    ? t('Nur die Verknüpfung wird entfernt, das Ziel bleibt erhalten.', 'Only the link is removed, its target is kept.')
    : entry.kind === 'dir'
      ? t('Der Ordner und alles, was darin liegt, wird endgültig gelöscht.', 'The folder and everything in it will be deleted permanently.')
      : t('Die Datei wird endgültig gelöscht.', 'The file will be deleted permanently.')
  return (
    <Modal
      open
      onClose={onClose}
      title={t(`„${entry.name}“ löschen?`, `Delete “${entry.name}”?`)}
      footer={
        <>
          <Button onClick={onClose}>{t('Abbrechen', 'Cancel')}</Button>
          <Button variant="danger" icon="trash" busy={busy} onClick={() => void run()}>
            {t('Löschen', 'Delete')}
          </Button>
        </>
      }
    >
      <p>{what}</p>
      {!entry.link && <p className="text-sm text-stone-600 dark:text-stone-400">{t('Es gibt keinen Papierkorb. Wiederherstellen geht nur aus einem Sicherungspunkt.', 'There is no recycle bin. Restoring is only possible from a snapshot.')}</p>}
      <ErrorText error={err} />
    </Modal>
  )
}

// --- Hochladen: eine Datei pro Anfrage, nacheinander, mit Fortschritt ---

type UploadState = 'wait' | 'run' | 'done' | 'error' | 'canceled'

type UploadItem = {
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

function useUploads(onUploaded: () => void) {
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
        const form = new FormData()
        form.append('file', it.file, it.file.name)
        try {
          const r = await upload<{ files: { path: string; size: number }[] }>('/files/upload?path=' + enc(it.dir), form, (loaded) => update(id, { loaded }), it.ctrl.signal)
          const saved = r.files[0]?.path ?? ''
          const savedName = saved.slice(saved.lastIndexOf('/') + 1)
          update(id, { state: 'done', loaded: it.file.size, savedAs: savedName && savedName !== it.file.name ? savedName : undefined })
          done.current()
        } catch (e) {
          if (e instanceof ApiError && e.code === 'aborted') update(id, { state: 'canceled' })
          else update(id, { state: 'error', error: errorText(e) })
        }
      }
    } finally {
      running.current = false
    }
  }

  const add = (dir: string, files: File[]) => {
    if (!dir || files.length === 0) return
    const fresh: UploadItem[] = files.map((file) => ({ id: ++seq.current, dir, file, loaded: 0, state: 'wait', ctrl: new AbortController() }))
    pending.current.push(...fresh)
    setItems((xs) => [...xs, ...fresh])
    void pump()
  }

  const cancel = (it: UploadItem) => {
    it.ctrl.abort()
    if (it.state === 'wait') update(it.id, { state: 'canceled' })
  }

  const clear = () => setItems((xs) => xs.filter((x) => x.state === 'wait' || x.state === 'run'))

  const busy = items.some((x) => x.state === 'wait' || x.state === 'run')
  useEffect(() => {
    if (!busy) return
    const warn = (e: BeforeUnloadEvent) => e.preventDefault()
    window.addEventListener('beforeunload', warn)
    return () => window.removeEventListener('beforeunload', warn)
  }, [busy])

  return { items, add, cancel, clear, busy }
}

function UploadList({ uploads, cur }: { uploads: Uploads; cur: string }) {
  const { t, lang } = usePrefs()
  if (uploads.items.length === 0) return null
  const status = (it: UploadItem): ReactNode => {
    switch (it.state) {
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
    <section aria-label={t('Hochladen', 'Uploads')} className="ora-panel rounded-lg p-4">
      <div className="mb-3 flex items-center justify-between gap-3">
        <h2 className="flex items-center gap-2 text-sm font-semibold">
          <Icon name="upload" className="size-4 text-brand-600 dark:text-brand-400" />
          {t('Hochladen', 'Uploads')}
        </h2>
        {!uploads.busy && (
          <Button size="sm" variant="ghost" onClick={uploads.clear}>
            {t('Liste leeren', 'Clear list')}
          </Button>
        )}
      </div>
      <ul className="space-y-3" aria-live="polite">
        {uploads.items.map((it) => (
          <li key={it.id} className="flex items-center gap-3">
            <Icon name="file" className="size-5 shrink-0 text-stone-400" />
            <div className="min-w-0 flex-1">
              <div className="flex items-baseline justify-between gap-3 text-sm">
                <span className="truncate">{it.file.name}</span>
                <span className="shrink-0 text-xs text-stone-500 tabular-nums">{status(it)}</span>
              </div>
              {(it.state === 'run' || it.state === 'wait') && <progress className="bar mt-1.5" value={it.loaded} max={Math.max(it.file.size, 1)} aria-label={it.file.name} />}
              {it.dir !== cur && <p className="truncate text-xs text-stone-500">{t(`nach ${it.dir}`, `to ${it.dir}`)}</p>}
              {it.savedAs && <p className="truncate text-xs text-stone-500">{t(`Gespeichert als „${it.savedAs}“ (Name war schon vergeben)`, `Saved as “${it.savedAs}” (name was taken)`)}</p>}
              {it.error && <p className="text-xs text-red-700 dark:text-red-300">{it.error}</p>}
            </div>
            {(it.state === 'run' || it.state === 'wait') && <IconButton icon="x" label={t(`„${it.file.name}“ abbrechen`, `Cancel “${it.file.name}”`)} onClick={() => uploads.cancel(it)} />}
          </li>
        ))}
      </ul>
    </section>
  )
}
