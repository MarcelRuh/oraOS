// Dateien: Ordner auf der Systemplatte und den Speicherbereichen durchsuchen,
// hoch- und herunterladen, Ordner anlegen, umbenennen, in den Papierkorb legen.
// Nur für Admins. Was oraOS selbst verwaltet (Einhängepunkte, Datenordner der
// Apps), ist geschützt. Aufbau: Seitenleiste (Orte), Kopfzeile, Inhalt, Fußzeile.
// Vorschau, Freigabelinks und frühere Versionen liegen in files/.
import { useContext, useEffect, useEffectEvent, useId, useImperativeHandle, useLayoutEffect, type Ref, useMemo, useRef, useState, type DragEvent, type ReactNode, type RefObject } from 'react'
import { api, ApiError, enc, errorText, sessionEnd, upload, type S } from '../api/client'
import { isAutoEco } from '../lib/eco'
import { useEnergy } from '../lib/liveStats'
import { Transfers, UploadActivity, WindowActive } from '../lib/windowActive'
import { transferStatus } from '../lib/activity'
import { downloadText } from '../lib/download'
import { useEvents } from '../lib/events'
import { jobPace, speedMeter, uploadBytes, uploadPace, useJobRates } from '../lib/transfers'
import { useApi, useInterval, type Loaded } from '../lib/useApi'
import { playMotion, useMarkerMotion } from '../lib/motion'
import { usePrefs, type Theme } from '../lib/prefs'
import { Link, LocalNavigation, navigate, useQuery } from '../lib/router'
import { bytes, dateTime } from '../lib/format'
import { Alert, Badge, Button, cx, Empty, ErrorText, IconButton, Input, Loading, Modal, Spinner, TextField, Toggle } from '../components/ui'
import { Icon, type IconName } from '../components/icons'
import { CopyCancel } from '../components/CopyCancel'
import { CountChip, NavButton, NavGroup, NavItem, SplitLayout } from '../components/SideNav'
import { canCopy, clipKey } from '../lib/fileClipboard'
import { canCancelCopy, copyCounts, copyPercent, copyWatch, IDLE, type CopyEnd, type CopyState, type CopyWatch, type PasteAnswer, type PasteQuestion } from '../lib/fileCopy'
import { baseName, dataDriveName, driveOf, favLook, favPlace, fileDrives, join, parentOf, placeName, rootFor, rootIcon, usbRoots, type Drive, type Fav, type Root, type RootsResponse } from '../lib/fileRoots'
import { PreviewDialog } from './files/Preview'
import { LinksDialog, ShareLinkDialog } from './files/ShareLinks'
import { ToolsDialog } from './files/Tools'
import { VersionsDialog } from './files/Versions'
import { useEntrySelection, type EntryBindings } from './files/useEntrySelection'
import './files-motion.css'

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

const param = (href: string, name: string) => new URLSearchParams(href.split('?')[1]).get(name) ?? ''
const tabPath = (href: string) => param(href, 'path')

// Eine Platte mit mehreren Ordnern hat eine eigene Übersicht. Ihre Adresse nennt den
// letzten davon: Er bleibt, auch wenn /DATA umzieht.
const driveHref = ({ folders }: Drive) => (folders.length > 1 ? '/files?drive=' + enc(folders[folders.length - 1].path) : hrefFor(folders[0].path))
const driveSpace = ({ folders }: Drive) => folders.find((r) => r.totalBytes > 0)

// firstHref: womit „Dateien“ beginnt. Nie auf einem Laufwerk, das jederzeit verschwinden kann.
function firstHref(roots: Root[], drives: Drive[]) {
  const drive = drives.find((d) => d.kind !== 'usb')
  const other = roots.find((r) => r.kind !== 'usb')
  return drive ? driveHref(drive) : other ? hrefFor(other.path) : ''
}

// locate: was eine Adresse zeigt – einen echten Ordner oder die Übersicht einer Platte.
// Die Übersicht hat keinen Pfad, also gibt es dort auch nichts zu lesen oder zu schreiben.
function locate(href: string, roots: Root[], drives: Drive[]): { path: string; overview?: Drive } {
  if (href === TRASH_HREF) return { path: '' }
  const to = tabPath(href) || param(href, 'drive') ? href : firstHref(roots, drives)
  const wanted = param(to, 'drive')
  if (!wanted) return { path: tabPath(to) }
  const drive = driveOf(wanted, drives)
  if (drive && drive.folders.length > 1) return { path: '', overview: drive }
  // Fehlt die Platte, sagt es ihr Ordner. Eine andere tritt nie an ihre Stelle.
  return { path: roots.length ? wanted : '' }
}

// Hauptordner samt eingehängter USB-Laufwerke, einmal für alle Tabs. Sie kommen und
// gehen ohne Meldung des Servers, deshalb fragt ein sichtbares Fenster regelmäßig nach.
const ROOTS = '/files/roots?usb=1'
const USB_POLL_MS = 15_000
const usbState = (roots: Root[]) => usbRoots(roots).map((r) => [r.path, r.name, r.availableBytes].join('\n')).join('\n')

function useRoots() {
  const roots = useApi<RootsResponse>(ROOTS)
  const { data, error, reload } = roots
  const asking = useRef(false)
  useInterval(() => {
    // Nach einem Fehler fehlt der Vergleich, dann gilt nur die ganze Liste.
    if (error) return reload()
    if (asking.current || !data) return
    asking.current = true
    api
      .get<RootsResponse>('/files/roots?usb=only')
      .then((now) => {
        // Nur Neues zeichnet die Listen neu.
        if (usbState(now.roots) !== usbState(data.roots)) void reload()
      })
      .catch(() => {}) // die nächste Runde versucht es wieder
      .finally(() => {
        asking.current = false
      })
  }, USB_POLL_MS, useContext(WindowActive))
  useEvents(['ws.reconnected'], () => void reload())
  useEffect(() => {
    const changed = () => void reload()
    document.addEventListener('oraos:drives-changed', changed)
    return () => document.removeEventListener('oraos:drives-changed', changed)
  }, [reload])
  // Ein anderer Füllstand heißt: beschrieben oder zwischendurch woanders eingesteckt.
  const known = useRef<Root[]>(undefined)
  useEffect(() => {
    if (!data) return
    const before = known.current
    const now = (known.current = usbRoots(data.roots))
    if (!before) return
    const free = new Map(before.map((r) => [r.path, r.availableBytes]))
    if (before.length !== now.length || now.some((r) => !free.has(r.path))) updatePanes()
    else for (const r of now) if (free.get(r.path) !== r.availableBytes) updatePanes(r.path)
  }, [data])
  return roots
}

export function FilesPage() {
  const { t } = usePrefs()
  const roots = useRoots()
  // Auch ein ausgeworfenes Laufwerk behält in offenen Tabs seinen Namen.
  const mounted = usbRoots(roots.data?.roots ?? [])
  const [usbSeen, setUsbSeen] = useState<Root[]>([])
  if (mounted.some((r) => !usbSeen.includes(r))) setUsbSeen([...mounted, ...usbSeen.filter((r) => !mounted.some((now) => now.path === r.path))])
  const q = useQuery('path')
  const disk = useQuery('drive')
  const href = useQuery('view') === 'trash' ? TRASH_HREF : q ? hrefFor(q) : disk ? '/files?drive=' + enc(disk) : '/files'
  const rootList = roots.data?.roots ?? []
  const drives = fileDrives(rootList, t)
  const [tabs, setTabs] = useState<FileTab[]>([{ id: 1, href }])
  const [active, setActive] = useState(1)
  const [split, setSplit] = useState(false)
  const next = useRef(2)
  const scope = useId()
  const side = split ? tabs.find((tab) => tab.id !== active)?.id : undefined
  const enqueue = useRef<Uploads['add']>(null)
  const copying = useRef<CopyWatch>(null)
  const clip = useClipboard(roots, usbSeen, copying)
  // Auch externe Links und den Verlauf des Browsers im aktiven Tab merken.
  if (tabs.some((tab) => tab.id === active && tab.href !== href)) {
    setTabs(tabs.map((tab) => (tab.id === active ? { ...tab, href } : tab)))
  }

  // Sichtbare Ansichten behalten ihren Platz, egal welcher Tab gerade aktiv ist.
  const views = tabs.filter((tab) => tab.id === active || tab.id === side).map((tab) => tab.id)
  const viewKey = views.join(' ')
  const nav = useRef<HTMLElement>(null)
  const area = useRef<HTMLDivElement>(null)
  const lastViews = useRef(viewKey)
  const refocus = useRef(false)
  useMarkerMotion(nav, String(active), '[aria-current="true"]')
  useLayoutEffect(() => {
    const before = lastViews.current.split(' ')
    lastViews.current = viewKey
    const stops = viewKey.split(' ').filter((id) => !before.includes(id)).map((id) => {
      const pane = area.current?.querySelector<HTMLElement>(`[data-pane="${id}"]`)
      return pane && playMotion(pane, 'ora-files-view', [{ opacity: 0, transform: 'translateY(6px)' }, { opacity: 1, transform: 'none' }], 180)
    })
    return () => stops.forEach((stop) => stop?.())
  }, [viewKey])
  useLayoutEffect(() => {
    const tab = nav.current?.querySelector<HTMLElement>(`[data-tab="${active}"]`)
    // Die ganze Gruppe samt Fokusring und Schließen-Schaltfläche einblenden.
    tab?.parentElement?.scrollIntoView({ block: 'nearest', inline: 'nearest' })
    // Der geschlossene Tab hatte den Fokus, er gehört jetzt dem aktiven.
    if (refocus.current) tab?.focus()
    refocus.current = false
  }, [active, tabs.length])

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
    refocus.current = true
    setTabs(rest)
  }
  // In der geteilten Ansicht gilt die Seite, in der gerade gearbeitet wird.
  const enter = (tab: FileTab) => {
    if (split && tab.id !== active) select(tab)
  }
  const local = (id: number, to: string) => {
    if (id === active || !to.startsWith('/files?')) navigate(to)
    else setTabs((all) => all.map((tab) => (tab.id === id ? { ...tab, href: to } : tab)))
  }

  const tabName = (href: string) => {
    if (href === TRASH_HREF) return t('Papierkorb', 'Trash')
    const { path, overview } = locate(href, rootList, drives)
    if (overview) return overview.label
    if (href === '/files') return t('Dateien', 'Files')
    // Der Einhängepunkt eines USB-Laufwerks endet auf eine Kennung, sein Name nicht.
    const root = [...rootList, ...usbSeen].find((r) => r.path === path)
    return root ? placeName(root, drives, t) : baseName(path) || t('Dateien', 'Files')
  }
  // Heißen zwei offene Ordner gleich, sagen ihre Tabs auch, wo sie liegen.
  const tabLabel = (tab: FileTab) => {
    const label = tabName(tab.href)
    const home = (href: string) => rootFor(tabPath(href), [...rootList, ...usbSeen])
    const root = home(tab.href)
    if (!root || root.path === tabPath(tab.href)) return label
    const twin = tabs.some((peer) => tabName(peer.href) === label && home(peer.href)?.path !== root.path)
    return twin ? `${placeName(root, drives, t)} · ${label}` : label
  }

  return (
    <div data-files className="@container/files relative flex min-h-0 min-w-0 flex-1 flex-col">
      <div className="flex items-center gap-1 border-b border-stone-200/80 px-2 py-1 dark:border-ora-purple/15">
        {split && (
          // Schmal ist nur eine Seite zu sehen, dafür in voller Größe. Hier geht es zur anderen.
          <div role="group" aria-label={t('Seite wählen', 'Choose side')} className="flex min-w-0 flex-1 gap-0.5 rounded-lg bg-stone-200/80 p-0.5 @3xl/files:hidden dark:bg-white/[0.06]">
            {tabs.filter((tab) => views.includes(tab.id)).map((tab) => (
              <button
                key={tab.id}
                type="button"
                aria-pressed={tab.id === active}
                aria-controls={`${scope}-pane-${tab.id}`}
                className="ora-press flex min-h-11 min-w-0 flex-1 items-center justify-center gap-2 rounded-md px-2 text-sm font-medium text-stone-700 focus-visible:outline-2 focus-visible:outline-brand-500 aria-pressed:bg-white aria-pressed:font-semibold aria-pressed:text-stone-900 aria-pressed:shadow-sm dark:text-stone-300 dark:aria-pressed:bg-ora-purple/45 dark:aria-pressed:text-white"
                onClick={() => enter(tab)}
              >
                <Icon name={tab.href === TRASH_HREF ? 'trash' : 'folder'} className="size-4 shrink-0" />
                <span className="truncate">{tabLabel(tab)}</span>
              </button>
            ))}
          </div>
        )}
        <nav ref={nav} className={cx('scroll-thin flex min-w-0 scroll-px-1 items-center gap-1 overflow-x-auto p-1', split && '@max-3xl/files:hidden')} aria-label={t('Offene Ordner', 'Open folders')}>
          {tabs.map((tab, i) => {
            const path = tabPath(tab.href)
            const label = tabLabel(tab)
            const on = tab.id === active
            const at = split ? views.indexOf(tab.id) : -1
            return (
              <div
                key={tab.id}
                className={cx(
                  'flex max-w-full shrink-0 items-center rounded-lg transition-colors',
                  on
                    ? 'bg-white/90 text-stone-900 shadow-sm ring-1 ring-stone-200 dark:bg-white/[0.08] dark:text-white dark:ring-ora-purple/30'
                    : 'text-stone-600 hover:bg-stone-500/10 dark:text-stone-300',
                )}
              >
                <button
                  type="button"
                  id={`${scope}-tab-${tab.id}`}
                  aria-controls={`${scope}-pane-${tab.id}`}
                  data-tab={tab.id}
                  className="relative flex min-w-11 items-center justify-center gap-1.5 rounded-lg p-2 text-sm font-medium sm:gap-2 sm:px-3 pointer-coarse:min-h-11"
                  title={path || label}
                  aria-current={on ? 'true' : undefined}
                  onClick={() => select(tab)}
                >
                  <Icon name={tab.href === TRASH_HREF ? 'trash' : 'folder'} className={cx('hidden size-4 shrink-0 sm:block', on ? 'text-brand-600 dark:text-brand-300' : 'text-stone-500 dark:text-stone-400')} />
                  <span className="max-w-40 truncate">{label}</span>
                  {at >= 0 && (
                    <>
                      <span aria-hidden="true" className="flex shrink-0 gap-0.5 max-md:flex-col">
                        {views.map((id) => (
                          <span key={id} className={cx('h-2.5 w-1.5 rounded-[2px] max-md:h-1 max-md:w-3', id === tab.id ? 'bg-current' : 'bg-current opacity-25')} />
                        ))}
                      </span>
                      <span className="sr-only">{at === 0 ? t(', erste Ansicht', ', first view') : t(', zweite Ansicht', ', second view')}</span>
                    </>
                  )}
                  {on && <span data-ora-marker aria-hidden="true" className="ora-fill absolute inset-x-3 bottom-0.5 h-0.5 rounded-full" />}
                </button>
                {tabs.length > 1 && <IconButton icon="x" className="shrink-0" label={t(`Tab ${i + 1} „${label}“ schließen`, `Close tab ${i + 1} “${label}”`)} onClick={() => close(tab.id)} />}
              </div>
            )
          })}
        </nav>
        <IconButton icon="plus" label={t('Neuer Tab', 'New tab')} className={split ? '@max-3xl/files:hidden' : undefined} disabled={tabs.length >= 8} onClick={() => add(true)} />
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
      {/* Eine Meldung darunter nimmt Leiste und Fußzeile nicht den Platz, sie scrollt vorher selbst. */}
      <div className={cx('group/work relative flex flex-1 flex-col', clip.ended ? 'min-h-[min(15rem,60%)]' : 'min-h-0')}>
        <div ref={area} className="flex min-h-0 flex-1 flex-col gap-px bg-stone-200/40 @3xl/files:flex-row dark:bg-ora-purple/5">
          {tabs.map((tab) => (
            <div
              key={tab.id}
              id={`${scope}-pane-${tab.id}`}
              role={split ? 'group' : undefined}
              aria-labelledby={split ? `${scope}-tab-${tab.id}` : undefined}
              data-pane={tab.id}
              data-current={(split && active === tab.id) || undefined}
              className={cx(
                'files-pane group/pane min-h-0 min-w-0 flex-1 flex-col',
                views.includes(tab.id) ? 'flex' : 'hidden',
                split && '@max-3xl/files:not-data-current:hidden',
                views[1] === tab.id && 'border-stone-300 @3xl/files:border-l dark:border-ora-purple/30',
              )}
              onPointerDownCapture={() => enter(tab)}
              onFocusCapture={() => enter(tab)}
            >
              <LocalNavigation value={(to) => local(tab.id, to)}>
                <FilePane roots={roots} drives={drives} usbSeen={usbSeen} clip={clip} active={tab.id === active} other={split ? tabs.find((peer) => peer.id !== tab.id && views.includes(peer.id))?.href : undefined} compact={split} href={tab.href} onAdd={(dir, files) => enqueue.current?.(dir, files)} />
              </LocalNavigation>
            </div>
          ))}
        </div>
        <UploadQueue ref={enqueue} />
      </div>
      <CopyTask ref={copying} name={(dir) => tabName(hrefFor(dir))} onBusy={clip.setBusy} onEnded={clip.setEnded} onDone={() => void roots.reload()} />
    </div>
  )
}

