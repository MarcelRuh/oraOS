// Markierungsrahmen wie im Windows-Explorer: mit der linken Maustaste auf freier Fläche ziehen.
//
//  • Ohne Taste beginnt die Auswahl neu, Umschalt ergänzt sie, Strg/Cmd kehrt die Treffer um.
//  • Am oberen und unteren Rand rollt die Fläche mit, das Mausrad geht auch.
//  • Escape, Kontextmenü und Fensterwechsel stellen die vorige Auswahl wieder her.
//  • Einfacher Klick auf freie Fläche hebt die Auswahl auf.
//
// Die Fläche braucht position: relative, denn der Rahmen liegt in ihr und rollt mit.
// Wählbar ist, was data-entry (Name) und data-selectable="true" trägt. Der Rahmen läuft an
// React vorbei: neu gezeichnet wird die Seite nur, wenn sich die Auswahl wirklich ändert.
import { useLayoutEffect, useRef, type PointerEvent, type PointerEventHandler, type RefObject } from 'react'

type Names = ReadonlySet<string>
type Select = (names: Names) => void
type Options = {
  scroller: RefObject<HTMLDivElement | null>
  enabled: boolean
  marks: Names
  onSelect: Select
}
type Item = { name: string; left: number; top: number; right: number; bottom: number }

const SLOP = 4 // ab hier ist es Ziehen, wie unter Windows
const EDGE = 28 // so nah am Rand beginnt das Rollen
const PACE = 20 // Pixel je Sekunde für jeden Pixel Tiefe im Rand
const FASTEST = 1600

const selectable = '[data-entry][data-selectable="true"]'
const occupied = '[data-entry], a, button, input, textarea, select, label, summary, thead, th, [role="button"], [role="alert"], [role="status"]'

const clamp = (value: number, max: number) => Math.max(0, Math.min(value, max))

// Ecke des sichtbaren Inhalts, ohne Rahmenlinie und Rollbalken.
function corner(host: HTMLElement) {
  const { left, top } = host.getBoundingClientRect()
  return { left: left + host.clientLeft, top: top + host.clientTop }
}

function isFree(host: HTMLElement, { target, clientX, clientY }: PointerEvent) {
  // Dialoge meldet React auch dann hierher, wenn sie im DOM woanders liegen.
  if (!host.contains(target as Element)) return false
  const hit = (target as Element).closest(occupied)
  if (hit && host.contains(hit)) return false
  const { left, top } = corner(host)
  const [x, y] = [clientX - left, clientY - top]
  if (x < 0 || y < 0 || x >= host.clientWidth || y >= host.clientHeight) return false
  // Gesperrte Einträge lassen die Maus beim Markieren durch, frei ist die Stelle trotzdem nicht.
  return ![...host.querySelectorAll('[data-entry]:not([data-selectable="true"])')].some((el) => {
    const r = el.getBoundingClientRect()
    return clientX >= r.left && clientX < r.right && clientY >= r.top && clientY < r.bottom
  })
}

// Nach dem Loslassen folgt noch ein Klick, gemeint war aber das Ziehen.
function swallowClick() {
  const off = new AbortController()
  const swallow = (e: Event) => {
    e.preventDefault()
    e.stopPropagation()
  }
  window.addEventListener('click', swallow, { capture: true, signal: off.signal })
  window.setTimeout(() => off.abort(), 0)
}

