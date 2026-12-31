// Markierungsrahmen von „Dateien“: Ziehen auf freier Fläche wie im Windows-Explorer.
// Die Fläche ist nachgebaut: 200 × 100 sichtbar, Einträge von 20 px Höhe mit 10 px Abstand
// (a: 10–30, b: 40–60, c: 70–90 …) und von x = 20 bis 120. Links und rechts davon ist frei.
import assert from 'node:assert/strict'
import { afterEach, beforeEach, test } from 'node:test'

const events = new EventTarget()
let frames = new Map()
let observers = new Set()
let timers = []
let measured = 0

class Observer {
  constructor(run) {
    this.run = run
  }
  observe(target, options) {
    assert.equal(options.childList && options.subtree, true)
    this.target = target
    observers.add(this)
  }
  disconnect() {
    observers.delete(this)
  }
}

class El extends EventTarget {
  nodeType = 1
  parts = []
  parent = null
  style = {}
  attrs = {}
  constructor(kind, attrs = {}) {
    super()
    this.kind = kind
    this.attrs = attrs
  }
  get isConnected() {
    return this.parent ? this.parent.isConnected : !!this.root
  }
  setAttribute(name, value) {
    this.attrs[name] = value
  }
  getAttribute(name) {
    return this.attrs[name] ?? null
  }
  append(...parts) {
    for (const part of parts) {
      part.parent = this
      this.parts.push(part)
    }
  }
  remove() {
    if (this.parent) this.parent.parts = this.parent.parts.filter((part) => part !== this)
    this.parent = null
  }
  contains(el) {
    for (let at = el; at; at = at.parent) if (at === this) return true
    return false
  }
  matches(selector) {
    return selector.split(',').some((part) => {
      const [, tag, rest] = /^\s*([a-z]*)(.*?)\s*$/.exec(part)
      if (tag && tag !== this.kind) return false
      const negated = /:not\((.*)\)/.exec(rest)?.[1]
      if (negated && this.matches(negated)) return false
      return [...rest.replace(/:not\(.*\)/, '').matchAll(/\[([\w-]+)(?:="?([^"\]]*)"?)?\]/g)].every(([, name, value]) =>
        value === undefined ? name in this.attrs : this.attrs[name] === value,
      )
    })
  }
  closest(selector) {
    for (let at = this; at; at = at.parent) if (at.matches(selector)) return at
    return null
  }
  querySelectorAll(selector) {
    return this.parts.flatMap((part) => [...(part.matches(selector) ? [part] : []), ...part.querySelectorAll(selector)])
  }
}

// Die Fläche beginnt im Fenster bei (100, 50).
class Area extends El {
  root = true
  clientLeft = 0
  clientTop = 0
  clientWidth = 200
  clientHeight = 100
  scrollLeft = 0
  captured = []
  #top = 0
  get scrollHeight() {
    return Math.max(this.clientHeight, ...this.querySelectorAll('[data-entry]').map((el) => el.top + 30))
  }
  get scrollTop() {
    return this.#top
  }
  set scrollTop(value) {
    this.#top = Math.max(0, Math.min(Math.trunc(value), this.scrollHeight - this.clientHeight))
  }
  getBoundingClientRect() {
    return { left: 100, top: 50, right: 300, bottom: 150, width: 200, height: 100 }
  }
  setPointerCapture(id) {
    this.captured.push(id)
  }
}

class Entry extends El {
  constructor(name, index, selectable = true) {
    super('li', { 'data-entry': name, ...(selectable && { 'data-selectable': 'true' }) })
    this.top = 10 + index * 30
  }
  getBoundingClientRect() {
    measured++
    const area = this.closest('main')
    const top = 50 + this.top - area.scrollTop
    return { left: 120, right: 220, top, bottom: top + 20, width: 100, height: 20 }
  }
}

const document = Object.assign(new EventTarget(), {
  nodeType: 9,
  activeElement: null,
  createElement: (kind) => new El(kind),
  getElementById: () => null,
})
Object.assign(globalThis, {
  window: globalThis,
  document,
  addEventListener: events.addEventListener.bind(events),
  removeEventListener: events.removeEventListener.bind(events),
  dispatchEvent: events.dispatchEvent.bind(events),
  requestAnimationFrame: (run) => {
    const id = Symbol()
    frames.set(id, run)
    return id
  },
  cancelAnimationFrame: (id) => frames.delete(id),
  MutationObserver: Observer,
  HTMLIFrameElement: class {},
  IS_REACT_ACT_ENVIRONMENT: true,
})

const { act, createElement } = await import('react')
const { createRoot } = await import('react-dom/client')
const { useSelectionBox } = await import('../src/pages/files/useSelectionBox.ts')

let area, list, scroller, press, marks, picks, root, clock, props

