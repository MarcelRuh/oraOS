import { useEffect, useId, useLayoutEffect, useRef, useState, type CSSProperties, type KeyboardEvent, type PointerEvent, type ReactNode } from 'react'
import { flushSync } from 'react-dom'
import { api, errorText, type S } from '../api/client'
import { Icon } from '../components/icons'
import { Alert, Button, Empty, IconButton, Loading, cx } from '../components/ui'
import { playMotion } from '../lib/motion'
import { usePrefs } from '../lib/prefs'
import { navigate, useHref } from '../lib/router'
import { useApi } from '../lib/useApi'

/* ---------------------------------------------------------------- Anordnung
   Drei Spalten, jede Karte belegt eine bis drei davon und rückt so weit wie
   möglich nach oben. Gespeichert wird pro Benutzer: `position` ist die Breite
   (left 1, right 2, full 3), `column` die frei gewählte Spalte. */

type Layout = S['HomeLayout']
type Stored = Layout['widgets'][number] & { column?: number }
type Id = Stored['id']
type Cards = Partial<Record<Id, ReactNode>>
export type Item = { id: Id; span: number; column: number }
type Heights = Record<string, number>
type Place = { id: string; x: number; y: number; w: number; h: number }

const GAP = 20
const positions = ['hidden', 'left', 'right', 'full'] as const
const homeColumn = (span: number) => (span === 2 ? 1 : 0)

const defaults: Stored[] = [
  { id: 'system', position: 'full' },
  { id: 'apps', position: 'left' },
  { id: 'storage', position: 'left' },
  { id: 'network', position: 'left' },
  { id: 'launchpad', position: 'right' },
  { id: 'shares', position: 'right' },
  { id: 'vms', position: 'hidden' },
  { id: 'lxc', position: 'hidden' },
]

// Ohne `column` stammt die Anordnung aus der früheren Ansicht: Dort standen Karten
// über die volle Breite immer oben. Später hinzugekommene Karten erhalten ihren Standardplatz.
export function readLayout(saved: Stored[]): Item[] {
  const items = [...saved, ...defaults.filter((d) => !saved.some((w) => w.id === d.id))].map((w) => {
    const span = positions.indexOf(w.position)
    return { id: w.id, span, column: Math.min(w.column ?? homeColumn(span), 3 - span) }
  })
  if (saved.some((w) => w.column !== undefined)) return items
  return [...items.filter((w) => w.span === 3), ...items.filter((w) => w.span !== 3)]
}

// `column` geht nur mit, wenn sich die Anordnung sonst nicht wiederherstellen lässt.
export function writeLayout(items: Item[]): Stored[] {
  if (JSON.stringify(items) === JSON.stringify(readLayout([]))) return []
  const shown = items.filter((w) => w.span)
  const lastFull = shown.findLastIndex((w) => w.span === 3)
  const plain = shown.every((w, i) => w.column === homeColumn(w.span) && (w.span === 3 || i > lastFull))
  return items.map((w) => ({ id: w.id, position: positions[w.span], ...(!plain && w.span ? { column: w.column } : {}) }))
}

export const columnCount = (width: number) => (width >= 896 ? 3 : width >= 640 ? 2 : 1)

// Bei zwei Spalten steht links die schmale, rechts die breite.
function fit({ span, column }: Item, cols: number) {
  if (cols === 1) return { x: 0, w: 1 }
  if (cols === 3) return { x: column, w: span }
  return column + span > 2 && column > 0 ? { x: 1, w: 1 } : { x: Math.min(column, 1), w: Math.min(span, 2 - Math.min(column, 1)) }
}

export function pack(items: Item[], heights: Heights, cols: number): Place[] {
  const tops = Array<number>(cols).fill(0)
  return items.map((item) => {
    const { x, w } = fit(item, cols)
    const h = heights[item.id] ?? 0
    const y = Math.max(...tops.slice(x, x + w))
    if (h) tops.fill(y + h + GAP, x, x + w)
    return { id: item.id, x, y, w, h }
  })
}

function lanes(width: number, cols: number) {
  const free = width - GAP * (cols - 1)
  const widths = cols === 2 ? [free * 0.4, free * 0.6] : Array<number>(cols).fill(free / cols)
  return widths.map((w, i) => ({ left: widths.slice(0, i).reduce((sum, v) => sum + v + GAP, 0), width: w }))
}

function frame(place: Place, width: number, cols: number) {
  const all = lanes(width, cols)
  const end = all[place.x + place.w - 1]
  return { left: all[place.x].left, top: place.y, width: end.left + end.width - all[place.x].left }
}

