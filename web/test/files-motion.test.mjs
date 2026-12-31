// Dateimanager: Vorgänge treffen den Ordner, der bei der Wahl zu sehen war, und jeder
// Dialog nennt sein Ziel. Dazu Tabs, geteilte Ansicht und die Grenzen der Animationen.
// Gezeichnet wird nichts: draw() ersetzt jedes HTML-Element durch einen Host mit seinen Angaben.
import assert from 'node:assert/strict'
import { existsSync, readFileSync } from 'node:fs'
import { registerHooks } from 'node:module'
import { afterEach, beforeEach, test } from 'node:test'
import ts from 'typescript'

const stubs = {
  '/lib/prefs.tsx': 'export const usePrefs = () => ({ t: (de) => de, lang: "de", theme: "light", setTheme() {} }); export const useT = () => usePrefs().t',
  '/lib/session.tsx': 'export const useSession = () => ({ isAdmin: true })',
  '/lib/useApi.ts': 'export const useApi = (path) => globalThis.answerFor(path); export const useInterval = (fn, ms, active = true) => globalThis.onInterval(fn, ms, active)',
}
const compilerOptions = { target: ts.ScriptTarget.ESNext, module: ts.ModuleKind.ESNext, jsx: ts.JsxEmit.React, jsxFactory: 'draw', jsxFragmentFactory: 'draw' }

registerHooks({
  resolve(name, context, next) {
    if (!name.startsWith('.') || !/\.tsx?$/.test(context.parentURL ?? '')) return next(name, context)
    if (/\.(svg|css)$/.test(name)) return { url: 'data:text/javascript,export default ""', shortCircuit: true }
    return next(name + (existsSync(new URL(name + '.ts', context.parentURL)) ? '.ts' : '.tsx'), context)
  },
  load(url, context, next) {
    const stub = Object.keys(stubs).find((path) => url.endsWith(path))
    if (stub) return { format: 'module', source: stubs[stub], shortCircuit: true }
    if (!url.endsWith('.tsx')) return next(url, context)
    return { format: 'module', source: ts.transpileModule(readFileSync(new URL(url), 'utf8'), { compilerOptions }).outputText, shortCircuit: true }
  },
})

const React = await import('react')
const { act, createElement, Fragment, useLayoutEffect, useState } = React

globalThis.ResizeObserver ??= class { observe() {} disconnect() {} }
const live = new Set() // alle gerade vorhandenen Elemente
const moves = []
const view = { matchMedia: () => Object.assign(new EventTarget(), { matches: false }) }
class FakeElement extends EventTarget {
  ownerDocument = { defaultView: view, hidden: false }
  isConnected = true
  style = {}
  clicks = 0
  focus() {
    document.activeElement = this
  }
  click() {
    this.clicks++
  }
  showModal() {
    this.open = true
  }
  close() {
    this.open = false
  }
  querySelector() {
    return null
  }
  querySelectorAll() {
    return []
  }
  contains() {
    return false
  }
  closest() {
    return null
  }
  getAttribute() {
    return null
  }
  scrollIntoView() {}
  animate(frames, { id }) {
    const move = Object.assign(new EventTarget(), { id, from: frames[0].transform, canceled: false, cancel: () => (move.canceled = true) })
    moves.push(move)
    return move
  }
  getBoundingClientRect() {
    return { left: 0, top: 0, width: 0, height: 0, right: 0, bottom: 0 }
  }
  scrollTo() {}
}

const words = (value) =>
  Array.isArray(value) ? value.map(words).join('') : typeof value === 'string' || typeof value === 'number' ? String(value) : ''

function Host({ tag, attrs, parts }) {
  const [node] = useState(() => ({ element: new FakeElement() }))
  useLayoutEffect(() => {
    Object.assign(node, { tag, attrs, own: words(parts) })
  })
  useLayoutEffect(() => {
    live.add(node)
    const ref = attrs.ref
    if (typeof ref === 'function') ref(node.element)
    else if (ref) ref.current = node.element
    return () => {
      live.delete(node)
      node.element.isConnected = false
      if (ref && typeof ref !== 'function') ref.current = null
    }
  }, [])
  return createElement(Fragment, null, ...solid(parts))
}
const solid = (value) =>
  (Array.isArray(value) ? value : [value]).flatMap((part) => (Array.isArray(part) ? [part.map((x) => (typeof x === 'object' ? x : null))] : typeof part === 'object' ? [part] : []))

globalThis.draw = (type, props, ...children) => {
  const { key, ...attrs } = props ?? {}
  const parts = children.length ? children : [attrs.children]
  if (type === globalThis.draw) return createElement(Fragment, null, ...solid(parts))
  if (typeof type === 'string') return createElement(Host, { key, tag: type, attrs, parts })
  return children.length ? createElement(type, props, ...children) : createElement(type, props)
}