function startDrag(host: HTMLElement, start: PointerEvent, marks: Names, onSelect: Select) {
  const mode = start.shiftKey ? 'add' : start.ctrlKey || start.metaKey ? 'toggle' : 'new'
  const { pointerId, clientX: startX, clientY: startY } = start
  const off = new AbortController()
  const box = document.createElement('div')
  box.className = 'pointer-events-none absolute z-5 rounded-[2px] border border-brand-500/70 bg-brand-500/12'
  box.setAttribute('aria-hidden', 'true')
  box.setAttribute('data-selection-box', '')

  let [x, y] = [startX, startY]
  let active = false
  let shown = marks
  let items: Item[] = []
  let stale = true
  let width = 0
  let frame = 0
  let last = 0
  let rest = 0

  // Mausposition im rollenden Inhalt. Draußen zählt der Rand. Die zwei Pixel sind die Linie
  // des Rahmens, sonst würde er die Fläche verlängern.
  const place = () => {
    const { left, top } = corner(host)
    return { x: host.scrollLeft + clamp(x - left, host.clientWidth - 2), y: host.scrollTop + clamp(y - top, host.clientHeight - 2) }
  }
  const anchor = place()

  const select = (next: Names) => {
    if (next.size === shown.size && [...next].every((name) => shown.has(name))) return
    shown = next
    onSelect(next)
  }

  // Einmal je Ziehen, auch bei tausenden Einträgen: danach wird nur noch gerechnet.
  const measure = () => {
    stale = false
    width = host.clientWidth
    box.style.display = 'none'
    anchor.y = Math.min(anchor.y, host.scrollHeight - 2)
    const { left, top } = corner(host)
    const [dx, dy] = [host.scrollLeft - left, host.scrollTop - top]
    items = [...host.querySelectorAll(selectable)].map((el) => {
      const r = el.getBoundingClientRect()
      return { name: el.getAttribute('data-entry') ?? '', left: r.left + dx, top: r.top + dy, right: r.right + dx, bottom: r.bottom + dy }
    })
    box.style.display = ''
  }

  const update = () => {
    if (stale || host.clientWidth !== width) measure()
    const end = place()
    const [left, right] = [Math.min(anchor.x, end.x), Math.max(anchor.x, end.x)]
    const [top, bottom] = [Math.min(anchor.y, end.y), Math.max(anchor.y, end.y)]
    Object.assign(box.style, { left: `${left}px`, top: `${top}px`, width: `${right - left}px`, height: `${bottom - top}px` })
    const next = new Set(mode === 'new' ? [] : marks)
    for (const item of items) {
      if (item.left >= right || item.right <= left || item.top >= bottom || item.bottom <= top) continue
      if (mode !== 'toggle' || !next.delete(item.name)) next.add(item.name)
    }
    select(next)
  }

  // Wie tief die Maus im Rand steckt, nach oben negativ. Wer dort beginnt und zur Mitte zieht,
  // will nicht rollen.
  const depth = () => {
    const { top } = corner(host)
    const above = top + EDGE - y
    const below = y - (top + host.clientHeight - EDGE)
    return below > 0 && y > startY ? below : above > 0 && y < startY ? -above : 0
  }

  // Rollt ein Stück weiter und meldet, ob noch etwas kommt. Bruchteile sammeln sich in rest,
  // weil der Browser sie beim Rollen verwirft.
  const roll = (now: number) => {
    const deep = depth()
    if (!deep) return false
    const ms = Math.min(last ? now - last : 16, 50)
    rest += (Math.sign(deep) * Math.min(Math.abs(deep) * PACE, FASTEST) * ms) / 1000
    const step = Math.trunc(rest)
    const before = host.scrollTop
    rest -= step
    host.scrollTop = before + step
    return !step || host.scrollTop !== before
  }

  const draw = (now: number) => {
    frame = 0
    const rolling = roll(now)
    last = rolling ? now : 0
    if (!rolling) rest = 0
    update()
    if (rolling) schedule()
  }
  const schedule = () => {
    frame ||= requestAnimationFrame(draw)
  }

  // Häkchen in den Einträgen ändern sich mit jeder Auswahl, ihre Lage nicht.
  const observer = new MutationObserver((changes) => {
    if (!changes.some(({ target }) => !(target as Element).closest('[data-entry]'))) return
    stale = true
    schedule()
  })

  const stop = () => {
    off.abort()
    observer.disconnect()
    cancelAnimationFrame(frame)
    box.remove()
  }
  const cancel = () => {
    stop()
    if (active) select(marks)
  }

  const listen = <K extends keyof WindowEventMap>(type: K, run: (e: WindowEventMap[K]) => void, capture = true) =>
    window.addEventListener(type, run, { capture, signal: off.signal })

  listen('pointermove', (e) => {
    if (e.pointerId !== pointerId) return
    // Außerhalb des Browsers oder nach dem Rollbalken fehlt das Loslassen.
    if (!(e.buttons & 1)) return stop()
    ;[x, y] = [e.clientX, e.clientY]
    if (!active) {
      if (Math.hypot(x - startX, y - startY) < SLOP) return
      active = true
      host.append(box)
      observer.observe(host, { childList: true, subtree: true })
      host.addEventListener('scroll', schedule, { signal: off.signal })
      host.setPointerCapture(pointerId)
    }
    schedule()
  })
  listen('pointerup', (e) => {
    if (e.pointerId !== pointerId) return
    ;[x, y] = [e.clientX, e.clientY]
    if (active) {
      update()
      swallowClick()
    }
    stop()
    if (!active && mode === 'new') onSelect(new Set())
  })
  listen('pointercancel', (e) => {
    if (e.pointerId === pointerId) cancel()
  })
  listen('contextmenu', cancel)
  // Nicht in der Einfangphase: Dort kämen auch Felder vorbei, die gerade den Fokus abgeben.
  listen('blur', cancel, false)
  listen('keydown', (e) => {
    if (e.key !== 'Escape') return
    if (active) {
      e.preventDefault()
      e.stopPropagation()
    }
    cancel()
  })
  // Sonst markiert der Browser Text oder zieht schon markierten mit.
  const prevent = (e: Event) => e.preventDefault()
  listen('selectstart', prevent)
  listen('dragstart', prevent)

  return { host, stop }
}

export function useSelectionBox({ scroller, enabled, marks, onSelect }: Options): PointerEventHandler<HTMLDivElement> {
  const latest = useRef(onSelect)
  const drag = useRef<ReturnType<typeof startDrag>>(undefined)
  const end = () => {
    drag.current?.stop()
    drag.current = undefined
  }

  // Ein anderer Ordner bringt eine neue Fläche mit. Seine Auswahl bleibt unberührt.
  useLayoutEffect(() => {
    latest.current = onSelect
    if (!enabled || drag.current?.host !== scroller.current) end()
  })
  useLayoutEffect(() => end, [])

  return (e) => {
    const host = scroller.current
    if (!host || !enabled || e.defaultPrevented || e.button !== 0 || e.pointerType !== 'mouse' || !isFree(host, e)) return
    end()
    drag.current = startDrag(host, e, marks, (names) => latest.current(names))
  }
}
