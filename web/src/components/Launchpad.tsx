// Apps auf der Startseite: frei anordnenbare Kacheln der installierten Apps (die
// Systemprogramme liegen im Dock), eigener Links (/home/links, Schlüssel "link:<id>")
// und Ordner (/home/folders, Schlüssel "folder:<id>"). Die Reihenfolge speichert der
// Server pro Benutzer (/home/order); Bewegungen laufen per FLIP über die Web Animations API.
//
//  • Rechtsklick bzw. langes Drücken (Touch) öffnet das Kachelmenü; Apps lassen sich dort
//    starten, stoppen und neu starten. Im Ordner (Apps und Links) per Rechtsklick oder „⋯“.
//  • Eine Kachel, die gerade installiert wird, öffnet den laufenden Schritt.
//  • Gedrückt halten und ziehen verschiebt eine Kachel (Maus: einfach ziehen).
//  • Eine Kachel mittig auf eine andere ziehen legt einen Ordner an bzw. legt sie hinein.
//  • „Anordnen“ (Menü oder Tastatur) erlaubt Pfeiltasten, A–Z und Zurücksetzen.
import { useEffect, useId, useLayoutEffect, useMemo, useRef, useState, type KeyboardEvent, type MouseEvent, type PointerEvent } from 'react'
import { api, enc, errorText, sessionEnd, type S } from '../api/client'
import { useApi, type Loaded } from '../lib/useApi'
import { usePrefs } from '../lib/prefs'
import { useSession } from '../lib/session'
import { Link, navigate } from '../lib/router'
import { TileMenu, type TileMenuItem } from './TileMenu'
import { AppRemoveModal } from './AppRemove'
import { AppUsageModal } from './AppUsage'
import { JobProgress } from './JobProgress'
import { installStep, useAppInstalls, type InstallStep } from '../lib/appInstalls'
import { toggleFavorite, useHomePrefs } from '../lib/homePrefs'
import { useAppUsage } from '../lib/useAppUsage'
import { useEnergy } from '../lib/liveStats'
import { cpuUsage, percent, ramUsage } from '../lib/format'
import { appState } from '../lib/labels'
import { playMotion } from '../lib/motion'
import { appIconUrl } from '../lib/appIcon'
import { saveHomeLinks, useHomeIcons } from '../lib/homeIcons'
import { TileImageModal, useTileImage, type TileImageTarget } from './TileImage'
import { Alert, Button, ErrorText, Modal, TextField, cx } from './ui'
import { type TileColor } from './AppIcon'
import { Icon } from './icons'
import { useLongPress, type LongPressStart } from '../lib/useLongPress'

type Item = { key: string; name: string; tile: TileColor; app?: S['App']; link?: S['HomeLink']; folder?: S['HomeFolder']; kids?: Item[] }
type Pos = { x: number; y: number }

// Leuchten hinter der Kachel beim Überfahren – passend zur Kachelfarbe.
const glow: Record<TileColor, string> = {
  brand: 'bg-[#ff4d9a]',
  teal: 'bg-[#06d6a0]',
  slate: 'bg-[#8a8ab0]',
  amber: 'bg-[#ffb000]',
  violet: 'bg-[#8338ec]',
  blue: 'bg-[#00b4d8]',
  rose: 'bg-[#ff006e]',
  stone: 'bg-[#a0a0b8]',
  graphite: 'bg-[#6a6a85]',
  fuchsia: 'bg-[#d000ff]',
  orange: 'bg-[#ff5400]',
  green: 'bg-[#3fbf6f]',
}

const hashTiles: TileColor[] = ['brand', 'violet', 'blue', 'teal', 'orange']
function hashColor(s: string): TileColor {
  let h = 0
  for (const c of s) h = (h * 31 + (c.codePointAt(0) ?? 0)) | 0
  return hashTiles[Math.abs(h) % hashTiles.length]
}

// merge ordnet die Kacheln nach der gespeicherten Reihenfolge; Unbekanntes fällt weg,
// Neues (z. B. frisch installierte Apps) kommt ans Ende.
function merge(items: Item[], order?: string[]): Item[] {
  if (!order || order.length === 0) return items
  const rest = new Map(items.map((i) => [i.key, i]))
  const out: Item[] = []
  for (const k of order) {
    const it = rest.get(k)
    if (it) {
      out.push(it)
      rest.delete(k)
    }
  }
  for (const it of items) if (rest.has(it.key)) out.push(it)
  return out
}