const document = Object.assign(new EventTarget(), {
  visibilityState: 'visible',
  activeElement: null,
  body: {},
  nodeType: 9,
  getElementById: () => null,
  querySelector: (selector) => (selector === 'dialog[open]' && [...live].find((node) => node.tag === 'dialog' && node.element.open)?.element) || null,
  getSelection: () => selected,
})
let selected = '' // markierter Text
const events = new EventTarget()
const requests = [] // jede Anfrage an den Server
const uploads = [] // jede übertragene Datei
let answers = {} // Antworten der Leseanfragen
let reply // Antwort auf Schreibvorgänge, auch als Funktion der Anfrage
let poll // regelmäßige Abfrage der Laufwerke
const place = { pathname: '/files', search: '', hash: '', origin: 'http://test' }
const goto = (_state, _title, to) => {
  const url = new URL(to, 'http://test')
  Object.assign(place, { pathname: url.pathname, search: url.search })
}
Object.assign(globalThis, {
  window: globalThis,
  document,
  location: place,
  history: { pushState: goto, replaceState: goto, state: null },
  addEventListener: events.addEventListener.bind(events),
  removeEventListener: events.removeEventListener.bind(events),
  dispatchEvent: events.dispatchEvent.bind(events),
  scrollTo() {},
  matchMedia: () => ({ matches: true, addEventListener() {}, removeEventListener() {} }),
  localStorage: { getItem: () => null, setItem() {}, removeItem() {} },
  HTMLElement: FakeElement,
  HTMLIFrameElement: class {},
  IS_REACT_ACT_ENVIRONMENT: true,
  answerFor: (path) => (path && answers[path]) || nothing,
  onInterval: (fn, ms, active) => {
    if (ms > 1000) poll = active ? fn : undefined // darunter läuft nur die Anzeige der Uploads
  },
  fetch: async (url, init = {}) => {
    const call = String(url).replace('/api/v1', '')
    if (call === '/files/roots?usb=only') {
      const result = answers['/files/roots?usb=1']
      const { roots } = result.fresh ?? result.data
      return Response.json({ roots: roots.filter((root) => root.kind === 'usb'), favorites: [] })
    }
    if (init.method === 'POST') {
      requests.push({ call, body: init.body ? JSON.parse(init.body) : undefined })
      const answer = typeof reply === 'function' ? await reply(requests.at(-1)) : reply
      if (answer) return new Response(JSON.stringify(answer.json), { status: answer.status })
    }
    return Response.json({ csrfToken: 'x', csrf: 'x', token: 'x' })
  },
  XMLHttpRequest: class {
    upload = {}
    setRequestHeader() {}
    abort() {}
    open(_method, url) {
      this.url = url
    }
    send(form) {
      uploads.push({ url: this.url, form })
    }
  },
})
const nothing = { data: undefined, loading: false, reload: async () => {} }
const ready = (data) => ({ data, loading: false, reload: async () => {} })

const { createRoot } = await import('react-dom/client')
const { FilesPage } = await import('../src/pages/Files.tsx')
const { ExternalStorage } = await import('../src/pages/ExternalStorage.tsx')
const { UploadActivity, WindowActive } = await import('../src/lib/windowActive.ts')
const source = readFileSync(new URL('../src/pages/Files.tsx', import.meta.url), 'utf8')

const file = (name) => ({ name, kind: 'file', size: 2048, modified: '2026-12-20T10:00:00Z' })
const folder = (name) => ({ name, kind: 'dir', size: 0, modified: '2026-12-20T10:00:00Z' })
const listing = (path, ...entries) => ['/files?path=' + encodeURIComponent(path), ready({ path, entries })]

let root
beforeEach(async () => {
  moves.length = 0
  Object.assign(place, { pathname: '/files', search: '?path=' + encodeURIComponent('/mnt/a/Fotos') })
  answers = Object.fromEntries([
    ['/files/roots?usb=1', ready({ roots: [{ path: '/mnt/a', name: 'a', kind: 'pool', size: 100, used: 10 }], favorites: [] })],
    ['/files/trash', ready({ items: [{ base: '/mnt/a', id: '7', name: 'alt.txt', path: '/mnt/a/Briefe/alt.txt', deletedAt: '2026-12-20T10:00:00Z', size: 2048, kind: 'file' }], totalBytes: 2048 })],
    listing('/mnt/a/Fotos', folder('Urlaub'), file('bild.png')),
    listing('/mnt/a/Fotos/Urlaub', file('strand.png')),
    listing('/mnt/a/Briefe', file('brief.txt')),
  ])
  root = createRoot(Object.assign(new EventTarget(), { nodeType: 1, nodeName: 'DIV', tagName: 'DIV', ownerDocument: document }))
  await act(async () => root.render(createElement(FilesPage)))
})
afterEach(async () => {
  await act(async () => root.unmount())
  live.clear()
  requests.length = uploads.length = 0
  reply = undefined
  selected = ''
})

const nodes = (check) => [...live].filter(check)
const named = (name) => (node) => (typeof name === 'string' ? node.attrs['aria-label'] === name || node.own.trim() === name : name.test(node.attrs['aria-label'] ?? '') || name.test(node.own))
const find = (tag, name) => {
  const found = nodes((node) => node.tag === tag && (!name || named(name)(node)))
  assert.ok(found.length, `${tag} „${name ?? ''}“ fehlt`)
  return found.at(-1)
}
const event = (extra) => ({ preventDefault() {}, stopPropagation() {}, currentTarget: new FakeElement(), target: new FakeElement(), ...extra })
const click = async (node) => {
  assert.ok(!node.attrs.disabled, 'Schaltfläche ist gesperrt')
  await act(async () => node.attrs.onClick(event()))
}
const visit = (path) =>
  act(async () => {
    goto(null, '', '/files?path=' + encodeURIComponent(path))
    dispatchEvent(new Event('oraos:navigate'))
  })