const names = (set) => [...set].sort().join('')
const fill = (host, ...entries) => {
  const ul = new El('ul')
  ul.append(...entries.map((name, i) => (typeof name === 'string' ? new Entry(name, i) : name)))
  host.append(ul)
  return ul
}
const render = (next = {}) =>
  act(async () => {
    Object.assign(props, next)
    root.render(createElement(Pane, { ...props }))
  })
function Pane({ enabled, marks }) {
  press = useSelectionBox({
    scroller,
    enabled,
    marks,
    onSelect: (next) => {
      picks.push(names(next))
      props.marks = next
    },
  })
  return null
}

// x und y zählen ab der Ecke der Fläche.
const at = (x, y) => ({ clientX: 100 + x, clientY: 50 + y })
const fire = (type, init = {}) => {
  const event = Object.assign(new Event(type, { cancelable: true }), { pointerId: 1, buttons: 1 }, init)
  events.dispatchEvent(event)
  return event
}
const down = (x, y, init = {}) =>
  press({ button: 0, buttons: 1, pointerId: 1, pointerType: 'mouse', ctrlKey: false, metaKey: false, shiftKey: false, defaultPrevented: false, target: list, currentTarget: area, ...at(x, y), ...init })
const move = (x, y, init) => fire('pointermove', { ...at(x, y), ...init })
const up = (x, y, init) => fire('pointerup', { ...at(x, y), buttons: 0, ...init })
// Ein Bild zeichnen, ms nach dem vorigen.
const frame = (ms = 16) => {
  const due = [...frames.values()]
  frames.clear()
  clock += ms
  for (const run of due) run(clock)
}
const box = () => area.parts.find((el) => 'data-selection-box' in el.attrs)
const bounds = () => ['left', 'top', 'width', 'height'].map((side) => parseFloat(box().style[side]))
// Nach jeder Bewegung ist nichts mehr übrig: Rahmen, Bilder, Beobachter und Zuhörer.
const idle = () => {
  assert.equal(box(), undefined)
  assert.equal(frames.size, 0)
  assert.equal(observers.size, 0)
  const before = picks.length
  move(150, 90)
  frame()
  up(150, 90)
  assert.equal(picks.length, before)
  assert.equal(fire('selectstart').defaultPrevented, false)
}

// Was der Hook auf „gleich danach“ verschoben hat.
const later = () => timers.splice(0).forEach((run) => run())
const { setTimeout: laterReal } = globalThis
beforeEach(async () => {
  Object.assign(globalThis, { setTimeout: (run, ms, ...rest) => (ms === 0 ? timers.push(run) : laterReal(run, ms, ...rest)) })
  frames = new Map()
  observers = new Set()
  timers = []
  measured = clock = 0
  picks = []
  area = new Area('main')
  list = fill(area, 'a', 'b', 'c', 'd', 'e', 'f')
  scroller = { current: area }
  marks = new Set()
  props = { enabled: true, marks }
  root = createRoot(Object.assign(new EventTarget(), { nodeType: 1, nodeName: 'DIV', tagName: 'DIV', ownerDocument: document }))
  await render()
})
afterEach(async () => {
  await act(async () => root.unmount())
  globalThis.setTimeout = laterReal
  later()
})

test('Ziehen auf freier Fläche markiert, was der Rahmen berührt, und gibt es beim Verkleinern wieder frei', () => {
  down(5, 5)
  move(60, 45)
  frame()
  assert.deepEqual(bounds(), [5, 5, 55, 40])
  assert.deepEqual(picks, ['ab'])
  assert.deepEqual(area.captured, [1])
  move(60, 25)
  frame()
  move(10, 45) // neben den Einträgen
  frame()
  move(130, 72)
  frame()
  up(130, 72)
  assert.deepEqual(picks, ['ab', 'a', '', 'abc'])
  idle()
})

test('In jede Richtung und nur bei Änderungen, höchstens einmal je Bild', () => {
  down(150, 95)
  move(140, 80)
  move(110, 65)
  move(110, 50)
  assert.deepEqual(picks, [])
  frame()
  assert.deepEqual(bounds(), [110, 50, 40, 45])
  move(108, 48)
  frame()
  assert.deepEqual(picks, ['bc'])
  assert.equal(measured, 6, 'Lage der Einträge nur einmal gelesen')
  up(108, 48)
  idle()
})

test('Loslassen vor dem nächsten Bild zählt mit', () => {
  down(5, 5)
  move(20, 20)
  up(60, 45)
  assert.deepEqual(picks, ['ab'])
  idle()
})

test('Nicht erlaubte Einträge bleiben außen vor', async () => {
  list.remove()
  list = fill(area, 'a', new Entry('x', 1, false), 'c')
  down(5, 5)
  move(60, 85)
  frame()
  assert.deepEqual(picks, ['ac'])
  up(60, 85)
})

