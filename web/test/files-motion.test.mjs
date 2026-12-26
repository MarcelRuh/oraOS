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
  '/lib/useApi.ts': 'export const useApi = (path) => globalThis.answerFor(path); export const useInterval = () => {}',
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

const document = Object.assign(new EventTarget(), { visibilityState: 'visible', activeElement: null, body: {}, nodeType: 9, getElementById: () => null })
const events = new EventTarget()
const requests = [] // jede Anfrage an den Server
const uploads = [] // jede übertragene Datei
let answers = {} // Antworten der Leseanfragen
let reply // Antwort auf den nächsten Schreibvorgang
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
  fetch: async (url, init = {}) => {
    const call = String(url).replace('/api/v1', '')
    if (init.method === 'POST') {
      requests.push({ call, body: init.body ? JSON.parse(init.body) : undefined })
      if (reply) return new Response(JSON.stringify(reply.json), { status: reply.status })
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
const source = readFileSync(new URL('../src/pages/Files.tsx', import.meta.url), 'utf8')

const file = (name) => ({ name, kind: 'file', size: 2048, modified: '2026-12-20T10:00:00Z' })
const folder = (name) => ({ name, kind: 'dir', size: 0, modified: '2026-12-20T10:00:00Z' })
const listing = (path, ...entries) => ['/files?path=' + encodeURIComponent(path), ready({ path, entries })]

let root
beforeEach(async () => {
  moves.length = 0
  Object.assign(place, { pathname: '/files', search: '?path=' + encodeURIComponent('/mnt/a/Fotos') })
  answers = Object.fromEntries([
    ['/files/roots', ready({ roots: [{ path: '/mnt/a', name: 'a', kind: 'pool', size: 100, used: 10 }], favorites: [] })],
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
  const roots = answers['/files/roots']
  const trail = () => nodes((node) => node.tag === 'nav' && node.attrs['aria-label'] === 'Pfad')[0].element
  answers['/files/roots'] = { ...nothing, loading: true }
  await visit('/mnt/a/Fotos/Urlaub')
  trail().scrollWidth = 420
  answers['/files/roots'] = roots
  await click(find('button', 'In diesem Ordner suchen'))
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