// Adresse ergänzen: ohne Schema bekommen IP-Adressen und Namen ohne Punkt
// (z. B. „router:8080“) http://, alles andere https://.
function normalizeUrl(raw: string): string {
  const v = raw.trim()
  if (!v || /^[a-z][a-z0-9+.-]*:\/\//i.test(v)) return v
  const host = v.split(/[/?#]/)[0]
  const local = /^(\d{1,3}\.){3}\d{1,3}(:\d+)?$/.test(host) || /^\[[0-9a-f:]+\](:\d+)?$/i.test(host) || !host.includes('.')
  return (local ? 'http://' : 'https://') + v
}

function linkUrlOk(v: string): boolean {
  try {
    const u = new URL(v)
    return (u.protocol === 'http:' || u.protocol === 'https:') && !!u.hostname && !u.username && !u.password
  } catch {
    return false
  }
}

function hostOf(v: string): string {
  try {
    return new URL(v).host
  } catch {
    return v
  }
}

const newLinkId = () => Date.now().toString(36) + Math.random().toString(36).slice(2, 8)

const stateDot: Record<S['App']['state'], string> = {
  running: 'bg-ora-green shadow-[0_0_6px_rgb(6_214_160/0.8)]',
  stopped: 'bg-stone-400',
  error: 'bg-red-500',
  partial: 'bg-ora-yellow',
  installing: 'bg-ora-yellow animate-pulse',
  updating: 'bg-ora-yellow animate-pulse',
  removing: 'bg-ora-yellow animate-pulse',
}

const still = () => typeof Element.prototype.animate !== 'function' || window.matchMedia('(prefers-reduced-motion: reduce)').matches
const same = (a: string[], b: string[]) => a.length === b.length && a.every((k, i) => k === b[i])

const tileGrid =
  'grid grid-cols-[repeat(auto-fill,minmax(4.5rem,1fr))] gap-x-1 gap-y-3 @md:grid-cols-[repeat(auto-fill,minmax(5.75rem,1fr))] @3xl:grid-cols-[repeat(auto-fill,minmax(6.5rem,1fr))]'
const tileCls =
  'group relative flex h-full w-full flex-col items-center gap-2 rounded-2xl px-0.5 pt-3 pb-2 text-center outline-none select-none [-webkit-touch-callout:none] hover:bg-white/50 focus-visible:ring-2 focus-visible:ring-brand-500 dark:hover:bg-white/[0.04]'
const labelCls = 'line-clamp-2 w-full text-xs leading-tight font-semibold hyphens-auto [overflow-wrap:anywhere] @xl:text-sm'
const tileActionCls =
  'absolute z-10 grid size-8 place-items-center rounded-full bg-ink text-white shadow-md hover:bg-brand-600 focus-visible:ring-2 focus-visible:ring-brand-500 dark:bg-white dark:text-ink'
const iconBox = 'size-16 @3xl:size-18'
// Zeitstempel für das Verweilen am Kachelrand (nur in Ereignissen genutzt, nie beim Rendern).
const nowMs = () => performance.now()

export function Launchpad({ apps, active = true }: { apps: Loaded<{ apps: S['App'][] }>; active?: boolean }) {
  const { t, lang } = usePrefs()
  const { isAdmin, user } = useSession()
  const installs = useAppInstalls(isAdmin, apps)
  // Auf Wunsch CPU und RAM unter den Symbolen; ohne Wunsch wird nichts gemessen.
  const [prefs, setPrefs] = useHomePrefs(user.id)
  const wantStats = prefs.stats
  const showStats = isAdmin && wantStats
  const usage = useAppUsage(showStats && active, useEnergy() === 'eco' ? 20000 : 8000)
  const saved = useApi<S['HomeOrder']>('/home/order')
  const links = useApi<S['HomeLinks']>('/home/links')
  const folders = useApi<S['HomeFolders']>('/home/folders')

  const [session] = useState(sessionEnd)
  const [local, setLocal] = useState<string[] | null>(null)
  // Optimistische Kopie der Ordner: Änderungen sind sofort sichtbar, der Server folgt.
  const [localFolders, setLocalFolders] = useState<S['HomeFolder'][] | null>(null)
  const [arranging, setArranging] = useState(false)
  const [dragKey, setDragKey] = useState<string | null>(null)
  const [dropKey, setDropKey] = useState<string | null>(null)
  const [err, setErr] = useState('')
  const [live, setLive] = useState('')
  const arrangeId = useId()
  const hintId = useId()
  const folderHintId = useId()
  // Dialog „Hinzufügen“: Auswahl (App-Store oder Link) bzw. Link-Formular.
  const [adder, setAdder] = useState<null | { step: 'choose' } | { step: 'link'; id?: string; name: string; url: string }>(null)
  const addChoice = 'ora-press ora-add-choice relative flex items-center gap-3 rounded-2xl border border-stone-200 bg-stone-50/60 p-4 text-left hover:border-brand-400 hover:bg-brand-50/60 focus-visible:ring-2 focus-visible:ring-brand-500 sm:flex-col sm:items-start dark:border-white/10 dark:bg-white/[0.03] dark:hover:bg-white/[0.07]'
  const linkChoice = useRef<HTMLButtonElement>(null)
  const linkForm = useRef<HTMLFormElement>(null)
  const step = adder?.step
  const previousStep = useRef(step)
  useLayoutEffect(() => {
    // Der Dialog bleibt beim Schrittwechsel offen, der bisherige Fokus fällt weg.
    if (step === 'link') linkForm.current?.querySelector<HTMLInputElement>('[data-autofocus]')?.focus()
    if (step === 'choose' && previousStep.current === 'link') linkChoice.current?.focus()
    previousStep.current = step
  }, [step])
  const [linkErr, setLinkErr] = useState('')
  const [linkBusy, setLinkBusy] = useState(false)
  // Kontextmenü (Rechtsklick / langes Drücken / „⋯“) und was daraus folgt.
  const [menu, setMenu] = useState<{ key: string; x: number; y: number; box?: Element | null } | null>(null)
  const menuFrom = useRef<HTMLElement | null>(null)
  // Kachel, die nach dem nächsten Rendern den Fokus bekommt
  const focusKey = useRef<string | null>(null)
  const [confirmLink, setConfirmLink] = useState<S['HomeLink'] | null>(null)
  const [removeApp, setRemoveApp] = useState<S['App'] | null>(null)
  const [imageFor, setImageFor] = useState<TileImageTarget | null>(null)
  const customIcons = useHomeIcons()
  // Bild im Link-Formular: erst „Speichern“ übernimmt es zusammen mit Name und Adresse.
  const link = adder?.step === 'link' ? adder : null
  const linkIcon = link?.id ? customIcons['link:' + link.id] : undefined
  const linkImage = useTileImage({ name: link?.name ?? '', current: linkIcon, busy: linkBusy, removable: true })
  const linkImageId = useId()
  const [job, setJob] = useState<{ id: string; title: string; error?: string } | null>(null)
  const [usageFor, setUsageFor] = useState('')
  // Neue Ordner und „Umbenennen“ öffnen direkt die Bearbeitung.
  const [folderOpen, setFolderOpen] = useState<{ id: string; name: string; editing: boolean } | null>(null)

  const items = useMemo<Item[]>(() => {
    const out: Item[] = (apps.data?.apps ?? []).map((a) => ({ key: 'app:' + a.id, name: a.name, tile: hashColor(a.name), app: a }))
    for (const l of links.data?.links ?? []) out.push({ key: 'link:' + l.id, name: l.name, tile: hashColor(l.url), link: l })
    return out
  }, [apps.data, links.data])
  const byKey = useMemo(() => new Map(items.map((i) => [i.key, i])), [items])
  const folderList = useMemo(() => localFolders ?? folders.data?.folders ?? [], [localFolders, folders.data])

  // Raster: alles, was in keinem Ordner liegt, plus die Ordner selbst (leere bleiben unsichtbar).
  const grid = useMemo<Item[]>(() => {
    const inFolder = new Set(folderList.flatMap((f) => f.items))
    const out = items.filter((i) => !inFolder.has(i.key))
    for (const f of folderList) {
      const kids = f.items.map((k) => byKey.get(k)).filter((x): x is Item => !!x)
      if (kids.length) out.push({ key: 'folder:' + f.id, name: f.name, tile: hashColor(f.id), folder: f, kids })
    }
    return out
  }, [items, byKey, folderList])

  // Ordner-Dialog: Inhalt des geöffneten Ordners
  const openF = folderOpen ? folderList.find((f) => f.id === folderOpen.id) : undefined
  // Beim Ziehen nur die Vorschau ändern. Erst beim Loslassen den Ordner speichern.
  const [folderPreview, setFolderPreview] = useState<string[]>()
  const kids = openF ? grid.find((it) => it.folder === openF)?.kids ?? [] : []
  const openKids = merge(kids, folderPreview)

  const ordered = merge(grid, local ?? saved.data?.order)
  const waiting = saved.loading || links.loading || folders.loading || (isAdmin && apps.loading)
  // Erst anordnen, wenn alles geladen ist – sonst würde eine halbe Liste gespeichert.
  const locked = waiting || (isAdmin && !apps.data) || !links.data || !folders.data
  const visible = ordered
  const activeTiles = openF ? openKids : visible
  const showAdd = !arranging
  const findItem = (key: string) => visible.find((i) => i.key === key) ?? byKey.get(key)
  // Installationsstand einer Kachel; bei Ordnern gemeinsam für die Apps darin.
  const stepOf = (it: Item) =>
    installStep((it.kids ?? [it]).flatMap((k) => (k.app?.state === 'installing' ? [k.app.id] : [])), installs)
  const stepText = (s: InstallStep) =>
    s.waiting ? t('Wartet auf Installation', 'Waiting to install') : appState('installing', t).text + (s.percent === undefined ? '' : ' · ' + percent(s.percent, lang))
  const countText = (n: number) => (n === 1 ? t('1 Element', '1 item') : t(`${n} Elemente`, `${n} items`))

  /* ------------------------------------------------------------ Links */
  const openAdder = () => {
    setLinkErr('')
    setAdder(isAdmin ? { step: 'choose' } : { step: 'link', name: '', url: '' })
  }
  const editLink = (l: S['HomeLink']) => {
    setLinkErr('')
    setAdder({ step: 'link', id: l.id, name: l.name, url: l.url })
  }
  const closeAdder = () => {
    linkImage.reset()
    setAdder(null)
  }
  // Der Server ersetzt die ganze Liste: ohne geladenen Stand gingen alle übrigen Links verloren.
  const saveLinks = async (change: (cur: S['HomeLink'][]) => S['HomeLink'][], icon?: S['HomeLinksRequest']['icon']): Promise<boolean> => {
    setLinkBusy(true)
    setLinkErr('')
    try {
      const next = change((links.data ?? (await api.get<S['HomeLinks']>('/home/links'))).links)
      if (session.aborted) return false
      const done = await saveHomeLinks({ links: next, icon })
      if (session.aborted) return false
      links.set({ links: done.links })
      closeAdder()
      return true
    } catch (e) {
      setLinkErr(errorText(e))
      return false
    } finally {
      setLinkBusy(false)
    }
  }
  const submitLink = () => {
    if (linkBusy || linkImage.working || !link) return
    const name = link.name.trim()
    const url = normalizeUrl(link.url)
    if (!name) return setLinkErr(t('Bitte einen Namen eingeben.', 'Please enter a name.'))
    if (!linkUrlOk(url))
      return setLinkErr(t('Bitte eine gültige Adresse eingeben, z. B. https://beispiel.de oder 192.168.1.1.', 'Please enter a valid address, e.g. https://example.com or 192.168.1.1.'))
    setLinkErr('')
    if (linkImage.missing)
      return linkImage.fail(t('Das Bild ist noch nicht geladen. Bitte erst „Laden“ wählen oder die Bild-URL leeren.', 'The image has not been loaded yet. Please choose “Load” first or clear the image URL.'))
    const id = link.id ?? newLinkId()
    const image = linkImage.draft
    void saveLinks(
      (cur) => (link.id ? cur.map((l) => (l.id === id ? { ...l, name, url } : l)) : [...cur, { id, name, url }]),
      image === undefined || image === (linkIcon ?? '') ? undefined : { key: 'link:' + id, image },
    )
  }
  // Das Bild räumt der Server mit dem Link auf.
  const removeLink = async (id: string, name: string) => {
    if (!(await saveLinks((cur) => cur.filter((l) => l.id !== id)))) return
    setConfirmLink(null)
    setLive(t(`„${name}“ entfernt.`, `“${name}” removed.`))
    const key = 'link:' + id
    if (!locked && folderList.some((f) => f.items.includes(key))) saveFolders(folderList.map((f) => ({ ...f, items: f.items.filter((k) => k !== key) })))
    // Im Ordner fiele der Fokus mit der Kachel weg: weiter zur nächsten. Ein leerer Ordner schließt.
    const i = openKids.findIndex((k) => k.key === key)
    if (i < 0 || !openF) return
    const near = openKids[i + 1] ?? openKids[i - 1]
    if (near) {
      focusKey.current = near.key
      return
    }
    const j = visible.findIndex((x) => x.key === 'folder:' + openF.id)
    focusKey.current = (visible[j + 1] ?? visible[j - 1])?.key ?? null
    setFolderOpen(null)
  }

  /* ------------------------------------------------------------ Refs */
  const ulRef = useRef<HTMLUListElement>(null)
  const folderRef = useRef<HTMLUListElement>(null)
  // Nur auf Home kann eine Kachel beim Ablegen einen neuen Ordner bilden.
  const drag = useRef({ key: '', folderId: undefined as string | undefined, id: -1, x0: 0, y0: 0, gx: 0, gy: 0, on: false, lx: 0, ly: 0, k0: [] as string[], zones: false })
  const flip = useRef<Map<string, Pos> | null>(null)
  const pending = useRef(false)
  const keysRef = useRef<string[]>([])
  const focusArrange = useRef(false)
  const touchRef = useRef(false)
  const known = useRef<WeakSet<Element>>(new WeakSet())
  const auto = useRef<{ raf: number; el: HTMLElement | null }>({ raf: 0, el: null })
  const saver = useRef<{ timer: number; keys: string[] | null; chain: Promise<unknown> }>({ timer: 0, keys: null, chain: Promise.resolve() })
  const dropRef = useRef<string | null>(null)
  const dwell = useRef<{ key: string; t: number; x: number; y: number } | null>(null)
  const unlisten = useRef<(() => void) | null>(null)
  const folderSave = useRef<{ chain: Promise<void>; seq: number }>({ chain: Promise.resolve(), seq: 0 })
  // Aktuelle Fassungen für die window-Listener eines laufenden Ziehens.
  const h = useRef<{ dragTo: (x: number, y: number) => void; endDrag: (drop: boolean) => void } | null>(null)

  /* ------------------------------------------------------------ Hilfen */
  const activeGrid = () => folderRef.current ?? ulRef.current
  const lis = () => Array.from(activeGrid()?.querySelectorAll<HTMLLIElement>(':scope > li[data-key]') ?? [])
  const liOf = (key: string) => lis().find((li) => li.dataset.key === key) ?? null
  const nameOf = (key: string) => findItem(key)?.name ?? ''

  // snapshot merkt sich die Positionen vor einer Änderung (das „First“ von FLIP).
  const snapshot = () => {
    const m = new Map<string, Pos>()
    for (const li of lis()) {
      const r = li.getBoundingClientRect()
      m.set(li.dataset.key ?? '', { x: r.left, y: r.top })
    }
    flip.current = m
  }

  // Nacheinander senden – sonst kann eine ältere Reihenfolge die neuere überholen.
  const sendOrder = (order: string[]) => {
    const s = saver.current
    s.chain = s.chain.then(async () => {
      if (session.aborted) return
      try {
        await api.put<S['HomeOrder']>('/home/order', { order })
        setErr('')
      } catch (e) {
        setErr(errorText(e))
      }
    })
  }
  const flush = () => {
    const s = saver.current
    window.clearTimeout(s.timer)
    s.timer = 0
    const order = s.keys
    s.keys = null
    if (order) sendOrder(order)
  }
  const persist = (keys: string[]) => {
    const s = saver.current
    s.keys = keys
    window.clearTimeout(s.timer)
    s.timer = window.setTimeout(flush, 400)
  }

  // saveFolders zeigt den neuen Stand sofort und schickt ihn der Reihe nach an den Server –
  // ist schon ein neuerer Stand unterwegs, entfällt der ältere.
  const saveFolders = (next: S['HomeFolder'][]) => {
    // Nur wirklich leere Ordner entfernen. Apps können vorübergehend fehlen
    // oder für den angemeldeten Benutzer unsichtbar sein.
    const clean = next.filter((f) => f.items.length > 0)
    setLocalFolders(clean)
    const fs = folderSave.current
    const n = ++fs.seq
    fs.chain = fs.chain.then(async () => {
      if (session.aborted || n !== fs.seq) return
      try {
        await api.put<S['HomeFolders']>('/home/folders', { folders: clean })
        setErr('')
      } catch (e) {
        if (session.aborted || n !== fs.seq) return
        setErr(errorText(e))
        setLocalFolders(null)
        await folders.reload()
      }
    })
  }

  // Nur die sichtbaren Plätze neu besetzen. Unbekannte Einträge und andere
  // Ordner bleiben unverändert, auch wenn gerade eine App verschwindet.
  const saveFolderOrder = (keys: string[]) => {
    if (!openF || locked || keys.length !== kids.length) return
    const order = new Set(keys)
    if (!kids.every((it) => order.has(it.key))) return
    let i = 0
    const items = openF.items.map((k) => (byKey.has(k) ? keys[i++] : k))
    saveFolders(folderList.map((f) => (f === openF ? { ...f, items } : f)))
  }

  // commit übernimmt Reihenfolge und Ordner gemeinsam (mit FLIP-Animation).
  const commit = (keys: string[], next: S['HomeFolder'][]) => {
    snapshot()
    keysRef.current = keys
    setLocal(keys)
    persist(keys)
    saveFolders(next)
  }

  const announce = (key: string, keys: string[]) => {
    const name = nameOf(key)
    const j = keys.indexOf(key) + 1
    setLive(t(`${name}: Position ${j} von ${keys.length}`, `${name}: position ${j} of ${keys.length}`))
  }

  // place hält die gezogene Kachel unter dem Zeiger – auch nachdem sie im DOM gewandert ist.
  const place = () => {
    const d = drag.current
    const ul = activeGrid()
    const li = ul ? liOf(d.key) : null
    if (!ul || !li) return
    const u = ul.getBoundingClientRect()
    li.style.transform = `translate(${d.lx - d.gx - u.left - li.offsetLeft}px, ${d.ly - d.gy - u.top - li.offsetTop}px)`
  }

  const move = (a: string, b: string | null) => {
    const keys = [...keysRef.current]
    const i = keys.indexOf(a)
    if (i < 0) return
    keys.splice(i, 1)
    let j = keys.length
    if (b !== null) {
      const jb = keys.indexOf(b)
      if (jb < 0) return
      j = i <= jb ? jb + 1 : jb
    }
    keys.splice(j, 0, a)
    if (same(keys, keysRef.current)) return
    snapshot()
    keysRef.current = keys
    pending.current = true
    if (drag.current.folderId) setFolderPreview(keys)
    else setLocal(keys)
  }

  const setDrop = (k: string | null) => {
    if (dropRef.current === k) return
    dropRef.current = k
    setDropKey(k)
  }

  // hitTest: Liegt der Zeiger über einer anderen Kachel, nimmt die gezogene deren Platz ein.
  // Mit Ablagezonen: mittig darüber = Ordner (Ziel leuchtet), am Rand kurz verweilen = verschieben.
  const hitTest = () => {
    if (pending.current) return
    const d = drag.current
    const ul = activeGrid()
    if (!ul) return
    const u = ul.getBoundingClientRect()
    const x = d.lx - u.left
    const y = d.ly - u.top
    const all = lis()
    const zones = d.zones && !d.key.startsWith('folder:')
    for (const li of all) {
      const k = li.dataset.key ?? ''
      if (k === d.key) continue
      if (x >= li.offsetLeft && x < li.offsetLeft + li.offsetWidth && y >= li.offsetTop && y < li.offsetTop + li.offsetHeight) {
        if (zones) {
          const rx = (x - li.offsetLeft) / li.offsetWidth
          const ry = (y - li.offsetTop) / li.offsetHeight
          if (rx > 0.2 && rx < 0.8 && ry > 0.08 && ry < 0.72) {
            dwell.current = null
            setDrop(k)
            return
          }
          setDrop(null)
          // Verschieben erst, wenn der Zeiger am Rand kurz ruht – wer nur darüber hinweg
          // zur Mitte zieht (z. B. langsamer Finger), soll nicht umsortieren.
          const w = dwell.current
          if (!w || w.key !== k || Math.hypot(d.lx - w.x, d.ly - w.y) > 10) {
            dwell.current = { key: k, t: nowMs(), x: d.lx, y: d.ly }
            return
          }
          if (nowMs() - w.t < 180) return
          dwell.current = null
        }
        move(d.key, k)
        return
      }
    }
    dwell.current = null
    setDrop(null)
    const last = all[all.length - 1]
    if (!last || last.dataset.key === d.key) return
    const bottom = last.offsetTop + last.offsetHeight
    if (y >= bottom || (y >= last.offsetTop && x >= last.offsetLeft + last.offsetWidth)) move(d.key, null)
  }

  const cols = () => {
    const all = lis()
    if (all.length === 0) return 1
    const top = all[0].offsetTop
    let c = 0
    for (const li of all) {
      if (li.offsetTop !== top) break
      c++
    }
    return Math.max(1, c)
  }

  // Auto-Scroll, wenn die Kachel an den oberen oder unteren Rand gezogen wird; prüft außerdem
  // ein offenes „Verweilen“ am Kachelrand, auch wenn der Zeiger stillsteht.
  const startAuto = () => {
    const a = auto.current
    let el = activeGrid()?.parentElement ?? null
    while (el && !/(auto|scroll)/.test(getComputedStyle(el).overflowY)) el = el.parentElement
    a.el = el
    const tick = () => {
      const d = drag.current
      if (!d.on) {
        a.raf = 0
        return
      }
      const r = a.el ? a.el.getBoundingClientRect() : { top: 0, bottom: window.innerHeight }
      const E = 56
      let v = 0
      if (d.ly < r.top + E) v = -Math.min(1.5, (r.top + E - d.ly) / E) * 14
      else if (d.ly > r.bottom - E) v = Math.min(1.5, (d.ly - (r.bottom - E)) / E) * 14
      if (v) {
        if (a.el) a.el.scrollTop += v
        else window.scrollBy(0, v)
        place()
        hitTest()
      } else if (dwell.current) hitTest()
      a.raf = requestAnimationFrame(tick)
    }
    cancelAnimationFrame(a.raf)
    a.raf = requestAnimationFrame(tick)
  }

  const dragTo = (x: number, y: number) => {
    const d = drag.current
    d.lx = x
    d.ly = y
    if (!d.on) {
      if (Math.hypot(x - d.x0, y - d.y0) < 4) return
      d.on = true
      for (const an of liOf(d.key)?.getAnimations?.() ?? []) an.cancel()
      setMenu(null)
      setDragKey(d.key)
      startAuto()
    }
    place()
    hitTest()
  }

  const moveInto = (key: string, fid: string) => {
    const f = folderList.find((x) => x.id === fid)
    if (!f || locked || !byKey.has(key) || folderList.some((x) => x.items.includes(key))) return
    if (f.items.length >= 200) return setErr(t('Der Ordner enthält bereits 200 Elemente.', 'This folder already contains 200 items.'))
    commit(
      keysRef.current.filter((k) => k !== key),
      folderList.map((x) => (x.id === fid ? { ...x, items: [...x.items, key] } : x)),
    )
    focusKey.current = 'folder:' + fid
    setLive(t(`„${nameOf(key)}“ in Ordner „${f.name}“ gelegt.`, `“${nameOf(key)}” moved to folder “${f.name}”.`))
  }

  // dropOnto legt key in den Ordner target bzw. macht aus zwei Kacheln einen neuen Ordner.
  const dropOnto = (key: string, target: string) => {
    if (target.startsWith('folder:')) return moveInto(key, target.slice(7))
    const keys = keysRef.current.filter((k) => k !== key)
    if (folderList.length >= 50) {
      setErr(t('Es sind höchstens 50 Ordner möglich.', 'At most 50 folders are possible.'))
      return
    }
    const f: S['HomeFolder'] = { id: newLinkId(), name: t('Neuer Ordner', 'New folder'), items: [target, key] }
    commit(
      keys.map((k) => (k === target ? 'folder:' + f.id : k)),
      [...folderList, f],
    )
    setLive(t(`Ordner aus „${nameOf(target)}“ und „${nameOf(key)}“ angelegt.`, `Folder created from “${nameOf(target)}” and “${nameOf(key)}”.`))
    setFolderOpen({ id: f.id, name: f.name, editing: true })
  }

  // endDrag legt die Kachel weich ab und speichert, falls sich etwas geändert hat.
  // drop=false (Abbruch): kein Ablegen in einen Ordner.
  const endDrag = (drop = true) => {
    const d = drag.current
    d.id = -1
    cancelAnimationFrame(auto.current.raf)
    auto.current.raf = 0
    unlisten.current?.()
    unlisten.current = null
    dwell.current = null
    const target = dropRef.current
    setDrop(null)
    if (!d.on) return
    d.on = false
    const li = liOf(d.key)
    const into = drop && target !== null && target !== d.key
    if (li) {
      const from = li.style.transform
      li.style.transform = ''
      if (from && !into) playMotion(li, 'lp-drop', [{ transform: from }, { transform: 'none' }], 260)
    }
    setDragKey(null)
    if (into) {
      dropOnto(d.key, target)
      return
    }
    const keys = keysRef.current
    if (d.folderId) {
      setFolderPreview(undefined)
      if (!drop || d.folderId !== openF?.id) return
    }
    if (!same(keys, d.k0)) {
      if (d.folderId) saveFolderOrder(keys)
      else persist(keys)
      announce(d.key, keys)
    }
  }

  // Beim Anordnen direkt ab pointerdown, sonst nach dem Start durch useLongPress.
  // window verfolgt den Zeiger auch dann weiter, wenn die Kachel im DOM wandert.
  const beginDrag = (key: string, s: LongPressStart, el: HTMLElement) => {
    if (locked || drag.current.id !== -1) return
    const li = el.closest('li')
    if (!li) return
    const r = li.getBoundingClientRect()
    drag.current = {
      key, folderId: openF?.id, id: s.pointerId, x0: s.x0, y0: s.y0,
      gx: s.x0 - r.left, gy: s.y0 - r.top, on: false, lx: s.x, ly: s.y,
      k0: keysRef.current, zones: !openF && !arranging,
    }
    try {
      el.setPointerCapture(s.pointerId)
    } catch {
      // Zeiger schon weg – die window-Listener reichen.
    }
    const onMove = (e: globalThis.PointerEvent) => {
      if (e.pointerId === drag.current.id) h.current?.dragTo(e.clientX, e.clientY)
    }
    const onUp = (e: globalThis.PointerEvent) => {
      if (e.pointerId === drag.current.id) h.current?.endDrag(true)
    }
    const onCancel = (e: globalThis.PointerEvent) => {
      if (e.pointerId === drag.current.id) h.current?.endDrag(false)
    }
    const onBlur = () => h.current?.endDrag(false)
    const onKey = (e: globalThis.KeyboardEvent) => {
      if (e.key !== 'Escape') return
      e.preventDefault()
      h.current?.endDrag(false)
    }
    window.addEventListener('pointermove', onMove)
    window.addEventListener('pointerup', onUp)
    window.addEventListener('pointercancel', onCancel)
    window.addEventListener('blur', onBlur)
    window.addEventListener('keydown', onKey)
    unlisten.current = () => {
      window.removeEventListener('pointermove', onMove)
      window.removeEventListener('pointerup', onUp)
      window.removeEventListener('pointercancel', onCancel)
      window.removeEventListener('blur', onBlur)
      window.removeEventListener('keydown', onKey)
    }
    dragTo(s.x, s.y)
  }

  const lp = useLongPress({
    onLong: (key, x, y, el) => {
      if (drag.current.on) return
      menuFrom.current = el
      setMenu({ key, x, y, box: el.closest('dialog') })
    },
    onDrag: locked ? undefined : beginDrag,
    disabled: arranging && !openF,
  })

  /* ------------------------------------------------------------ Layout-Effekte */
  useLayoutEffect(() => {
    h.current = { dragTo, endDrag }
  })

  useEffect(() => {
    const s = saver.current
    const a = auto.current
    const u = unlisten
    return () => {
      u.current?.()
      cancelAnimationFrame(a.raf)
      window.clearTimeout(s.timer)
      const order = s.keys
      if (order) void s.chain.then(() => {
        if (!session.aborted) return api.put('/home/order', { order })
      }).catch(() => {})
    }
  }, [session])

  useLayoutEffect(() => {
    keysRef.current = activeTiles.map((i) => i.key)
    pending.current = false
    const ul = activeGrid()
    if (!ul) return
    const calm = still()
    const u = ul.getBoundingClientRect()
    const first = flip.current
    flip.current = null
    const d = drag.current
    let fresh = 0
    for (const li of lis()) {
      const key = li.dataset.key ?? ''
      if (!known.current.has(li)) {
        // Auftritt neuer Kacheln, leicht versetzt
        known.current.add(li)
        if (!calm)
          playMotion(li, 'lp-enter', [
            { opacity: 0.4, transform: 'translateY(10px) scale(.96)' },
            { opacity: 1, transform: 'none' },
          ], 340, Math.min(fresh, 7) * 24)
        fresh++
        continue
      }
      const f = first?.get(key)
      if (!f || calm || (d.on && key === d.key)) continue
      const dx = f.x - (u.left + li.offsetLeft)
      const dy = f.y - (u.top + li.offsetTop)
      if (Math.abs(dx) < 0.5 && Math.abs(dy) < 0.5) continue
      for (const an of li.getAnimations?.() ?? []) if (an.id === 'lp-flip') an.cancel()
      playMotion(li, 'lp-flip', [{ transform: `translate(${dx}px, ${dy}px)` }, { transform: 'none' }], 240)
    }
    if (d.on) place()
    if (focusKey.current) {
      const k = focusKey.current
      focusKey.current = null
      const li = liOf(k)
      li?.querySelector<HTMLElement>(':scope > a, :scope > button')?.focus()
    }
    if (focusArrange.current) {
      focusArrange.current = false
      document.getElementById(arrangeId)?.focus()
    }
  })

  /* ------------------------------------------------------------ Aktionen */
  // focus: welche Kachel danach den Fokus bekommt (null = keine).
  const startArrange = (focus: string | null) => {
    if (locked) return
    snapshot()
    setArranging(true)
    focusKey.current = focus
    setLive(t('Anordnen aktiv. Ziehe Kacheln oder nutze die Pfeiltasten.', 'Arranging. Drag tiles or use the arrow keys.'))
  }

  const finish = () => {
    endDrag(false)
    flush()
    snapshot()
    setArranging(false)
    focusArrange.current = true
    setLive(t('Anordnen beendet.', 'Arranging finished.'))
  }

  const sortAZ = () => {
    const keys = [...ordered].sort((a, b) => a.name.localeCompare(b.name, lang, { sensitivity: 'base' })).map((i) => i.key)
    if (
      same(
        keys,
        ordered.map((i) => i.key),
      )
    ) {
      setLive(t('Schon alphabetisch sortiert.', 'Already sorted alphabetically.'))
      return
    }
    snapshot()
    setLocal(keys)
    persist(keys)
    setLive(t('Alphabetisch sortiert.', 'Sorted alphabetically.'))
  }

  const reset = () => {
    snapshot()
    const s = saver.current
    window.clearTimeout(s.timer)
    s.keys = null
    setLocal([])
    sendOrder([])
    setLive(t('Standard-Reihenfolge wiederhergestellt.', 'Default order restored.'))
  }

  /* ------------------------------------------------------------ Ordner */
  const newFolderWith = (key: string) => {
    if (folderList.length >= 50) return setErr(t('Es sind höchstens 50 Ordner möglich.', 'At most 50 folders are possible.'))
    const f: S['HomeFolder'] = { id: newLinkId(), name: t('Neuer Ordner', 'New folder'), items: [key] }
    commit(
      keysRef.current.map((k) => (k === key ? 'folder:' + f.id : k)),
      [...folderList, f],
    )
    setFolderOpen({ id: f.id, name: f.name, editing: true })
  }

  // takeOut legt ein Element zurück neben den Ordner; ein leerer Ordner verschwindet.
  const takeOut = (fid: string, key: string) => {
    const f = folderList.find((x) => x.id === fid)
    if (!f) return
    const rest = f.items.filter((k) => k !== key)
    const fk = 'folder:' + fid
    const keys = visible.map((it) => it.key)
    const i = keys.indexOf(fk)
    const alive = rest.some((k) => byKey.has(k))
    if (alive) keys.splice(i < 0 ? keys.length : i + 1, 0, key)
    else if (i >= 0) keys.splice(i, 1, key)
    else keys.push(key)
    commit(keys, folderList.map((x) => (x.id === fid ? { ...x, items: rest } : x)))
    setLive(t(`„${nameOf(key)}“ aus dem Ordner genommen.`, `“${nameOf(key)}” taken out of the folder.`))
    if (alive) {
      const index = openKids.findIndex((it) => it.key === key)
      focusKey.current = (openKids[index + 1] ?? openKids[index - 1])?.key ?? null
    } else {
      setFolderOpen(null)
      focusKey.current = key
    }
  }

  // dissolve setzt den Inhalt an die Stelle des Ordners.
  const dissolve = (fid: string) => {
    const f = folderList.find((x) => x.id === fid)
    if (!f) return
    const fk = 'folder:' + fid
    const kids = f.items.filter((k) => byKey.has(k))
    const keys = visible.map((it) => it.key)
    const i = keys.indexOf(fk)
    if (i >= 0) keys.splice(i, 1, ...kids)
    else keys.push(...kids)
    commit(
      keys,
      folderList.filter((x) => x.id !== fid),
    )
    setFolderOpen(null)
    focusKey.current = kids[0] ?? null
    setLive(t(`Ordner „${f.name}“ aufgelöst.`, `Folder “${f.name}” dissolved.`))
  }

  // closeFolder übernimmt einen geänderten Namen (1–40 Zeichen, sonst bleibt der alte).
  const closeFolder = () => {
    if (drag.current.id !== -1) endDrag(false)
    const fo = folderOpen
    setFolderOpen(null)
    if (!fo) return
    focusKey.current = 'folder:' + fo.id
    const f = folderList.find((x) => x.id === fo.id)
    const name = fo.name.trim().slice(0, 40)
    if (!f || !name || name === f.name) return
    saveFolders(folderList.map((x) => (x.id === f.id ? { ...x, name } : x)))
    setLive(t(`Ordner heißt jetzt „${name}“.`, `Folder renamed to “${name}”.`))
  }

  /* ------------------------------------------------------------ Kontextmenü */
  // Rechtsklick beim Anordnen und im Ordner. Auf Touch gibt es „⋯“.
  const folderMenu = (it: Item) => !!it.link || (isAdmin && !!it.app)
  const onTileContext = (e: MouseEvent<HTMLElement>, key: string) => {
    e.preventDefault()
    const pt = (e.nativeEvent as { pointerType?: string }).pointerType
    if (pt === 'touch' || pt === 'pen' || (pt === undefined && touchRef.current && e.clientX !== 0)) return
    if (drag.current.on) return
    const el = e.currentTarget
    let x = e.clientX
    let y = e.clientY
    if (x === 0 && y === 0) {
      const r = el.getBoundingClientRect()
      x = r.left + r.width / 2
      y = r.top + r.height / 2
    }
    menuFrom.current = el
    setMenu({ key, x, y, box: el.closest('dialog') })
  }
  const closeMenu = (refocus: boolean) => {
    setMenu(null)
    if (refocus) menuFrom.current?.focus()
  }

  // Start, Stopp und Neustart laufen als Auftrag; der Dialog zeigt ihn live.
  const act = async (a: S['App'], action: 'start' | 'stop' | 'restart') => {
    const title =
      action === 'start'
        ? t(`${a.name} wird gestartet`, `Starting ${a.name}`)
        : action === 'stop'
          ? t(`${a.name} wird gestoppt`, `Stopping ${a.name}`)
          : t(`${a.name} wird neu gestartet`, `Restarting ${a.name}`)
    try {
      const r = await api.post<S['JobStarted']>(`/apps/${enc(a.id)}/actions`, { action })
      if (!session.aborted) setJob({ id: r.jobId, title })
    } catch (e) {
      if (!session.aborted) setJob({ id: '', title, error: errorText(e) })
    }
  }
  const settingsOf = (a: S['App']) => '/apps?view=installed&app=' + enc(a.id)
  /** Laufenden Installationsschritt zeigen; ohne bekannten Auftrag die App in der Verwaltung. */
  const showInstall = (a: S['App']) => {
    const id = installs.findLast((x) => x.app === a.id)?.id
    if (id) return setJob({ id, title: t(`${a.name} wird installiert`, `Installing ${a.name}`) })
    if (folderOpen) closeFolder()
    navigate(settingsOf(a))
  }
  const toggleStats = () => {
    setPrefs({ stats: !wantStats })
    setLive(wantStats ? t('CPU und RAM sind ausgeblendet.', 'CPU and RAM are hidden.') : t('CPU und RAM stehen unter den Symbolen.', 'CPU and RAM are shown below the icons.'))
  }
  const togglePin = (a: S['App']) => {
    const pinned = prefs.favorites.includes(a.id)
    setPrefs({ favorites: toggleFavorite(prefs.favorites, a.id) })
    setLive(pinned ? t(`${a.name} ist im App-Verbrauch nicht mehr angeheftet.`, `${a.name} is no longer pinned in app usage.`) : t(`${a.name} steht im App-Verbrauch oben.`, `${a.name} is pinned to the top of app usage.`))
  }

  const appItems = (a: S['App']): TileMenuItem[] => {
    if (a.state === 'installing')
      return [
        { id: 'step', label: t('Installationsschritt anzeigen', 'Show installation step'), icon: 'download' },
        { id: 'settings', label: t('Einstellungen', 'Settings'), icon: 'edit' },
      ]
    const on = a.state === 'running' || a.state === 'partial'
    const off = a.busy || a.state === 'updating' || a.state === 'removing'
    const out: TileMenuItem[] = []
    if (a.state !== 'running') out.push({ id: 'start', label: t('Starten', 'Start'), icon: 'play', disabled: off })
    if (on) out.push({ id: 'stop', label: t('Stoppen', 'Stop'), icon: 'stop', disabled: off })
    if (a.state !== 'stopped') out.push({ id: 'restart', label: t('Neu starten', 'Restart'), icon: 'refresh', disabled: off })
    out.push(
      { id: 'usage', label: t('Verbrauch und Verlauf', 'Usage and history'), icon: 'cpu', sep: true },
      prefs.favorites.includes(a.id)
        ? { id: 'pin', label: t('Im Verbrauch lösen', 'Unpin from usage'), icon: 'star', iconClass: 'fill-current' }
        : { id: 'pin', label: t('Im Verbrauch anheften', 'Pin in usage'), icon: 'star' },
      { id: 'settings', label: t('Einstellungen', 'Settings'), icon: 'edit' },
      { id: 'stats', label: wantStats ? t('CPU/RAM ausblenden', 'Hide CPU/RAM') : t('CPU/RAM unter Symbolen', 'CPU/RAM below icons'), icon: wantStats ? 'minus' : 'plus' },
    )
    return out
  }

  const menuItems = (it: Item): TileMenuItem[] => {
    const out: TileMenuItem[] = []
    const i = activeTiles.findIndex((x) => x.key === it.key)
    const editing = openF ? folderOpen?.editing : arranging
    const order = () => {
      if (!editing) out.push({ id: 'move', label: t('Verschieben', 'Move'), icon: 'grid', sep: true, disabled: locked })
      out.push(
        { id: 'first', label: t('An den Anfang', 'Move to start'), icon: 'up', sep: editing, disabled: locked || i <= 0 },
        { id: 'last', label: t('Ans Ende', 'Move to end'), icon: 'up', iconClass: 'rotate-180', disabled: locked || i < 0 || i === activeTiles.length - 1 },
      )
    }
    if (it.folder) {
      out.push({ id: 'openfolder', label: t('Öffnen', 'Open'), icon: 'folder' }, { id: 'rename', label: t('Umbenennen', 'Rename'), icon: 'edit' })
      order()
      out.push({ id: 'dissolve', label: t('Ordner auflösen', 'Dissolve folder'), icon: 'x', sep: true, disabled: locked })
      return out
    }
    const l = it.link
    const a = it.app
    const url = l?.url ?? (a && a.state === 'running' ? a.webUrl : undefined)
    if (url) out.push({ id: 'open', label: t('Öffnen', 'Open'), icon: 'external' })
    if (l) out.push({ id: 'edit', label: t('Bearbeiten', 'Edit'), icon: 'edit' })
    if (a && isAdmin) out.push(...appItems(a))
    out.push({ id: 'image', label: t('Bild ändern …', 'Change image …'), icon: 'image' })
    if (openF) {
      order()
      out.push({ id: 'out', label: t('Herausnehmen', 'Take out'), icon: 'minus', disabled: locked })
    } else {
      folderList
        .slice(0, 5)
        .forEach((f, n) => out.push({ id: 'into:' + f.id, label: t(`In „${f.name}“ legen`, `Move to “${f.name}”`), icon: 'folder', sep: n === 0, disabled: locked || f.items.length >= 200 }))
      out.push({ id: 'newfolder', label: t('Neuer Ordner …', 'New folder …'), icon: 'folderPlus', sep: folderList.length === 0, disabled: locked || folderList.length >= 50 })
      order()
    }
    if (l) out.push({ id: 'remove', label: t('Entfernen …', 'Remove …'), icon: 'trash', danger: true, sep: true })
    if (a) out.push({ id: 'uninstall', label: t('Deinstallieren …', 'Uninstall …'), icon: 'trash', danger: true, sep: true, disabled: a.busy })
    return out
  }

  const onMenuSelect = (id: string) => {
    const it = menu ? findItem(menu.key) : undefined
    if (!it) return
    const l = it.link
    const a = it.app
    const f = it.folder
    const key = it.key
    if (id.startsWith('into:')) return moveInto(key, id.slice(5))
    switch (id) {
      case 'open': {
        const url = l?.url ?? (a && a.state === 'running' ? a.webUrl : undefined)
        if (url) window.open(url, '_blank', 'noopener,noreferrer')
        break
      }
      case 'openfolder':
        if (f) setFolderOpen({ id: f.id, name: f.name, editing: false })
        break
      case 'rename':
        if (f) setFolderOpen({ id: f.id, name: f.name, editing: true })
        break
      case 'dissolve':
        if (f) dissolve(f.id)
        break
      case 'newfolder':
        newFolderWith(key)
        break
      case 'edit':
        if (l) editLink(l)
        break
      case 'step':
        if (a) showInstall(a)
        break
      case 'start':
      case 'stop':
      case 'restart':
        if (a) void act(a, id)
        break
      case 'usage':
        if (a) setUsageFor(a.id)
        break
      case 'settings':
        if (folderOpen) closeFolder()
        if (a) navigate(settingsOf(a) + '&open=settings')
        break
      case 'stats':
        toggleStats()
        break
      case 'pin':
        if (a) togglePin(a)
        break
      case 'image':
        setImageFor({ key, name: it.name, fallback: a ? appIconUrl(a) : undefined })
        break
      case 'out':
        if (openF) takeOut(openF.id, key)
        break
      case 'move':
        if (folderOpen) {
          focusKey.current = key
          setFolderOpen({ ...folderOpen, editing: true })
        } else startArrange(key)
        break
      case 'first':
        shift(key, 0, key)
        break
      case 'last':
        shift(key, activeTiles.length - 1, key)
        break
      case 'remove':
        if (l) {
          setLinkErr('')
          setConfirmLink(l)
        }
        break
      case 'uninstall':
        if (a) setRemoveApp(a)
        break
    }
  }

  const menuItem = menu ? findItem(menu.key) : undefined

  /* ------------------------------------------------------------ Tastatur (Anordnen) */
  const onTileKey = (e: KeyboardEvent<HTMLButtonElement>, key: string) => {
    const keys = [...keysRef.current]
    const i = keys.indexOf(key)
    const n = keys.length
    let j: number
    if (e.key === 'ArrowLeft') j = i - 1
    else if (e.key === 'ArrowRight') j = i + 1
    else if (e.key === 'ArrowUp') j = i - cols()
    else if (e.key === 'ArrowDown') j = i + cols()
    else if (e.key === 'Home') j = 0
    else if (e.key === 'End') j = n - 1
    else return
    e.preventDefault()
    shift(key, Math.max(0, Math.min(n - 1, j)), key)
  }

  // shift setzt eine Kachel an Position j (Tastatur und Kontextmenü) und speichert.
  const shift = (key: string, j: number, focus: string | null) => {
    if (locked || drag.current.on) return
    const keys = activeTiles.map((i) => i.key)
    const i = keys.indexOf(key)
    if (i < 0 || j === i) return
    keys.splice(i, 1)
    keys.splice(j, 0, key)
    snapshot()
    keysRef.current = keys
    if (openF) saveFolderOrder(keys)
    else {
      setLocal(keys)
      persist(keys)
    }
    focusKey.current = focus
    announce(key, keys)
  }

  /* ------------------------------------------------------------ Darstellung */
  // iconOf: eigenes Bild vor dem Standardbild der App (Links haben sonst nur den Anfangsbuchstaben).
  const iconOf = (it: Item) => customIcons[it.key] ?? (it.app ? appIconUrl(it.app) : undefined)
  const mini = (it: Item) => {
    const img = iconOf(it)
    if (img) return <img src={img} alt="" loading="lazy" draggable={false} className="size-full object-contain" />
    return <span className="font-display text-xs font-bold text-brand-500">{it.name.slice(0, 1).toUpperCase()}</span>
  }

  const glowSpan = (it: Item) => (
    <span
      aria-hidden="true"
      className={cx(
        'pointer-events-none absolute top-3 left-1/2 -z-10 -translate-x-1/2 rounded-[30%] opacity-0 blur-xl transition-opacity duration-300 group-hover:opacity-60 group-focus-visible:opacity-60',
        iconBox,
        glow[it.tile],
        (dragKey === it.key || dropKey === it.key) && 'opacity-70',
      )}
    />
  )
  const lift = cx('relative', !arranging && 'transition-transform duration-300 ease-ora motion-safe:group-hover:-translate-y-1 motion-safe:group-hover:scale-[1.06]')

  // Der Balken wiederholt nur den Text daneben und bleibt deshalb für Vorleseprogramme stumm.
  const installBar = (s: InstallStep) => <progress aria-hidden="true" className="bar ora-install" value={s.waiting ? 0 : s.percent} max={100} />
  const installFace = (s: InstallStep) => (
    <span className="-mt-1 flex w-full max-w-20 flex-col gap-1 text-xs text-stone-600 tabular-nums dark:text-stone-300">
      {installBar(s)}
      {s.waiting || s.percent === undefined ? (
        stepText(s)
      ) : (
        <span>
          <span className="sr-only">{appState('installing', t).text} </span>
          {percent(s.percent, lang)}
        </span>
      )}
    </span>
  )

  const folderFace = (it: Item) => {
    const kids = it.kids ?? []
    const step = stepOf(it)
    return (
      <>
        {glowSpan(it)}
        <span className={lift}>
          <span
            className={cx(
              'grid shrink-0 grid-cols-2 grid-rows-2 gap-1 rounded-[22%] bg-white/60 p-2 shadow-[0_8px_20px_-10px_rgb(40_20_80/0.5)] ring-1 ring-stone-900/10 backdrop-blur-md dark:bg-white/10 dark:ring-ora-purple/30',
              iconBox,
            )}
          >
            {kids.slice(0, 4).map((k) => (
              <span key={k.key} className="grid min-h-0 min-w-0 place-items-center overflow-hidden rounded-[28%] bg-white p-0.5 shadow-sm dark:bg-[#14141f]">
                {mini(k)}
              </span>
            ))}
          </span>
        </span>
        <span className={labelCls}>{it.name}</span>
        {step ? installFace(step) : <span className="-mt-1.5 text-xs text-stone-500 dark:text-stone-400">{countText(kids.length)}</span>}
      </>
    )
  }

  const linkFace = (it: Item, l: S['HomeLink']) => (
    <>
      {glowSpan(it)}
      <span className={lift}>
        <span
          className={cx(
            'relative grid shrink-0 place-items-center rounded-[22%] bg-white p-2.5 shadow-[0_8px_20px_-10px_rgb(40_20_80/0.5)] ring-1 ring-stone-900/10 dark:bg-[#14141f] dark:ring-ora-purple/30',
            iconBox,
          )}
        >
          {customIcons[it.key] ? (
            <img src={customIcons[it.key]} alt="" draggable={false} className="size-full object-contain" />
          ) : (
            <span className="font-display text-2xl font-bold text-brand-500">{l.name.slice(0, 1).toUpperCase()}</span>
          )}
          <span className="absolute -right-1 -bottom-1 grid size-5 place-items-center rounded-full bg-ink text-white ring-2 ring-white dark:bg-white dark:text-ink dark:ring-ink">
            <Icon name="link" className="size-3" />
          </span>
        </span>
        {!arranging && !folderOpen?.editing && (
          <span className="absolute -top-1.5 -right-1.5 grid size-5 place-items-center rounded-full bg-ink/85 text-white opacity-0 ring-1 ring-white/25 transition-opacity duration-200 group-hover:opacity-100 group-focus-visible:opacity-100">
            <Icon name="external" className="size-3" />
          </span>
        )}
      </span>
      <span className={labelCls}>{it.name}</span>
      <span className="-mt-1.5 w-full truncate text-xs text-stone-500 dark:text-stone-400">{hostOf(l.url)}</span>
    </>
  )

  const statsOf = (a: S['App']) => {
    if (!showStats || (a.state !== 'running' && a.state !== 'partial')) return undefined
    const now = usage.items?.find((x) => x.id === a.id)
    return { cpu: 'CPU ' + cpuUsage(now?.cpuPercent, lang), ram: 'RAM ' + ramUsage(now?.memoryBytes, lang, now?.memoryEstimated) }
  }
  const statsFace = (a: S['App']) => {
    const s = statsOf(a)
    return (
      s && (
        <span data-stats className="-mt-1.5 flex w-full flex-col text-xs leading-snug whitespace-nowrap text-stone-600 tabular-nums dark:text-stone-300">
          <span>{s.cpu} </span>
          <span>{s.ram}</span>
        </span>
      )
    )
  }

  const face = (it: Item) => {
    if (it.folder) return folderFace(it)
    if (it.link) return linkFace(it, it.link)
    const a = it.app
    if (!a) return null
    const img = iconOf(it)
    const st = appState(a.state, t)
    const step = stepOf(it)
    const open = a.state === 'running' && !!a.webUrl
    return (
      <>
        {glowSpan(it)}
        <span className={lift}>
          <span
            className={cx(
              'relative grid shrink-0 place-items-center rounded-[22%] bg-white p-2.5 shadow-[0_8px_20px_-10px_rgb(40_20_80/0.5)] ring-1 ring-stone-900/10 dark:bg-[#14141f] dark:ring-ora-purple/30',
              iconBox,
            )}
          >
            {img ? (
              <img src={img} alt="" loading="lazy" draggable={false} className="size-full object-contain" />
            ) : (
              <span className="font-display text-2xl font-bold text-brand-500">{a.name.slice(0, 1).toUpperCase()}</span>
            )}
            <span className={cx('absolute -right-1 -bottom-1 size-3.5 rounded-full ring-2 ring-white dark:ring-ink', stateDot[a.state])} />
            {a.updateAvailable && <span className="absolute -top-1 -left-1 size-3 rounded-full bg-ora-yellow ring-2 ring-white dark:ring-ink" />}
          </span>
          {open && !arranging && !folderOpen && (
            <span className="absolute -top-1.5 -right-1.5 grid size-5 place-items-center rounded-full bg-ink/85 text-white opacity-0 ring-1 ring-white/25 transition-opacity duration-200 group-hover:opacity-100 group-focus-visible:opacity-100">
              <Icon name="external" className="size-3" />
            </span>
          )}
        </span>
        <span className={labelCls}>{it.name}</span>
        {step ? installFace(step) : a.state !== 'running' && <span className="-mt-1.5 text-xs text-stone-500 dark:text-stone-400">{st.text}</span>}
        {statsFace(a)}
      </>
    )
  }

  const tileMenuButton = (it: Item, place: 'home' | 'folder') => (
    <button
      type="button"
      aria-haspopup="menu"
      aria-expanded={menu?.key === it.key}
      aria-label={t(`Aktionen für „${it.name}“`, `Actions for “${it.name}”`)}
      title={
        place === 'home'
          ? t('Bearbeiten, verschieben oder entfernen', 'Edit, move or remove')
          : it.link
            ? t('Bearbeiten, Bild ändern oder entfernen', 'Edit, change image or remove')
            : t('Starten, stoppen, Einstellungen …', 'Start, stop, settings…')
      }
      className={cx(
        tileActionCls,
        place === 'folder'
          ? 'top-0 right-0 pointer-fine:opacity-0 pointer-fine:group-hover/cell:opacity-100 pointer-fine:group-focus-within/cell:opacity-100'
          : 'top-0.5 left-0.5 ring-2 ring-white dark:ring-ink',
      )}
      onClick={(e) => {
        const r = e.currentTarget.getBoundingClientRect()
        menuFrom.current = e.currentTarget
        const box = place === 'folder' ? e.currentTarget.closest('dialog') : undefined
        setMenu({ key: it.key, x: box ? r.right : r.left, y: r.bottom + 4, box })
      }}
    >
      <Icon name="more" className="size-4" />
    </button>
  )

  const tile = (it: Item, idx: number, inFolder = false) => {
    if (inFolder ? folderOpen?.editing : arranging) {
      const count = inFolder ? openKids.length : visible.length
      const dragging = dragKey === it.key
      return (
        <button
          type="button"
          aria-label={t(`${it.name}, Position ${idx + 1} von ${count}`, `${it.name}, position ${idx + 1} of ${count}`)}
          aria-describedby={inFolder ? folderHintId : hintId}
          className={cx(
            tileCls,
            'touch-none transition-[scale,background-color,box-shadow] duration-200',
            dragging ? 'scale-[1.08] cursor-grabbing bg-white/85 shadow-2xl shadow-ora-purple/30 dark:bg-white/10' : 'lp-wiggle cursor-grab',
          )}
          onPointerDown={(e) => onDragDown(e, it.key)}
          onKeyDown={(e) => onTileKey(e, it.key)}
          onContextMenu={!inFolder || folderMenu(it) ? (e) => onTileContext(e, it.key) : undefined}
        >
          {face(it)}
        </button>
      )
    }
    const cls = cx(tileCls, 'ora-press', dragKey === it.key && 'scale-[1.08] cursor-grabbing bg-white/85 shadow-2xl shadow-ora-purple/30 dark:bg-white/10')
    const bind = !inFolder || folderMenu(it) ? lp.bind(it.key) : {}
    const f = it.folder
    const step = stepOf(it)
    if (f) {
      const about = countText(it.kids?.length ?? 0) + (step ? ' – ' + stepText(step) : '')
      return (
        <button
          type="button"
          draggable={false}
          aria-haspopup="dialog"
          title={t(`Ordner „${it.name}“ – ${about}`, `Folder “${it.name}” – ${about}`)}
          className={cx(cls, 'cursor-pointer')}
          onClick={() => setFolderOpen({ id: f.id, name: f.name, editing: false })}
          {...bind}
        >
          {face(it)}
        </button>
      )
    }
    if (it.link) {
      return (
        <a
          href={it.link.url}
          target="_blank"
          rel="noreferrer noopener"
          draggable={false}
          title={t(`${it.name} öffnen (neuer Tab) – ${it.link.url}`, `Open ${it.name} (new tab) – ${it.link.url}`)}
          className={cls}
          {...bind}
        >
          {face(it)}
        </a>
      )
    }
    const a = it.app
    if (!a) return null
    const st = appState(a.state, t)
    const upd = a.updateAvailable ? t(' – Update verfügbar', ' – update available') : ''
    if (a.state === 'running' && a.webUrl) {
      return (
        <a href={a.webUrl} target="_blank" rel="noreferrer" draggable={false} title={t(`${a.name} öffnen (neuer Tab)`, `Open ${a.name} (new tab)`) + upd} className={cls} {...bind}>
          {face(it)}
        </a>
      )
    }
    if (step) {
      return (
        <button
          type="button"
          draggable={false}
          aria-haspopup="dialog"
          title={t(`${a.name} – ${stepText(step)}. Installationsschritt anzeigen`, `${a.name} – ${stepText(step)}. Show installation step`)}
          className={cx(cls, 'cursor-pointer')}
          onClick={() => showInstall(a)}
          {...bind}
        >
          {face(it)}
        </button>
      )
    }
    return (
      <Link to={settingsOf(a)} onClick={inFolder ? closeFolder : undefined} draggable={false} title={`${a.name} – ${st.text}${upd}`} className={cls} {...bind}>
        {face(it)}
      </Link>
    )
  }

  /* ------------------------------------------------------------ Zeiger: Ziehen (Anordnen) */
  function onDragDown(e: PointerEvent<HTMLButtonElement>, key: string) {
    if (e.button !== 0 || !e.isPrimary) return
    const { pointerId, clientX: x, clientY: y } = e
    beginDrag(key, { pointerId, x0: x, y0: y, x, y }, e.currentTarget)
  }

  const menuStep = menu && menuItem ? stepOf(menuItem) : undefined
  const usageApp = usageFor ? apps.data?.apps.find((x) => x.id === usageFor) : undefined

  return (
    <section
      aria-labelledby="home-apps"
      className="@container relative"
      onKeyDown={(e) => {
        if (e.key === 'Escape' && arranging) {
          e.preventDefault()
          finish()
        }
      }}
    >
      {/* Kein Kasten: die Apps liegen wie Symbole direkt auf der Startseite. */}
      <h2 id="home-apps" className="sr-only">
        {t('Apps', 'Apps')}
      </h2>

      {arranging ? (
        <div className="glass sticky top-2 z-30 mb-3 flex flex-wrap items-center gap-x-3 gap-y-2 rounded-2xl px-3 py-2">
          <p id={hintId} className="flex min-w-0 flex-1 basis-48 items-start gap-2 text-xs text-stone-700 sm:text-sm dark:text-stone-200">
            <Icon name="sparkle" className="mt-px size-4 shrink-0 text-ora-purple dark:text-brand-300" />
            <span>{t('Ziehen oder mit den Pfeiltasten verschieben – wird automatisch gespeichert.', 'Drag or move with the arrow keys – saved automatically.')}</span>
          </p>
          <div className="flex flex-wrap items-center gap-1.5">
            {isAdmin && (
              <Button variant="ghost" size="sm" icon={wantStats ? 'check' : 'cpu'} aria-pressed={wantStats} title={t('CPU und RAM unter den Symbolen anzeigen', 'Show CPU and RAM below the icons')} onClick={toggleStats}>
                CPU/RAM
              </Button>
            )}
            <Button variant="ghost" size="sm" icon="list" onClick={sortAZ}>
              A–Z
            </Button>
            <Button variant="ghost" size="sm" icon="undo" onClick={reset}>
              {t('Zurücksetzen', 'Reset')}
            </Button>
            <Button variant="primary" size="sm" icon="check" onClick={finish}>
              {t('Fertig', 'Done')}
            </Button>
          </div>
        </div>
      ) : (
        // Für Tastatur: erscheint erst beim Fokussieren (Maus/Touch: Menü → Verschieben).
        <Button id={arrangeId} variant="ghost" size="sm" icon="grid" disabled={locked} onClick={() => startArrange(ordered[0]?.key ?? null)} className="sr-only focus:not-sr-only focus:mb-2">
          {t('Apps anordnen', 'Arrange apps')}
        </Button>
      )}

      {(err || apps.error || links.error || folders.error) && (
        <Alert tone="crit" className="mb-3">
          {err || apps.error || links.error || folders.error}
        </Alert>
      )}
      <p aria-live="polite" className="sr-only">
        {live}
      </p>

      {/* Kacheln */}
      {waiting ? (
        <ul aria-hidden="true" className={tileGrid}>
          {Array.from({ length: 8 }, (_, i) => (
            <li key={i} className="flex flex-col items-center gap-2 pt-3 pb-2">
              <span className={cx('animate-pulse rounded-[22%] bg-stone-900/10 dark:bg-white/10', iconBox)} />
              <span className="h-2.5 w-12 animate-pulse rounded bg-stone-900/10 dark:bg-white/10" />
            </li>
          ))}
        </ul>
      ) : visible.length === 0 && !showAdd ? (
        <div className="glass rounded-2xl border border-dashed border-stone-900/15 px-4 py-8 text-center text-sm text-stone-500 dark:border-white/15 dark:text-stone-400">
          <p className="font-semibold text-ink dark:text-white">{t('Noch keine Apps installiert', 'No apps installed yet')}</p>
          <Link to="/apps" className="mt-2 inline-flex items-center gap-1.5 font-semibold text-brand-700 hover:underline dark:text-brand-400">
            <Icon name="apps" className="size-4" />
            {t('Zum App-Store', 'Open the App Store')}
          </Link>
        </div>
      ) : (
        <ul
          ref={ulRef}
          className={cx('lp-grid relative', tileGrid)}
          onPointerDownCapture={(e) => {
            touchRef.current = e.pointerType !== 'mouse'
          }}
        >
          {visible.map((it, idx) => (
            <li
              key={it.key}
              data-key={it.key}
              data-name={it.name}
              className={cx(
                'relative isolate rounded-2xl transition-[scale,background-color,box-shadow] duration-150',
                dragKey === it.key && 'z-20',
                dropKey === it.key && 'scale-[1.06] bg-brand-500/15 ring-2 ring-brand-500/70',
              )}
            >
              {tile(it, idx)}
              {arranging && dragKey !== it.key && tileMenuButton(it, 'home')}
            </li>
          ))}
          {showAdd && (
            <li className="relative isolate">
              <button
                type="button"
                onClick={openAdder}
                aria-haspopup="dialog"
                title={isAdmin ? t('App aus dem App-Store oder eigenen Link hinzufügen', 'Add an app from the App Store or your own link') : t('Eigenen Link hinzufügen', 'Add your own link')}
                className={cx(tileCls, 'ora-press cursor-pointer')}
              >
                <span
                  className={cx(
                    'grid place-items-center rounded-[22%] border-2 border-dashed border-ora-purple/40 text-ora-purple transition-colors duration-300 group-hover:border-ora-pink group-hover:text-ora-pink dark:text-brand-400',
                    iconBox,
                  )}
                >
                  <Icon name="plus" className="size-7 transition-transform duration-300 ease-ora motion-safe:group-hover:rotate-90" />
                </span>
                <span className={labelCls}>{isAdmin ? t('App hinzufügen', 'Add app') : t('Link hinzufügen', 'Add link')}</span>
              </button>
            </li>
          )}
        </ul>
      )}

      <Modal
        open={adder !== null}
        closeDisabled={linkBusy}
        onClose={() => !linkBusy && closeAdder()}
        title={link ? (link.id ? t('Link bearbeiten', 'Edit link') : t('Link hinzufügen', 'Add link')) : t('Hinzufügen', 'Add')}
        footer={
          link ? (
            <>
              {link.id && (
                <Button variant="danger" icon="trash" disabled={linkBusy} onClick={() => link.id && void removeLink(link.id, link.name)} className="mr-auto">
                  {t('Entfernen', 'Remove')}
                </Button>
              )}
              <Button
                variant="ghost"
                disabled={linkBusy}
                onClick={() => {
                  closeAdder()
                  if (isAdmin && !link.id) setAdder({ step: 'choose' })
                }}
              >
                {isAdmin && !link.id ? t('Zurück', 'Back') : t('Abbrechen', 'Cancel')}
              </Button>
              <Button variant="primary" icon="check" type="submit" form="home-link-form" busy={linkBusy} disabled={linkImage.working}>
                {t('Speichern', 'Save')}
              </Button>
            </>
          ) : undefined
        }
      >
        {adder?.step === 'choose' && (
          <div className="grid gap-3 sm:grid-cols-2">
            <Link
              to="/apps"
              onClick={() => setAdder(null)}
              className={addChoice}
            >
              <span className="ora-fill grid size-11 shrink-0 place-items-center rounded-xl text-white shadow-sm">
                <Icon name="apps" className="size-6" />
              </span>
              <span className="min-w-0">
                <Icon name="arrow" className="absolute top-5 right-4 hidden size-5 sm:block" />
                <span className="block font-semibold">{t('Aus dem App-Store', 'From the App Store')}</span>
                <span className="mt-0.5 block text-sm text-stone-600 dark:text-stone-300">{t('Eine App auf diesem Gerät installieren.', 'Install an app on this device.')}</span>
              </span>
            </Link>
            <button
              type="button"
              ref={linkChoice}
              onClick={() => setAdder({ step: 'link', name: '', url: '' })}
              className={addChoice}
            >
              <span className="grid size-11 shrink-0 place-items-center rounded-xl bg-linear-to-br from-sky-600 to-indigo-700 text-white shadow-sm">
                <Icon name="link" className="size-6" />
              </span>
              <span className="min-w-0">
                <Icon name="arrow" className="absolute top-5 right-4 hidden size-5 sm:block" />
                <span className="block font-semibold">{t('Link hinzufügen', 'Add link')}</span>
                <span className="mt-0.5 block text-sm text-stone-600 dark:text-stone-300">
                  {t('Eine Webseite oder ein Gerät im Netz verknüpfen.', 'Link to a website or a device on your network.')}
                </span>
              </span>
            </button>
          </div>
        )}
        {adder?.step === 'link' && (
          <form
            ref={linkForm}
            id="home-link-form"
            className="space-y-4"
            noValidate
            onSubmit={(e) => {
              e.preventDefault()
              submitLink()
            }}
          >
            <TextField
              label={t('Name', 'Name')}
              value={adder.name}
              maxLength={60}
              data-autofocus
              required
              placeholder={t('z. B. Router', 'e.g. Router')}
              onChange={(e) => setAdder({ ...adder, name: e.target.value })}
            />
            <TextField
              label={t('Adresse', 'Address')}
              type="url"
              inputMode="url"
              autoCapitalize="off"
              autoCorrect="off"
              spellCheck={false}
              value={adder.url}
              maxLength={2000}
              required
              placeholder="https://… oder 192.168.1.1"
              hint={t('Öffnet sich in einem neuen Tab. Nur für dich sichtbar.', 'Opens in a new tab. Only visible to you.')}
              onChange={(e) => setAdder({ ...adder, url: e.target.value })}
            />
            {adder.id && (
              <p className="text-xs text-stone-500 dark:text-stone-400">
                {t(
                  'Verschieben: Kachel gedrückt halten und ziehen – oder Rechtsklick → Verschieben. Mittig auf eine andere Kachel ziehen legt einen Ordner an.',
                  'To move: press and hold the tile, then drag – or right-click → Move. Drop it onto the middle of another tile to create a folder.',
                )}
              </p>
            )}
            <ErrorText error={linkErr} reveal />
          </form>
        )}
        {link && (
          <div role="group" aria-labelledby={linkImageId} className="space-y-4 border-t border-stone-200 pt-4 dark:border-white/10">
            <p id={linkImageId} className="text-sm font-medium">
              {t('Bild (optional)', 'Image (optional)')}
            </p>
            {linkImage.fields}
          </div>
        )}
      </Modal>

      {menu && menuItem && (
        <TileMenu
          x={menu.x}
          y={menu.y}
          title={menuItem.name}
          subtitle={menuStep ? stepText(menuStep) : menuItem.folder ? countText(menuItem.kids?.length ?? 0) : menuItem.link ? hostOf(menuItem.link.url) : menuItem.app ? appState(menuItem.app.state, t).text : undefined}
          items={menuItems(menuItem)}
          onSelect={onMenuSelect}
          onClose={closeMenu}
          container={menu.box}
        />
      )}

      <Modal
        open={!!folderOpen && !!openF}
        wide={openKids.length > 4}
        onClose={closeFolder}
        title={folderOpen?.name.trim() || t('Ordner', 'Folder')}
        footer={
          <>
            {folderOpen?.editing ? (
              <Button variant="ghost" icon="x" className="mr-auto" disabled={locked} onClick={() => openF && dissolve(openF.id)}>
                {t('Auflösen', 'Dissolve')}
              </Button>
            ) : (
              <Button variant="ghost" icon="edit" className="mr-auto" onClick={() => folderOpen && setFolderOpen({ ...folderOpen, editing: true })}>
                {t('Bearbeiten', 'Edit')}
              </Button>
            )}
            <Button variant="primary" icon="check" onClick={closeFolder}>
              {t('Fertig', 'Done')}
            </Button>
          </>
        }
      >
        {folderOpen && openF && (
          <div className="@container space-y-4">
            {folderOpen.editing && (
              <form
                noValidate
                onSubmit={(e) => {
                  e.preventDefault()
                  closeFolder()
                }}
              >
                <TextField
                  label={t('Name', 'Name')}
                  value={folderOpen.name}
                  maxLength={40}
                  autoFocus
                  data-autofocus
                  onFocus={(e) => e.currentTarget.select()}
                  error={folderOpen.name.trim() ? undefined : t('Ohne Namen bleibt der bisherige.', 'Without a name, the previous one is kept.')}
                  onChange={(e) => setFolderOpen({ ...folderOpen, name: e.target.value })}
                />
              </form>
            )}
            {err && <Alert tone="crit">{err}</Alert>}
            <p aria-live="polite" className="sr-only">{live}</p>
            <ul
              ref={folderRef}
              className={cx('lp-grid relative', tileGrid)}
              onPointerDownCapture={(e) => {
                touchRef.current = e.pointerType !== 'mouse'
              }}
            >
              {openKids.map((k, idx) => (
                <li key={k.key} data-key={k.key} className={cx('group/cell relative isolate min-w-0', dragKey === k.key && 'z-20')}>
                  {tile(k, idx, true)}
                  {folderOpen.editing ? (
                    <button
                      type="button"
                      aria-label={t(`„${k.name}“ herausnehmen`, `Take “${k.name}” out`)}
                      title={t('Herausnehmen', 'Take out')}
                      disabled={locked}
                      className={cx(tileActionCls, 'top-0 right-0')}
                      onClick={() => takeOut(openF.id, k.key)}
                    >
                      <Icon name="minus" className="size-4" />
                    </button>
                  ) : (
                    folderMenu(k) && tileMenuButton(k, 'folder')
                  )}
                </li>
              ))}
            </ul>
            {folderOpen.editing && (
              <p id={folderHintId} className="text-xs text-stone-500 dark:text-stone-400">
                {t('Ziehe die Kacheln oder verschiebe sie mit den Pfeiltasten. Die Reihenfolge wird automatisch gespeichert.', 'Drag tiles or use the arrow keys to move them. The order is saved automatically.')}
              </p>
            )}
          </div>
        )}
      </Modal>

      <Modal
        open={confirmLink !== null}
        onClose={() => !linkBusy && setConfirmLink(null)}
        title={t(`„${confirmLink?.name ?? ''}“ entfernen?`, `Remove “${confirmLink?.name ?? ''}”?`)}
        footer={
          <>
            <Button variant="ghost" disabled={linkBusy} onClick={() => setConfirmLink(null)}>
              {t('Abbrechen', 'Cancel')}
            </Button>
            <Button variant="danger" icon="trash" busy={linkBusy} onClick={() => confirmLink && void removeLink(confirmLink.id, confirmLink.name)}>
              {t('Entfernen', 'Remove')}
            </Button>
          </>
        }
      >
        <p className="text-sm text-stone-600 dark:text-stone-300">
          {t('Die Kachel verschwindet von der Startseite. Die Webseite selbst bleibt unberührt.', 'The tile disappears from the home screen. The website itself is not affected.')}
        </p>
        {confirmLink && <p className="mt-2 truncate text-xs text-stone-500 dark:text-stone-400">{confirmLink.url}</p>}
        <ErrorText error={linkErr} />
      </Modal>

      <TileImageModal target={imageFor} onClose={() => setImageFor(null)} />

      {removeApp && (
        <AppRemoveModal
          app={removeApp}
          onClose={() => setRemoveApp(null)}
          onJob={(id) => {
            const name = removeApp.name
            setRemoveApp(null)
            setJob({ id, title: t(`${name} wird entfernt`, `Removing ${name}`) })
          }}
          onDone={() => void apps.reload()}
        />
      )}
      <Modal open={!!job} onClose={() => setJob(null)} title={job?.title ?? ''} footer={<Button onClick={() => setJob(null)}>{t('Schließen', 'Close')}</Button>}>
        {job?.error ? <Alert tone="crit">{job.error}</Alert> : job && <JobProgress jobId={job.id} onDone={() => void apps.reload()} />}
      </Modal>
      {usageApp && <AppUsageModal app={usageApp} onClose={() => setUsageFor('')} onChanged={() => void apps.reload()} />}
    </section>
  )
}