const redraw = () => act(async () => root.render(createElement(FilesPage)))
const targets = () => nodes((node) => node.attrs['data-files-place'] !== undefined).map((node) => node.attrs['data-files-place'])
const openActions = (name) => click(find('button', new RegExp(`(Aktionen|Mehr).*${name.replace('.', '\\.')}|${name.replace('.', '\\.')}.*(Aktionen|Mehr)`)))
const sentTo = ({ url, form }) => decodeURIComponent(url) + ' ' + (form instanceof FormData ? [...form].map(([key, value]) => `${key}=${typeof value === 'string' ? value : value.name}`).join('&') : '')

test('Importieren landet in dem Ordner, in dem die Auswahl geöffnet wurde', async () => {
  await click(find('button', 'Dateien importieren'))
  const picker = nodes((node) => node.tag === 'input' && node.attrs.type === 'file')[0]
  assert.ok(picker)
  assert.equal(picker.element.clicks, 1)
  await visit('/mnt/a/Briefe')
  await act(async () => picker.attrs.onChange({ target: { files: [new File(['x'], 'neu.txt')], value: 'neu.txt' } }))
  assert.equal(uploads.length, 1)
  assert.match(sentTo(uploads[0]), /\/mnt\/a\/Fotos(?!\/)/)
  assert.doesNotMatch(sentTo(uploads[0]), /Briefe/)
  assert.ok(targets().includes('/mnt/a/Fotos'), 'die Uploadliste nennt den Zielordner')
  const list = nodes((node) => node.tag === 'section' && node.attrs['aria-label'] === 'Hochladen')
  assert.equal(list.length, 1)
  assert.equal(nodes((node) => node.tag === 'ul' && node.attrs['aria-live']).length, 0, 'laufender Fortschritt wird nicht vorgelesen')
  assert.ok(nodes((node) => node.attrs.role === 'status' && /1 .*(lädt|laden|wart|übertragen)/i.test(node.own)).length, 'ein ruhiger Status nennt die Zahl')
})

test('Ohne Papierkorb löscht ein zweiter Klick nichts endgültig', async () => {
  await openActions('bild.png')
  await click(find('button', 'Löschen …'))
  assert.ok(targets().includes('/mnt/a/Fotos'), 'der Löschdialog nennt den Ordner')
  reply = { status: 409, json: { error: { code: 'no_trash', message: 'Hier gibt es keinen Papierkorb.' } } }
  const main = () => nodes((node) => node.tag === 'button' && /löschen|Papierkorb/i.test(node.own) && !node.attrs.role && node.attrs.type !== undefined && !/Abbrechen/.test(node.own)).at(-1)
  await click(main())
  assert.deepEqual(requests.map(({ body }) => body), [{ path: '/mnt/a/Fotos/bild.png' }])
  assert.equal(main().attrs.disabled, true, 'erst nach bewusster Wahl wieder bedienbar')
  assert.equal(requests.length, 1)
  const wahl = nodes((node) => node.attrs.role === 'switch').at(-1)
  assert.equal(wahl.attrs['aria-checked'], false)
  reply = { status: 200, json: {} }
  await click(wahl)
  await click(main())
  assert.deepEqual(requests.at(-1).body, { path: '/mnt/a/Fotos/bild.png', permanent: true })
})

test('Neuer Ordner, Umbenennen und Aktionen nennen den Zielordner', async () => {
  await click(find('button', /Neuer Ordner/))
  assert.deepEqual(targets(), ['/mnt/a/Fotos'])
  await click(find('button', 'Abbrechen'))
  assert.deepEqual(targets(), [])
  await openActions('Urlaub')
  assert.deepEqual(targets(), ['/mnt/a/Fotos'])
  await click(find('button', 'Umbenennen'))
  assert.deepEqual(targets(), ['/mnt/a/Fotos'])
})

test('Beim Ziehen steht der Zielordner über der Fläche', async () => {
  const area = nodes((node) => node.attrs.onDrop && node.attrs.onDragOver)[0]
  await act(async () => area.attrs.onDragOver(event({ dataTransfer: { types: ['Files'], dropEffect: '' } })))
  assert.deepEqual(targets(), ['/mnt/a/Fotos'])
})

test('Endgültiges Löschen im Papierkorb nennt Herkunft und Menge', async () => {
  await act(async () => {
    goto(null, '', '/files?view=trash')
    dispatchEvent(new Event('oraos:navigate'))
  })
  await click(find('button', /alt\.txt.*endgültig|endgültig/i))
  assert.ok(targets().includes('/mnt/a/Briefe'))
  await click(find('button', 'Abbrechen'))
  await click(find('button', /Papierkorb leeren|^Leeren/))
  assert.ok(nodes((node) => /1 Element/.test(node.own)).length, 'die Rückfrage nennt die Anzahl')
})

const tabs = () => nodes((node) => node.tag === 'button' && node.attrs['data-tab'] !== undefined).sort((a, b) => a.attrs['data-tab'] - b.attrs['data-tab'])
const panes = () => nodes((node) => node.attrs['data-pane'] !== undefined).sort((a, b) => a.attrs['data-pane'] - b.attrs['data-pane'])

