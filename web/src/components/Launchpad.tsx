// Apps auf der Startseite: Launchpad mit Suche und frei anordnenbaren Kacheln der
// installierten Apps (die Systemprogramme liegen im Dock). Kacheln (Ziehen, langes Drücken, Pfeiltasten, A–Z). Die Reihenfolge speichert der Server
// pro Benutzer (/home/order); Bewegungen laufen per FLIP über die Web Animations API.
// Dazu kommen eigene Links (/home/links, Kachel-Schlüssel "link:<id>"), die jeder
// Benutzer über „App hinzufügen“ → „Link hinzufügen“ anlegt.
import { useEffect, useId, useLayoutEffect, useMemo, useRef, useState, type KeyboardEvent, type PointerEvent } from 'react'
import { api, errorText, type S } from '../api/client'
import { useApi } from '../lib/useApi'
import { useEvents } from '../lib/events'
import { usePrefs } from '../lib/prefs'
import { useSession } from '../lib/session'
import { Link } from '../lib/router'
import { appState } from '../lib/labels'
import { appIconUrl } from '../lib/appIcon'
import { Alert, Button, ErrorText, Modal, TextField, cx } from './ui'
import { type TileColor } from './AppIcon'
import { Icon } from './icons'

type Item = { key: string; name: string; tile: TileColor; app?: S['App']; link?: S['HomeLink'] }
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
  running: 'bg-ora-green lp-breathe',
  stopped: 'bg-stone-400',
  error: 'bg-red-500',
  partial: 'bg-ora-yellow',
  installing: 'bg-ora-yellow animate-pulse',
  updating: 'bg-ora-yellow animate-pulse',
  removing: 'bg-ora-yellow animate-pulse',
}

const EASE = 'cubic-bezier(0.23, 1, 0.32, 1)'
const still = () => window.matchMedia('(prefers-reduced-motion: reduce)').matches
const same = (a: string[], b: string[]) => a.length === b.length && a.every((k, i) => k === b[i])

const tileCls =
  'group relative flex h-full w-full flex-col items-center gap-2 rounded-2xl px-0.5 pt-3 pb-2 text-center outline-none select-none [-webkit-touch-callout:none] hover:bg-white/50 focus-visible:ring-2 focus-visible:ring-brand-500 dark:hover:bg-white/[0.04]'
const labelCls = 'line-clamp-2 w-full text-[11px] leading-tight font-semibold hyphens-auto @md:text-xs @xl:text-sm'
const iconBox = 'size-16 @3xl:size-18'