// Setzt eine Karte vor die sichtbare Karte an Stelle `index`. Karten einer anderen Rolle bleiben, wo sie sind.
export function insertAt(items: Item[], shown: Id[], item: Item, index: number) {
  const before = shown.filter((id) => id !== item.id)[index]
  const next = items.filter((w) => w.id !== item.id)
  next.splice(before ? next.findIndex((w) => w.id === before) : next.length, 0, item)
  return next
}

function columnsFor(item: Item, cols: number) {
  if (cols === 1 || item.span === 3) return [item.column]
  if (cols === 2) return [0, item.column || 1]
  return item.span === 2 ? [0, 1] : [0, 1, 2]
}

const only = (items: Item[], shown: Id[]) => items.filter((w) => shown.includes(w.id))

// Der Platz, dessen linke obere Ecke der gezogenen Karte am nächsten liegt. Der bisherige
// Platz hat einen kleinen Vorsprung, damit die Karten an der Grenze nicht hin und her springen.
export function nearest(items: Item[], shown: Id[], id: Id, at: { left: number; top: number }, heights: Heights, width: number) {
  const cols = columnCount(width)
  const item = items.find((w) => w.id === id)!
  const old = shown.indexOf(id)
  let best = { score: Infinity, items }
  for (let index = 0; index < shown.length; index++) {
    for (const column of columnsFor(item, cols)) {
      const next = insertAt(items, shown, { ...item, column }, index)
      const box = frame(pack(only(next, shown), heights, cols).find((p) => p.id === id)!, width, cols)
      const same = index === old && column === item.column
      const score = Math.hypot(box.left - at.left, box.top - at.top) + Math.abs(index - old) * 0.01 - (same ? 12 : 0)
      if (score < best.score) best = { score, items: next }
    }
  }
  return best.items
}

// Ein Schritt mit den Pfeiltasten: seitlich eine Spalte, senkrecht bis zur nächsten Stelle, die sichtbar etwas ändert.
export function step(items: Item[], shown: Id[], id: Id, key: string, heights: Heights, cols: number) {
  const item = items.find((w) => w.id === id)!
  const old = shown.indexOf(id)
  if (key === 'ArrowLeft' || key === 'ArrowRight') {
    const columns = columnsFor(item, cols)
    const column = columns[columns.indexOf(item.column) + (key === 'ArrowLeft' ? -1 : 1)]
    return column === undefined ? undefined : insertAt(items, shown, { ...item, column }, old)
  }
  const top = (list: Item[]) => pack(only(list, shown), heights, cols).find((p) => p.id === id)!.y
  const now = top(items)
  const by = key === 'ArrowUp' ? -1 : 1
  for (let index = old + by; index >= 0 && index < shown.length; index += by) {
    const next = insertAt(items, shown, item, index)
    if ((top(next) - now) * by > 0) return next
  }
}

/* ---------------------------------------------------------------- Bausteine */

function Grip() {
  return (
    <svg viewBox="0 0 24 24" className="size-5 shrink-0" fill="currentColor" aria-hidden="true">
      {[6, 12, 18].map((y) => [9, 15].map((x) => <circle key={`${x}-${y}`} cx={x} cy={y} r="1.6" />))}
    </svg>
  )
}

function SizePicker({ name, span, onChange }: { name: string; span: number; onChange: (span: number) => void }) {
  const { t } = usePrefs()
  const labels = ['', t('Schmal', 'Narrow'), t('Breit', 'Wide'), t('Volle Breite', 'Full width')]
  return (
    <div role="group" aria-label={t(`Größe von ${name}`, `Size of ${name}`)} className="flex">
      {[1, 2, 3].map((n) => (
        <button
          key={n}
          type="button"
          aria-label={labels[n]}
          title={labels[n]}
          aria-pressed={span === n}
          onClick={() => onChange(n)}
          className={cx(
            'ora-press grid h-10 w-9 place-items-center rounded-md pointer-coarse:size-11',
            span === n ? 'bg-ora-purple/15 text-ora-purple dark:text-[#c4b0ff]' : 'text-stone-500 hover:bg-stone-200/70 dark:text-stone-400 dark:hover:bg-white/10',
          )}
        >
          <svg viewBox="0 0 22 14" className="w-5.5" aria-hidden="true">
            {[0, 1, 2].map((i) => (
              <rect key={i} x={i * 7.5 + 0.5} y="0.5" width="6" height="13" rx="1.5" fill={i < n ? 'currentColor' : 'none'} stroke="currentColor" strokeOpacity={i < n ? 1 : 0.55} />
            ))}
          </svg>
        </button>
      ))}
    </div>
  )
}