test('Der aktive Ordner ist markiert und jeder Tab hat einen eigenen Namen', async () => {
  await click(find('button', 'Neuer Tab'))
  await visit('/mnt/a/Briefe')
  assert.deepEqual(tabs().map((node) => node.attrs['aria-current']), [undefined, 'true'])
  assert.equal(nodes((node) => node.attrs['data-ora-marker'] !== undefined).length, 1)
  assert.ok(find('button', 'Tab 1 „Fotos“ schließen'))
  assert.ok(find('button', 'Tab 2 „Briefe“ schließen'))
  await click(find('button', 'Tab 2 „Briefe“ schließen'))
  assert.deepEqual(tabs().map((node) => node.attrs['aria-current']), ['true'])
})

test('In der geteilten Ansicht bleibt jeder Ordner auf seiner Seite', async () => {
  await click(find('button', 'Ansicht teilen'))
  await visit('/mnt/a/Briefe')
  const selected = () => panes().filter((node) => node.attrs['data-current']).map((node) => node.attrs['data-pane'])
  assert.deepEqual(selected(), [1])
  for (const [i, pane] of panes().entries()) {
    const tab = tabs()[i].attrs
    assert.ok(tab.id && pane.attrs.id)
    assert.equal(tab['aria-controls'], pane.attrs.id)
    assert.equal(pane.attrs['aria-labelledby'], tab.id)
  }
  const before = panes().map((node) => node.attrs.className)
  assert.equal(before.length, 2)
  await click(tabs()[1])
  const after = panes().map((node) => node.attrs.className)
  for (const cls of [...before, ...after]) assert.doesNotMatch(cls, /(^|\s)(md:)?order-/)
  assert.deepEqual(after, before, 'ein Wechsel des aktiven Tabs verschiebt keine Ansicht')
  assert.deepEqual(tabs().map((node) => node.attrs['aria-current']), [undefined, 'true'])
  assert.deepEqual(selected(), [2])
  await click(find('button', 'Einzelansicht'))
  assert.deepEqual(selected(), [])
})

test('Nur ein echter Ordnerwechsel bewegt sich, Nachladen nicht', async () => {
  const inhalt = () => moves.filter(({ id }) => id === 'ora-files')
  assert.equal(inhalt().length, 0, 'der erste Ordner steht sofort')
  await visit('/mnt/a/Fotos/Urlaub')
  assert.deepEqual(inhalt().map(({ from }) => from), ['translateX(14px)'], 'hinein')
  Object.assign(answers, Object.fromEntries([listing('/mnt/a/Fotos/Urlaub', file('strand.png'), file('neu.png'))]))
  await click(find('button', 'In diesem Ordner suchen'))
  assert.ok(nodes((node) => /neu\.png/.test(node.own + (node.attrs['aria-label'] ?? '') + (node.attrs.title ?? ''))).length, 'die neue Liste steht da')
  assert.equal(inhalt().length, 1, 'Nachladen bewegt nichts')
  assert.equal(inhalt()[0].canceled, false)
  await visit('/mnt/a/Fotos')
  assert.equal(inhalt()[0].canceled, true, 'ein neuer Wechsel bricht den alten ab')
  assert.equal(inhalt()[1].from, 'translateX(-14px)', 'hinauf')
})

test('Die Pfadleiste zeigt den aktuellen Ordner, auch wenn das Laufwerk erst später lädt', async () => {
  const roots = answers['/files/roots?usb=1']
  const trail = () => nodes((node) => node.tag === 'nav' && node.attrs['aria-label'] === 'Pfad')[0].element
  answers['/files/roots?usb=1'] = { ...nothing, loading: true }
  await visit('/mnt/a/Fotos/Urlaub')
  trail().scrollWidth = 420
  answers['/files/roots?usb=1'] = roots
  await redraw()
  assert.equal(trail().scrollLeft, 420)
})