export function Launchpad() {
  const { t, lang } = usePrefs()
  const { isAdmin } = useSession()
  const apps = useApi<{ apps: S['App'][] }>(isAdmin ? '/apps' : null)
  useEvents(['apps.changed'], () => void apps.reload())
  const saved = useApi<S['HomeOrder']>('/home/order')
  const links = useApi<S['HomeLinks']>('/home/links')

  const [local, setLocal] = useState<string[] | null>(null)
  const [arranging, setArranging] = useState(false)
  const [dragKey, setDragKey] = useState<string | null>(null)
  const [err, setErr] = useState('')
  const [live, setLive] = useState('')
  const arrangeId = useId()
  const hintId = useId()
  // Dialog „Hinzufügen“: Auswahl (App-Store oder Link) bzw. Link-Formular.
  const [adder, setAdder] = useState<null | { step: 'choose' } | { step: 'link'; id?: string; name: string; url: string }>(null)
  const [linkErr, setLinkErr] = useState('')
  const [linkBusy, setLinkBusy] = useState(false)

  const items = useMemo<Item[]>(() => {
    const out: Item[] = (apps.data?.apps ?? []).map((a) => ({ key: 'app:' + a.id, name: a.name, tile: hashColor(a.name), app: a }))
    for (const l of links.data?.links ?? []) out.push({ key: 'link:' + l.id, name: l.name, tile: hashColor(l.url), link: l })
    return out
  }, [apps.data, links.data])

  const ordered = merge(items, local ?? saved.data?.order)
  const waiting = saved.loading || links.loading || (isAdmin && apps.loading)
  // Erst anordnen, wenn alles geladen ist – sonst würde eine halbe Liste gespeichert.
  const locked = waiting || (isAdmin && !apps.data) || !links.data
  const visible = ordered
  const showAdd = !arranging

  /* ------------------------------------------------------------ Links */
  const openAdder = () => {
    setLinkErr('')
    setAdder(isAdmin ? { step: 'choose' } : { step: 'link', name: '', url: '' })
  }
  const editLink = (l: S['HomeLink']) => {
    setLinkErr('')
    setAdder({ step: 'link', id: l.id, name: l.name, url: l.url })
  }
  const saveLinks = async (next: S['HomeLink'][]) => {
    setLinkBusy(true)
    setLinkErr('')
    try {
      await api.put<S['HomeLinks']>('/home/links', { links: next })
      await links.reload()
      setAdder(null)
    } catch (e) {
      setLinkErr(errorText(e))
    } finally {
      setLinkBusy(false)
    }
  }
  const submitLink = () => {
    if (!adder || adder.step !== 'link') return
    const name = adder.name.trim()
    const url = normalizeUrl(adder.url)
    if (!name) return setLinkErr(t('Bitte einen Namen eingeben.', 'Please enter a name.'))
    if (!linkUrlOk(url)) return setLinkErr(t('Bitte eine gültige Adresse eingeben, z. B. https://beispiel.de oder 192.168.1.1.', 'Please enter a valid address, e.g. https://example.com or 192.168.1.1.'))
    const cur = links.data?.links ?? []
    const next = adder.id ? cur.map((l) => (l.id === adder.id ? { ...l, name, url } : l)) : [...cur, { id: newLinkId(), name, url }]
    void saveLinks(next)
  }
  const removeLink = (id: string) => void saveLinks((links.data?.links ?? []).filter((l) => l.id !== id))

  /* ------------------------------------------------------------ Refs */
  const ulRef = useRef<HTMLUListElement>(null)
  const drag = useRef({ key: '', id: -1, x0: 0, y0: 0, gx: 0, gy: 0, on: false, lx: 0, ly: 0, k0: [] as string[] })
  const flip = useRef<Map<string, Pos> | null>(null)
  const pending = useRef(false)
  const keysRef = useRef<string[]>([])
  const focusKey = useRef<string | null>(null)
  const focusArrange = useRef(false)
  const press = useRef({ timer: 0, x: 0, y: 0, touch: false })
  const suppressClick = useRef(false)
  const known = useRef<WeakSet<Element>>(new WeakSet())
  const auto = useRef<{ raf: number; el: HTMLElement | null }>({ raf: 0, el: null })
  const saver = useRef<{ timer: number; keys: string[] | null }>({ timer: 0, keys: null })

  /* ------------------------------------------------------------ Hilfen */
  const lis = () => Array.from(ulRef.current?.querySelectorAll<HTMLLIElement>(':scope > li[data-key]') ?? [])
  const liOf = (key: string) => lis().find((li) => li.dataset.key === key) ?? null
  const nameOf = (key: string) => items.find((i) => i.key === key)?.name ?? ''

  // snapshot merkt sich die Positionen vor einer Änderung (das „First“ von FLIP).
  const snapshot = () => {
    const m = new Map<string, Pos>()
    for (const li of lis()) {
      const r = li.getBoundingClientRect()
      m.set(li.dataset.key ?? '', { x: r.left, y: r.top })
    }
    flip.current = m
  }

  const flush = () => {
    const s = saver.current
    window.clearTimeout(s.timer)
    s.timer = 0
    const order = s.keys
    s.keys = null
    if (order) api.put<S['HomeOrder']>('/home/order', { order }).then(() => setErr(''), (e: unknown) => setErr(errorText(e)))
  }
  const persist = (keys: string[]) => {
    const s = saver.current
    s.keys = keys
    window.clearTimeout(s.timer)
    s.timer = window.setTimeout(flush, 400)
  }

  const announce = (key: string, keys: string[]) => {
    const name = nameOf(key)
    const j = keys.indexOf(key) + 1
    setLive(t(`${name}: Position ${j} von ${keys.length}`, `${name}: position ${j} of ${keys.length}`))
  }

  // place hält die gezogene Kachel unter dem Zeiger – auch nachdem sie im DOM gewandert ist.
  const place = () => {
    const d = drag.current
    const ul = ulRef.current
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
    setLocal(keys)
  }

  // hitTest: Liegt der Zeiger über einer anderen Kachel, nimmt die gezogene deren Platz ein.
  const hitTest = () => {
    if (pending.current) return
    const d = drag.current
    const ul = ulRef.current
    if (!ul) return
    const u = ul.getBoundingClientRect()
    const x = d.lx - u.left
    const y = d.ly - u.top
    const all = lis()
    for (const li of all) {
      if (li.dataset.key === d.key) continue
      if (x >= li.offsetLeft && x < li.offsetLeft + li.offsetWidth && y >= li.offsetTop && y < li.offsetTop + li.offsetHeight) {
        move(d.key, li.dataset.key ?? null)
        return
      }
    }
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

  // Auto-Scroll, wenn die Kachel an den oberen oder unteren Rand gezogen wird.
  const startAuto = () => {
    const a = auto.current
    let el = ulRef.current?.parentElement ?? null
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
      }
      a.raf = requestAnimationFrame(tick)
    }
    cancelAnimationFrame(a.raf)
    a.raf = requestAnimationFrame(tick)
  }

  // endDrag legt die Kachel weich ab und speichert, falls sich etwas geändert hat.
  const endDrag = () => {
    const d = drag.current
    d.id = -1
    cancelAnimationFrame(auto.current.raf)
    auto.current.raf = 0
    if (!d.on) return
    d.on = false
    const li = liOf(d.key)
    if (li) {
      const from = li.style.transform
      li.style.transform = ''
      if (from && !still()) li.animate([{ transform: from }, { transform: 'none' }], { duration: 260, easing: EASE })
    }
    setDragKey(null)
    const keys = keysRef.current
    if (!same(keys, d.k0)) {
      persist(keys)
      announce(d.key, keys)
    }
  }

  /* ------------------------------------------------------------ Layout-Effekte */
  useEffect(() => {
    const s = saver.current
    const a = auto.current
    const p = press.current
    return () => {
      window.clearTimeout(p.timer)
      cancelAnimationFrame(a.raf)
      window.clearTimeout(s.timer)
      if (s.keys) api.put('/home/order', { order: s.keys }).catch(() => {})
    }
  }, [])

  useLayoutEffect(() => {
    keysRef.current = visible.map((i) => i.key)
    pending.current = false
    const ul = ulRef.current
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
        if (!calm) li.animate([{ opacity: 0, transform: 'translateY(10px) scale(.96)' }, { opacity: 1, transform: 'none' }], { duration: 420, delay: Math.min(fresh, 24) * 22, easing: EASE, fill: 'backwards' })
        fresh++
        continue
      }
      const f = first?.get(key)
      if (!f || calm || (d.on && key === d.key)) continue
      const dx = f.x - (u.left + li.offsetLeft)
      const dy = f.y - (u.top + li.offsetTop)
      if (Math.abs(dx) < 0.5 && Math.abs(dy) < 0.5) continue
      for (const an of li.getAnimations()) if (an.id === 'lp-flip') an.cancel()
      const an = li.animate([{ transform: `translate(${dx}px, ${dy}px)` }, { transform: 'none' }], { duration: 240, easing: EASE })
      an.id = 'lp-flip'
    }
    if (d.on) place()
    if (focusKey.current) {
      const k = focusKey.current
      focusKey.current = null
      liOf(k)?.querySelector<HTMLElement>(':scope > button')?.focus()
    }
    if (focusArrange.current) {
      focusArrange.current = false
      document.getElementById(arrangeId)?.focus()
    }
  })

  /* ------------------------------------------------------------ Aktionen */
  const startArrange = (fromButton: boolean) => {
    if (locked) return
    snapshot()
    setArranging(true)
    if (fromButton) focusKey.current = ordered[0]?.key ?? null
    setLive(t('Anordnen aktiv. Ziehe Kacheln oder nutze die Pfeiltasten.', 'Arranging. Drag tiles or use the arrow keys.'))
  }

  const finish = () => {
    endDrag()
    flush()
    snapshot()
    setArranging(false)
    focusArrange.current = true
    setLive(t('Anordnen beendet.', 'Arranging finished.'))
  }

  const sortAZ = () => {
    const keys = [...ordered].sort((a, b) => a.name.localeCompare(b.name, lang, { sensitivity: 'base' })).map((i) => i.key)
    if (same(keys, ordered.map((i) => i.key))) {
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
    api.put<S['HomeOrder']>('/home/order', { order: [] }).then(() => setErr(''), (e: unknown) => setErr(errorText(e)))
    setLive(t('Standard-Reihenfolge wiederhergestellt.', 'Default order restored.'))
  }

  /* ------------------------------------------------------------ Zeiger: Ziehen (Anordnen) */
  const onDragDown = (e: PointerEvent<HTMLButtonElement>, key: string) => {
    if (e.button !== 0 || drag.current.id !== -1) return
    const li = e.currentTarget.parentElement
    if (!li) return
    const r = li.getBoundingClientRect()
    drag.current = { key, id: e.pointerId, x0: e.clientX, y0: e.clientY, gx: e.clientX - r.left, gy: e.clientY - r.top, on: false, lx: e.clientX, ly: e.clientY, k0: keysRef.current }
    e.currentTarget.setPointerCapture(e.pointerId)
  }
  const onDragMove = (e: PointerEvent<HTMLButtonElement>) => {
    const d = drag.current
    if (d.id !== e.pointerId) return
    d.lx = e.clientX
    d.ly = e.clientY
    if (!d.on) {
      if (Math.hypot(e.clientX - d.x0, e.clientY - d.y0) < 4) return
      d.on = true
      for (const an of liOf(d.key)?.getAnimations() ?? []) an.cancel()
      setDragKey(d.key)
      startAuto()
    }
    place()
    hitTest()
  }
  const onDragUp = (e: PointerEvent<HTMLButtonElement>) => {
    if (drag.current.id === e.pointerId) endDrag()
  }

  /* ------------------------------------------------------------ Zeiger: langes Drücken (normal) */
  const onPressDown = (e: PointerEvent<HTMLElement>) => {
    const p = press.current
    window.clearTimeout(p.timer)
    p.timer = 0
    p.touch = e.pointerType !== 'mouse'
    if (locked || e.button !== 0) return
    p.x = e.clientX
    p.y = e.clientY
    p.timer = window.setTimeout(() => {
      p.timer = 0
      suppressClick.current = true
      navigator.vibrate?.(10)
      startArrange(false)
    }, 550)
  }
  const onPressMove = (e: PointerEvent<HTMLElement>) => {
    const p = press.current
    if (p.timer && Math.hypot(e.clientX - p.x, e.clientY - p.y) > 8) {
      window.clearTimeout(p.timer)
      p.timer = 0
    }
  }
  const onPressEnd = () => {
    window.clearTimeout(press.current.timer)
    press.current.timer = 0
  }
  const pressProps = {
    draggable: false,
    onPointerDown: onPressDown,
    onPointerMove: onPressMove,
    onPointerUp: onPressEnd,
    onPointerCancel: onPressEnd,
    onPointerLeave: onPressEnd,
    onContextMenu: (e: { preventDefault: () => void }) => {
      if (press.current.touch) e.preventDefault()
    },
  }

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
    j = Math.max(0, Math.min(n - 1, j))
    if (i < 0 || j === i) return
    keys.splice(i, 1)
    keys.splice(j, 0, key)
    snapshot()
    keysRef.current = keys
    setLocal(keys)
    persist(keys)
    focusKey.current = key
    announce(key, keys)
  }

  /* ------------------------------------------------------------ Darstellung */
  const linkFace = (it: Item, l: S['HomeLink']) => (
    <>
      <span
        aria-hidden="true"
        className={cx(
          'pointer-events-none absolute top-3 left-1/2 -z-10 -translate-x-1/2 rounded-[30%] opacity-0 blur-xl transition-opacity duration-300 group-hover:opacity-60 group-focus-visible:opacity-60',
          iconBox,
          glow[it.tile],
          dragKey === it.key && 'opacity-70',
        )}
      />
      <span className={cx('relative', !arranging && 'transition-transform duration-300 ease-ora group-hover:-translate-y-1 group-hover:scale-[1.06]')}>
        <span className={cx('relative grid shrink-0 place-items-center rounded-[22%] bg-white p-2.5 shadow-[0_8px_20px_-10px_rgb(40_20_80/0.5)] ring-1 ring-stone-900/10 dark:bg-[#14141f] dark:ring-ora-purple/30', iconBox)}>
          <span className="font-display text-2xl font-bold text-brand-500">{l.name.slice(0, 1).toUpperCase()}</span>
          <span className="absolute -right-1 -bottom-1 grid size-5 place-items-center rounded-full bg-ink text-white ring-2 ring-white dark:bg-white dark:text-ink dark:ring-ink">
            <Icon name="link" className="size-3" />
          </span>
        </span>
        {!arranging && (
          <span className="absolute -top-1.5 -right-1.5 grid size-5 place-items-center rounded-full bg-ink/85 text-white opacity-0 ring-1 ring-white/25 transition-opacity duration-200 group-hover:opacity-100 group-focus-visible:opacity-100">
            <Icon name="external" className="size-3" />
          </span>
        )}
      </span>
      <span className={labelCls}>{it.name}</span>
      <span className="-mt-1.5 w-full truncate text-[11px] text-stone-500 dark:text-stone-400">{hostOf(l.url)}</span>
    </>
  )

  const face = (it: Item) => {
    if (it.link) return linkFace(it, it.link)
    const a = it.app
    if (!a) return null
    const img = appIconUrl(a)
    const st = appState(a.state, t)
    const open = a.state === 'running' && !!a.webUrl
    return (
      <>
        <span
          aria-hidden="true"
          className={cx(
            'pointer-events-none absolute top-3 left-1/2 -z-10 -translate-x-1/2 rounded-[30%] opacity-0 blur-xl transition-opacity duration-300 group-hover:opacity-60 group-focus-visible:opacity-60',
            iconBox,
            glow[it.tile],
            dragKey === it.key && 'opacity-70',
          )}
        />
        <span className={cx('relative', !arranging && 'transition-transform duration-300 ease-ora group-hover:-translate-y-1 group-hover:scale-[1.06]')}>
          <span className={cx('relative grid shrink-0 place-items-center rounded-[22%] bg-white p-2.5 shadow-[0_8px_20px_-10px_rgb(40_20_80/0.5)] ring-1 ring-stone-900/10 dark:bg-[#14141f] dark:ring-ora-purple/30', iconBox)}>
              {img ? (
                <img src={img} alt="" loading="lazy" draggable={false} className="size-full object-contain" />
              ) : (
                <span className="font-display text-2xl font-bold text-brand-500">{a.name.slice(0, 1).toUpperCase()}</span>
              )}
              <span className={cx('absolute -right-1 -bottom-1 size-3.5 rounded-full ring-2 ring-white dark:ring-ink', stateDot[a.state])} />
              {a.updateAvailable && <span className="absolute -top-1 -left-1 size-3 rounded-full bg-ora-yellow ring-2 ring-white dark:ring-ink" />}
          </span>
          {open && !arranging && (
            <span className="absolute -top-1.5 -right-1.5 grid size-5 place-items-center rounded-full bg-ink/85 text-white opacity-0 ring-1 ring-white/25 transition-opacity duration-200 group-hover:opacity-100 group-focus-visible:opacity-100">
              <Icon name="external" className="size-3" />
            </span>
          )}
        </span>
        <span className={labelCls}>{it.name}</span>
        {a.state !== 'running' && <span className="-mt-1.5 text-[11px] text-stone-500 dark:text-stone-400">{st.text}</span>}
      </>
    )
  }

  const tile = (it: Item, idx: number) => {
    if (arranging) {
      const dragging = dragKey === it.key
      return (
        <button
          type="button"
          aria-label={t(`${it.name}, Position ${idx + 1} von ${visible.length}`, `${it.name}, position ${idx + 1} of ${visible.length}`)}
          aria-describedby={hintId}
          className={cx(
            tileCls,
            'touch-none transition-[scale,background-color,box-shadow] duration-200',
            dragging ? 'scale-[1.08] cursor-grabbing bg-white/85 shadow-2xl shadow-ora-purple/30 dark:bg-white/10' : 'lp-wiggle cursor-grab',
          )}
          onPointerDown={(e) => onDragDown(e, it.key)}
          onPointerMove={onDragMove}
          onPointerUp={onDragUp}
          onPointerCancel={onDragUp}
          onKeyDown={(e) => onTileKey(e, it.key)}
          onContextMenu={(e) => e.preventDefault()}
        >
          {face(it)}
        </button>
      )
    }
    const cls = cx(tileCls, 'ora-press')
    if (it.link) {
      return (
        <a href={it.link.url} target="_blank" rel="noreferrer noopener" title={t(`${it.name} öffnen (neuer Tab) – ${it.link.url}`, `Open ${it.name} (new tab) – ${it.link.url}`)} className={cls} {...pressProps}>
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
        <a href={a.webUrl} target="_blank" rel="noreferrer" title={t(`${a.name} öffnen (neuer Tab)`, `Open ${a.name} (new tab)`) + upd} className={cls} {...pressProps}>
          {face(it)}
        </a>
      )
    }
    return (
      <Link to="/apps?view=installed" title={`${a.name} – ${st.text}${upd}`} className={cls} {...pressProps}>
        {face(it)}
      </Link>
    )
  }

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
        // Für Tastatur: erscheint erst beim Fokussieren (Maus/Touch: gedrückt halten).
        <Button id={arrangeId} variant="ghost" size="sm" icon="grid" disabled={locked} onClick={() => startArrange(true)} className="sr-only focus:not-sr-only focus:mb-2">
          {t('Apps anordnen', 'Arrange apps')}
        </Button>
      )}

      {(err || apps.error) && (
        <Alert tone="crit" className="mb-3">
          {err || apps.error}
        </Alert>
      )}
      <p aria-live="polite" className="sr-only">
        {live}
      </p>

      {/* Kacheln */}
      {waiting ? (
        <ul aria-hidden="true" className="grid grid-cols-[repeat(auto-fill,minmax(4.5rem,1fr))] gap-x-1 gap-y-3 @md:grid-cols-[repeat(auto-fill,minmax(5.75rem,1fr))] @3xl:grid-cols-[repeat(auto-fill,minmax(6.5rem,1fr))]">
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
          className="lp-grid relative grid grid-cols-[repeat(auto-fill,minmax(4.5rem,1fr))] gap-x-1 gap-y-3 @md:grid-cols-[repeat(auto-fill,minmax(5.75rem,1fr))] @3xl:grid-cols-[repeat(auto-fill,minmax(6.5rem,1fr))]"
          onPointerDownCapture={() => {
            suppressClick.current = false
          }}
          onClickCapture={(e) => {
            if (!suppressClick.current) return
            suppressClick.current = false
            e.preventDefault()
            e.stopPropagation()
          }}
        >
          {visible.map((it, idx) => (
            <li key={it.key} data-key={it.key} data-name={it.name} className={cx('relative isolate', dragKey === it.key && 'z-20')}>
              {tile(it, idx)}
              {arranging && it.link && dragKey !== it.key && (
                <button
                  type="button"
                  onClick={() => it.link && editLink(it.link)}
                  aria-label={t(`Link „${it.name}“ bearbeiten oder entfernen`, `Edit or remove link “${it.name}”`)}
                  title={t('Bearbeiten oder entfernen', 'Edit or remove')}
                  className="absolute top-0.5 left-0.5 z-10 grid size-8 place-items-center rounded-full bg-ink text-white shadow-lg ring-2 ring-white outline-none hover:bg-brand-600 focus-visible:ring-brand-500 dark:bg-white dark:text-ink dark:ring-ink"
                >
                  <Icon name="edit" className="size-4" />
                </button>
              )}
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
                <span className={cx('grid place-items-center rounded-[22%] border-2 border-dashed border-ora-purple/40 text-ora-purple transition-colors duration-300 group-hover:border-ora-pink group-hover:text-ora-pink dark:text-brand-400', iconBox)}>
                  <Icon name="plus" className="size-7 transition-transform duration-300 ease-ora group-hover:rotate-90" />
                </span>
                <span className={labelCls}>{isAdmin ? t('App hinzufügen', 'Add app') : t('Link hinzufügen', 'Add link')}</span>
              </button>
            </li>
          )}
        </ul>
      )}

      <Modal
        open={adder !== null}
        onClose={() => !linkBusy && setAdder(null)}
        title={adder?.step === 'link' ? (adder.id ? t('Link bearbeiten', 'Edit link') : t('Link hinzufügen', 'Add link')) : t('Hinzufügen', 'Add')}
        footer={
          adder?.step === 'link' ? (
            <>
              {adder.id && (
                <Button variant="danger" icon="trash" disabled={linkBusy} onClick={() => adder.id && removeLink(adder.id)} className="mr-auto">
                  {t('Entfernen', 'Remove')}
                </Button>
              )}
              <Button variant="ghost" disabled={linkBusy} onClick={() => (isAdmin && !adder.id ? setAdder({ step: 'choose' }) : setAdder(null))}>
                {isAdmin && !adder.id ? t('Zurück', 'Back') : t('Abbrechen', 'Cancel')}
              </Button>
              <Button variant="primary" icon="check" type="submit" form="home-link-form" busy={linkBusy}>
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
              className="ora-press flex items-start gap-3 rounded-xl border border-stone-200 p-4 outline-none hover:border-brand-400 hover:bg-brand-50/60 focus-visible:ring-2 focus-visible:ring-brand-500 dark:border-white/10 dark:hover:bg-white/5"
            >
              <Icon name="apps" className="mt-0.5 size-6 shrink-0 text-brand-600 dark:text-brand-400" />
              <span className="min-w-0">
                <span className="block font-semibold">{t('Aus dem App-Store', 'From the App Store')}</span>
                <span className="mt-0.5 block text-sm text-stone-500 dark:text-stone-400">{t('Eine App auf diesem Gerät installieren.', 'Install an app on this device.')}</span>
              </span>
            </Link>
            <button
              type="button"
              onClick={() => setAdder({ step: 'link', name: '', url: '' })}
              className="ora-press flex items-start gap-3 rounded-xl border border-stone-200 p-4 text-left outline-none hover:border-brand-400 hover:bg-brand-50/60 focus-visible:ring-2 focus-visible:ring-brand-500 dark:border-white/10 dark:hover:bg-white/5"
            >
              <Icon name="link" className="mt-0.5 size-6 shrink-0 text-brand-600 dark:text-brand-400" />
              <span className="min-w-0">
                <span className="block font-semibold">{t('Link hinzufügen', 'Add link')}</span>
                <span className="mt-0.5 block text-sm text-stone-500 dark:text-stone-400">{t('Eine Webseite oder ein Gerät im Netz als Kachel, z. B. Router oder Drucker.', 'A website or network device as a tile, e.g. router or printer.')}</span>
              </span>
            </button>
          </div>
        )}
        {adder?.step === 'link' && (
          <form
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
              autoFocus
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
              <p className="text-xs text-stone-500 dark:text-stone-400">{t('Verschieben: Kachel gedrückt halten und ziehen.', 'To move: press and hold the tile, then drag.')}</p>
            )}
            <ErrorText error={linkErr} />
          </form>
        )}
      </Modal>
    </section>
  )
}