// Fortschrittsmeldungen sollen keine großen Dateilisten neu zeichnen.
function UploadQueue({ ref }: { ref: Ref<Uploads['add']> }) {
  const { t, lang } = usePrefs()
  const uploads = useUploads(updatePanes)
  const report = useContext(UploadActivity)
  const channel = useContext(Transfers)
  // Bytes und Tempo nur im Sekundentakt: So bleibt die Anzeige lesbar und sinkt auch bei Stillstand.
  const [pace, setPace] = useState('')
  useInterval(() => {
    const live = uploads.items.some((it) => it.state === 'wait' || it.state === 'run')
    setPace(live ? uploadBytes(uploads.items, uploads.speed()) : '')
  }, 1000, uploads.items.length > 0)
  const status = transferStatus(uploads.items)
  const snapshot = status && pace ? `${status},${pace}` : status
  const measured = uploadPace(snapshot)
  useLayoutEffect(() => channel.publish(snapshot), [channel, snapshot])
  useLayoutEffect(() => () => channel.publish(''), [channel])
  const { busy } = uploads
  useLayoutEffect(() => {
    if (!busy || !report) return
    report(true)
    return () => report(false)
  }, [report, busy])
  useImperativeHandle(ref, () => uploads.add)
  return (
    <>
      <UploadList uploads={uploads} pace={measured && downloadText(measured, lang).pace} />
      <p role="status" className="sr-only">
        {uploadSummary(uploads.items, t)}
      </p>
    </>
  )
}

// Angesagt werden nur echte Zustandswechsel, nicht jedes übertragene Byte.
function uploadSummary(items: UploadItem[], t: T) {
  const n = (...states: UploadState[]) => items.filter((it) => states.includes(it.state)).length
  const files = (k: number) => (k === 1 ? t('1 Datei', '1 file') : t(`${k} Dateien`, `${k} files`))
  const [open, paused, failed, done] = [n('wait', 'run'), n('paused'), n('error'), n('done')]
  return [
    open === 1 && t('1 Datei wird übertragen', '1 file is uploading'),
    open > 1 && t('Mehrere Dateien werden übertragen', 'Several files are uploading'),
    paused > 0 && t(`${files(paused)} pausiert`, `${files(paused)} paused`),
    failed > 0 && t(`${files(failed)} fehlgeschlagen`, `${files(failed)} failed`),
    !open && done > 0 && t(`${files(done)} hochgeladen`, `${files(done)} uploaded`),
  ].filter(Boolean).join(', ')
}

/* ---------------------------------------------------------------- Zwischenablage */

const DRAG_TYPE = 'application/x-oraos-selection'
type Clip = ReturnType<typeof useClipboard>

// useClipboard gilt für alle Tabs und beide Seiten dieses Fensters.
function useClipboard(roots: Loaded<RootsResponse>, usbSeen: Root[], task: RefObject<CopyWatch | null>) {
  const [items, setItems] = useState<string[]>([])
  const [cut, setCut] = useState(false)
  const dragged = useRef<{ paths: string[]; root: string; movable: boolean } | null>(null)
  const [busy, setBusy] = useState(false)
  const [ended, setEnded] = useState(false)
  // Ausgeworfenes ist endgültig vergessen: Steckt es wieder, kann es etwas anderes sein.
  const list = roots.data?.roots
  if (list) {
    const kept = items.filter((path) => {
      const root = rootFor(path, list)
      const usb = rootFor(path, usbSeen)
      return root && (!usb || usb.path === root.path)
    })
    if (kept.length < items.length) setItems(kept)
  }
  return {
    items,
    busy,
    ended,
    setBusy,
    setEnded,
    getSource: () => dragged.current,
    setSource: (source: typeof dragged.current) => { dragged.current = source },
    paste: (dest: string, paths = items) => void task.current?.start(dest, paths),
    cut,
    moved: (paths: string[], done: number) => setItems((current) => current === paths ? current.slice(done) : current),
    copy: (paths: string[], move = false) => {
      setCut(move)
      setItems(paths)
      task.current?.dismiss()
    },
    clear: () => setItems([]),
  }
}

// CopyTask zeigt den Kopierauftrag des Servers, auch einen, der vor dem Öffnen begann.
// Wie bei UploadQueue zeichnet sein Sekundentakt keine Dateilisten neu.
function CopyTask({ ref, name, onBusy, onEnded, onDone }: {
  ref: Ref<CopyWatch>
  name: (dir: string) => string
  onBusy: (busy: boolean) => void
  onEnded: (ended: boolean) => void
  onDone: () => void
}) {
  const [state, setState] = useState<CopyState>(IDLE)
  const [watch] = useState(() => copyWatch(api, setState))
  const { live, end, sent } = state
  useImperativeHandle(ref, () => watch)
  useEffect(() => {
    watch.open()
    return watch.close
  }, [watch])
  useEvents(['job', 'ws.reconnected'], (m) => watch.event(m.type, m.data as Partial<S['Job']> | undefined))
  useInterval(() => void watch.check(), useContext(WindowActive) ? 1000 : 10_000, !!live?.job)

  const [busy, ended] = [!!live, !!end]
  useLayoutEffect(() => onBusy(busy), [onBusy, busy])
  useLayoutEffect(() => onEnded(ended), [onEnded, ended])
  const refresh = useEffectEvent(({ dest, result }: CopyEnd) => {
    if (result?.made.length) document.dispatchEvent(new CustomEvent('oraos:files-moved', { detail: { dest, name: baseName(result.made[0]) } }))
    else updatePanes(dest)
    // Ersetztes liegt jetzt im Papierkorb.
    if (result?.replaced.length) updatePanes()
    onDone()
  })
  useEffect(() => {
    if (end?.fresh) refresh(end)
  }, [end])

  const question = live?.status.question
  const reply = sent && sent.id === question?.id ? sent : undefined
  return (
    <>
      <PasteStatus state={state} name={name} onRetry={watch.start} onCancel={watch.cancel} onClose={watch.dismiss} />
      {question && <ConflictDialog key={question.id} {...question} busy={!!reply?.busy} error={reply?.error} onAnswer={(answer) => void watch.reply(answer)} />}
    </>
  )
}

const clipName = (paths: string[], t: T) => (paths.length === 1 ? t(`„${baseName(paths[0])}“`, `“${baseName(paths[0])}”`) : count(paths.length, t))

const PASTED_MS = 8000
const PASTE_LINE = 'flex min-h-12 items-center gap-3 border-t border-stone-200/80 px-4 py-1.5 text-sm dark:border-ora-purple/15'

// PasteStatus: Erfolg verschwindet von selbst, Fehler bleiben, bis jemand sie schließt.
function PasteStatus({ state: { live, end, stale }, name, onRetry, onCancel, onClose }: {
  state: CopyState
  name: (dir: string) => string
  onRetry: (dest: string, paths: string[]) => void
  onCancel: (id: string) => Promise<void>
  onClose: () => void
}) {
  const { t } = usePrefs()
  const result = end?.result
  const good = result && !result.failed.length && !result.left.length
  const close = useEffectEvent(onClose)
  useEffect(() => {
    if (!good) return
    const timer = setTimeout(() => close(), PASTED_MS)
    return () => clearTimeout(timer)
  }, [good, result])
  const dest = end ? name(end.dest) : ''
  const made = result?.made.length ?? 0
  const total = result ? made + result.skipped.length + result.stopped.length + result.failed.length + result.left.length : 0
  const renamed = result?.renamed.length === 1
    ? t(`Der Name war vergeben, die Kopie heißt „${result.renamed[0]}“.`, `The name was taken, the copy is called “${result.renamed[0]}”.`)
    : result?.renamed.length
      ? t(`${count(result.renamed.length, t)} mit neuem Namen, weil der alte vergeben war.`, `${count(result.renamed.length, t)} got a new name because the old one was taken.`)
      : ''
  const replaced = result?.replaced.length ?? 0
  const skipped = result?.skipped.length ?? 0
  const stopped = result?.stopped.length ?? 0
  const notes = [
    replaced > 0 && (replaced === 1
      ? t('1 Element ersetzt, die vorherige Version liegt im Papierkorb.', '1 item replaced, its previous version is in the trash.')
      : t(`${count(replaced, t)} ersetzt, die vorherigen Versionen liegen im Papierkorb.`, `${count(replaced, t)} replaced, their previous versions are in the trash.`)),
    renamed,
    skipped > 0 && t(`${count(skipped, t)} übersprungen.`, `${count(skipped, t)} skipped.`),
    stopped > 0 && t(`Abgebrochen, ${count(stopped, t)} nicht kopiert.`, `Cancelled, ${count(stopped, t)} not copied.`),
  ].filter((note): note is string => !!note)
  const nothing = t(`Nach „${dest}“ wurde nichts kopiert`, `Nothing was copied to “${dest}”`)
  const title = result
    ? made ? t(`${made} von ${total} Elementen nach „${dest}“ kopiert`, `Copied ${made} of ${total} items to “${dest}”`) : nothing
    : end?.id ? t(`Kopieren nach „${dest}“ wurde unterbrochen`, `Copying to “${dest}” was interrupted`)
    : end?.unsure ? t(`Unklar, ob das Kopieren nach „${dest}“ begonnen hat`, `It is unclear whether copying to “${dest}” started`)
    : t(`Kopieren nach „${dest}“ wurde nicht gestartet`, `Copying to “${dest}” did not start`)
  return (
    <div className="scroll-thin min-h-0 overflow-y-auto">
      {/* Angesagt werden Anfang und Ende, nicht jeder einzelne Eintrag. */}
      <div role="status">
        {live && (
          <p className="sr-only">
            {live.status.phase === 'stopping'
              ? t(`Kopieren nach „${name(live.status.dest)}“ wird abgebrochen`, `Cancelling copying to “${name(live.status.dest)}”`)
              : t(`Kopieren nach „${name(live.status.dest)}“ läuft`, `Copying to “${name(live.status.dest)}”`)}
          </p>
        )}
        {good && (
          <div className={PASTE_LINE}>
            {made > 0 ? <Icon name="check" className="size-5 shrink-0 text-emerald-700 dark:text-emerald-300" /> : <Icon name="info" className="size-5 shrink-0 text-stone-500 dark:text-stone-400" />}
            <div className="min-w-0 flex-1 [overflow-wrap:anywhere]">
              <p className="font-medium">{made ? t(`${count(made, t)} nach „${dest}“ kopiert`, `Copied ${count(made, t)} to “${dest}”`) : nothing}</p>
              {notes.map((note) => <p key={note} className="text-stone-600 dark:text-stone-300">{note}</p>)}
            </div>
            <IconButton icon="x" label={t('Meldung schließen', 'Dismiss message')} onClick={onClose} />
          </div>
        )}
      </div>
      {live && <CopyProgress live={live} stale={stale} dest={name(live.status.dest)} onCancel={onCancel} />}
      {end && !good && (
        <Alert tone="crit" className="mx-3 my-2" title={title}>
          {!!result?.failed.length && (
            <ul className="scroll-thin max-h-[min(8rem,15vh)] overflow-y-auto [overflow-wrap:anywhere]">
              {result.failed.map((it) => (
                <li key={it.path}>
                  <span className="line-clamp-1 font-medium break-all" title={baseName(it.path)}>{baseName(it.path)}</span>
                  {it.error || t('Ein Ordner lässt sich nicht in sich selbst kopieren.', 'A folder cannot be copied into itself.')}
                </li>
              ))}
            </ul>
          )}
          {end.error && <p>{end.error}</p>}
          {!result && end.id && <p>{t('Was bis dahin kopiert wurde, ist nicht bekannt. Bitte prüfe den Zielordner, bevor du neu kopierst.', 'It is not known what was copied until then. Please check the destination folder before copying again.')}</p>}
          {!!result?.left.length && <p>{t(`${count(result.left.length, t)} danach nicht mehr versucht.`, `${count(result.left.length, t)} not attempted after that.`)}</p>}
          {notes.map((note) => <p key={note}>{note}</p>)}
          <div className="mt-2 -ml-7 flex flex-wrap gap-2">
            {end.retry.length > 0 && <Button size="sm" disabled={!!live} onClick={() => onRetry(end.dest, end.retry)}>{t('Erneut versuchen', 'Try again')}</Button>}
            <Button size="sm" onClick={onClose}>{t('Schließen', 'Close')}</Button>
          </div>
        </Alert>
      )}
    </div>
  )
}

function CopyProgress({ live: { job, status }, stale, dest, onCancel }: {
  live: NonNullable<CopyState['live']>
  stale: boolean
  dest: string
  onCancel: (id: string) => Promise<void>
}) {
  const { t, lang } = usePrefs()
  const rates = useJobRates(useMemo(() => job && { jobs: [job] }, [job]))
  const { phase, path } = status
  const name = path && baseName(path)
  const percent = job && copyPercent(job)
  const stopping = phase === 'stopping'
  const title = stopping
    ? t(`Kopieren nach „${dest}“ wird abgebrochen`, `Cancelling copying to “${dest}”`)
    : phase === 'waiting'
      ? t(`Kopieren nach „${dest}“ wartet auf deine Entscheidung`, `Copying to “${dest}” is waiting for your decision`)
      : phase === 'scanning' || !name
        ? t(`Kopieren nach „${dest}“ wird vorbereitet`, `Preparing to copy to “${dest}”`)
        : t(`„${name}“ wird nach „${dest}“ kopiert`, `Copying “${name}” to “${dest}”`)
  const facts = [...copyCounts(status, t), job && jobPace(job, rates[job.id], lang)].filter(Boolean).join(' · ')
  const hint = stale
    ? stopping
      ? t('Keine Verbindung. Der Abbruch läuft auf dem Server weiter.', 'No connection. The server keeps cancelling without the browser.')
      : t('Keine Verbindung. Der Server kopiert ohne den Browser weiter.', 'No connection. The server keeps copying without the browser.')
    : stopping
      ? t('Die unfertige Kopie wird entfernt, der Browser kann geschlossen werden.', 'The unfinished copy is being removed, you can close the browser.')
      : job && t('Läuft auf dem Server weiter, der Browser kann geschlossen werden.', 'Runs on the server, you can close the browser.')
  return (
    <div className={PASTE_LINE}>
      {phase === 'waiting' ? <Icon name="alert" className="size-5 shrink-0 text-amber-800 dark:text-amber-300" /> : <Spinner className="size-5 shrink-0" />}
      {/* Ist es schmal, rückt der Knopf unter den Text, die Rückfrage braucht immer die ganze Zeile. */}
      <div className="flex min-w-0 flex-1 flex-wrap items-center gap-x-4 gap-y-2">
        <div className="min-w-52 flex-1 space-y-1">
          <div className="flex gap-3">
            <p className="min-w-0 flex-1 truncate" title={(!stopping && path) || undefined}>{title}</p>
            {percent !== undefined && <span className="shrink-0 tabular-nums">{percent} %</span>}
          </div>
          {/* Ohne value bewegt sich der Balken nur: Beim Vorbereiten steht der Umfang noch nicht fest. */}
          <progress className="bar block w-full" max={100} value={percent} aria-label={t('Fortschritt', 'Progress')} />
          {facts && <p className="text-xs text-stone-600 tabular-nums dark:text-stone-400">{facts}</p>}
          {hint && <p className="text-xs text-stone-600 dark:text-stone-400">{hint}</p>}
        </div>
        {job && canCancelCopy(status) && <CopyCancel key={job.id} onCancel={() => onCancel(job.id)} />}
      </div>
    </div>
  )
}

