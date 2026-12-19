// Programme & Apps auf der Startseite: Launchpad mit Suche, Filter und frei anordnenbaren
// Kacheln (Ziehen, langes Drücken, Pfeiltasten, A–Z). Die Reihenfolge speichert der Server
// pro Benutzer (/home/order); Bewegungen laufen per FLIP über die Web Animations API.
import { useEffect, useId, useLayoutEffect, useMemo, useRef, useState, type KeyboardEvent, type PointerEvent } from 'react'
import { api, errorText, type S } from '../api/client'
import { useApi } from '../lib/useApi'
import { useEvents } from '../lib/events'
import { usePrefs } from '../lib/prefs'
import { useSession } from '../lib/session'
import { Link, navigate } from '../lib/router'
import { appState } from '../lib/labels'
import { appIconUrl } from '../lib/appIcon'
import { appsFor, type SystemApp } from '../lib/apps'
import { Alert, Badge, Button, Input, cx } from './ui'
import { AppTile, type TileColor } from './AppIcon'
import { Icon } from './icons'

type Filter = 'all' | 'sys' | 'app'
type Item = { key: string; kind: 'sys' | 'app'; name: string; search: string[]; tile: TileColor; sys?: SystemApp; app?: S['App'] }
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

  const [local, setLocal] = useState<string[] | null>(null)
  const [arranging, setArranging] = useState(false)
  const [dragKey, setDragKey] = useState<string | null>(null)
  const [search, setSearch] = useState('')
  const [filter, setFilter] = useState<Filter>('all')
  const [err, setErr] = useState('')
  const [live, setLive] = useState('')
  const arrangeId = useId()
  const hintId = useId()

  const items = useMemo<Item[]>(() => {
    const sys: Item[] = appsFor(isAdmin).map((a) => ({ key: 'sys:' + a.path, kind: 'sys', name: t(a.de, a.en), search: [a.de, a.en, a.descDe, a.descEn], tile: a.tile, sys: a }))
    const inst: Item[] = (apps.data?.apps ?? []).map((a) => ({ key: 'app:' + a.id, kind: 'app', name: a.name, search: [a.name, a.catalogId ?? ''], tile: hashColor(a.name), app: a }))
    return [...sys, ...inst]
  }, [isAdmin, apps.data, t])

  const ordered = merge(items, local ?? saved.data?.order)
  const waiting = saved.loading || (isAdmin && apps.loading)
  // Erst anordnen, wenn alles geladen ist – sonst würde eine halbe Liste gespeichert.
  const locked = waiting || (isAdmin && !apps.data)
  const q = search.trim().toLocaleLowerCase()
  const hit = (xs: string[]) => !q || xs.some((x) => x.toLocaleLowerCase().includes(q))
  const visible = arranging ? ordered : ordered.filter((i) => (filter === 'all' || i.kind === filter) && hit(i.search))
  const nSys = items.filter((i) => i.kind === 'sys').length
  const nApp = items.length - nSys
  const showAdd = isAdmin && !q && filter !== 'sys' && !arranging && !(filter === 'app' && nApp === 0)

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
    setSearch('')
    setFilter('all')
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

  const openOnly = () => {
    if (visible.length !== 1) return
    const it = visible[0]
    if (it.sys) navigate(it.sys.path)
    else if (it.app?.state === 'running' && it.app.webUrl) window.open(it.app.webUrl, '_blank', 'noopener')
    else navigate('/apps?view=installed')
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
  const face = (it: Item) => {
    const a = it.app
    const img = a ? appIconUrl(a) : ''
    const st = a ? appState(a.state, t) : null
    const open = !!a && a.state === 'running' && !!a.webUrl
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
          {it.sys ? (
            <AppTile app={it.sys} size="lg" className="@3xl:size-18" />
          ) : a ? (
            <span className={cx('relative grid shrink-0 place-items-center rounded-[22%] bg-white p-2.5 shadow-[0_8px_20px_-10px_rgb(40_20_80/0.5)] ring-1 ring-stone-900/10 dark:bg-[#14141f] dark:ring-ora-purple/30', iconBox)}>
              {img ? (
                <img src={img} alt="" loading="lazy" draggable={false} className="size-full object-contain" />
              ) : (
                <span className="font-display text-2xl font-bold text-brand-500">{a.name.slice(0, 1).toUpperCase()}</span>
              )}
              <span className={cx('absolute -right-1 -bottom-1 size-3.5 rounded-full ring-2 ring-white dark:ring-ink', stateDot[a.state])} />
              {a.updateAvailable && <span className="absolute -top-1 -left-1 size-3 rounded-full bg-ora-yellow ring-2 ring-white dark:ring-ink" />}
            </span>
          ) : null}
          {open && !arranging && (
            <span className="absolute -top-1.5 -right-1.5 grid size-5 place-items-center rounded-full bg-ink/85 text-white opacity-0 ring-1 ring-white/25 transition-opacity duration-200 group-hover:opacity-100 group-focus-visible:opacity-100">
              <Icon name="external" className="size-3" />
            </span>
          )}
        </span>
        <span className={labelCls}>{it.name}</span>
        {a && a.state !== 'running' && st && <span className="-mt-1.5 text-[11px] text-stone-500 dark:text-stone-400">{st.text}</span>}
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
    if (it.sys) {
      return (
        <Link to={it.sys.path} title={t(it.sys.descDe, it.sys.descEn)} className={cls} {...pressProps}>
          {face(it)}
        </Link>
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

  const chips: { id: Filter; de: string; en: string; n: number }[] = [
    { id: 'all', de: 'Alle', en: 'All', n: items.length },
    { id: 'sys', de: 'Programme', en: 'Programs', n: nSys },
    { id: 'app', de: 'Apps', en: 'Apps', n: nApp },
  ]

  return (
    <section
      aria-labelledby="home-apps"
      className="@container"
      onKeyDown={(e) => {
        if (e.key === 'Escape' && arranging) {
          e.preventDefault()
          finish()
        }
      }}
    >
      <div
        data-arranging={arranging || undefined}
        className="glass lp-pad relative isolate overflow-hidden rounded-2xl p-3 @md:p-5 @xl:p-6"
        onPointerMove={(e) => {
          if (e.pointerType !== 'mouse') return
          const r = e.currentTarget.getBoundingClientRect()
          e.currentTarget.style.setProperty('--mx', `${Math.round(e.clientX - r.left)}px`)
          e.currentTarget.style.setProperty('--my', `${Math.round(e.clientY - r.top)}px`)
        }}
      >
        <span aria-hidden="true" className="lp-spot pointer-events-none absolute inset-0 -z-10" />

        {/* Kopf */}
        <div className="flex flex-wrap items-center gap-x-3 gap-y-2">
          <span className="ora-fill-3 grid size-10 shrink-0 place-items-center rounded-xl text-white shadow-lg shadow-ora-pink/25">
            <Icon name={arranging ? 'grid' : 'apps'} className="size-5" />
          </span>
          <div className="min-w-0 flex-1">
            <h2 id="home-apps" className="flex flex-wrap items-center gap-x-2 gap-y-1 font-display text-lg leading-tight font-bold">
              {t('Programme & Apps', 'Programs & apps')}
              <Badge>{items.length}</Badge>
            </h2>
            <p className="truncate text-xs text-stone-500 dark:text-stone-400">
              {arranging ? t('Änderungen werden automatisch gespeichert.', 'Changes are saved automatically.') : t('Gedrückt halten zum Anordnen', 'Press and hold to arrange')}
            </p>
          </div>
          <div className="flex basis-full flex-wrap items-center gap-1.5 @xl:basis-auto">
            {arranging ? (
              <>
                <Button variant="ghost" size="sm" icon="list" onClick={sortAZ}>
                  A–Z
                </Button>
                <Button variant="ghost" size="sm" icon="undo" onClick={reset}>
                  {t('Zurücksetzen', 'Reset')}
                </Button>
                <Button variant="primary" size="sm" icon="check" onClick={finish}>
                  {t('Fertig', 'Done')}
                </Button>
              </>
            ) : (
              <>
                <Button id={arrangeId} variant="ghost" size="sm" icon="grid" disabled={locked} onClick={() => startArrange(true)}>
                  {t('Anordnen', 'Arrange')}
                </Button>
                {isAdmin && (
                  <Link to="/apps" className="ora-press inline-flex min-h-9 items-center gap-1.5 rounded-md px-2 text-sm font-semibold text-brand-700 hover:bg-brand-500/10 dark:text-brand-400">
                    <Icon name="apps" className="size-4" />
                    {t('App-Store', 'App Store')}
                  </Link>
                )}
              </>
            )}
          </div>
        </div>

        {/* Suche und Filter */}
        {!arranging && (
          <div className="mt-4 flex flex-col gap-2 @xl:flex-row @xl:items-center">
            <div className="relative min-w-0 flex-1">
              <Icon name="search" className="pointer-events-none absolute top-1/2 left-4 size-4 -translate-y-1/2 text-stone-400" />
              <Input
                type="search"
                value={search}
                placeholder={t('Programme & Apps suchen …', 'Search programs & apps …')}
                aria-label={t('Programme und Apps durchsuchen', 'Search programs and apps')}
                className="min-h-11! rounded-xl! pl-11 text-ellipsis"
                onChange={(e) => {
                  snapshot()
                  setSearch(e.target.value)
                }}
                onKeyDown={(e) => {
                  if (e.key === 'Escape' && search) {
                    e.preventDefault()
                    snapshot()
                    setSearch('')
                  } else if (e.key === 'Enter') {
                    e.preventDefault()
                    openOnly()
                  }
                }}
              />
            </div>
            {isAdmin && (
              <div role="group" aria-label={t('Anzeigen', 'Show')} className="flex shrink-0 gap-1 rounded-xl bg-stone-900/5 p-1 dark:bg-white/5">
                {chips.map((c) => (
                  <button
                    key={c.id}
                    type="button"
                    aria-pressed={filter === c.id}
                    onClick={() => {
                      snapshot()
                      setFilter(c.id)
                    }}
                    className={cx(
                      'ora-press inline-flex min-h-9 flex-1 items-center justify-center gap-1.5 rounded-lg px-3 text-sm font-semibold outline-none focus-visible:ring-2 focus-visible:ring-brand-500 @xl:flex-none',
                      filter === c.id ? 'bg-white text-ink shadow-sm dark:bg-white/15 dark:text-white' : 'text-stone-600 hover:text-ink dark:text-stone-300 dark:hover:text-white',
                    )}
                  >
                    {t(c.de, c.en)}
                    <span className={cx('text-xs tabular-nums', filter === c.id ? 'text-brand-600 dark:text-brand-300' : 'text-stone-400')}>{c.n}</span>
                  </button>
                ))}
              </div>
            )}
          </div>
        )}

        {arranging && (
          <p id={hintId} className="mt-4 flex items-start gap-2 rounded-xl bg-ora-purple/10 px-3 py-2.5 text-xs text-stone-700 sm:text-sm dark:bg-ora-purple/15 dark:text-stone-200">
            <Icon name="sparkle" className="mt-px size-4 shrink-0 text-ora-purple dark:text-brand-300" />
            {t('Ziehe Kacheln an ihren Platz – oder fokussiere eine Kachel und verschiebe sie mit den Pfeiltasten.', 'Drag tiles into place – or focus a tile and move it with the arrow keys.')}
          </p>
        )}

        {(err || apps.error) && (
          <Alert tone="crit" className="mt-4">
            {err || apps.error}
          </Alert>
        )}
        <p aria-live="polite" className="sr-only">
          {live}
        </p>

        {/* Kacheln */}
        {waiting ? (
          <ul aria-hidden="true" className="mt-4 grid grid-cols-[repeat(auto-fill,minmax(4.5rem,1fr))] gap-x-1 gap-y-3 @md:grid-cols-[repeat(auto-fill,minmax(5.75rem,1fr))] @3xl:grid-cols-[repeat(auto-fill,minmax(6.5rem,1fr))]">
            {Array.from({ length: 8 }, (_, i) => (
              <li key={i} className="flex flex-col items-center gap-2 pt-3 pb-2">
                <span className={cx('animate-pulse rounded-[22%] bg-stone-900/10 dark:bg-white/10', iconBox)} />
                <span className="h-2.5 w-12 animate-pulse rounded bg-stone-900/10 dark:bg-white/10" />
              </li>
            ))}
          </ul>
        ) : visible.length === 0 && !showAdd ? (
          <div className="mt-4 rounded-xl border border-dashed border-stone-900/15 px-4 py-8 text-center text-sm text-stone-500 dark:border-white/15 dark:text-stone-400">
            {filter === 'app' && nApp === 0 && !q ? (
              <>
                <p className="font-semibold text-ink dark:text-white">{t('Noch keine Apps installiert', 'No apps installed yet')}</p>
                <Link to="/apps" className="mt-2 inline-flex items-center gap-1.5 font-semibold text-brand-700 hover:underline dark:text-brand-400">
                  <Icon name="apps" className="size-4" />
                  {t('Zum App-Store', 'Open the App Store')}
                </Link>
              </>
            ) : (
              t(`Nichts gefunden für „${search.trim()}“.`, `Nothing found for “${search.trim()}”.`)
            )}
          </div>
        ) : (
          <ul
            ref={ulRef}
            className="lp-grid relative mt-4 grid grid-cols-[repeat(auto-fill,minmax(4.5rem,1fr))] gap-x-1 gap-y-3 @md:grid-cols-[repeat(auto-fill,minmax(5.75rem,1fr))] @3xl:grid-cols-[repeat(auto-fill,minmax(6.5rem,1fr))]"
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
              </li>
            ))}
            {showAdd && (
              <li className="relative isolate">
                <Link to="/apps" title={t('Neue Apps im App-Store finden', 'Find new apps in the App Store')} className={cx(tileCls, 'ora-press')}>
                  <span className={cx('grid place-items-center rounded-[22%] border-2 border-dashed border-ora-purple/40 text-ora-purple transition-colors duration-300 group-hover:border-ora-pink group-hover:text-ora-pink dark:text-brand-400', iconBox)}>
                    <Icon name="plus" className="size-7 transition-transform duration-300 ease-ora group-hover:rotate-90" />
                  </span>
                  <span className={labelCls}>{t('App hinzufügen', 'Add app')}</span>
                </Link>
              </li>
            )}
          </ul>
        )}
      </div>
    </section>
  )
}