/* ---------------------------------------------------------------- Raster */

type Drag = { id: Id; x: number; y: number; scroll: number; left: number; top: number; pointer: { x: number; y: number }; moving: boolean; frame: number }

function Board({ current, cards, banner, editing, onSaved }: { current: Item[]; cards: Cards; banner?: ReactNode; editing: boolean; onSaved: (layout: Layout) => void }) {
  const { t } = usePrefs()
  const hintId = useId()
  const grid = useRef<HTMLDivElement>(null)
  const header = useRef<HTMLDivElement>(null)
  const drag = useRef<Drag>(undefined)
  const before = useRef<Map<string, DOMRect>>(undefined)
  const stops = useRef(new Map<string, () => void>())
  const focus = useRef<string>(undefined)
  const [size, setSize] = useState<{ width: number; heights: Heights }>({ width: 0, heights: {} })
  const [draft, setDraft] = useState<Item[]>()
  const [target, setTarget] = useState<{ id: Id; items: Item[] }>()
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')
  const [said, setSaid] = useState('')
  if (!editing && (draft || target || error || said)) {
    setDraft(undefined)
    setTarget(undefined)
    setError('')
    setSaid('')
  }

  const names: Record<Id, string> = {
    system: t('Systemauslastung', 'System usage'),
    apps: t('App-Verbrauch', 'App usage'),
    vms: t('VM-Verbrauch', 'VM usage'),
    lxc: t('LXC-Verbrauch', 'LXC usage'),
    storage: t('Speicher', 'Storage'),
    network: t('Netzwerk', 'Network'),
    launchpad: t('Apps und Links', 'Apps and links'),
    shares: t('Freigaben', 'Shares'),
  }

  const items = (editing && draft) || current
  const allowed = items.filter((w) => cards[w.id])
  const visible = allowed.filter((w) => w.span)
  const shown = visible.map((w) => w.id)
  const hidden = allowed.filter((w) => !w.span)
  const { width, heights } = size
  const cols = columnCount(width)
  const lastLead = visible.findIndex((w) => w.span !== 3)
  const lead = lastLead < 0 ? visible.length : lastLead

  // Der Hinweis auf eine neue Version steht unter den führenden Karten voller Breite.
  const layoutOf = (list: Item[]) => {
    const own = only(list, shown)
    if (editing) return pack(own, heights, cols)
    const notice = { id: 'banner', span: 3, column: 0 } as unknown as Item
    return pack([...own.slice(0, lead), notice, ...own.slice(lead)], heights, cols)
  }
  const places = new Map(layoutOf(target?.items ?? items).map((p) => [p.id, p]))
  // Die gezogene Karte bleibt bis zum Loslassen an ihrem Ausgangsplatz und folgt dem Zeiger.
  const origin = target && layoutOf(items).find((p) => p.id === target.id)
  const spot = target && places.get(target.id)
  const height = Math.max(0, ...[...places.values(), ...(origin ? [origin] : [])].map((p) => p.y + p.h))

  function measure() {
    const el = grid.current
    // Hinter einem geöffneten Fenster ist der Schreibtisch ausgeblendet: alte Maße behalten.
    if (!el?.clientWidth) return
    const next = { width: el.clientWidth, heights: {} as Heights }
    for (const card of el.querySelectorAll<HTMLElement>(':scope > [data-card]')) next.heights[card.dataset.card!] = card.offsetHeight
    setSize((old) => (JSON.stringify(old) === JSON.stringify(next) ? old : next))
  }
  const cardKey = `${editing} ${shown.join(' ')}`
  useLayoutEffect(measure)
  useLayoutEffect(() => {
    const el = grid.current
    if (!el || typeof ResizeObserver === 'undefined') return
    const observer = new ResizeObserver(() => flushSync(measure))
    observer.observe(el)
    for (const card of el.querySelectorAll(':scope > [data-card]')) observer.observe(card)
    return () => observer.disconnect()
  }, [cardKey])

  // Karten gleiten von ihrem alten an den neuen Platz.
  const card = (id: string) => grid.current?.querySelector<HTMLElement>(`:scope > [data-card="${id}"]`)
  function capture() {
    before.current = new Map(shown.flatMap((id) => {
      const el = card(id)
      return el ? [[id, el.getBoundingClientRect()] as const] : []
    }))
  }
  useLayoutEffect(() => {
    if (focus.current) {
      const handle = card(focus.current)?.querySelector<HTMLElement>('[data-grip]')
      focus.current = undefined
      handle?.focus({ preventScroll: true })
      handle?.scrollIntoView?.({ block: 'nearest' })
    }
    const from = before.current
    before.current = undefined
    from?.forEach((old, id) => {
      const el = card(id)
      if (!el || id === target?.id) return
      stops.current.get(id)?.()
      const now = el.getBoundingClientRect()
      const dx = old.left - now.left
      const dy = old.top - now.top
      if (!dx && !dy) return
      const stop = playMotion(el, 'home-move', [{ transform: `translate(${dx}px,${dy}px)` }, { transform: 'none' }], 260)
      if (stop) stops.current.set(id, stop)
    })
  })

  useEffect(() => {
    if (editing) header.current?.focus({ preventScroll: true })
    return () => {
      cancelAnimationFrame(drag.current?.frame ?? 0)
      drag.current = undefined
    }
  }, [editing])

  function change(next: Item[], id?: Id) {
    capture()
    commit(next, id)
  }
  function commit(next: Item[], id?: Id) {
    setError('')
    setDraft(next)
    if (!id) return
    const list = next.filter((w) => shown.includes(w.id))
    const place = pack(list, heights, cols).find((p) => p.id === id)
    const at = list.findIndex((w) => w.id === id) + 1
    if (place) setSaid(t(`${names[id]}: Spalte ${place.x + 1} von ${cols}, Platz ${at} von ${list.length}`, `${names[id]}: column ${place.x + 1} of ${cols}, place ${at} of ${list.length}`))
  }

  /* Ziehen mit Maus, Stift oder Finger */
  const scroller = () => grid.current?.closest<HTMLElement>('.overflow-y-auto')
  function follow() {
    const d = drag.current
    if (!d) return
    const scroll = scroller()
    if (scroll) {
      // Am oberen und unteren Rand scrollt die Seite mit.
      const box = scroll.getBoundingClientRect()
      const near = 72
      const by = Math.max(0, d.pointer.y - (box.bottom - near)) - Math.max(0, box.top + near - d.pointer.y)
      if (by) scroll.scrollTop += Math.max(-near, Math.min(near, by)) / 5
    }
    const dx = d.pointer.x - d.x
    const dy = d.pointer.y - d.y + (scroll?.scrollTop ?? 0) - d.scroll
    card(d.id)!.style.transform = `translate(${dx}px,${dy}px)`
    const from = target?.items ?? items
    const next = nearest(from, only(from, shown).map((w) => w.id), d.id, { left: d.left + dx, top: d.top + dy }, heights, width)
    if (!target || JSON.stringify(next) !== JSON.stringify(from)) {
      capture()
      setTarget({ id: d.id, items: next })
    }
    d.frame = requestAnimationFrame(() => followRef.current())
  }
  // Die laufende Bewegung rechnet immer mit den Werten der letzten Darstellung.
  const followRef = useRef(follow)
  useLayoutEffect(() => {
    followRef.current = follow
  })
  function finish(keep: boolean) {
    const d = drag.current
    if (!d) return
    cancelAnimationFrame(d.frame)
    drag.current = undefined
    if (!d.moving) return
    capture()
    card(d.id)!.style.transform = ''
    if (keep && target) commit(target.items, d.id)
    setTarget(undefined)
  }
  const grip = (item: Item) => ({
    onPointerDown(e: PointerEvent<HTMLButtonElement>) {
      if (busy || drag.current || e.button || !e.isPrimary) return
      const place = places.get(item.id)
      if (!place) return
      e.currentTarget.setPointerCapture(e.pointerId)
      const { left, top } = frame(place, width, cols)
      const pointer = { x: e.clientX, y: e.clientY }
      drag.current = { id: item.id, ...pointer, scroll: scroller()?.scrollTop ?? 0, left, top, pointer, moving: false, frame: 0 }
    },
    onPointerMove(e: PointerEvent<HTMLButtonElement>) {
      const d = drag.current
      if (!d) return
      d.pointer = { x: e.clientX, y: e.clientY }
      if (d.moving || Math.hypot(e.clientX - d.x, e.clientY - d.y) < 5) return
      d.moving = true
      stops.current.get(d.id)?.()
      follow()
    },
    onPointerUp: () => finish(true),
    onPointerCancel: () => finish(false),
    onLostPointerCapture: () => finish(false),
    onKeyDown(e: KeyboardEvent<HTMLButtonElement>) {
      if (e.key === 'Escape' && drag.current) {
        e.preventDefault()
        e.stopPropagation()
        finish(false)
        return
      }
      if (busy || drag.current || e.altKey || e.ctrlKey || e.metaKey || !/^Arrow(Left|Right|Up|Down)$/.test(e.key)) return
      e.preventDefault()
      const next = step(items, shown, item.id, e.key, heights, cols)
      if (!next) return
      focus.current = item.id
      change(next, item.id)
    },
  })

  function resize(item: Item, span: number) {
    change(items.map((w) => (w.id === item.id ? { ...w, span, column: Math.min(w.column, 3 - span) } : w)))
    setSaid(t(`${names[item.id]}: Breite ${span} von 3`, `${names[item.id]}: width ${span} of 3`))
  }
  function hide(item: Item) {
    change(items.map((w) => (w.id === item.id ? { ...w, span: 0, column: 0 } : w)))
    setSaid(t(`${names[item.id]} ausgeblendet`, `${names[item.id]} hidden`))
    header.current?.focus({ preventScroll: true })
  }
  function show(item: Item) {
    const span = positions.indexOf(defaults.find((d) => d.id === item.id)!.position) || 1
    focus.current = item.id
    change([...items.filter((w) => w.id !== item.id), { id: item.id, span, column: homeColumn(span) }])
    setSaid(t(`${names[item.id]} eingeblendet`, `${names[item.id]} shown`))
  }

  const close = () => navigate('/', true)
  async function save() {
    setBusy(true)
    setError('')
    try {
      onSaved(await api.put<Layout>('/home/layout', { widgets: writeLayout(items) }))
      close()
    } catch (e) {
      setError(errorText(e))
    } finally {
      setBusy(false)
    }
  }

  const styleOf = (place: Place | undefined, index: number): CSSProperties => ({
    ['--home-i' as string]: Math.min(index, 2),
    ...(width && place ? { position: 'absolute', ...frame(place, width, cols) } : {}),
  })
  const standard = JSON.stringify(items) === JSON.stringify(readLayout([]))

  return (
    <div className="space-y-5">
      {editing && (
        <div
          ref={header}
          tabIndex={-1}
          role="group"
          aria-label={t('Home anpassen', 'Customize Home')}
          className="ora-panel sticky top-0 z-30 flex flex-wrap items-center gap-x-4 gap-y-3 rounded-xl p-3 outline-none sm:px-4"
        >
          <div className="min-w-0 flex-1 basis-64">
            <h2 className="font-semibold">{t('Home anpassen', 'Customize Home')}</h2>
            <p id={hintId} className="text-sm text-stone-600 dark:text-stone-300">
              {cols === 1
                ? t('Am Griff ziehen oder Pfeiltasten nutzen. Breite und Spalten wirken auf größeren Bildschirmen.', 'Drag the handle or use the arrow keys. Width and columns apply to larger screens.')
                : t('Am Griff ziehen oder Pfeiltasten nutzen. Die Anordnung gilt nur für dich.', 'Drag the handle or use the arrow keys. This layout only applies to you.')}
            </p>
          </div>
          <div className="flex flex-wrap gap-1 max-sm:w-full sm:gap-2">
            <Button size="sm" variant="ghost" icon="undo" className="max-sm:flex-1 max-sm:px-2!" disabled={busy || standard} onClick={() => { change(readLayout([])); setSaid(t('Standard wiederhergestellt', 'Default restored')) }}>
              {t('Zurücksetzen', 'Reset')}
            </Button>
            <Button size="sm" className="max-sm:flex-1 max-sm:px-2!" disabled={busy} onClick={close}>{t('Abbrechen', 'Cancel')}</Button>
            <Button size="sm" variant="primary" className="max-sm:flex-1 max-sm:px-2!" busy={busy} onClick={() => void save()}>{t('Speichern', 'Save')}</Button>
          </div>
          {error && <Alert tone="crit" className="basis-full" title={t('Speichern fehlgeschlagen', 'Save failed')}>{error}</Alert>}
          <p role="status" className="sr-only">{said}</p>
        </div>
      )}

      {editing && hidden.length > 0 && (
        <div className="flex flex-wrap items-center gap-2 rounded-xl border border-dashed border-ora-purple/40 bg-white/60 p-3 dark:bg-ink/60">
          <p className="mr-1 text-sm font-medium">{t('Ausgeblendet', 'Hidden')}</p>
          {hidden.map((w) => (
            <Button key={w.id} size="sm" icon="plus" disabled={busy} aria-label={t(`${names[w.id]} einblenden`, `Show ${names[w.id]}`)} onClick={() => show(w)}>
              {names[w.id]}
            </Button>
          ))}
        </div>
      )}

      {!visible.length && (
        <>
          {!editing && banner}
          <Empty icon="grid" title={t('Alle Karten sind ausgeblendet.', 'All cards are hidden.')}>
            {!editing && <Button onClick={() => navigate('/?edit=home', true)}>{t('Home anpassen', 'Customize Home')}</Button>}
          </Empty>
        </>
      )}

      <div ref={grid} className={cx('relative', !width && 'space-y-5')} style={width ? { height } : undefined}>
        {spot && (
          <div aria-hidden="true" className="absolute rounded-2xl border-2 border-dashed border-ora-purple/60 bg-ora-purple/10" style={{ ...frame(spot, width, cols), height: spot.h }} />
        )}
        {visible.map((item, i) => {
          const held = target?.id === item.id
          return (
            <div
              key={item.id}
              data-card={item.id}
              style={styleOf(held ? origin : places.get(item.id), i)}
              className={cx(editing && 'rounded-2xl bg-white/85 ring-1 ring-ora-purple/40 dark:bg-card/90', held && 'z-20 shadow-2xl ring-2 ring-ora-purple')}
            >
              {editing && (
                <div className="flex flex-wrap items-center justify-end gap-1 p-1.5">
                  <button
                    type="button"
                    data-grip=""
                    aria-label={t(`${names[item.id]} verschieben`, `Move ${names[item.id]}`)}
                    aria-describedby={hintId}
                    className={cx('flex min-h-11 min-w-32 flex-1 touch-none items-center gap-2 rounded-lg px-2 text-left text-sm font-semibold select-none hover:bg-ora-purple/10', held ? 'cursor-grabbing' : 'cursor-grab')}
                    {...grip(item)}
                  >
                    <Grip />
                    <span className="truncate">{names[item.id]}</span>
                  </button>
                  <SizePicker name={names[item.id]} span={item.span} onChange={(n) => !busy && resize(item, n)} />
                  <IconButton icon="x" label={t(`${names[item.id]} ausblenden`, `Hide ${names[item.id]}`)} disabled={busy} onClick={() => hide(item)} />
                </div>
              )}
              {/* Beim Anpassen bleibt der Inhalt sichtbar, reagiert aber nicht. Auf dem Handy gekürzt, damit die Wege kurz sind. */}
              {/* @container: Der Inhalt richtet sich nach der Breite seiner Karte, nicht nach dem Bildschirm. */}
              <div inert={editing} className={cx('peer @container', editing && 'pointer-events-none', editing && cols === 1 && 'max-h-40 overflow-hidden rounded-b-2xl')}>
                {cards[item.id]}
              </div>
              {editing && (
                <p className="hidden items-center gap-2 px-4 pb-4 text-sm text-stone-600 peer-empty:flex dark:text-stone-400">
                  <Icon name="info" className="size-4 shrink-0" />
                  {t('Zurzeit ohne Inhalt', 'Nothing to show right now')}
                </p>
              )}
            </div>
          )
        })}
        {!editing && visible.length > 0 && (
          <div data-card="banner" style={styleOf(places.get('banner'), 1)}>
            {banner}
          </div>
        )}
      </div>
    </div>
  )
}

/* ---------------------------------------------------------------- Laden */

export function WidgetLayout({ cards, banner }: { cards: Cards; banner?: ReactNode }) {
  const { t } = usePrefs()
  const editing = useHref() === '/?edit=home'
  const layout = useApi<Layout>('/home/layout')
  const [stored, setStored] = useState<Layout>()
  // Karten erst mit der Anordnung zeigen: Ausgeblendete Verbrauchskarten sollen keine Messung auslösen.
  if (layout.loading && !layout.data) return <Loading />
  const failed = Boolean(layout.error) && !layout.data
  return (
    <div className="space-y-5">
      {failed && (
        <Alert tone="warn" title={t('Anordnung nicht geladen', 'Layout unavailable')}>
          <Button size="sm" icon="refresh" onClick={() => void layout.reload()}>{t('Erneut versuchen', 'Try again')}</Button>
        </Alert>
      )}
      <Board current={readLayout((stored ?? layout.data)?.widgets ?? [])} cards={cards} banner={banner} editing={editing && !failed} onSaved={setStored} />
    </div>
  )
}