// ConflictDialog fragt vor jedem vergebenen Namen. Vorgewählt ist die Wahl, bei der nichts
// verschwindet, und erst der Knopf bestätigt: Auch ein Doppelklick ersetzt so nichts.
function ConflictDialog({ path, dest, conflict: { kind, replaceToken }, changed, more, busy, error, onAnswer }: PasteQuestion & {
  busy: boolean
  error: string | undefined
  onAnswer: (answer: PasteAnswer) => void
}) {
  const { t } = usePrefs()
  const id = useId()
  const [choice, setChoice] = useState<'keep' | 'replace' | 'skip'>('keep')
  const [all, setAll] = useState(false)
  const name = baseName(path)
  const there = kind === 'dir' ? t('Der vorhandene Ordner', 'The existing folder') : kind === 'file' ? t('Die vorhandene Datei', 'The existing file') : t('Der vorhandene Eintrag', 'The existing item')
  const same = t(`${there} bleibt unverändert.`, `${there} stays as it is.`)
  const options = [
    { value: 'keep' as const, label: t('Beide behalten', 'Keep both'), hint: `${t('Die Kopie bekommt eine Nummer im Namen.', 'The copy gets a number in its name.')} ${same}` },
    ...(replaceToken ? [{
      value: 'replace' as const,
      label: t('Ersetzen', 'Replace'),
      hint: kind === 'dir'
        ? t(`${there} kommt samt Inhalt in den Papierkorb, die Kopie tritt an seine Stelle. Die Inhalte werden nicht zusammengeführt.`, `${there} and everything in it moves to the trash and the copy takes its place. The contents are not merged.`)
        : t(`${there} kommt in den Papierkorb, die Kopie tritt an ihre Stelle.`, `${there} moves to the trash and the copy takes its place.`),
    }] : []),
    { value: 'skip' as const, label: t('Überspringen', 'Skip'), hint: `${t('Hier wird nichts kopiert.', 'Nothing is copied here.')} ${same}` },
  ]
  return (
    <Modal
      open
      onClose={() => onAnswer({ choice: 'stop' })}
      title={t(`„${name}“ gibt es schon`, `“${name}” already exists`)}
      footer={
        <>
          <Button disabled={busy} onClick={() => onAnswer({ choice: 'stop' })}>{t('Abbrechen', 'Cancel')}</Button>
          <Button variant={choice === 'replace' ? 'danger' : 'primary'} type="submit" form={id} busy={busy} disabled={busy}>{options.find((it) => it.value === choice)?.label}</Button>
        </>
      }
    >
      {changed && <Alert tone="warn">{t('Quelle oder Ziel hat sich inzwischen geändert. Bitte wähle neu.', 'The source or destination has changed. Please choose again.')}</Alert>}
      <Place label={t('Im Ordner', 'In the folder')} path={dest} />
      <form
        id={id}
        className="space-y-4"
        onSubmit={(e) => {
          e.preventDefault()
          onAnswer({ choice, all })
        }}
      >
        <fieldset className="space-y-2">
          <legend className="mb-1 text-sm font-medium">{t('Was soll passieren?', 'What should happen?')}</legend>
          {options.map((it) => (
            <label key={it.value} className="flex min-h-11 items-start gap-3 py-1 text-sm">
              <input type="radio" name={`${id}-choice`} value={it.value} className="mt-0.5 size-4 shrink-0 accent-brand-600" checked={choice === it.value} data-autofocus={it.value === 'keep' || undefined} aria-describedby={`${id}-${it.value}`} onChange={() => setChoice(it.value)} />
              <span>
                <span className="font-medium">{it.label}</span>
                <span id={`${id}-${it.value}`} className="block text-stone-600 dark:text-stone-400">{it.hint}</span>
              </span>
            </label>
          ))}
        </fieldset>
        {!replaceToken && <p className="text-sm text-stone-600 dark:text-stone-400">{t('Ersetzen ist hier nicht möglich, etwa bei geschützten Einträgen, unterschiedlichen Typen oder identischen Pfaden.', 'Replace is unavailable here. This can happen with protected items, different types or identical paths.')}</p>}
        {more > 0 && (
          <Toggle
            checked={all}
            onChange={setAll}
            label={kind === 'dir' ? t('Auch für weitere vorhandene Ordner', 'Also for other existing folders') : kind === 'file' ? t('Auch für weitere vorhandene Dateien', 'Also for other existing files') : t('Auch für weitere Einträge dieser Art', 'Also for other items of this kind')}
            hint={t(`Noch nicht geprüft: ${count(more, t)}`, `Not checked yet: ${count(more, t)}`)}
          />
        )}
        <p className="text-xs text-stone-600 dark:text-stone-400">{t('Ohne Antwort endet der Auftrag nach 30 Minuten, der Rest wird dann nicht kopiert.', 'Without an answer the task ends after 30 minutes and the rest is not copied.')}</p>
        {error && <ErrorText error={error} reveal />}
      </form>
    </Modal>
  )
}

// ClipBar steht unter dem Inhalt, damit beim Markieren nichts unter dem Zeiger verrutscht.
function ClipBar({ marking, marked, hidden, clip, canPaste, onAll, onCopy, onActions, onPaste, onUnmark, onClear, t }: {
  marking: boolean
  marked: number
  hidden: number
  clip: Clip
  canPaste: boolean
  onAll: () => void
  onActions: () => void
  onCopy: () => void
  onPaste: () => void
  onUnmark: () => void
  onClear: () => void
  t: T
}) {
  const choosing = marking || marked > 0
  if (!choosing && !clip.items.length) return null
  return (
    <div data-bar role="group" aria-label={choosing ? t('Markierung', 'Selection') : t('Zwischenablage', 'Clipboard')} className="@container/clip shrink-0 border-t border-stone-200/80 bg-brand-500/5 px-2 py-1 text-sm sm:px-3 dark:border-ora-purple/15">
      <div className="flex min-h-11 items-center gap-1.5">
        {choosing ? (
          <>
            <p className="min-w-0 flex-1 truncate pl-2 font-medium tabular-nums">
              {t(`${marked.toLocaleString('de-DE')} markiert`, `${marked.toLocaleString('en-US')} selected`)}
              {hidden > 0 && <span className="font-normal text-stone-600 dark:text-stone-400">{t(`, ${hidden} ausgeblendet`, `, ${hidden} hidden`)}</span>}
            </p>
            <Button size="sm" className="shrink-0" aria-label={t('Alle markieren', 'Select all')} onClick={onAll}>
              <span className="@md/clip:hidden">{t('Alle', 'All')}</span>
              <span className="@max-md/clip:hidden">{t('Alle markieren', 'Select all')}</span>
            </Button>
            <Button size="sm" variant="primary" icon="copy" className="shrink-0" aria-label={t('Kopieren', 'Copy')} disabled={!marked} onClick={onCopy}>
              <span className="@max-[22rem]/clip:hidden">{t('Kopieren', 'Copy')}</span>
            </Button>
            {marked > 0 && <IconButton icon="more" label={t('Aktionen für Auswahl', 'Selection actions')} aria-haspopup="dialog" onClick={onActions} />}
            <IconButton icon="x" label={t('Markierung aufheben', 'Clear selection')} onClick={onUnmark} />
          </>
        ) : (
          <>
            <Icon name="copy" className="ml-2 size-4 shrink-0 text-stone-500 dark:text-stone-400" />
            <p className="min-w-0 flex-1 truncate font-medium">
              <span className="font-normal text-stone-600 @max-md/clip:sr-only dark:text-stone-400">{clip.cut ? t('Ausgeschnitten · ', 'Cut · ') : t('Zwischenablage: ', 'Clipboard: ')}</span>
              {clipName(clip.items, t)}
            </p>
            <Button size="sm" variant="primary" className="shrink-0" busy={clip.busy} disabled={clip.busy || !canPaste} onClick={onPaste}>{clip.cut ? t('Hierher verschieben', 'Move here') : t('Hier einfügen', 'Paste here')}</Button>
            <IconButton icon="x" label={t('Zwischenablage leeren', 'Clear clipboard')} onClick={onClear} />
          </>
        )}
      </div>
    </div>
  )
}

// Tiefer hinein kommt von rechts, zurück hinauf von links, alles andere von unten.
function shift(from: string, to: string) {
  // Die Übersicht einer Platte steht für alle ihre Ordner.
  const [a, b] = [from, to].map((scene) => scene.slice(scene.indexOf('/')).split('\0').map((path) => path.replace(/\/$/, '') + '/'))
  const holds = (outer: string[], inner: string[]) => inner.length === 1 && outer.some((path) => inner[0].startsWith(path))
  if (a.join() === b.join()) return 'translateY(6px)'
  return holds(a, b) ? 'translateX(14px)' : holds(b, a) ? 'translateX(-14px)' : 'translateY(6px)'
}

// So lange blendet ein gelöschter oder wiederhergestellter Eintrag aus (files-motion.css).
const LEAVE_MS = 150

const ejectedTitle = (r: Root, t: T) => t(`USB-Laufwerk „${r.name}“ ist nicht mehr verbunden`, `USB drive “${r.name}” is no longer connected`)

function updatePanes(dir?: string) {
  document.dispatchEvent(new CustomEvent('oraos:files-changed', { detail: dir }))
}