test('Strg und Cmd kehren Treffer um, Umschalt ergänzt, ohne Taste beginnt die Auswahl neu', async () => {
  for (const [keys, during, after] of [
    [{ ctrlKey: true }, 'be', 'ae'],
    [{ metaKey: true }, 'be', 'ae'],
    [{ shiftKey: true }, 'abe', 'ae'],
    [{ ctrlKey: true, shiftKey: true }, 'abe', 'ae'],
    [{}, 'ab', ''],
  ]) {
    picks = []
    await render({ marks: new Set(['a', 'e']) })
    down(5, 5, keys)
    move(60, 45)
    frame()
    await render() // die Auswahl kommt als neue Vorgabe zurück, Ausgang bleibt der Anfang
    move(10, 45)
    frame()
    up(10, 45)
    assert.deepEqual(picks, [during, after], JSON.stringify(keys))
  }
})

test('Einfacher Klick auf freie Fläche hebt auf, mit Strg, Cmd oder Umschalt nicht', async () => {
  await render({ marks: new Set(['a']) })
  down(5, 5)
  move(7, 6) // Zittern ist noch kein Ziehen
  assert.equal(frames.size, 0)
  up(7, 6)
  assert.deepEqual(picks, [''])
  for (const key of ['ctrlKey', 'metaKey', 'shiftKey']) {
    down(5, 5, { [key]: true })
    up(5, 5)
  }
  assert.deepEqual(picks, [''])
  assert.equal(fire('click').defaultPrevented, false, 'ein Klick bleibt ein Klick')
  idle()
})

test('Kein Start auf Einträgen, Bedienelementen, Tabellenkopf, Meldungen, Rollbalken, mit Touch oder anderen Tasten', async () => {
  await render({ marks: new Set(['a']) })
  const none = (init, x = 5, y = 5) => {
    down(x, y, init)
    move(90, 90)
    frame()
    up(90, 90)
    assert.deepEqual(picks, [])
    assert.equal(box(), undefined)
  }
  const inside = (kind, attrs) => {
    const el = new El(kind, attrs)
    const text = new El('span')
    el.append(text)
    area.append(el)
    return text
  }
  none({ target: list.parts[0] })
  for (const kind of ['button', 'a', 'input', 'textarea', 'select', 'label', 'thead', 'th']) none({ target: inside(kind) })
  for (const role of ['button', 'alert', 'status']) none({ target: inside('div', { role }) })
  none({ target: new El('div') }) // Dialog per Portal: React meldet ihn, im DOM liegt er woanders
  none({}, 203, 5) // Rollbalken
  none({}, 5, 103)
  none({ pointerType: 'touch' })
  none({ pointerType: 'pen' })
  none({ button: 2 })
  none({ defaultPrevented: true })
  // Gesperrte Einträge lassen die Maus durch, freie Fläche sind sie trotzdem nicht.
  list.append(new Entry('x', 2.2, false))
  none({}, 60, 80)
  await render({ enabled: false })
  none({})
  // Was außerhalb der Fläche liegt, hat nichts zu sagen: etwa ein Fenster mit role="button".
  const frameEl = new El('div', { role: 'button' })
  frameEl.root = true
  area.parent = frameEl
  await render({ enabled: true })
  down(5, 5)
  up(5, 5)
  assert.deepEqual(picks, [''])
})

test('Am Rand rollt die Fläche weiter, je weiter draußen, desto schneller, und bis zum Ende', () => {
  const all = 'abcdefghijklmnopqrstuvwxyz'
  list.remove()
  list = fill(area, ...all)
  down(5, 5)
  move(60, 95)
  frame()
  const steps = [area.scrollTop]
  for (let i = 0; i < 6; i++) frame()
  const near = area.scrollTop
  assert.ok(near > steps[0], 'rollt ohne weitere Bewegung')
  move(60, 180)
  for (let i = 0; i < 6; i++) frame()
  assert.ok(area.scrollTop - near > near, 'draußen schneller')
  for (let i = 0; i < 100; i++) frame()
  assert.equal(area.scrollTop, area.scrollHeight - 100)
  assert.equal(picks.at(-1), all)
  assert.equal(frames.size, 0, 'am Ende ruht es')
  const [, top, , height] = bounds()
  assert.equal(top, 5)
  assert.ok(top + height < area.scrollHeight, 'der Rahmen verlängert die Fläche nicht')
  move(60, -60)
  for (let i = 0; i < 200; i++) frame()
  assert.equal(area.scrollTop, 0, 'und wieder zurück')
  up(60, 20)
  assert.equal(picks.at(-1), 'a')
  idle()
})

test('Am Rand begonnen rollt nichts, solange die Maus zur Mitte zieht', () => {
  down(5, 95)
  move(60, 85)
  frame()
  assert.equal(area.scrollTop, 0)
  assert.equal(frames.size, 0)
  up(60, 85)
})