test('Bewegung bleibt gekapselt und billig', () => {
  const css = readFileSync(new URL('../src/pages/files-motion.css', import.meta.url), 'utf8').replace(/\/\*[\s\S]*?\*\//g, '')
  assert.match(source, /import '\.\/files-motion\.css'/)
  for (const [, name] of css.matchAll(/@keyframes\s+([\w-]+)/g)) assert.match(name, /^files-/)
  for (const [, name] of css.matchAll(/\.([a-zA-Z][\w-]*)/g)) assert.match(name, /^(files-|dark$)/)
  const start = css.indexOf('@media (prefers-reduced-motion: no-preference)')
  assert.ok(start > 0)
  assert.doesNotMatch(css.slice(0, start), /(^|[\s;{])(animation|transition)(-\w+)*\s*:/, 'Bewegung nur ohne „weniger Bewegung“')
  for (const [, list] of css.matchAll(/transition(?:-property)?\s*:\s*([^;]+);/g)) {
    for (const part of list.split(/,(?![^(]*\))/)) assert.match(part.trim(), /^(transform|translate|opacity)\b/)
  }
  for (const [, body] of css.matchAll(/@keyframes\s+[\w-]+\s*\{((?:[^{}]*\{[^{}]*\})*)/g)) {
    for (const [, prop] of body.matchAll(/([\w-]+)\s*:/g)) assert.match(prop, /^(transform|translate|opacity)$/)
  }
  assert.doesNotMatch(css, /infinite/)
  // Listen dürfen lang sein: keine Bewegung je Eintrag.
  for (const name of ['EntryGrid', 'EntryTable', 'TrashView', 'UploadList']) {
    const at = source.indexOf(`function ${name}(`)
    assert.ok(at > 0, name)
    assert.doesNotMatch(source.slice(at, source.indexOf('\n}\n', at)), /playMotion|useMarkerMotion/, name)
  }
})

// Externe USB-Laufwerke: nur in „Dateien“, erkennbar und nie mit altem Inhalt.
const STICK = '/mnt/oraos/temp-backup-21a3501d38c7'
const pool = { path: '/mnt/a', name: 'a', kind: 'pool', totalBytes: 100, availableBytes: 90 }
const stick = { path: STICK, name: 'temp-backup', kind: 'usb', totalBytes: 1000, availableBytes: 500 }
const seen = (...names) => names.filter((name) => nodes((node) => (node.own + (node.attrs['aria-label'] ?? '') + (node.attrs.title ?? '')).includes(name)).length)
// drives setzt die Antwort für „Laufwerke“ und zählt, wie oft was neu geladen wird.
const drives = async (...roots) => {
  answers['/files/roots?usb=1'] = { ...counted('Laufwerke'), data: { roots, favorites: [] } }
  await redraw()
}
let loads = {}
const counted = (name) => ({ loading: false, reload: async () => void (loads[name] = (loads[name] ?? 0) + 1) })
const openStick = async (dir = STICK, ...entries) => {
  loads = {}
  answers['/files?path=' + encodeURIComponent(dir)] = { ...counted('Inhalt'), data: { path: dir, entries } }
  await drives(pool, stick)
  await visit(dir)
}

test('Ein USB-Laufwerk steht mit Namen und „USB“ unter „Extern“, nur „Dateien“ fragt danach', async () => {
  await drives(pool, stick)
  assert.equal(nodes((node) => node.tag === 'a' && node.attrs.href === '/files?path=' + encodeURIComponent(STICK)).length, 1)
  assert.deepEqual(seen('temp-backup', 'USB · 500 B frei'), ['temp-backup', 'USB · 500 B frei'])
  await openStick(STICK, file('sicherung.tar'))
  assert.equal(find('h1').own.trim(), 'temp-backup')
  assert.equal(nodes((node) => node.own === 'temp-backup-21a3501d38c7').length, 0, 'Tab und Pfadleiste nennen den Namen')
  assert.ok(!find('button', 'Dateien importieren').attrs.disabled)
  for (const other of ['components/FolderPicker', 'pages/apps/Move', 'pages/Apps', 'pages/Storage', 'pages/vms/IsoPicker']) {
    assert.doesNotMatch(readFileSync(new URL(`../src/${other}.tsx`, import.meta.url), 'utf8'), /usb=1/, other)
  }
})

test('Ohne Pfad öffnet sich nie ein USB-Laufwerk', async () => {
  Object.assign(answers, Object.fromEntries([listing('/mnt/a', file('start.txt'))]))
  await drives(stick, pool)
  await act(async () => {
    goto(null, '', '/files')
    dispatchEvent(new Event('oraos:navigate'))
  })
  assert.equal(find('h1').own.trim(), 'a')
  assert.deepEqual(seen('start.txt'), ['start.txt'])
})

test('Für Dateien auf USB gibt es keinen dauerhaften Freigabelink', async () => {
  await openActions('bild.png')
  assert.equal(nodes((node) => node.tag === 'button' && node.own.includes('Link teilen')).length, 1, 'auf dem Pool wie bisher')
  await openStick(STICK, file('sicherung.tar'))
  await openActions('sicherung.tar')
  assert.equal(nodes((node) => node.tag === 'button' && node.own.includes('Link teilen')).length, 0)
  await click(find('button', 'Vorschau'))
  assert.equal(nodes((node) => node.tag === 'dialog' && node.element.open).length, 1)
  assert.equal(nodes((node) => node.tag === 'button' && node.own.includes('Link teilen')).length, 0)
  assert.equal(nodes((node) => node.tag === 'button' && node.own.includes('Frühere Versionen')).length, 1)
})

test('Ein Tab behält nach dem Auswerfen den Laufwerksnamen, auch wenn er gerade nicht offen war', async () => {
  await openStick(STICK, file('sicherung.tar'))
  await click(find('button', 'Neuer Tab'))
  const tabs = nodes((node) => node.attrs['data-tab'])
  assert.equal(tabs.length, 2)
  await drives(pool)
  await click(tabs[0])
  assert.deepEqual(seen('sicherung.tar'), [])
  assert.ok(seen('USB-Laufwerk „temp-backup“ ist nicht mehr verbunden').length)
  assert.equal(nodes((node) => node.own === 'temp-backup-21a3501d38c7').length, 0)
})

test('Nach dem Auswerfen verschwinden Inhalt und Dialog, nichts wird umgeleitet, danach geht es frisch weiter', async () => {
  await openStick(STICK + '/Fotos', file('alt.jpg'))
  await openActions('alt.jpg')
  await click(find('button', 'Umbenennen'))
  assert.equal(nodes((node) => node.tag === 'dialog').length, 1)
  await drives(pool)
  assert.deepEqual(seen('alt.jpg'), [], 'kein alter Inhalt')
  assert.equal(nodes((node) => node.tag === 'dialog').length, 0)
  assert.ok(seen('USB-Laufwerk „temp-backup“ ist nicht mehr verbunden').length)
  for (const name of ['Dateien importieren', 'Neuer Ordner']) assert.ok(find('button', name).attrs.disabled, name)
  const drop = nodes((node) => node.tag === 'section' && node.attrs.onDrop)[0]
  await act(async () => drop.attrs.onDrop(event({ dataTransfer: { items: [{ kind: 'file', getAsFile: () => new File(['x'], 'neu.txt') }] } })))
  assert.equal(uploads.length, 0)
  assert.equal(place.search, '?path=' + encodeURIComponent(STICK + '/Fotos'), 'der Ort bleibt stehen')

  answers['/files?path=' + encodeURIComponent(STICK + '/Fotos')] = { ...counted('Inhalt'), data: { path: STICK + '/Fotos', entries: [file('neu.jpg')] } }
  loads = {}
  await drives(pool, stick)
  assert.deepEqual(seen('alt.jpg', 'neu.jpg', 'nicht mehr verbunden'), ['neu.jpg'])
  assert.equal(loads.Inhalt, 1, 'der Inhalt wird neu gelesen')
  assert.equal(nodes((node) => node.tag === 'dialog').length, 0, 'kein alter Dialog kehrt zurück')
  assert.ok(!find('button', 'Dateien importieren').attrs.disabled)
})

test('„Zum Anfang“ führt nach dem Auswerfen auf ein festes Laufwerk', async () => {
  Object.assign(answers, Object.fromEntries([listing('/mnt/a', file('start.txt'))]))
  await openStick(STICK, file('alt.jpg'))
  await drives(pool)
  await click(find('button', 'Zum Anfang'))
  assert.equal(place.search, '?path=' + encodeURIComponent('/mnt/a'))
  assert.deepEqual(seen('start.txt', 'nicht mehr verbunden'), ['start.txt'])
})

test('Verschieben bietet nur verbundene Laufwerke an und bleibt nach dem Auswerfen geschlossen', async () => {
  const offer = () => nodes((node) => node.tag === 'button' && node.own.includes('In den anderen Ordner verschieben'))
  const dialogs = () => nodes((node) => node.tag === 'dialog').length
  await drives(pool, stick)
  await click(find('button', 'Ansicht teilen'))
  await openStick(STICK, file('sicherung.tar'))
  await openActions('bild.png')
  await click(offer()[0])
  assert.equal(dialogs(), 1)
  assert.ok(targets().includes(STICK), 'das Ziel steht im Dialog')
  await drives(pool)
  assert.equal(dialogs(), 0)
  await openActions('bild.png')
  assert.equal(offer().length, 0)
  await click(find('button', 'Umbenennen'))
  await drives(pool, stick)
  assert.equal(nodes((node) => node.tag === 'button' && node.own === 'Verschieben').length, 0)
  assert.deepEqual(requests, [])
})

test('Ein neu eingehängtes Laufwerk erscheint von selbst, ohne Änderung wird nichts neu geladen', async () => {
  await openStick(STICK, file('sicherung.tar'))
  loads = {}
  await act(async () => poll())
  assert.deepEqual(loads, {})
  answers['/files/roots?usb=1'].fresh = { roots: [pool], favorites: [] }
  await act(async () => poll())
  assert.deepEqual(loads, { Laufwerke: 1 }, 'ausgeworfen')
  answers['/files/roots?usb=1'].fresh = { roots: [{ ...pool, availableBytes: 1 }, stick], favorites: [] }
  loads = {}
  await act(async () => poll())
  assert.deepEqual(loads, {}, 'feste Laufwerke zählen nicht')
  // Dasselbe Laufwerk mit anderem Füllstand: Es war zwischendurch weg oder wurde beschrieben.
  await drives(pool, { ...stick, availableBytes: 400 })
  assert.deepEqual(loads, { Inhalt: 1 })
  await act(async () => root.render(createElement(WindowActive.Provider, { value: false }, createElement(FilesPage))))
  assert.equal(poll, undefined, 'ein verborgenes Fenster fragt nicht')
})

test('„Externe Speicher“ meldet jede Änderung sofort an „Dateien“', async () => {
  await drives(pool, stick)
  loads = {}
  const other = createRoot(Object.assign(new EventTarget(), { nodeType: 1, nodeName: 'DIV', tagName: 'DIV', ownerDocument: document }))
  answers['/storage/external'] = ready({ entries: [{ id: '1', kind: 'usb', name: 'temp-backup', path: STICK, source: '', online: true }], usb: [], disabled: false })
  await act(async () => other.render(createElement(ExternalStorage)))
  await click(find('button', 'Auswerfen'))
  assert.deepEqual(requests.map(({ body }) => body.action), ['eject'])
  assert.deepEqual(loads, { Laufwerke: 1 })
  await act(async () => other.unmount())
})

/* ---------------------------------------------------------------- Kopieren und Einfügen */

// press drückt eine Taste (mit Strg) und meldet, ob „Dateien“ sie übernommen hat.
const press = async (key, extra = { ctrlKey: true }) => {
  const e = Object.assign(new Event('keydown', { cancelable: true }), { key, ...extra })
  await act(async () => document.dispatchEvent(e))
  return e.defaultPrevented
}
const boxes = () => nodes((node) => node.tag === 'input' && node.attrs.type === 'checkbox')
const box = (name) => boxes().find((node) => node.attrs['aria-label'] === `„${name}“ markieren`)
const mark = (name) => act(async () => box(name).attrs.onChange({ target: { checked: !box(name).attrs.checked } }))
const marked = () => boxes().filter((node) => node.attrs.checked).map((node) => node.attrs['aria-label'].match(/„(.*)“/)[1])
const buttons = (name) => nodes((node) => node.tag === 'button' && named(name)(node))
const PASTE = 'Hier einfügen'
// copied antwortet wie der Server: gleicher Name im Ziel, außer er steht in taken.
const copied = (...taken) => ({ body: { path, destination } }) => {
  const name = path.split('/').at(-1)
  return { status: 200, json: { path: `${destination}/${taken.includes(name) ? name + ' (2)' : name}` } }
}
const copies = () => requests.filter(({ call }) => call === '/files/copy').map(({ body }) => `${body.path} → ${body.destination}`)

test('Markieren, Kopieren und mehrfach Einfügen gehen über Ordner und Tabs hinweg', async () => {
  reply = copied()
  assert.equal(buttons(PASTE).length, 0)
  await mark('Urlaub')
  await mark('bild.png')
  assert.deepEqual(marked(), ['Urlaub', 'bild.png'])
  await click(find('button', 'Kopieren'))
  assert.deepEqual(marked(), [])
  assert.deepEqual(requests, [], 'Kopieren merkt nur vor')
  await visit('/mnt/a/Briefe')
  await click(find('button', PASTE))
  const all = ['/mnt/a/Fotos/Urlaub → /mnt/a/Briefe', '/mnt/a/Fotos/bild.png → /mnt/a/Briefe']
  assert.deepEqual(copies(), all)
  assert.deepEqual(seen('2 Elemente nach „Briefe“ kopiert'), ['2 Elemente nach „Briefe“ kopiert'])
  await click(find('button', 'Neuer Tab'))
  await click(find('button', PASTE))
  assert.deepEqual(copies(), [...all, ...all])
  await click(find('button', 'Zwischenablage leeren'))
  assert.equal(buttons(PASTE).length, 0)
  assert.equal(await press('v'), false)
})

test('Strg und Cmd mit A, C und V sowie Escape', async () => {
  reply = copied('bild.png')
  assert.equal(await press('c'), false, 'ohne Markierung bleibt Strg+C beim Browser')
  assert.equal(await press('v'), false)
  assert.equal(await press('Escape', {}), false)
  assert.equal(await press('a'), true)
  assert.deepEqual(marked(), ['Urlaub', 'bild.png'])
  assert.equal(await press('Escape', {}), true)
  assert.deepEqual(marked(), [])
  await mark('bild.png')
  selected = 'Text'
  assert.equal(await press('c'), false, 'markierter Text geht vor')
  selected = ''
  assert.equal(await press('c', { metaKey: true }), true)
  assert.equal(await press('Escape', {}), false)
  assert.equal(buttons(PASTE).length, 1, 'Escape leert die Zwischenablage nicht')
  assert.equal(await press('v', { metaKey: true, repeat: true }), true)
  assert.deepEqual(copies(), [], 'eine gehaltene Taste fügt nicht ein')
  assert.equal(await press('v', { metaKey: true }), true)
  assert.deepEqual(copies(), ['/mnt/a/Fotos/bild.png → /mnt/a/Fotos'])
  assert.ok(seen('bild.png (2)').length, 'der neue Name wird genannt')
})

test('Während kopiert wird, löst nichts ein zweites Mal aus und das Fenster bleibt offen', async () => {
  const reports = []
  await act(async () => root.render(createElement(UploadActivity.Provider, { value: (on) => reports.push(on) }, createElement(FilesPage))))
  let answer
  reply = () => new Promise((done) => (answer = done))
  await press('a')
  await press('c')
  await visit('/mnt/a/Briefe')
  await press('v')
  assert.equal(find('button', PASTE).attrs.disabled, true)
  await press('v')
  assert.equal(copies().length, 1)
  assert.deepEqual(reports, [true])
  const leave = new Event('beforeunload', { cancelable: true })
  dispatchEvent(leave)
  assert.equal(leave.defaultPrevented, true)
  // Weiterarbeiten geht: Der Rest landet trotzdem im Ordner, in dem eingefügt wurde.
  await visit('/mnt/a/Fotos')
  for (const name of ['Urlaub', 'bild.png']) await act(async () => answer({ status: 200, json: { path: '/mnt/a/Briefe/' + name } }))
  assert.deepEqual(copies(), ['/mnt/a/Fotos/Urlaub → /mnt/a/Briefe', '/mnt/a/Fotos/bild.png → /mnt/a/Briefe'])
  assert.deepEqual(reports, [true, false])
  assert.equal(find('button', PASTE).attrs.disabled, false)
})

test('Fehler bleiben stehen, bis sie geschlossen werden, und nur der Rest wird wiederholt', async () => {
  answers = { ...answers, ...Object.fromEntries([listing('/mnt/a/Fotos', folder('Urlaub'), file('a.txt'), file('b.txt'))]) }
  await redraw()
  const good = copied()
  reply = (request) => (request.body.path.endsWith('a.txt') ? { status: 409, json: { error: { code: 'no_space', message: 'Nicht genug Platz.' } } } : good(request))
  await press('a')
  await press('c')
  await visit('/mnt/a/Fotos/Urlaub')
  await press('v')
  assert.deepEqual(copies().length, 2, 'der Ordner selbst wird gar nicht erst angefragt')
  assert.ok(seen('Nicht genug Platz.').length)
  assert.ok(seen('nicht in sich selbst').length)
  reply = good
  requests.length = 0
  await click(find('button', 'Erneut versuchen'))
  assert.deepEqual(copies(), ['/mnt/a/Fotos/a.txt → /mnt/a/Fotos/Urlaub'])
  assert.deepEqual(seen('Nicht genug Platz.'), [])
})

test('Ein Bereich zeigt nach dem Einfügen den neuen Inhalt', async () => {
  reply = copied()
  await openStick(STICK, file('sicherung.tar'))
  await mark('sicherung.tar')
  await press('c')
  loads = {}
  await press('v')
  assert.deepEqual(copies(), [`${STICK}/sicherung.tar → ${STICK}`])
  assert.equal(loads.Inhalt, 1)
  assert.ok(loads.Laufwerke, 'der freie Platz stimmt wieder')
})

test('Nach dem Auswerfen ist nichts mehr markiert und nichts mehr einzufügen', async () => {
  await openStick(STICK, file('sicherung.tar'), file('foto.jpg'))
  await mark('sicherung.tar')
  await press('c')
  await mark('foto.jpg')
  await drives(pool)
  assert.deepEqual(marked(), [])
  await visit('/mnt/a/Briefe')
  assert.equal(buttons(PASTE).length, 0)
  await drives(pool, stick)
  assert.equal(buttons(PASTE).length, 0, 'auch nicht, wenn es wieder steckt')
  assert.deepEqual(requests, [])
})

test('Die Markierung gilt nur für Vorhandenes in diesem Ordner', async () => {
  await press('a')
  const old = answers
  answers = { ...old, ...Object.fromEntries([listing('/mnt/a/Fotos', folder('Urlaub'))]) }
  await redraw()
  assert.deepEqual(marked(), ['Urlaub'])
  answers = old
  await redraw()
  assert.deepEqual(marked(), ['Urlaub'], 'ein neuer Eintrag mit altem Namen ist nicht markiert')
  await visit('/mnt/a/Fotos/Urlaub')
  await visit('/mnt/a/Fotos')
  assert.deepEqual(marked(), [])
})

test('Geschützte Ordner, Verknüpfungen und Spezialdateien lassen sich nicht markieren', async () => {
  const special = [{ ...folder('apps'), protected: true }, { ...file('verweis'), link: true }, { ...file('sockel'), kind: 'other' }]
  answers = { ...answers, ...Object.fromEntries([listing('/mnt/a/Fotos', ...special, file('bild.png'))]) }
  await redraw()
  assert.deepEqual(special.map(({ name }) => box(name)), [undefined, undefined, undefined])
  await press('a')
  assert.deepEqual(marked(), ['bild.png'])
  await openActions('apps')
  assert.equal(buttons('Kopieren').length, 1, 'nur der in der Leiste')
})

test('Dialoge, Papierkorb und verborgene Fenster behalten ihre Tasten', async () => {
  await press('a')
  await press('c')
  await openActions('bild.png')
  assert.deepEqual([await press('a'), await press('v'), await press('Escape', {})], [false, false, false])
  await click(find('button', 'Kopieren'))
  assert.equal(nodes((node) => node.tag === 'dialog').length, 0)
  assert.ok(seen('„bild.png“ kopiert').length, 'das Aktionsmenü kopiert die eine Datei')
  await act(async () => {
    goto(null, '', '/files?view=trash')
    dispatchEvent(new Event('oraos:navigate'))
  })
  assert.deepEqual([await press('a'), await press('v')], [false, false])
  assert.equal(buttons(PASTE).length, 0)
  await visit('/mnt/a/Fotos')
  assert.equal(buttons(PASTE).length, 1)
  await act(async () => root.render(createElement(WindowActive.Provider, { value: false }, createElement(FilesPage))))
  assert.deepEqual([await press('a'), await press('v')], [false, false])
  assert.deepEqual(requests, [])
})

test('Geteilt wirken die Tasten in der Seite, in der gerade gearbeitet wird', async () => {
  reply = copied()
  await click(find('button', 'Ansicht teilen'))
  await visit('/mnt/a/Briefe')
  await press('a')
  assert.deepEqual(marked(), ['brief.txt'])
  await press('c')
  const other = panes().find((node) => !node.attrs['data-current'])
  await act(async () => other.attrs.onPointerDownCapture())
  await press('v')
  assert.deepEqual(copies(), ['/mnt/a/Briefe/brief.txt → /mnt/a/Fotos'])
})

test('Auf Touch führt „Markieren“ sichtbar in die Auswahl und wieder heraus', async () => {
  await click(find('button', 'Markieren'))
  assert.equal(find('button', 'Markieren').attrs['aria-pressed'], true)
  assert.equal(find('button', 'Kopieren').attrs.disabled, true)
  assert.equal(nodes((node) => node.tag === 'button' && /^Aktionen für/.test(node.attrs['aria-label'] ?? '')).length, 0, 'Tippen markiert nur')
  await click(find('button', 'Alle markieren'))
  assert.deepEqual(marked(), ['Urlaub', 'bild.png'])
  await click(find('button', 'Markierung aufheben'))
  assert.deepEqual(marked(), [])
  assert.equal(find('button', 'Markieren').attrs['aria-pressed'], false)
  await openActions('bild.png')
})