function FilePane({ roots, drives, usbSeen, clip, active, href, compact, onAdd, other }: { roots: Loaded<RootsResponse>; drives: Drive[]; usbSeen: Root[]; clip: Clip; active: boolean; other?: string; href: string; compact: boolean; onAdd: Uploads['add'] }) {
  const { t, lang } = usePrefs()
  const goTo = useContext(LocalNavigation) ?? navigate
  const rootList = roots.data?.roots ?? []
  const favs = roots.data?.favorites ?? []
  const trashMode = href === TRASH_HREF
  const { path: cur, overview } = locate(href, rootList, drives)
  const first = firstHref(rootList, drives)
  const root = rootFor(cur, rootList)
  // Ausgeworfen: Der Ort bleibt stehen, aber ohne alten Inhalt und ohne Aktionen.
  // Steckt das Laufwerk wieder, lädt der Ordner neu.
  const usb = rootFor(cur, usbSeen)
  const ejected = roots.data && usb && root?.path !== usb.path ? usb : undefined
  const drive = ejected ?? root
  const usbPath = root?.kind === 'usb' ? root.path : ''
  const listing = useApi<S['FileListing']>(cur && !ejected ? '/files?path=' + enc(cur) : null)
  const trash = useApi<S['TrashListing']>('/files/trash')
  const reloadFiles = listing.reload
  const reloadTrash = trash.reload
  useEffect(() => {
    const changed = (event: Event) => {
      const dir = (event as CustomEvent<string>).detail
      if (!dir || dir === cur || dir === usbPath) void reloadFiles()
      if (!dir) void reloadTrash()
    }
    document.addEventListener('oraos:files-changed', changed)
    return () => document.removeEventListener('oraos:files-changed', changed)
  }, [cur, usbPath, reloadFiles, reloadTrash])
  // Während eines Ausfalls kann ein Abruf gescheitert oder eine Änderung entgangen sein.
  useEvents(['ws.reconnected'], () => {
    void reloadFiles()
    void reloadTrash()
  })
  const [filter, setFilter] = useState({ path: '', text: '' })
  const [search, setSearch] = useState(false)
  const [dialog, setDialog] = useState<Dialog | null>(null)
  const [drag, setDrag] = useState(false)
  const [note, setNote] = useState('')
  const [said, setSaid] = useState('')
  // Auswahlmodus: Ein Tipp auf einen Eintrag markiert ihn, statt ihn zu öffnen.
  const [marking, setMarking] = useState(false)
  const unmark = () => {
    selection.reset()
    setMarking(false)
  }
  // Dialoge, Hinweise und Markiertes gelten nur für den Ordner, in dem sie entstanden sind.
  const loc = trashMode ? TRASH_HREF : overview ? driveHref(overview) : cur ? hrefFor(cur) : ''
  const place = ejected ? '' : loc
  const [shownPlace, setShownPlace] = useState(place)
  const [drawer, setDrawer] = useState(false)
  const [order, setOrder] = useState<SortMode>(readOrder)
  const [view, setViewState] = useState<ViewMode>(readView)
  const [favBusy, setFavBusy] = useState('')
  const picker = useRef<HTMLInputElement>(null)
  // Ordner, für den die Dateiauswahl geöffnet wurde. Er gilt auch nach einem Wechsel.
  const target = useRef('')
  const area = useRef<HTMLElement>(null)
  const scroller = useRef<HTMLDivElement>(null)
  const lastScene = useRef('')
  const [back, setBack] = useState(false)

  // Eigener Verlauf für Zurück/Vorwärts (unabhängig von anderen Fenstern)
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
  const selection = useEntrySelection({
    scroller, entries: shown, grid: view === 'grid', marking,
    enabled: !!data && !trashMode && !dialog && !drawer,
    onActions: (entry, multiple) => setDialog(multiple ? { kind: 'selection' } : { kind: 'actions', entry }),
  })
  const { marks, mark, bindings } = selection
  if (shownPlace !== place) {
    setShownPlace(place)
    setDialog(null)
    setNote('')
    unmark()
  }
  const marked = marks.size ? entries.filter((entry) => marks.has(entry.name) && canCopy(entry)) : []
  // Was inzwischen fehlt, ist auch dann nicht mehr markiert, wenn der Name wieder auftaucht.
  if (data && marked.length !== marks.size) selection.reset(new Set(marked.map((entry) => entry.name)))
  const hidden = text ? marked.length - shown.filter((entry) => marks.has(entry.name)).length : 0
  const canChange = marked.length > 0 && !hidden && marked.every((entry) => !entry.protected)
  if (dialog?.kind === 'pasteMove' && dialog.paths !== clip.items) setDialog(null)
  const home = root ? hrefFor(root.path) : first
  const favByPath = new Map(favs.map((f) => [f.path, f]))
  const fav = favByPath.get(cur)
  // Hat die Platte mehrere Ordner, heißt jeder wie dort. Wo er liegt, sagt die Pfadleiste.
  const top = drive && cur === drive.path ? ((driveOf(cur, drives)?.folders.length ?? 0) > 1 ? baseName(cur) : placeName(drive, drives, t)) : ''
  const title = trashMode ? t('Papierkorb', 'Trash') : overview ? overview.label : top || (fav ? favPlace(fav, rootList, t).label : cur ? baseName(cur) : t('Dateien', 'Files'))
  const canWrite = !trashMode && !!data
  const aside = other && locate(other, rootList, drives).path
  const destination = aside && rootFor(aside, rootList) ? aside : undefined
  // Ein verschwundenes Ziel darf später nicht ungefragt wieder vorgeschlagen werden.
  if (dialog?.kind === 'move' && dialog.dest !== destination) setDialog(null)
  const amount = trashMode ? trash.data && count(trash.data.items.length, t) : data && count(data.entries.length, t, data.truncated)
  const usage = overview ? driveSpace(overview) : root
  const picked = dialog && 'entry' in dialog ? dialog.entry.name : ''
  // Nur ein neuer Ordner oder eine andere Darstellung bewegt sich, kein Nachladen.
  const scene = trashMode ? (trash.data ? TRASH_HREF : '') : overview ? view + ' ' + overview.folders.map((r) => r.path).join('\0') : data ? view + ' ' + data.path : ''
  useLayoutEffect(() => {
    if (!scene) return
    const from = lastScene.current
    lastScene.current = scene
    if (!from || from === scene) return
    // Der geöffnete Ordner ist mit seiner Liste verschwunden, der Fokus bleibt im Inhalt.
    if (document.activeElement === document.body) area.current?.focus({ preventScroll: true })
    if (!scroller.current) return
    return playMotion(scroller.current, 'ora-files', [{ opacity: 0, transform: shift(from, scene) }, { opacity: 1, transform: 'none' }], 190)
  }, [scene])

  // Nach „Umbenennen“ gleitet der Eintrag von seinem alten Platz an den neuen, ein neuer
  // Ordner blendet ein. Bewegt wird nur dieser eine, erst wenn die Liste ihn zeigt.
  const moving = useRef<{ dir: string; name: string; from?: DOMRect }>(undefined)
  useEffect(() => {
    const receive = (e: Event) => {
      const { dest, name } = (e as CustomEvent<{ dest: string; name: string }>).detail
      if (dest !== cur) return
      moving.current = { dir: dest, name }
      void reloadFiles()
      void roots.reload()
    }
    document.addEventListener('oraos:files-moved', receive)
    return () => document.removeEventListener('oraos:files-moved', receive)
  }, [cur, reloadFiles, roots])
  const entryEl = (name: string) => scroller.current?.querySelector<HTMLElement>(`[data-entry="${CSS.escape(name)}"]`)
  const settle = (name: string, before?: string) => {
    moving.current = { dir: cur, name, from: before ? entryEl(before)?.getBoundingClientRect() : undefined }
    setSaid(before ? t(`„${before}“ heißt jetzt „${name}“.`, `“${before}” is now called “${name}”.`) : t(`Ordner „${name}“ angelegt.`, `Folder “${name}” created.`))
    updatePanes(cur)
  }
  useLayoutEffect(() => {
    const move = moving.current
    if (!move || !data) return
    const el = move.dir === data.path ? scroller.current?.querySelector<HTMLElement>(`[data-entry="${CSS.escape(move.name)}"]`) : undefined
    if (move.dir === data.path && !el) return
    moving.current = undefined
    if (!el?.getClientRects().length) return
    el.scrollIntoView({ block: 'nearest' })
    // Der umbenannte Eintrag ist neu in der Liste, der Fokus folgt ihm.
    if (document.activeElement === document.body) el.querySelector<HTMLElement>('a, button')?.focus({ preventScroll: true })
    const to = el.getBoundingClientRect()
    const start = move.from ? { transform: `translate(${move.from.left - to.left}px, ${move.from.top - to.top}px)` } : { opacity: 0, transform: 'scale(.94)' }
    return playMotion(el, 'ora-files-moved', [start, { opacity: 1, transform: 'none' }], 260)
  }, [data])

  // Gelöschtes blendet aus, dann rückt die Liste nach. Mit neuen Daten endet das von selbst.
  const [leaving, setLeaving] = useState<{ name: string; data: typeof data }>()
  const gone = leaving && leaving.data === data ? leaving.name : ''
  const leave = (name: string, hard: boolean) => {
    setLeaving({ name, data })
    setSaid(hard ? t(`„${name}“ wurde gelöscht.`, `“${name}” has been deleted.`) : t(`„${name}“ liegt jetzt im Papierkorb.`, `“${name}” is now in the trash.`))
    setTimeout(updatePanes, LEAVE_MS)
  }

  // Ordner an die Seitenleiste „Favorisiert“ heften oder davon lösen
  const toggleFav: FavToggle = (path, on) => {
    if (favBusy) return
    setFavBusy(path)
    setNote('')
    api
      .post(on ? '/files/favorites' : '/files/favorites/remove', { path })
      .then(() => roots.reload())
      .catch((e: unknown) => {
        const name = baseName(path)
        const message = on
          ? t(`„${name}“ konnte nicht zu den Favoriten hinzugefügt werden.`, `Could not add “${name}” to favorites.`)
          : t(`„${name}“ konnte nicht aus den Favoriten entfernt werden.`, `Could not remove “${name}” from favorites.`)
        setNote(`${message} ${errorText(e)}`)
      })
      .finally(() => setFavBusy(''))
  }

  const reloadAll = () => (overview ? void roots.reload() : updatePanes())

  // Mit einem Filter kommt nur dazu, was zu sehen ist.
  const markAll = () => {
    const next = new Set([...marks, ...shown.filter(canCopy).map((entry) => entry.name)])
    selection.reset(next)
    setSaid(t(`${next.size} markiert`, `${next.size} selected`))
  }
  const copy = (list: Entry[], cut = false) => {
    const paths = list.map((entry) => join(cur, entry.name))
    clip.copy(paths, cut)
    unmark()
    if (cut) {
      setSaid(t(`${clipName(paths, t)} ausgeschnitten.`, `Cut ${clipName(paths, t)}.`))
      return
    }
    setSaid(t(`${clipName(paths, t)} kopiert. Öffne den Zielordner und füge dort ein.`, `Copied ${clipName(paths, t)}. Open the target folder and paste there.`))
  }
  const paste = (dest = cur) => {
    if (!clip.items.length || !canWrite || clip.busy) return
    if (clip.cut) setDialog({ kind: 'pasteMove', paths: clip.items, dest })
    else clip.paste(dest)
  }
  const remove = () => {
    if (!canChange) return
    setDialog(marked.length === 1 ? { kind: 'delete', entry: marked[0] } : { kind: 'trashMany', paths: marked.map((entry) => join(cur, entry.name)) })
  }
  // Der gedrückte Knopf verschwindet mit seiner Leiste, der Fokus bleibt im Inhalt.
  const settled = (run: () => void) => {
    run()
    area.current?.focus({ preventScroll: true })
  }
  const front = useContext(WindowActive)
  const onKey = useEffectEvent((e: KeyboardEvent) => {
    const key = clipKey(e)
    if (e.defaultPrevented || e.isComposing || !front || !active || trashMode || dialog || drawer || document.querySelector('dialog[open]')) return
    // Nur hier oder wenn nichts Bestimmtes den Fokus hat, sonst gehört die Taste jemand anderem.
    if (e.target instanceof HTMLElement && !e.target.contains(area.current) && !e.target.closest('[data-files]')) return
    if (!key) {
      const field = e.target instanceof HTMLElement ? e.target : null
      if (field && !field.contains(area.current) && !area.current?.contains(field)) return
      if (field?.closest('input:not([type="checkbox"]), textarea, select, [contenteditable], button:not([data-open]), a:not([data-open])')) return
      const mod = e.ctrlKey || e.metaKey
      const plain = !mod && !e.shiftKey && !e.altKey
      const focused = field?.closest<HTMLElement>('[data-entry]')?.dataset.entry
      if (e.key === 'F2' && plain && canChange && marked.length === 1) {
        setDialog({ kind: 'rename', entry: marked[0] })
      } else if (e.key === 'Delete' && plain && canChange) {
        if (!e.repeat) remove()
      } else if (mod && e.shiftKey && !e.altKey && e.key.toLowerCase() === 'n' && canWrite) {
        setDialog({ kind: 'mkdir' })
      } else if (e.altKey && !mod && !e.shiftKey && e.key === 'ArrowUp' && root && cur !== root.path) {
        goTo(hrefFor(parentOf(cur)))
      } else if (e.key === 'Enter' && plain && !field?.closest('[data-open]') && marked.length === 1 && !hidden) {
        entryEl(marked[0].name)?.querySelector<HTMLElement>('[data-open]')?.click()
      } else if ((e.key === ' ' && field?.closest('input')) || !selection.navigate(e, focused)) return
    } else if (key === 'all') {
      if (!shown.some(canCopy)) return
      markAll()
    } else if (key === 'copy' || key === 'cut') {
      // Markierter Text geht vor.
      if (!marked.length || String(document.getSelection() ?? '')) return
      if (key === 'cut' && !canChange) return
      copy(marked, key === 'cut')
    } else if (key === 'paste') {
      if (!clip.items.length || !canWrite) return
      if (!e.repeat) paste()
    } else {
      if (!marking && !marked.length) return
      unmark()
      setSaid(t('Markierung aufgehoben', 'Selection cleared'))
    }
    e.preventDefault()
  })
  useEffect(() => {
    const press = (e: KeyboardEvent) => onKey(e)
    document.addEventListener('keydown', press)
    return () => document.removeEventListener('keydown', press)
  }, [])

  const addFiles = (dir: string, files: File[], skipped = 0) => {
    setNote(skipped > 0 ? t('Ordner lassen sich nicht hochladen – nur einzelne Dateien.', 'Folders cannot be uploaded – only single files.') : '')
    onAdd(dir, files)
  }

  // Beide Ansichten teilen die Quelle. In die Browser-Zwischenablage
  // gelangen weder Pfade noch Download-Links.
  const dropTarget = useRef<HTMLElement | null>(null)
  const indicate = (next: HTMLElement | null) => {
    if (dropTarget.current === next) return
    dropTarget.current?.removeAttribute('data-drop')
    next?.setAttribute('data-drop', '')
    dropTarget.current = next
  }
  const startDrag = (e: DragEvent<HTMLElement>) => {
    const target = e.target as HTMLElement
    const name = target.closest<HTMLElement>('[data-entry]')?.dataset.entry
    const entry = shown.find((item) => item.name === name)
    const selected = entry && marks.has(entry.name)
    if (!root || !entry || !canCopy(entry) || marking || (selected && hidden) ||
        target.closest('label, input, button:not([data-open]), a:not([data-open])')) {
      e.preventDefault()
      return
    }
    if (!selected) selection.reset(new Set([entry.name]))
    const items = selected ? marked : [entry]
    const movable = items.every((item) => !item.protected)
    clip.setSource({ paths: items.map((item) => join(cur, item.name)), root: root.path, movable })
    e.dataTransfer.clearData()
    e.dataTransfer.setData(DRAG_TYPE, '1')
    e.dataTransfer.effectAllowed = movable ? 'copyMove' : 'copy'
  }
  const localDrop = (e: DragEvent<HTMLElement>) => {
    const source = clip.getSource()
    if (!source || !canWrite || !root || rootFor(source.paths[0], rootList)?.path !== source.root) return
    const row = (e.target as HTMLElement).closest<HTMLElement>('[data-entry]')
    const item = row && shown.find((entry) => entry.name === row.dataset.entry)
    if (item?.kind === 'dir' && item.link) return
    const folder = item?.kind === 'dir'
    const dest = folder ? join(cur, item.name) : cur
    if (dest === parentOf(source.paths[0]) || source.paths.some((p) => p === dest || dest.startsWith(p + '/'))) return
    const copy = e.ctrlKey || e.metaKey || !source.movable || rootFor(dest, rootList)?.path !== source.root
    if (copy && clip.busy) return
    return { dest, copy, paths: source.paths, highlight: folder ? row : e.currentTarget }
  }
  const onDrop = (e: DragEvent<HTMLElement>) => {
    e.preventDefault()
    setDrag(false)
    indicate(null)
    if (e.dataTransfer.types?.includes(DRAG_TYPE)) {
      const drop = localDrop(e)
      clip.setSource(null)
      if (drop?.copy) clip.paste(drop.dest, drop.paths)
      else if (drop) setDialog({ kind: 'dropMove', paths: drop.paths, dest: drop.dest })
      return
    }
    if (!canWrite) return
    const files: File[] = []
    let skipped = 0
    for (const it of Array.from(e.dataTransfer.items)) {
      if (it.kind !== 'file') continue
      const f = it.getAsFile()
      if (!f || it.webkitGetAsEntry?.()?.isDirectory) skipped++
      else files.push(f)
    }
    addFiles(cur, files, skipped)
  }

  const sidebar = (onNav?: () => void) => (
    <Sidebar
      roots={rootList}
      drives={drives}
      favs={favs}
      active={trashMode ? 'trash' : cur}
      open={overview ?? driveOf(root?.path, drives)}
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

  const pick = () => {
    target.current = cur
    picker.current?.click()
  }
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
          addFiles(target.current || cur, Array.from(e.target.files ?? []))
          e.target.value = ''
        }}
      />

      <div className="flex min-w-0 flex-1 flex-col">
        {/* Kopfzeile */}
        <header className="@container/bar flex shrink-0 flex-wrap items-center gap-x-1 gap-y-1 @2xl/files:gap-x-2 border-b border-stone-200/80 px-2 py-2 sm:px-3 dark:border-ora-purple/15">
          <IconButton icon="menu" label={t('Orte anzeigen', 'Show places')} className={compact ? '' : 'lg:hidden'} onClick={() => setDrawer(true)} />
          <div className="flex items-center">
            <IconButton icon="back" label={t('Zurück', 'Back')} className={trail.i <= 0 ? '@max-md/bar:hidden' : undefined} disabled={trail.i <= 0} onClick={() => go(-1)} />
            <IconButton icon="chevron" label={t('Vorwärts', 'Forward')} className="@max-md/bar:hidden" disabled={trail.i >= trail.list.length - 1} onClick={() => go(1)} />
          </div>
          {/* Platz für Titel und Anzahl reservieren, bevor die Werkzeuge in dieselbe Zeile rücken. */}
          <div className="flex min-w-0 grow basis-24 items-center gap-3 pl-1 @max-2xl/bar:flex-col @max-2xl/bar:items-start @max-2xl/bar:gap-0 @2xl/bar:basis-48">
            <h1 className="relative max-w-full truncate text-lg @max-2xl/bar:pb-0.5 @2xl/bar:-mb-1 @2xl/bar:pb-1 font-bold tracking-tight @md/bar:text-xl @2xl/bar:text-2xl">
              {title}
              {compact && (
                <span
                  aria-hidden="true"
                  className="ora-fill absolute inset-x-0 bottom-0 h-0.5 rounded-full opacity-0 group-data-current/pane:opacity-100 @max-3xl/files:hidden motion-safe:transition-opacity motion-safe:duration-150 forced-colors:border-b-2"
                />
              )}
            </h1>
            {amount && (
              <>
                <span className="shrink-0 @max-2xl/bar:hidden">
                  <CountChip>{amount}</CountChip>
                </span>
                <span className="text-xs text-stone-600 tabular-nums @2xl/bar:hidden dark:text-stone-400">{amount}</span>
              </>
            )}
          </div>
          {trashMode ? (
            <div className="ml-auto flex items-center gap-1">
              <IconButton icon="refresh" label={t('Neu laden', 'Reload')} onClick={() => void trash.reload()} />
              <Button variant="danger" size="sm" icon="trash" disabled={!trash.data || trash.data.items.length === 0} onClick={() => setDialog({ kind: 'empty' })}>
                {t('Leeren', 'Empty')}
              </Button>
            </div>
          ) : (
            // Schmal bleiben Suchen, Importieren und ein Menü mit dem Rest: eine Zeile statt zwei.
            <div className={cx('ml-auto flex items-center justify-end gap-1', search && data && '@max-2xl/bar:w-full')}>
              {cur && (
                <span className="@max-2xl/bar:hidden">
                  <StarButton on={!!fav} name={title} disabled={!data || !!favBusy} onClick={() => toggleFav(cur, !fav)} />
                </span>
              )}
              {search && data ? (
                <div className="relative min-w-0 @max-2xl/bar:flex-1 @2xl/bar:w-52">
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
                      setBack(true)
                      setSearch(false)
                    }}
                    onBlur={() => !text && setSearch(false)}
                  />
                </div>
              ) : (
                <IconButton
                  icon="search"
                  label={t('In diesem Ordner suchen', 'Search this folder')}
                  disabled={!data || data.entries.length === 0}
                  autoFocus={back}
                  onBlur={() => setBack(false)}
                  onClick={() => {
                    setBack(false)
                    setSearch(true)
                  }}
                />
              )}
              <IconButton
                icon="check"
                label={t('Markieren', 'Select')}
                aria-pressed={marking}
                className={cx('@max-sm/bar:hidden', marking && 'bg-ora-purple/10 text-brand-700! dark:text-brand-300!')}
                disabled={!marking && !entries.some(canCopy)}
                onClick={() => (marking ? unmark() : setMarking(true))}
              />
              <IconButton icon="folderPlus" label={t('Neuer Ordner', 'New folder')} className="@max-2xl/bar:hidden" disabled={!canWrite} onClick={() => setDialog({ kind: 'mkdir' })} />
              <IconButton icon="storage" label={t('Werkzeuge: Größen, Duplikate, Umbenennen', 'Tools: sizes, duplicates, rename')} className="@max-2xl/bar:hidden" disabled={!data} onClick={() => setDialog({ kind: 'tools' })} />
              <IconButton icon="refresh" label={t('Neu laden', 'Reload')} className="@max-2xl/bar:hidden" disabled={!loc} onClick={reloadAll} />
              <ViewOptions
                view={view}
                onView={setView}
                order={order}
                onOrder={setOrder}
                tools={[
                  { icon: 'check', name: marking ? t('Markierung aufheben', 'Clear selection') : t('Markieren', 'Select'), run: () => (marking ? unmark() : setMarking(true)), off: !marking && !entries.some(canCopy), className: '@sm/bar:hidden' },
                  { icon: 'folderPlus', name: t('Neuer Ordner', 'New folder'), run: () => setDialog({ kind: 'mkdir' }), off: !canWrite },
                  { icon: 'star', name: fav ? t('Aus Favoriten entfernen', 'Remove from favorites') : t('Zu Favoriten hinzufügen', 'Add to favorites'), run: () => toggleFav(cur, !fav), off: !data || !!favBusy },
                  { icon: 'storage', name: t('Werkzeuge', 'Tools'), run: () => setDialog({ kind: 'tools' }), off: !data },
                  { icon: 'refresh', name: t('Neu laden', 'Reload'), run: reloadAll, off: !loc },
                ]}
                t={t}
              />
              <span aria-hidden="true" className="mx-1 h-5 w-px bg-stone-300 @max-2xl/bar:hidden dark:bg-ora-purple/25" />
              <Button variant="primary" size="sm" icon="upload" className="shrink-0" disabled={!canWrite} onClick={pick} aria-label={t('Dateien importieren', 'Import files')}>
                <span className="@max-lg/bar:hidden">{t('Importieren', 'Import')}</span>
              </Button>
            </div>
          )}
        </header>

        {/* Inhalt */}
        <section
          ref={area}
          tabIndex={-1}
          aria-label={trashMode ? t('Papierkorb', 'Trash') : t(`Ordnerinhalt: ${title}`, `Folder contents: ${title}`)}
          className="files-area relative min-h-0 flex-1 overflow-hidden"
          onDragStart={startDrag}
          onDragEnd={() => {
            clip.setSource(null)
            indicate(null)
          }}
          onDragOver={(e) => {
            if (e.dataTransfer.types.includes(DRAG_TYPE)) {
              const drop = localDrop(e)
              indicate(drop?.highlight ?? null)
              if (drop) {
                e.preventDefault()
                e.dataTransfer.dropEffect = drop.copy ? 'copy' : 'move'
              }
              return
            }
            if (!canWrite || !e.dataTransfer.types.includes('Files')) return
            e.preventDefault()
            e.dataTransfer.dropEffect = 'copy'
            setDrag(true)
          }}
          onDragLeave={(e) => {
            if (!e.currentTarget.contains(e.relatedTarget as Node | null)) {
              indicate(null)
              setDrag(false)
            }
          }}
          onDrop={onDrop}
        >
          <p role="status" className="sr-only">
            {ejected ? ejectedTitle(ejected, t) : said}
          </p>
          <div
            key={loc}
            ref={scroller}
            className={cx('scroll-thin relative h-full overflow-y-auto', view === 'list' && shown.length > 0 && 'pointer-fine:pl-3')}
            onPointerDown={selection.pointerDown}
            onContextMenu={(e) => {
              if (!canWrite || (e.target as Element).closest('[data-entry], thead, a, button, input')) return
              e.preventDefault()
              unmark()
              setDialog({ kind: 'background' })
            }}
          >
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
                {ejected && (
                  <div className="p-4">
                    <Empty icon="disk" title={ejectedTitle(ejected, t)}>
                      <p>{t('Sobald es wieder verbunden ist, erscheint der Inhalt hier von selbst.', 'Its contents reappear here as soon as it is connected again.')}</p>
                      <div className="mt-4 flex flex-wrap justify-center gap-2">
                        {first && (
                          <Button size="sm" icon="back" onClick={() => goTo(first)}>
                            {t('Zum Anfang', 'Back to start')}
                          </Button>
                        )}
                        <Button size="sm" icon="disk" onClick={() => goTo('/storage')}>
                          {t('Speicher öffnen', 'Open storage')}
                        </Button>
                      </div>
                    </Empty>
                  </div>
                )}
                {roots.data && !first && !drive && (
                  <div className="p-4">
                    <Empty icon="folder" title={t('Keine Ordner verfügbar', 'No folders available')}>
                      {t('Lege unter „Speicher“ einen Speicherbereich an.', 'Create a storage pool under “Storage”.')}
                    </Empty>
                  </div>
                )}
                {cur && !ejected && !data && !listing.error && (
                  <div className="files-wait">
                    <Loading />
                  </div>
                )}
                {overview && <DriveFolders folders={overview.folders} view={view} />}
                {listing.error && (
                  <div className="space-y-3 p-4">
                    <Alert tone="crit">{listing.error}</Alert>
                    <Button size="sm" icon="refresh" onClick={() => void listing.reload()}>{t('Erneut versuchen', 'Try again')}</Button>
                    {home && loc !== home && (
                      <Button size="sm" icon="back" onClick={() => goTo(home)}>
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
                {data && shown.length > 0 && view === 'grid' && <EntryGrid dir={data.path} entries={shown} favs={favByPath} favBusy={favBusy} onFav={toggleFav} onDialog={setDialog} picked={picked} gone={gone} marks={marks} marking={marking} onMark={mark} bindings={bindings} />}
                {data && shown.length > 0 && view === 'list' && <EntryTable dir={data.path} entries={shown} favs={favByPath} favBusy={favBusy} onFav={toggleFav} onDialog={setDialog} picked={picked} gone={gone} marks={marks} marking={marking} onMark={mark} bindings={bindings} />}
              </>
            )}
          </div>
          {drag && (
            <div className="pointer-events-none absolute inset-2 flex flex-col items-center justify-center gap-2 rounded-xl px-4 border-2 border-dashed border-brand-500 bg-white/80 backdrop-blur-sm dark:bg-ink/80">
              <p className="flex items-center gap-2 text-lg font-semibold text-brand-600 dark:text-brand-400">
                <Icon name="upload" className="size-6" />
                {t('Loslassen zum Hochladen', 'Drop to upload')}
              </p>
              <Place label={t('Ziel:', 'Target:')} path={cur} />
            </div>
          )}

        </section>

        {!trashMode && (
          <ClipBar
            marking={marking}
            marked={marked.length}
            hidden={hidden}
            clip={clip}
            canPaste={canWrite}
            onAll={markAll}
            onCopy={() => settled(() => copy(marked))}
            onActions={() => setDialog(!hidden && marked.length === 1 ? { kind: 'actions', entry: marked[0] } : { kind: 'selection' })}
            onPaste={() => paste()}
            onUnmark={() => settled(unmark)}
            onClear={() => settled(clip.clear)}
            t={t}
          />
        )}

        {/* Fußzeile: Pfad und freier Platz */}
        <footer className="flex min-h-12 shrink-0 items-center gap-1 border-t border-stone-200/80 px-2 py-1 sm:px-3 dark:border-ora-purple/15">
          {trashMode ? (
            <p className="flex min-w-0 items-center gap-2 px-2 text-sm text-stone-600 dark:text-stone-400">
              <Icon name="trash" className="size-4 shrink-0" />
              <span className="truncate">{t('Gelöschtes bleibt hier, bis du den Papierkorb leerst.', 'Deleted items stay here until you empty the trash.')}</span>
            </p>
          ) : (
            loc && <PathBar key={loc} path={cur} root={drive} drive={overview ?? driveOf(drive?.path, drives)} t={t} />
          )}
          {usage && <UsageChip root={usage} />}
        </footer>
      </div>

      {dialog?.kind === 'selection' && (
        <Modal open onClose={closeDialog} title={t('Auswahl', 'Selection')}>
          <p className="font-semibold">{count(marked.length, t)}</p>
          <div className="-mx-2 space-y-0.5">
            <button type="button" className={actionRow} disabled={!marked.length} onClick={() => { copy(marked); closeDialog() }}>
              <Icon name="copy" className="size-5" />{t('Auswahl kopieren', 'Copy selection')}
            </button>
            <button type="button" className={actionRow} disabled={!canChange} onClick={() => { copy(marked, true); closeDialog() }}>
              <Icon name="cut" className="size-5" />{t('Ausschneiden', 'Cut')}
            </button>
            <button type="button" className={cx(actionRow, 'text-red-700! dark:text-red-300!')} disabled={!canChange} onClick={remove}>
              <Icon name="trash" className="size-5" />{t('Löschen …', 'Delete …')}
            </button>
          </div>
          {!canChange && <p className="text-sm">{hidden ? t('Die Auswahl enthält ausgeblendete Elemente. Hebe den Filter auf oder markiere neu.', 'Some selected items are hidden. Clear the filter or select again.') : t('Geschützte Einträge können nur kopiert werden.', 'Protected items can only be copied.')}</p>}
        </Modal>
      )}
      {dialog?.kind === 'background' && (
        <Modal open onClose={closeDialog} title={title}>
          <div className="-mx-2 space-y-0.5">
            <button type="button" className={actionRow} disabled={!canWrite} onClick={() => setDialog({ kind: 'mkdir' })}>
              <Icon name="folderPlus" className="size-5" />{t('Neuer Ordner', 'New folder')}
            </button>
            <button type="button" className={actionRow} disabled={!clip.items.length || clip.busy || !canWrite} onClick={() => { closeDialog(); paste() }}>
              <Icon name="copy" className="size-5" />{t('Hier einfügen', 'Paste here')}
            </button>
            <button type="button" className={actionRow} disabled={!shown.some(canCopy)} onClick={() => { markAll(); closeDialog() }}>
              <Icon name="check" className="size-5" />{t('Alle markieren', 'Select all')}
            </button>
          </div>
        </Modal>
      )}
      {(dialog?.kind === 'pasteMove' || dialog?.kind === 'dropMove' || dialog?.kind === 'trashMany') && (
        <BatchDialog paths={dialog.paths} dest={dialog.kind === 'trashMany' ? undefined : dialog.dest} roots={rootList} onClose={closeDialog} onFinish={(done, warning) => {
          const { paths } = dialog
          if (dialog.kind === 'pasteMove') clip.moved(paths, done)
          else if (parentOf(paths[0]) === cur) selection.reset(new Set(paths.slice(done).map(baseName)))
          if (warning) {
            setNote(t(`${done} von ${paths.length} erledigt. Stopp bei „${baseName(paths[done])}“. ${warning}`, `${done} of ${paths.length} completed. Stopped at “${baseName(paths[done])}”. ${warning}`))
            scroller.current?.scrollTo?.(0, 0)
          } else {
            setNote('')
            setSaid(dialog.kind !== 'trashMany' ? t('Auswahl verschoben.', 'Selection moved.') : t('Auswahl in den Papierkorb verschoben.', 'Selection moved to trash.'))
          }
          if (done) void roots.reload()
          closeDialog()
        }} />
      )}
      {dialog?.kind === 'mkdir' && <NameDialog mode="mkdir" dir={cur} onClose={closeDialog} onDone={(name) => settle(name)} />}
      {dialog?.kind === 'actions' && (
        <ActionsDialog
          destination={canWrite ? destination : undefined}
          dir={cur}
          entry={dialog.entry}
          fav={favByPath.has(join(cur, dialog.entry.name))}
          favBusy={!!favBusy}
          shareable={!usbPath}
          onFav={toggleFav}
          onCopy={(cut) => copy([dialog.entry], cut)}
          clipboard={canWrite && !clip.busy && clip.items.length ? { paths: clip.items, cut: clip.cut, paste } : undefined}
          onDialog={setDialog}
          onClose={closeDialog}
        />
      )}
      {dialog?.kind === 'move' && destination === dialog.dest && (
        <MoveDialog dir={cur} name={dialog.entry.name} dest={dialog.dest} onClose={closeDialog} onDone={() => {
          const name = dialog.entry.name
          setLeaving({ name, data })
          setSaid(t(`„${name}“ nach „${dialog.dest}“ verschoben.`, `Moved “${name}” to “${dialog.dest}”.`))
          document.dispatchEvent(new CustomEvent('oraos:files-moved', { detail: { dest: dialog.dest, name } }))
          void roots.reload()
          setTimeout(() => updatePanes(cur), LEAVE_MS)
        }} />
      )}
      {dialog?.kind === 'rename' && <NameDialog mode="rename" dir={cur} entry={dialog.entry} onClose={closeDialog} onDone={(name) => settle(name, dialog.entry.name)} />}
      {dialog?.kind === 'delete' && <DeleteDialog dir={cur} entry={dialog.entry} onClose={closeDialog} onDone={(hard) => leave(dialog.entry.name, hard)} />}
      {dialog?.kind === 'preview' && (
        <PreviewDialog
          path={join(cur, dialog.entry.name)}
          name={dialog.entry.name}
          onShare={usbPath ? undefined : () => setDialog({ kind: 'share', entry: dialog.entry })}
          onVersions={() => setDialog({ kind: 'versions', entry: dialog.entry })}
          onClose={closeDialog}
        />
      )}
      {dialog?.kind === 'share' && <ShareLinkDialog path={join(cur, dialog.entry.name)} name={dialog.entry.name} onList={() => setDialog({ kind: 'links' })} onClose={closeDialog} />}
      {dialog?.kind === 'versions' && <VersionsDialog path={join(cur, dialog.entry.name)} name={dialog.entry.name} onRestored={() => updatePanes(cur)} onClose={closeDialog} />}
      {dialog?.kind === 'links' && <LinksDialog onClose={closeDialog} />}
      {dialog?.kind === 'tools' && data && <ToolsDialog path={cur} entries={entries} canWrite={canWrite} onRenamed={() => updatePanes(cur)} onClose={closeDialog} />}
      {dialog?.kind === 'purge' && (
        <ConfirmDialog
          title={t(`„${dialog.item.name}“ endgültig löschen?`, `Delete “${dialog.item.name}” permanently?`)}
          action={t('Endgültig löschen', 'Delete permanently')}
          run={() => api.post('/files/trash/delete', { base: dialog.item.base, id: dialog.item.id })}
          onClose={closeDialog}
          onDone={reloadAll}
        >
          <p>{t('Der Eintrag wird aus dem Papierkorb entfernt und lässt sich danach nicht mehr wiederherstellen.', 'The item is removed from the trash and cannot be restored afterwards.')}</p>
          <Place label={t('Gelöscht aus', 'Deleted from')} path={parentOf(dialog.item.path)} />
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
          <p>{t('Alles im Papierkorb wird endgültig gelöscht.', 'Everything in the trash will be deleted permanently.')}</p>
          {trash.data && (
            <p className="font-semibold tabular-nums">
              {`${count(trash.data.items.length, t, trash.data.truncated)}, ${bytes(trash.data.totalBytes, lang)}`}
            </p>
          )}
        </ConfirmDialog>
      )}
    </SplitLayout>
  )
}