test('Eine lange Pause zwischen zwei Bildern springt nicht', () => {
  down(5, 5)
  move(60, 120)
  frame()
  const before = area.scrollTop
  frame(5000)
  assert.ok(area.scrollTop - before < 60)
  up(60, 120)
})

test('Mausrad während des Ziehens nimmt den Rahmen mit', () => {
  down(5, 5)
  move(60, 25)
  frame()
  area.scrollTop = 30
  area.dispatchEvent(new Event('scroll'))
  frame()
  assert.deepEqual(bounds(), [5, 5, 55, 50])
  assert.deepEqual(picks, ['a', 'ab'])
  up(60, 25)
})

test('Ändert sich der Ordner unterwegs, wird neu gemessen, bei der Markierung selbst nicht', () => {
  down(5, 5)
  move(60, 25)
  frame()
  assert.equal(measured, 6)
  const [observer] = observers
  observer.run([{ type: 'childList', target: list.parts[0] }]) // Häkchen im Eintrag
  move(60, 26)
  frame()
  assert.equal(measured, 6)
  list.parts[0].remove()
  list.parts.forEach((el, i) => (el.top = 10 + i * 30))
  observer.run([{ type: 'childList', target: list }])
  frame()
  assert.deepEqual(picks, ['a', 'b'])
  area.clientWidth = 150 // Fenster schmaler: andere Spalten
  list.parts[0].top = 200
  move(60, 27)
  frame()
  assert.deepEqual(picks, ['a', 'b', ''])
  up(60, 27)
})

test('Escape, Kontextmenü, Abbruch durch den Browser und Fensterwechsel stellen die Auswahl wieder her', async () => {
  for (const [type, init] of [['keydown', { key: 'Escape' }], ['contextmenu'], ['pointercancel'], ['blur']]) {
    picks = []
    await render({ marks: new Set(['f']) })
    down(5, 5)
    move(60, 45)
    frame()
    assert.equal(fire('keydown', { key: 'x' }).defaultPrevented, false)
    const event = fire(type, init)
    assert.equal(event.defaultPrevented, type === 'keydown', 'Escape hebt danach nicht noch die Auswahl auf')
    assert.deepEqual(picks, ['ab', 'f'], type)
    idle()
    // Vor dem eigentlichen Ziehen gibt es nichts wiederherzustellen, etwa bei Strg+Klick am Mac.
    picks = []
    down(5, 5)
    assert.equal(fire(type, init).defaultPrevented, false)
    assert.deepEqual(picks, [])
    idle()
  }
})

test('Außerhalb des Browsers losgelassen: Die nächste Bewegung ohne Taste beendet das Ziehen', () => {
  down(5, 5)
  move(60, 45)
  frame()
  move(80, 90, { buttons: 0 })
  assert.deepEqual(picks, ['ab'])
  idle()
  down(5, 5)
  move(80, 90, { buttons: 0 })
  assert.deepEqual(picks, ['ab'], 'auch vor dem Ziehen, etwa nach dem Rollbalken')
  idle()
})

test('Ein zweiter Zeiger stört nicht', () => {
  down(5, 5)
  move(60, 45, { pointerId: 2 })
  assert.equal(frames.size, 0)
  move(60, 45)
  up(10, 10, { pointerId: 2 })
  frame()
  assert.deepEqual(picks, ['ab'])
  up(60, 45)
  idle()
})

test('Ordnerwechsel, Abschalten und Schließen räumen auf und fassen die neue Auswahl nicht an', async () => {
  const drag = () => {
    down(5, 5)
    move(60, 45)
    frame()
    move(60, 95)
    assert.equal(frames.size, 1)
    assert.ok(box())
    picks = []
  }
  drag()
  await render({ enabled: false })
  assert.deepEqual(picks, [])
  idle()
  await render({ enabled: true })

  drag()
  const old = area
  area = new Area('main')
  list = fill(area, 'n')
  scroller.current = area
  await render({ marks: new Set() })
  assert.equal(old.parts.length, 1)
  assert.deepEqual(picks, [])
  idle()

  drag()
  await act(async () => root.unmount())
  assert.deepEqual(picks, [])
  idle()
})

test('Während des Ziehens markiert der Browser keinen Text, und der Klick danach zählt nicht', () => {
  down(5, 5)
  assert.equal(fire('selectstart').defaultPrevented, true)
  assert.equal(fire('dragstart').defaultPrevented, true)
  move(60, 45)
  up(60, 45)
  assert.equal(fire('click').defaultPrevented, true)
  later()
  assert.equal(fire('click').defaultPrevented, false)
})

test('Dateien von außen gehen den Rahmen nichts an', () => {
  down(5, 5)
  for (const type of ['dragenter', 'dragover', 'drop']) assert.equal(fire(type).defaultPrevented, false)
  up(5, 5)
})