type Dialog =
  | { kind: 'selection' | 'background' }
  | { kind: 'trashMany'; paths: string[] }
  | { kind: 'pasteMove' | 'dropMove'; paths: string[]; dest: string }
  | { kind: 'move'; entry: Entry; dest: string } | { kind: 'mkdir' | 'empty' | 'links' | 'tools' } | { kind: 'actions' | 'rename' | 'delete' | 'preview' | 'share' | 'versions'; entry: Entry } | { kind: 'purge'; item: TrashItem }

/* ---------------------------------------------------------------- Seitenleiste */

function Sidebar({
  roots,
  drives,
  favs,
  active,
  open,
  trashBytes,
  favBusy,
  onFav,
  onLinks,
  onNav,
  onClose,
  t,
}: {
  roots: Root[]
  drives: Drive[]
  favs: Fav[]
  active: string
  open?: Drive
  trashBytes?: number
  favBusy: string
  onFav: FavToggle
  onLinks: () => void
  onNav?: () => void
  onClose?: () => void
  t: T
}) {
  const { lang } = usePrefs()
  const driveItem = (drive: Drive) => {
    const look = rootIcon[drive.kind]
    const space = driveSpace(drive)
    return (
      <li key={drive.folders[0].path}>
        <NavItem
          to={driveHref(drive)}
          icon={look.icon}
          tone={look.tone}
          label={drive.label}
          sub={space && `${bytes(space.availableBytes, lang)} ${t('frei von', 'free of')} ${bytes(space.totalBytes, lang)}`}
          active={open === drive && !favs.some((f) => f.path === active)}
          onNav={onNav}
        />
      </li>
    )
  }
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
            const look = favPlace(f, roots, t)
            return (
              <li key={f.path} className="group/fav relative">
                <NavItem to={hrefFor(f.path)} icon={look.icon} tone={look.tone} label={look.label} active={active === f.path} onNav={onNav} className="pr-10" />
                <button
                  type="button"
                  disabled={!!favBusy}
                  aria-label={t(`„${look.label}“ aus Favoriten entfernen`, `Remove “${look.label}” from favorites`)}
                  title={t('Aus Favoriten entfernen', 'Remove from favorites')}
                  onClick={() => onFav(f.path, false)}
                  className="ora-press absolute top-1/2 right-1.5 grid size-7 -translate-y-1/2 place-items-center rounded-md text-stone-500 opacity-0 transition-opacity group-focus-within/fav:opacity-100 group-hover/fav:opacity-100 hover:bg-stone-200/80 hover:text-red-700 focus-visible:opacity-100 disabled:opacity-40 pointer-coarse:right-0 pointer-coarse:size-11 [@media(hover:none)]:opacity-100 dark:text-stone-400 dark:hover:bg-white/[0.08] dark:hover:text-red-400"
                >
                  <Icon name="x" className="size-4" />
                </button>
              </li>
            )
          })}
          {favs.length === 0 && (
            <li className="flex items-start gap-2 px-2.5 text-xs leading-relaxed text-stone-600 dark:text-stone-400">
              <Icon name="star" className="mt-0.5 size-3.5 shrink-0" />
              {t('Hefte Ordner mit dem Stern oben rechts hier an.', 'Pin folders here with the star in the top bar.')}
            </li>
          )}
        </NavGroup>
      )}

      {roots.length > 0 && (
        <NavGroup title={t('Speicher', 'Storage')}>
          {drives.filter((drive) => drive.kind !== 'usb').map(driveItem)}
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
            className="ora-press grid size-7 place-items-center rounded-md text-stone-500 pointer-coarse:size-11 hover:bg-stone-200/70 hover:text-brand-600 dark:text-stone-400 dark:hover:bg-ora-purple/15 dark:hover:text-brand-400"
          >
            <Icon name="plus" className="size-4" />
          </Link>
        }
      >
        {drives.filter((drive) => drive.kind === 'usb').map(driveItem)}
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

type Tool = { icon: IconName; name: string; run: () => void; off?: boolean; className?: string }

function ViewOptions({ view, onView, order, onOrder, tools, t }: {
  view: ViewMode
  onView: (v: ViewMode) => void
  order: SortMode
  onOrder: (v: SortMode) => void
  // Werkzeuge, für die in einer schmalen Kopfzeile kein Platz ist
  tools: Tool[]
  t: T
}) {
  const [open, setOpen] = useState(false)
  const label = t('Ansicht und Sortierung', 'View and sort')
  const row = 'flex min-h-12 w-full items-center gap-3 rounded-md px-3 text-left text-sm hover:bg-stone-100 focus-visible:outline-2 focus-visible:outline-brand-500 disabled:opacity-45 dark:hover:bg-white/10'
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
        className={cx('@max-2xl/bar:hidden', order !== 'name' && 'bg-ora-purple/10 text-brand-700! dark:text-brand-300!')}
        onClick={() => setOpen(true)}
      />
      <IconButton icon="more" label={t('Werkzeuge und Ansicht', 'Tools and view')} aria-haspopup="dialog" className="@2xl/bar:hidden" onClick={() => setOpen(true)} />
      <div className="flex @max-2xl/bar:hidden">
        <ViewSwitch value={view} onChange={onView} t={t} />
      </div>
      {open && (
        <Modal open onClose={() => setOpen(false)} title={label}>
          <ul className="-mx-2 border-b border-stone-200 pb-3 @2xl/bar:hidden dark:border-ora-purple/20">
            {tools.map((tool) => (
              <li key={tool.icon} className={tool.className}>
                <button type="button" className={row} disabled={tool.off} onClick={() => { setOpen(false); tool.run() }}>
                  <Icon name={tool.icon} className="size-5 shrink-0 text-stone-500 dark:text-stone-400" />
                  {tool.name}
                </button>
              </li>
            ))}
          </ul>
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
// Hat die Platte mehrere Ordner, steht sie vor dem Ordner und führt zur Übersicht.
function PathBar({ path, root, drive, t }: { path: string; root: Root | undefined; drive: Drive | undefined; t: T }) {
  const goTo = useContext(LocalNavigation) ?? navigate
  const [edit, setEdit] = useState(false)
  const [value, setValue] = useState(path)
  const trail = useRef<HTMLElement>(null)
  // Auch wenn die Seite erst später sichtbar wird, steht der offene Ordner am sichtbaren Ende.
  useLayoutEffect(() => {
    const el = trail.current
    if (!el) return
    const end = () => { el.scrollLeft = el.scrollWidth }
    end()
    const seen = new ResizeObserver(end)
    seen.observe(el)
    return () => seen.disconnect()
  }, [path, edit, root?.path, drive?.folders.length]) // das Laufwerk kommt nach dem Pfad und ändert die Einträge
  const parts = root ? path.slice(root.path.length).split('/').filter(Boolean) : []
  const several = drive && drive.folders.length > 1
  const items = [
    ...(several ? [{ label: drive.label, to: driveHref(drive) }] : []),
    ...(root ? [{ label: several ? baseName(root.path) : placeName(root, drive ? [drive] : [], t), to: hrefFor(root.path) }] : path ? [{ label: path, to: hrefFor(path) }] : []),
    ...(root ? parts.map((p, i) => ({ label: p, to: hrefFor(join(root.path, parts.slice(0, i + 1).join('/'))) })) : []),
  ]
  return (
    <>
      <IconButton icon="edit" label={edit ? t('Pfadeingabe schließen', 'Close path input') : t('Pfad eingeben', 'Enter path')} aria-pressed={edit} onClick={() => setEdit((v) => !v)} />
      {edit ? (
        <form
          className="min-w-0 flex-1"
          onSubmit={(e) => {
            e.preventDefault()
            const v = value.trim()
            setEdit(false)
            if (v || path) goTo(hrefFor(v.replace(/\/+$/, '') || '/'))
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
        <nav ref={trail} aria-label={t('Pfad', 'Path')} className="files-path min-w-0 flex-1">
          <ol className="flex items-center gap-0.5 text-sm whitespace-nowrap">
            {items.map((it, i) => {
              const last = i === items.length - 1
              return (
                <li key={it.to} className="flex shrink-0 items-center gap-0.5">
                  <span aria-hidden="true" className="text-stone-600 dark:text-stone-400">
                    /
                  </span>
                  {last ? (
                    <span aria-current="page" className="truncate px-1 py-1 font-semibold">
                      {it.label}
                    </span>
                  ) : (
                    <Link to={it.to} className="max-w-40 truncate rounded-sm px-1 py-1 text-stone-600 hover:bg-stone-200/70 hover:text-brand-600 dark:text-stone-400 dark:hover:bg-ora-purple/12 dark:hover:text-brand-400">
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
  const drive = root.kind === 'usb' ? 'USB' : root.dataDrive ?? dataDriveName(root)
  const used = Math.max(0, root.totalBytes - root.availableBytes)
  const share = used / root.totalBytes
  const lit = Math.min(10, Math.max(used > 0 ? 1 : 0, Math.round(share * 10)))
  const tone = share >= 0.9 ? 'bg-red-500 shadow-[0_0_5px_rgb(255_84_0/0.8)]' : share >= 0.8 ? 'bg-amber-400' : 'bg-brand-500 shadow-[0_0_5px_rgb(255_0_110/0.75)]'
  return (
    <div
      className="ml-auto flex shrink-0 items-center gap-2.5 rounded-full bg-white/80 px-3 py-1.5 text-xs ring-1 ring-stone-200 dark:bg-white/[0.05] dark:ring-ora-purple/20"
      title={t(`${Math.round(share * 100)} % belegt`, `${Math.round(share * 100)}% used`)}
    >
      {drive ? (
        <span className="max-w-16 truncate sm:max-w-24" title={drive}>{drive}</span>
      ) : (
        <span className="hidden gap-[3px] sm:flex" aria-hidden="true">
          {Array.from({ length: 10 }, (_, i) => (
            <span key={i} className={cx('size-1.5 rounded-full', i < lit ? tone : 'bg-stone-300 dark:bg-white/15')} />
          ))}
        </span>
      )}
      <span className="whitespace-nowrap tabular-nums">
        <strong className="font-semibold">
          {bytes(root.availableBytes, lang)} {t('verfügbar', 'available')}
        </strong>
        <span className="text-stone-600 dark:text-stone-400"> / {bytes(root.totalBytes, lang)}</span>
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
        <path d="M7 2h24l15 15v36a5 5 0 0 1-5 5H7a5 5 0 0 1-5-5V7a5 5 0 0 1 5-5z" strokeWidth="1" className="fill-white stroke-stone-300 dark:fill-card dark:stroke-ora-purple/40" />
        <path d="M31 2v10a5 5 0 0 0 5 5h10" strokeWidth="1" className="fill-stone-100 stroke-stone-300 dark:fill-[#222c47] dark:stroke-ora-purple/40" />
        <path d="M10 28h22M10 34h28M10 40h18" strokeWidth="2.2" strokeLinecap="round" className="stroke-stone-200 dark:stroke-white/10" />
      </svg>
      {ext && (
        <span aria-hidden="true" className={cx('absolute bottom-2 left-1/2 max-w-[92%] -translate-x-1/2 truncate rounded px-1.5 py-px font-mono text-[0.6875rem] leading-4 font-bold uppercase', tone.pill)}>
          {ext.slice(0, 5)}
        </span>
      )}
    </span>
  )
}

/* ---------------------------------------------------------- Miniaturbilder */

// Was die Vorschau zeigen kann (backend/internal/files/preview.go). Alles andere lädt ein Klick herunter.
export const canPreview = (name: string) =>
  /\.(png|jpe?g|gif|webp|avif|bmp|mp4|m4v|webm|mp3|m4a|ogg|opus|wav|flac|txt|md|log|csv|json|ya?ml|toml|xml|html|css|m?js|go|py|sh|conf|ini|env|sql|svg|srt)$/i.test(name)

// Die API liefert Originale. Deshalb lädt nur, was sichtbar und klein genug ist, höchstens
// zwei Bilder zugleich, und im Speicher bleibt allein die verkleinerte Fassung.
const THUMB = { bytes: 8 << 20, pixels: 40e6, head: 256 << 10, keep: 150, width: 160, height: 128, jobs: 2 }

export const canThumb = (e: Pick<Entry, 'name' | 'kind' | 'size' | 'link'>) =>
  e.kind === 'file' && !e.link && e.size > 0 && e.size <= THUMB.bytes && /\.(png|jpe?g|gif|webp|bmp)$/i.test(e.name)

const savesData = () => !!(navigator as Navigator & { connection?: { saveData?: boolean } }).connection?.saveData

// Maße aus dem Dateikopf. Eine kleine Datei kann ein riesiges Bild enthalten; das wird
// abgelehnt, bevor der Browser es entpackt. Unbekanntes bekommt kein Miniaturbild.
export function imageSize(b: Uint8Array): [number, number] | undefined {
  if (b.length < 30) return
  const v = new DataView(b.buffer, b.byteOffset, b.length)
  const tag = (at: number) => String.fromCharCode(...b.subarray(at, at + 4))
  if (v.getUint32(0) === 0x89504e47) return [v.getUint32(16), v.getUint32(20)]
  if (tag(0) === 'GIF8') return [v.getUint16(6, true), v.getUint16(8, true)]
  if (tag(0).startsWith('BM')) return [Math.abs(v.getInt32(18, true)), Math.abs(v.getInt32(22, true))]
  if (tag(0) === 'RIFF' && tag(8) === 'WEBP') {
    const kind = tag(12)
    if (kind === 'VP8X') return [1 + (v.getUint32(24, true) & 0xffffff), 1 + (v.getUint32(26, true) >>> 8)]
    if (kind === 'VP8L') return [1 + (v.getUint32(21, true) & 0x3fff), 1 + ((v.getUint32(21, true) >>> 14) & 0x3fff)]
    if (kind === 'VP8 ') return [v.getUint16(26, true) & 0x3fff, v.getUint16(28, true) & 0x3fff]
    return
  }
  if (v.getUint16(0) !== 0xffd8) return
  for (let at = 2; at + 9 <= b.length && b[at] === 0xff; ) {
    const mark = b[at + 1]
    if (mark === 0xff) at++
    else if (mark >= 0xc0 && mark <= 0xcf && ![0xc4, 0xc8, 0xcc].includes(mark)) return [v.getUint16(at + 7), v.getUint16(at + 5)]
    else at += 2 + v.getUint16(at + 2)
  }
}

// null: Diese Datei hat kein brauchbares Bild, nicht noch einmal laden.
const thumbs = new Map<string, ImageBitmap | null>()
const jobs: { signal: AbortSignal; run: () => Promise<void> }[] = []
let running = 0

function nextJob() {
  while (running < THUMB.jobs) {
    const job = jobs.shift()
    if (!job) return
    if (job.signal.aborted) continue
    running++
    // Ein Abbruch oder Netzfehler lässt das Dateisymbol stehen.
    void job.run().catch(() => {}).finally(() => {
      running--
      nextJob()
    })
  }
}

async function readThumb(path: string, signal: AbortSignal) {
  const res = await fetch('/api/v1/files/media?path=' + enc(path), { signal })
  // Seit der Auflistung kann die Datei gewachsen sein.
  if (!res.ok || Number(res.headers.get('content-length')) > THUMB.bytes) {
    void res.body?.cancel()
    return null
  }
  const blob = await res.blob()
  const [w, h] = imageSize(new Uint8Array(await blob.slice(0, THUMB.head).arrayBuffer())) ?? [0, 0]
  if (!w || !h || w * h > THUMB.pixels) return null
  const scale = Math.min(1, THUMB.width / w, THUMB.height / h)
  // Nur die Breite nennen: Das Verhältnis bleibt auch bei gedrehten Fotos richtig.
  return createImageBitmap(blob, { resizeWidth: Math.max(1, Math.round(w * scale)), resizeQuality: 'medium' }).catch(() => null)
}

const watched = new WeakMap<Element, (visible: boolean) => void>()
let watcher: IntersectionObserver | undefined

function whenVisible(el: Element, report: (visible: boolean) => void) {
  if (typeof IntersectionObserver !== 'function') return
  watcher ??= new IntersectionObserver((list) => list.forEach((item) => watched.get(item.target)?.(item.isIntersecting)))
  watched.set(el, report)
  watcher.observe(el)
  return () => watcher?.unobserve(el)
}

function Thumb({ path, entry }: { path: string; entry: Entry }) {
  const key = `${path}\n${entry.modifiedAt}\n${entry.size}`
  const box = useRef<HTMLSpanElement>(null)
  const canvas = useRef<HTMLCanvasElement>(null)
  const [done, setDone] = useState('')
  const image = done === key || thumbs.has(key) ? thumbs.get(key) : undefined

  useEffect(() => {
    if (thumbs.has(key) || !box.current) return
    let load: AbortController | undefined
    const stop = whenVisible(box.current, (visible) => {
      load?.abort()
      load = undefined
      if (!visible) return
      const { signal } = (load = new AbortController())
      const run = async () => {
        const made = thumbs.has(key) ? thumbs.get(key)! : await readThumb(path, signal)
        thumbs.set(key, made)
        if (thumbs.size > THUMB.keep) thumbs.delete(thumbs.keys().next().value!)
        if (signal.aborted) return
        stop?.()
        setDone(key)
      }
      jobs.push({ signal, run })
      nextJob()
    })
    return () => {
      stop?.()
      load?.abort()
    }
  }, [key, path])
  useLayoutEffect(() => {
    if (!image || !canvas.current) return
    canvas.current.width = image.width
    canvas.current.height = image.height
    canvas.current.getContext('2d')?.drawImage(image, 0, 0)
  }, [image])

  return (
    <span ref={box} className="grid h-16 w-20 place-items-center">
      {image ? (
        <canvas ref={canvas} aria-hidden="true" className="max-h-16 max-w-20 rounded-md bg-white shadow-[0_4px_8px_rgb(10_10_15/0.18)] ring-1 ring-stone-300 dark:bg-white/10 dark:ring-ora-purple/40" />
      ) : (
        <FileArt name={entry.name} />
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
        <span className="ora-fill-3 absolute -right-2 -bottom-2 grid size-12 place-items-center rounded-full text-white shadow-[0_0_18px_rgb(255_0_110/0.55)] ring-4 ring-stone-100 dark:ring-ink">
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
  'ora-press relative grid size-8 place-items-center rounded-md bg-white/95 text-stone-600 pointer-coarse:after:absolute pointer-coarse:after:-inset-1.5 shadow-sm ring-1 ring-stone-200 hover:text-brand-600 dark:bg-card/95 dark:text-stone-300 dark:ring-ora-purple/30 dark:hover:text-brand-400'

type EntryProps = { dir: string; entries: Entry[]; favs: Map<string, Fav>; favBusy: string; onFav: FavToggle; onDialog: (d: Dialog) => void; picked: string; gone: string; bindings: EntryBindings; marks: ReadonlySet<string>; marking: boolean; onMark: (name: string, shift?: boolean) => void }

// Mark: das Kästchen eines Eintrags. Im Auswahlmodus reicht seine Fläche über den ganzen Eintrag.
function Mark({ name, on, className, onMark }: { name: string; on: boolean; className: string; onMark: (name: string, shift?: boolean) => void }) {
  const { t } = usePrefs()
  return (
    <label className={cx('cursor-pointer', className)}>
      <input type="checkbox" className="size-5 shrink-0 cursor-pointer accent-brand-600" aria-label={t(`„${name}“ markieren`, `Select “${name}”`)} checked={on} onChange={(event) => onMark(name, (event.nativeEvent as MouseEvent | undefined)?.shiftKey)} />
    </label>
  )
}

// DriveFolders: die Hauptordner einer Platte. Es sind echte Orte, die an verschiedenen
// Stellen liegen – deshalb nur Links, keine Einträge zum Umbenennen oder Löschen.
function DriveFolders({ folders, view }: { folders: Root[]; view: ViewMode }) {
  const grid = view === 'grid'
  return (
    <ul className={grid ? 'grid grid-cols-[repeat(auto-fill,minmax(7.5rem,1fr))] gap-1.5 p-3 sm:p-4' : undefined}>
      {folders.map((r) => (
        <li key={r.path} className={grid ? undefined : 'border-b border-stone-200/70 dark:border-ora-purple/10'}>
          <Link
            to={hrefFor(r.path)}
            className={
              grid
                ? 'files-tile flex h-full flex-col items-center gap-1.5 rounded-xl px-2 pt-3 pb-2.5 text-center transition-colors hover:bg-white/80 hover:shadow-sm dark:hover:bg-white/[0.05] focus-visible:outline-2 focus-visible:outline-brand-500'
                : 'flex min-h-11 items-center gap-3 px-4 py-2 text-sm font-medium hover:bg-white/70 focus-visible:outline-2 focus-visible:-outline-offset-2 focus-visible:outline-brand-500 dark:hover:bg-white/[0.04]'
            }
          >
            {grid ? <FolderArt /> : <Icon name="folder" className="size-5 shrink-0 text-ora-purple dark:text-[#a98bff]" />}
            <span className={grid ? 'line-clamp-2 w-full text-sm leading-snug font-medium break-words' : 'truncate'}>{baseName(r.path)}</span>
          </Link>
        </li>
      ))}
    </ul>
  )
}

function EntryGrid({ dir, entries, favs, favBusy, onFav, onDialog, picked, gone, marks, marking, onMark, bindings }: EntryProps) {
  const { t, lang } = usePrefs()
  // Nur das selbst gewählte „Sparsam“ verzichtet auf Vorschaubilder, nicht das automatische.
  const pictures = (useEnergy() !== 'eco' || isAutoEco()) && !savesData()
  return (
    <ul className="grid grid-cols-[repeat(auto-fill,minmax(7.5rem,1fr))] gap-1.5 p-3 sm:p-4">
      {entries.map((e) => {
        const p = join(dir, e.name)
        const fav = favs.get(p)
        const meta = e.kind === 'file' ? bytes(e.size, lang) : kindText(e, t)
        const body = (
          <>
            {e.kind === 'dir' ? <FolderArt glyph={fav?.key ? favLook[fav.key].icon : undefined} /> : pictures && canThumb(e) ? <Thumb path={p} entry={e} /> : <FileArt name={e.name} />}
            <span className="line-clamp-2 w-full text-sm leading-snug font-medium break-words">{e.name}</span>
            <span className="text-xs text-stone-600 dark:text-stone-400">{meta}</span>
          </>
        )
        const cls = cx(
          'files-tile flex h-full flex-col items-center gap-1.5 rounded-xl px-2 pt-3 pb-2.5 text-center transition-colors hover:bg-white/80 hover:shadow-sm dark:hover:bg-white/[0.05] focus-visible:outline-2 focus-visible:outline-brand-500',
          (picked === e.name || marks.has(e.name)) && 'bg-brand-500/10 ring-1 ring-brand-500/40',
        )
        return (
          <li key={e.name} data-entry={e.name} {...bindings(e)} data-leaving={gone === e.name || undefined} className={cx('files-entry group relative', marking && !canCopy(e) && 'pointer-events-none opacity-50')}>
            {e.kind === 'dir' ? (
              <Link data-open draggable={false} to={hrefFor(p)} className={cls} title={e.name}>
                {body}
              </Link>
            ) : e.kind === 'file' && canPreview(e.name) ? (
              <button data-open type="button" aria-haspopup="dialog" className={cx(cls, 'w-full')} title={t(`„${e.name}“ ansehen`, `Preview “${e.name}”`)} onClick={() => onDialog({ kind: 'preview', entry: e })}>
                {body}
              </button>
            ) : e.kind === 'file' ? (
              <a data-open draggable={false} href={downloadUrl(p)} download={e.name} className={cls} title={t(`„${e.name}“ herunterladen`, `Download “${e.name}”`)}>
                {body}
              </a>
            ) : (
              <div className={cx(cls, 'text-stone-500')} title={kindText(e, t)}>
                {body}
              </div>
            )}
            {(e.link || e.kind === 'dir') && (
              // Darüber steht das Kästchen. Auf Touch-Geräten gibt es das erst beim Markieren.
              <div className={cx('absolute left-1.5 flex items-center gap-1', !canCopy(e) ? 'top-1.5' : marks.size ? 'top-10' : 'top-10 [@media(hover:none)]:top-1.5')}>
                {e.link && (
                  <span title={t('Verknüpfung', 'Link')} className="grid size-6 place-items-center rounded-full bg-white/90 text-stone-500 shadow-sm dark:bg-card dark:text-stone-300">
                    <Icon name="link" className="size-3.5" />
                    <span className="sr-only">{t('Verknüpfung', 'Link')}</span>
                  </span>
                )}
                {marking ? null : fav ? (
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
              {!marking && e.kind === 'file' && (
                <div className="opacity-0 transition-opacity group-focus-within:opacity-100 group-hover:opacity-100 [@media(hover:none)]:hidden">
                  <button type="button" className={smallBtn} aria-label={t(`Aktionen für „${e.name}“`, `Actions for “${e.name}”`)} title={t('Vorschau, Link, Versionen …', 'Preview, link, versions …')} aria-haspopup="dialog" onClick={() => onDialog({ kind: 'actions', entry: e })}>
                    <Icon name="more" className="size-4" />
                  </button>
                </div>
              )}
              {!marking && !e.protected && (
                <div className="flex gap-1 opacity-0 transition-opacity group-focus-within:opacity-100 group-hover:opacity-100 [@media(hover:none)]:hidden">
                  {/* Bei Dateien steckt Umbenennen im Aktionsblatt, sonst wird die Kachel zu voll. */}
                  {e.kind !== 'file' && (
                    <button type="button" className={smallBtn} aria-label={t(`„${e.name}“ umbenennen`, `Rename “${e.name}”`)} title={t('Umbenennen', 'Rename')} onClick={() => onDialog({ kind: 'rename', entry: e })}>
                      <Icon name="edit" className="size-4" />
                    </button>
                  )}
                  <button
                    type="button"
                    className={cx(smallBtn, 'hover:text-red-700! dark:hover:text-red-400!')}
                    aria-label={t(`„${e.name}“ löschen`, `Delete “${e.name}”`)}
                    title={t('Löschen', 'Delete')}
                    onClick={() => onDialog({ kind: 'delete', entry: e })}
                  >
                    <Icon name="trash" className="size-4" />
                  </button>
                </div>
              )}
              {/* Touch: ein ruhiger ⋯-Knopf statt zwei Dauer-Knöpfen; alles Weitere im Aktionsblatt. */}
              {!marking && (!e.protected || e.kind !== 'other') && (
                <div className="hidden [@media(hover:none)]:block">
                  <button type="button" className="-m-1.5 grid size-11 place-items-center" aria-label={t(`Aktionen für „${e.name}“`, `Actions for “${e.name}”`)} aria-haspopup="dialog" onClick={() => onDialog({ kind: 'actions', entry: e })}>
                    <span className={smallBtn}><Icon name="more" className="size-4" /></span>
                  </button>
                </div>
              )}
              {e.protected && (
                <span title={t(...PROTECTED_HINT)} className="grid size-6 place-items-center rounded-full bg-white/90 text-amber-600 shadow-sm dark:bg-card dark:text-amber-300">
                  <Icon name="lock" className="size-3.5" />
                  <span className="sr-only">{t('Geschützt', 'Protected')}</span>
                </span>
              )}
            </div>
            {canCopy(e) && (
              <Mark
                name={e.name}
                on={marks.has(e.name)}
                onMark={onMark}
                className={cx(
                  'absolute z-1',
                  marking ? 'inset-0 rounded-xl p-2.5 hover:bg-brand-500/5' : 'top-1.5 left-1.5 grid size-8 place-items-center rounded-md bg-white/95 shadow-sm ring-1 ring-stone-200 dark:bg-card/95 dark:ring-ora-purple/30',
                  !marking && !marks.size && 'opacity-0 transition-opacity group-focus-within:opacity-100 group-hover:opacity-100 [@media(hover:none)]:hidden',
                )}
              />
            )}
          </li>
        )
      })}
    </ul>
  )
}

const iconLink =
  'ora-press inline-flex size-10 items-center pointer-coarse:size-11 justify-center rounded-md text-stone-600 hover:bg-stone-200/70 hover:text-brand-600 dark:text-stone-300 dark:hover:bg-ora-purple/12 dark:hover:text-brand-400'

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

function EntryTable({ dir, entries, favs, favBusy, onFav, onDialog, picked, gone, marks, marking, onMark, bindings }: EntryProps) {
  const { t, lang } = usePrefs()
  const box = !marking && !marks.size && '[@media(hover:none)]:hidden'
  return (
    <table className="w-full text-sm">
      <thead className="sr-only sm:not-sr-only">
        <tr className="text-left text-xs font-semibold text-stone-600 dark:text-stone-300">
          <th scope="col" className="sticky top-0 z-10 bg-stone-100/95 py-2.5 pr-3 pl-4 backdrop-blur dark:bg-card/95">
            {t('Name', 'Name')}
          </th>
          <th scope="col" className="sticky top-0 z-10 hidden bg-stone-100/95 px-3 py-2.5 text-right backdrop-blur sm:table-cell dark:bg-card/95">
            {t('Größe', 'Size')}
          </th>
          <th scope="col" className="sticky top-0 z-10 hidden bg-stone-100/95 px-3 py-2.5 backdrop-blur md:table-cell dark:bg-card/95">
            {t('Geändert', 'Modified')}
          </th>
          <th scope="col" className="sticky top-0 z-10 bg-stone-100/95 py-2.5 pr-3 pl-3 text-right backdrop-blur dark:bg-card/95">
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
            <tr key={e.name} data-entry={e.name} {...bindings(e)} data-leaving={gone === e.name || undefined} className={cx('files-entry files-row border-t border-stone-200/70 hover:bg-white/70 dark:border-ora-purple/10 dark:hover:bg-white/[0.04]', (picked === e.name || marks.has(e.name)) && 'bg-brand-500/10', marking && !canCopy(e) && 'pointer-events-none opacity-50')}>
              <td className="relative w-full max-w-0 py-1.5 pr-3 pl-4">
                <div className="flex min-w-0 items-center gap-3">
                  {canCopy(e) ? (
                    <Mark name={e.name} on={marks.has(e.name)} onMark={onMark} className={cx('flex shrink-0', marking ? 'after:absolute after:inset-0 after:z-1' : '-m-2 p-2', box)} />
                  ) : (
                    <span className={cx('size-5 shrink-0', box)} />
                  )}
                  <Icon name={icon} aria-label={kindText(e, t)} role="img" aria-hidden={undefined} className={cx('size-5 shrink-0', tone)} />
                  <div className="min-w-0">
                    <div className="flex min-w-0 items-center gap-2">
                      {e.kind === 'dir' ? (
                        <Link data-open draggable={false} to={hrefFor(p)} className="truncate font-medium pointer-coarse:after:absolute pointer-coarse:after:inset-0 hover:text-brand-600 hover:underline dark:hover:text-brand-400">
                          {e.name}
                        </Link>
                      ) : e.kind === 'file' && canPreview(e.name) ? (
                        <button
                          data-open
                          type="button"
                          aria-haspopup="dialog"
                          title={t(`„${e.name}“ ansehen`, `Preview “${e.name}”`)}
                          className="truncate text-left pointer-coarse:after:absolute pointer-coarse:after:inset-0 hover:text-brand-600 hover:underline dark:hover:text-brand-400"
                          onClick={() => onDialog({ kind: 'preview', entry: e })}
                        >
                          {e.name}
                        </button>
                      ) : e.kind === 'file' ? (
                        <a data-open draggable={false} href={downloadUrl(p)} download={e.name} className="truncate pointer-coarse:after:absolute pointer-coarse:after:inset-0 hover:text-brand-600 hover:underline dark:hover:text-brand-400">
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
                {!marking && (!e.protected || e.kind !== 'other') && (
                  <IconButton icon="more" className="sm:hidden" label={t(`Aktionen für „${e.name}“`, `Actions for “${e.name}”`)}
                    aria-haspopup="dialog" onClick={() => onDialog({ kind: 'actions', entry: e })} />
                )}
                {!marking && (
                  <div className="files-actions hidden sm:inline-flex">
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
                          className="hover:text-red-700! dark:hover:text-red-400!"
                          onClick={() => onDialog({ kind: 'delete', entry: e })}
                        />
                      </>
                    )}
                  </div>
                )}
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
  const [leaving, setLeaving] = useState<{ id: string; trash: typeof trash.data }>()
  const gone = leaving && leaving.trash === trash.data ? leaving.id : ''
  const restore = async (it: TrashItem) => {
    setBusy(it.base + it.id)
    setErr('')
    setRestored('')
    try {
      const r = await api.post<{ path: string }>('/files/trash/restore', { base: it.base, id: it.id })
      setRestored(r.path)
      setLeaving({ id: it.base + it.id, trash: trash.data })
      setTimeout(onChanged, LEAVE_MS)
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
            <li key={it.base + it.id} data-leaving={gone === it.base + it.id || undefined} className="files-entry flex items-center gap-3 px-4 py-2 hover:bg-white/60 dark:hover:bg-white/[0.03]">
              <Icon name={it.kind === 'dir' ? 'folder' : 'file'} className={cx('size-6 shrink-0', it.kind === 'dir' ? 'text-ora-purple dark:text-[#a98bff]' : kindTone[kindOf(extOf(it.name))].icon)} />
              <div className="min-w-0 flex-1">
                <p className="truncate font-medium">{it.name}</p>
                <p className="truncate text-xs text-stone-600 dark:text-stone-400">
                  {t('aus', 'from')} <span className="font-mono">{parentOf(it.path)}</span> · {dateTime(it.deletedAt, lang)}
                  {it.kind === 'file' || it.size > 0 ? ` · ${bytes(it.size, lang)}` : ''}
                </p>
              </div>
              <Button size="sm" icon="undo" busy={busy === it.base + it.id} disabled={!!busy} onClick={() => void restore(it)}>
                <span className="hidden sm:inline">{t('Wiederherstellen', 'Restore')}</span>
                <span className="sr-only sm:hidden">{t(`„${it.name}“ wiederherstellen`, `Restore “${it.name}”`)}</span>
              </Button>
              <IconButton icon="trash" label={t(`„${it.name}“ endgültig löschen`, `Delete “${it.name}” permanently`)} className="hover:text-red-700! dark:hover:text-red-400!" disabled={!!busy} onClick={() => onDialog({ kind: 'purge', item: it })} />
            </li>
          ))}
        </ul>
      )}
    </div>
  )
}

/* ---------------------------------------------------------------- Dialoge */

// Place: nennt den vollen Zielordner, bevor etwas geschrieben oder gelöscht wird.
function Place({ label, path }: { label: string; path: string }) {
  return (
    <p data-files-place={path} className="flex max-w-full items-start gap-2 text-sm text-stone-600 dark:text-stone-300">
      <Icon name="folder" className="mt-0.5 size-4 shrink-0 text-brand-600 dark:text-brand-300" />
      <span className="min-w-0">
        {label}{' '}
        <span translate="no" className="font-mono [overflow-wrap:anywhere]">
          {path}
        </span>
      </span>
    </p>
  )
}

function MoveDialog({ dir, name, dest, onClose, onDone }: {
  dir: string; name: string; dest: string; onClose: () => void; onDone: () => void
}) {
  const { t } = usePrefs()
  const [busy, setBusy] = useState(false)
  const [err, setErr] = useState('')
  const move = async () => {
    if (busy) return
    setBusy(true)
    setErr('')
    try {
      await api.post('/files/move', { path: join(dir, name), destination: dest })
      onDone()
      onClose()
    } catch (e) {
      setErr(e instanceof ApiError && e.code === 'different_storage'
        ? t('Verschieben ist nur innerhalb desselben Speicherbereichs möglich.', 'Moves must stay within the same storage area.')
        : e instanceof ApiError && e.code === 'name_taken'
          ? t('Im Ziel gibt es bereits einen Eintrag mit diesem Namen.', 'An item with this name already exists at the destination.')
          : errorText(e))
    } finally {
      setBusy(false)
    }
  }
  return (
    <Modal open onClose={onClose} closeDisabled={busy} title={t('Verschieben', 'Move')} footer={
      <>
        <Button disabled={busy} onClick={onClose}>{t('Abbrechen', 'Cancel')}</Button>
        <Button variant="primary" busy={busy} onClick={move}>{t('Verschieben', 'Move')}</Button>
      </>
    }>
      <p className="font-semibold [overflow-wrap:anywhere]">{name}</p>
      <Place label={t('Von', 'From')} path={dir} />
      <Place label={t('Nach', 'To')} path={dest} />
      <p className="text-sm">{t('Nur im selben Speicherbereich. Bestehende Dateien bleiben erhalten.', 'Within the same storage area only. Existing files are kept.')}</p>
      <ErrorText error={err} />
    </Modal>
  )
}

function NameDialog({ mode, dir, entry, onClose, onDone }: { mode: 'mkdir' | 'rename'; dir: string; entry?: Entry; onClose: () => void; onDone: (name: string) => void }) {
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
      onDone(clean)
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
      <Place label={mode === 'mkdir' ? t('Wird angelegt in', 'Created in') : t('Liegt in', 'Located in')} path={dir} />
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

// Mehrere Einträge werden nacheinander über die gleichen, geprüften Endpunkte
// bearbeitet. Bei einem Fehler bleiben der aktuelle und alle folgenden erhalten.
function BatchDialog({ paths, dest, roots, onClose, onFinish }: {
  paths: string[]
  dest?: string
  roots: Root[]
  onClose: () => void
  onFinish: (done: number, warning: string) => void
}) {
  const { t } = usePrefs()
  const [progress, setProgress] = useState<number | null>(null)
  const busy = progress !== null
  const mounted = useRef(true)
  useEffect(() => {
    mounted.current = true
    return () => { mounted.current = false }
  }, [])
  const from = parentOf(paths[0])
  const blocked = !dest ? '' : rootFor(from, roots)?.path !== rootFor(dest, roots)?.path
    ? t('Verschieben geht nur im selben Speicherbereich. Nutze zum Übertragen „Kopieren“.', 'Move within the same storage area. Use Copy to transfer to another drive.')
    : from === dest || paths.some((p) => p === dest || dest.startsWith(p + '/'))
      ? t('Wähle einen anderen Zielordner außerhalb der Auswahl.', 'Choose another destination outside the selection.')
      : ''
  const run = async () => {
    if (busy || blocked) return
    let done = 0
    try {
      for (const path of paths) {
        if (!mounted.current) return
        setProgress(done)
        if (dest) await api.post('/files/move', { path, destination: dest })
        else await api.post('/files/delete', { path })
        done++
      }
      if (mounted.current) onFinish(done, '')
    } catch (e) {
      if (mounted.current) onFinish(done, errorText(e))
    } finally {
      if (done) updatePanes()
    }
  }
  return (
    <Modal open onClose={onClose} closeDisabled={busy} title={dest ? t('Auswahl verschieben', 'Move selection') : t('Auswahl löschen', 'Delete selection')} footer={
      <>
        <Button disabled={busy} onClick={onClose}>{t('Abbrechen', 'Cancel')}</Button>
        {!blocked && <Button variant={dest ? 'primary' : 'danger'} busy={busy} onClick={run}>{dest ? t('Verschieben', 'Move') : t('In den Papierkorb', 'Move to trash')}</Button>}
      </>
    }>
      <p className="font-semibold" role="status">{busy ? t(`${progress} von ${paths.length} erledigt`, `${progress} of ${paths.length} completed`) : count(paths.length, t)}</p>
      <ul className="scroll-thin max-h-32 overflow-auto text-sm [overflow-wrap:anywhere]">
        {paths.map((path) => <li key={path}>{baseName(path)}</li>)}
      </ul>
      <Place label={t('Von', 'From')} path={from} />
      {dest && <Place label={t('Nach', 'To')} path={dest} />}
      {blocked ? <Alert tone="warn">{blocked}</Alert> : (
        <p className="text-sm">{dest ? t('Bestehende Dateien bleiben erhalten.', 'Existing files are kept.') : t('Alle ausgewählten Ordner samt Inhalt und alle ausgewählten Dateien kommen in den Papierkorb.', 'All selected folders, their contents and the selected files will be moved to the trash.')}</p>
      )}
    </Modal>
  )
}

const actionRow =
    'ora-press flex min-h-12 w-full items-center gap-3 rounded-md px-3 text-left text-[15px] font-medium text-stone-800 hover:bg-stone-100 focus-visible:outline-2 focus-visible:outline-brand-500 disabled:opacity-40 dark:text-stone-100 dark:hover:bg-white/[0.06]'

// ActionsDialog: Aktionsblatt für Touch-Geräte. Große Ziele (min. 48 px),
// gefährliche Aktion zuletzt und farblich abgesetzt.
// Freigabelinks gelten dauerhaft und passen deshalb nicht zu USB (shareable).
function ActionsDialog({ dir, entry, fav, favBusy, shareable, onFav, onCopy, clipboard, onDialog, onClose, destination }: {
  destination?: string
  dir: string
  entry: Entry
  fav: boolean
  favBusy: boolean
  shareable: boolean
  onFav: FavToggle
  onCopy: (cut?: boolean) => void
  clipboard?: { paths: string[]; cut: boolean; paste: (dest: string) => void }
  onDialog: (d: Dialog) => void
  onClose: () => void
}) {
  const { t } = usePrefs()
  const p = join(dir, entry.name)
  const row = actionRow
  return (
    <Modal open onClose={onClose} title={t('Aktionen', 'Actions')}>
      <div className="space-y-1">
        <p className="text-sm font-semibold [overflow-wrap:anywhere]">{entry.name}</p>
        <Place label={t('Liegt in', 'Located in')} path={dir} />
      </div>
      <ul className="-mx-2 -my-2 space-y-0.5">
        {entry.kind === 'dir' && (
          <li>
            <Link to={hrefFor(p)} className={row} onClick={onClose}>
              <Icon name="folder" className="size-5 text-stone-500 dark:text-stone-400" />
              {t('Öffnen', 'Open')}
            </Link>
          </li>
        )}
        {entry.kind === 'dir' && !entry.link && clipboard && !clipboard.paths.some((path) => path === p || p.startsWith(path + '/')) && (
          <li>
            <button type="button" className={row} onClick={() => { onClose(); clipboard.paste(p) }}>
              <Icon name={clipboard.cut ? 'cut' : 'copy'} className="size-5 text-stone-500 dark:text-stone-400" />
              {clipboard.cut ? t('In diesen Ordner verschieben …', 'Move into this folder…') : t('In diesen Ordner einfügen', 'Paste into this folder')}
            </button>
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
            {shareable && (
              <li>
                <button type="button" className={row} onClick={() => onDialog({ kind: 'share', entry })}>
                  <Icon name="link" className="size-5 text-stone-500 dark:text-stone-400" />
                  {t('Link teilen', 'Share link')}
                </button>
              </li>
            )}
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
        {canCopy(entry) && (
          <li>
            <button
              type="button"
              className={row}
              onClick={() => {
                onCopy()
                onClose()
              }}
            >
              <Icon name="copy" className="size-5 text-stone-500 dark:text-stone-400" />
              {t('Kopieren', 'Copy')}
            </button>
          </li>
        )}
        {!entry.protected && (
          <>
            {canCopy(entry) && (
              <li>
                <button type="button" className={row} onClick={() => { onCopy(true); onClose() }}>
                  <Icon name="cut" className="size-5 text-stone-500 dark:text-stone-400" />
                  {t('Ausschneiden', 'Cut')}
                </button>
              </li>
            )}
            {destination && destination !== dir && destination !== p && !destination.startsWith(p + '/') && (entry.kind === 'file' || entry.kind === 'dir') && (
              <li>
                <button type="button" className={row} onClick={() => onDialog({ kind: 'move', entry, dest: destination })}>
                  <Icon name="folder" className="size-5 text-stone-500 dark:text-stone-400" />
                  {t('In den anderen Ordner verschieben …', 'Move to the other folder…')}
                </button>
              </li>
            )}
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
function DeleteDialog({ dir, entry, onClose, onDone }: { dir: string; entry: Entry; onClose: () => void; onDone: (hard: boolean) => void }) {
  const { t } = usePrefs()
  const [busy, setBusy] = useState(false)
  const [err, setErr] = useState('')
  const [permanent, setPermanent] = useState(false)
  const [noTrash, setNoTrash] = useState('')
  const hard = permanent || !!noTrash
  const choice = useRef<HTMLDivElement>(null)
  // Ohne Papierkorb braucht das Löschen eine eigene Zustimmung, kein zweiter Klick auf derselben Stelle.
  useEffect(() => {
    if (noTrash) choice.current?.querySelector('button')?.focus()
  }, [noTrash])
  const run = async () => {
    setBusy(true)
    setErr('')
    try {
      await api.post('/files/delete', permanent ? { path: join(dir, entry.name), permanent: true } : { path: join(dir, entry.name) })
      onDone(permanent)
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
          <Button variant={hard ? 'danger' : 'primary'} icon="trash" busy={busy} disabled={!!noTrash && !permanent} onClick={() => void run()}>
            {hard ? t('Endgültig löschen', 'Delete permanently') : t('In den Papierkorb', 'Move to trash')}
          </Button>
        </>
      }
    >
      {noTrash && <Alert tone="warn">{noTrash}</Alert>}
      <p>{what}</p>
      <Place label={t('Liegt in', 'Located in')} path={dir} />
      <div ref={choice}>
        <Toggle
          checked={permanent}
          onChange={setPermanent}
          label={noTrash ? t('Ja, endgültig löschen', 'Yes, delete permanently') : t('Sofort endgültig löschen', 'Delete permanently right away')}
          hint={
            noTrash
              ? t('Wiederherstellen geht dann nur noch aus einem Sicherungspunkt.', 'Restoring is then only possible from a snapshot.')
              : t('Überspringt den Papierkorb. Wiederherstellen geht dann nur noch aus einem Sicherungspunkt.', 'Skips the trash. Restoring is then only possible from a snapshot.')
          }
        />
      </div>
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
      <div className="space-y-3">{children}</div>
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
  const [meter] = useState(() => speedMeter())
  const sent = useRef(0)
  const done = useRef(onUploaded)
  useEffect(() => {
    done.current = onUploaded
  })

  const update = (id: number, patch: Partial<UploadItem>) => setItems((xs) => xs.map((x) => (x.id === id ? { ...x, ...patch } : x)))

  const pump = async () => {
    if (running.current) return
    running.current = true
    meter.reset()
    try {
      for (let it = pending.current.shift(); it; it = pending.current.shift()) {
        if (it.ctrl.signal.aborted) continue
        const id = it.id
        update(id, { state: 'run' })
        try {
          // Große Dateien melden zuerst, was der Server schon hat. Das wurde nicht jetzt übertragen.
          let last = it.file.size > chunkSize ? undefined : 0
          const saved = await sendFile(it, (loaded) => {
            if (last !== undefined) sent.current += Math.max(0, loaded - last)
            last = loaded
            meter.add(sent.current)
            update(id, { loaded })
          })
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

  const prioritize = (it: UploadItem) => {
    const queue = pending.current
    const index = queue.findIndex(q => q.ctrl === it.ctrl && !q.ctrl.signal.aborted)
    if (index < 0) return
    const [next] = queue.splice(index, 1)
    queue.unshift(next)
    const order = new Map(queue.map((q,i) => [q.ctrl,i]))
    setItems(xs => [...xs.filter(x=>x.state!=='wait'), ...xs.filter(x=>x.state==='wait')
      .sort((a,b)=>(order.get(a.ctrl) ?? Infinity) - (order.get(b.ctrl) ?? Infinity))])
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

  return { items, add, cancel, resume, prioritize, clear, busy, speed: () => meter.rate() }
}

// UploadList schwebt unten rechts über dem Inhalt.
function UploadList({ uploads, pace }: { uploads: Uploads; pace?: string }) {
  const { t, lang } = usePrefs()
  if (uploads.items.length === 0) return null
  const firstWaiting = uploads.items.find(x=>x.state==='wait')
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
      className="glass-strong absolute right-3 bottom-3 left-3 z-20 group-has-[.files-pane.flex_[data-bar]]/work:bottom-29 max-h-[60%] animate-fade-in overflow-hidden rounded-xl ring-1 ring-stone-200 sm:left-auto sm:w-96 dark:ring-ora-purple/30"
    >
      <div className="ora-fill-3 h-0.5" aria-hidden="true" />
      <div className="flex items-center justify-between gap-3 px-4 pt-3 pb-2">
        <h2 className="flex items-center gap-2 text-sm font-semibold">
          <Icon name="upload" className="size-4 text-brand-600 dark:text-brand-400" />
          {t('Hochladen', 'Uploads')}
        </h2>
        {uploads.busy
          ? pace && <span className="truncate text-xs text-stone-600 tabular-nums dark:text-stone-400">{pace}</span>
          : <IconButton icon="x" label={t('Liste schließen', 'Close list')} onClick={uploads.clear} />}
      </div>
      <ul className="scroll-thin max-h-64 space-y-3 overflow-y-auto px-4 pb-4">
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
              <p data-files-place={it.dir} title={it.dir} className="truncate text-xs text-stone-600 dark:text-stone-400">{t(`nach ${it.dir}`, `to ${it.dir}`)}</p>
              {it.state==='wait' && firstWaiting!==it && <Button size="sm" variant="ghost" aria-label={t('Als Nächstes','Upload next')+' · '+it.file.name} onClick={()=>uploads.prioritize(it)}>{t('Als Nächstes','Upload next')}</Button>}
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
