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
  '/lib/session.tsx': 'export const useSession = () => ({ isAdmin: true, user: { id: 1, name: "test" } })',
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
let copyPoll // regelmäßige Abfrage des laufenden Kopierauftrags
const stored = new Map() // localStorage

// Der Kopierdienst: Ein Auftrag läuft unabhängig vom Fenster. Im Ziel vergeben ist taken, nicht
// lesbar broken; paused hält vor dem nächsten Eintrag an.
let service
const newService = () => (service = { jobs: [], taken: {}, broken: {}, paused: false })
const outcomeOf = ({ outcome, ...copy }, full) => (full ? { ...copy, outcome } : copy)
const jobView = ({ work: _work, copy, ...job }, full) => ({ ...job, result: { copy: outcomeOf(copy, full && job.state !== 'running') } })
function advance(job) {
  const { copy, work } = job
  const { outcome } = copy
  while (work.rest.length) {
    if (service.paused) return
    const path = work.rest[0]
    const name = path.split('/').at(-1)
    const there = service.taken[name]
    const answer = there && (work.answer ?? work.all[there.kind])
    const changed = answer?.choice === 'replace' && !answer.all && answer.token !== there.replaceToken
    work.answer = undefined
    Object.assign(copy, { phase: 'copying', path })
    if (there && (!answer || changed)) {
      const question = { id: 'q' + ++work.asked, path, dest: copy.dest, changed, more: work.rest.length - 1, conflict: there }
      return void Object.assign(copy, { phase: 'waiting', question })
    }
    if (answer?.choice === 'stop') {
      outcome.stopped = work.rest.splice(0)
      break
    }
    work.rest.shift()
    copy.done++
    const target = `${copy.dest}/${name}${answer?.choice === 'keep' ? ' (2)' : ''}`
    if (service.broken[name] || copy.dest === path) {
      outcome.failed.push({ path, error: service.broken[name] ?? 'Ein Ordner lässt sich nicht in sich selbst kopieren.' })
      copy.failedCount++
    } else if (answer?.choice === 'skip') outcome.skipped.push(path)
    else {
      outcome.made.push(target)
      if (answer) outcome[answer.choice === 'keep' ? 'renamed' : 'replaced'].push(target.split('/').at(-1))
    }
  }
  copy.phase = 'finished'
  Object.assign(job, { state: outcome.failed.length ? 'failed' : 'done', finishedAt: new Date().toISOString() })
  if (outcome.failed.length) job.error = 'Einige Einträge konnten nicht kopiert werden.'
}
const problem = (code, message) => Response.json({ error: { code, message } }, { status: 409 })
function copyService(call, body) {
  const active = service.jobs.find((job) => job.state === 'running')
  if (call === '/files/copy-jobs') {
    if (active) return problem('copy_busy', 'Es wird schon kopiert.')
    const outcome = { dest: body.destination, made: [], renamed: [], replaced: [], skipped: [], stopped: [], left: [], failed: [] }
    const copy = { phase: 'scanning', dest: body.destination, path: '', total: body.paths.length, done: 0, copied: 0, failedCount: 0, bytes: 0, totalBytes: 0, outcome }
    const job = { id: 'copy' + (service.jobs.length + 1), kind: 'files.copy', state: 'running', progress: 0, message: '', createdAt: new Date().toISOString(), copy, work: { rest: [...body.paths], all: {}, asked: 0 } }
    service.jobs.unshift(job)
    const started = Response.json({ jobId: job.id, job: jobView(job) }, { status: 202 })
    advance(job)
    return started
  }
  if (/^\/files\/copy-jobs\/.*\/answer$/.test(call)) {
    const { question } = active?.copy ?? {}
    if (question?.id !== body.id) return problem('copy_expired', 'Diese Frage ist nicht mehr aktuell.')
    const answer = { ...body, token: question.conflict.replaceToken }
    if (body.all) active.work.all[question.conflict.kind] = answer
    active.work.answer = answer
    delete active.copy.question
    advance(active)
    return new Response(null, { status: 204 })
  }
  if (/^\/files\/copy-jobs\/.*\/cancel$/.test(call)) {
    if (!active || call !== `/files/copy-jobs/${active.id}/cancel`) return problem('copy_expired', 'Dieser Kopierauftrag ist nicht mehr aktiv.')
    active.copy.phase = 'stopping'
    delete active.copy.question
    return new Response(null, { status: 204 })
  }
  if (call.startsWith('/jobs?')) return Response.json({ jobs: service.jobs.map((job) => jobView(job)) })
  const job = call.startsWith('/jobs/') && service.jobs.find(({ id }) => call === '/jobs/' + id)
  if (job) return Response.json(jobView(job, true))
}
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
  localStorage: { getItem: (key) => stored.get(key) ?? null, setItem: (key, value) => stored.set(key, value), removeItem: (key) => stored.delete(key) },
  HTMLElement: FakeElement,
  HTMLIFrameElement: class {},
  IS_REACT_ACT_ENVIRONMENT: true,
  answerFor: (path) => (path && answers[path]) || nothing,
  onInterval: (fn, ms, active) => {
    if (String(fn).includes('watch.check')) copyPoll = active ? fn : undefined
    else if (ms > 1000) poll = active ? fn : undefined // darunter läuft nur die Anzeige der Uploads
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
    const served = copyService(call, init.body && JSON.parse(init.body))
    if (served) return served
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
const { ActivityCenter } = await import('../src/components/ActivityCenter.tsx')
const { ExternalStorage } = await import('../src/pages/ExternalStorage.tsx')
const { UploadActivity, WindowActive } = await import('../src/lib/windowActive.ts')
const { setSession } = await import('../src/api/client.ts')
const { startEvents, stopEvents } = await import('../src/lib/events.ts')
const source = readFileSync(new URL('../src/pages/Files.tsx', import.meta.url), 'utf8')

const file = (name) => ({ name, kind: 'file', size: 2048, modified: '2026-12-20T10:00:00Z' })
const folder = (name) => ({ name, kind: 'dir', size: 0, modified: '2026-12-20T10:00:00Z' })
const listing = (path, ...entries) => ['/files?path=' + encodeURIComponent(path), ready({ path, entries })]

let root
beforeEach(async () => {
  moves.length = 0
  newService()
  stored.clear()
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

test('Ein USB-Laufwerk steht mit Name und Speicherplatz unter „Extern“, nur „Dateien“ fragt danach', async () => {
  await drives(pool, stick)
  assert.equal(nodes((node) => node.tag === 'a' && node.attrs.href === '/files?path=' + encodeURIComponent(STICK)).length, 1)
  assert.deepEqual(seen('temp-backup', 'USB · ', '500 B frei von 1 KB', '90 B frei von 100 B'), ['temp-backup', '500 B frei von 1 KB', '90 B frei von 100 B'])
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

// Umzug von /DATA: Beide Ordner liegen auf demselben Laufwerk und bleiben unterscheidbar.
const OWN = '/srv/oraos-disk/Files'
const moved = [
  { path: '/DATA', name: 'SSD · /DATA', kind: 'system', dataDrive: 'SSD', totalBytes: 1000, availableBytes: 700 },
  { path: OWN, name: 'SSD', kind: 'single', dataDrive: 'SSD', totalBytes: 1000, availableBytes: 700 },
  { path: '/srv/oraos-system/Files', name: 'Systemplatte', kind: 'system', totalBytes: 300, availableBytes: 200 },
]
const SSD = '/files?drive=' + encodeURIComponent(OWN)
const open = (to) => act(async () => {
  goto(null, '', to)
  dispatchEvent(new Event('oraos:navigate'))
})
const crumbs = () => nodes((node) => node.tag === 'nav' && node.attrs['aria-label'] === 'Pfad').length && nodes((node) => (node.tag === 'span' && node.attrs['aria-current'] === 'page') || (node.tag === 'a' && /max-w-40/.test(node.attrs.className ?? ''))).map((node) => node.own.trim())
const crumb = (name) => nodes((node) => node.tag === 'a' && /max-w-40/.test(node.attrs.className ?? '') && node.own.trim() === name)[0]
const headings = () => nodes((node) => node.tag === 'h1').map((node) => node.own.trim()).sort()
const leads = (path) => nodes((node) => node.tag === 'a' && node.attrs.href === '/files?path=' + encodeURIComponent(path) && !/max-w-40/.test(node.attrs.className ?? ''))
const follow = (node) => act(async () => node.attrs.onClick(event({ button: 0 })))
const bothPlaces = (...own) => Object.assign(answers, Object.fromEntries([listing('/DATA', folder('AppData')), listing('/DATA/AppData', file('daten.txt')), listing(OWN, ...own), listing(OWN + '/AppData', file('eigen.txt'))]))

test('Ein später Favoritenfehler nennt nach dem Ordnerwechsel weiterhin den betroffenen Ordner', async () => {
  const pending = Promise.withResolvers()
  reply = () => pending.promise
  await click(find('button', /Fotos.*zu Favoriten hinzufügen/))
  assert.deepEqual(requests.at(-1), { call: '/files/favorites', body: { path: '/mnt/a/Fotos' } })
  await visit('/mnt/a/Briefe')
  assert.equal(crumbs().at(-1), 'Briefe')
  await act(async () => pending.resolve({ status: 500, json: { error: { code: 'internal', message: 'Gerade nicht möglich.' } } }))
  assert.ok(nodes((node) => node.own.includes('Gerade nicht möglich.')).length)
  assert.ok(nodes((node) => node.own.includes('Fotos') && node.own.includes('Gerade nicht möglich.')).length)
})

test('Die SSD zeigt DATA und Files, darunter geht es getrennt weiter und über die Brotkrumen zurück', async () => {
  bothPlaces(folder('AppData'))
  await drives(...moved)
  await open(SSD)
  assert.deepEqual(headings(), ['SSD'])
  assert.deepEqual(crumbs(), ['SSD'])
  assert.deepEqual([leads('/DATA').length, leads(OWN).length], [1, 1])
  await follow(leads('/DATA')[0])
  assert.equal(place.search, '?path=%2FDATA')
  assert.ok(find('button', /Aktionen.*AppData|AppData.*Aktionen/))
  await visit('/DATA/AppData')
  assert.deepEqual(crumbs().sort(), ['AppData', 'DATA', 'SSD'])
  assert.deepEqual(seen('daten.txt', 'eigen.txt'), ['daten.txt'])
  await follow(crumb('DATA'))
  assert.deepEqual(headings(), ['DATA'])
  await follow(crumb('SSD'))
  assert.equal('/files' + place.search, SSD)
  await follow(leads(OWN)[0])
  assert.deepEqual(headings(), ['Files'])
  await visit(OWN + '/AppData')
  assert.deepEqual(crumbs().sort(), ['AppData', 'Files', 'SSD'])
  assert.deepEqual(seen('daten.txt', 'eigen.txt'), ['eigen.txt'])
  // „Zurück“ kennt auch die Übersicht.
  await click(find('button', 'Zurück'))
  await click(find('button', 'Zurück'))
  assert.equal('/files' + place.search, SSD)
})

test('Auf der Platte selbst lässt sich nichts ablegen, einfügen oder anlegen', async () => {
  bothPlaces()
  await drives(...moved)
  await click(find('button', 'Markieren'))
  await mark('bild.png')
  await press('c')
  await open(SSD)
  for (const name of ['Dateien importieren', 'Neuer Ordner', 'In diesem Ordner suchen']) assert.ok(find('button', name).attrs.disabled, name)
  assert.equal(buttons(PASTE).filter((node) => !node.attrs.disabled).length, 0)
  await press('v')
  const area = nodes((node) => node.attrs.onDrop && node.attrs.onDragOver)[0]
  await act(async () => area.attrs.onDragOver(event({ dataTransfer: { types: ['Files'], dropEffect: '' } })))
  await act(async () => area.attrs.onDrop(event({ dataTransfer: { items: [{ kind: 'file', getAsFile: () => new File(['x'], 'neu.txt') }] } })))
  assert.deepEqual(targets(), [])
  assert.equal(uploads.length, 0)
  assert.deepEqual(copies(), [])
  assert.equal(buttons(/Favoriten/).length, 0, 'kein Stern ohne Ordner')
  // Neu laden fragt dort die Laufwerke neu ab.
  loads = {}
  await click(find('button', 'Neu laden'))
  assert.equal(loads.Laufwerke, 1)
})

test('Zwischen Platte und Ordner bewegt sich der Inhalt hinein und hinauf', async () => {
  bothPlaces()
  await drives(...moved)
  await open(SSD)
  const last = () => moves.filter(({ id }) => id === 'ora-files').at(-1).from
  await visit(OWN)
  assert.equal(last(), 'translateX(14px)')
  await open(SSD)
  assert.equal(last(), 'translateX(-14px)')
  await visit('/mnt/a/Fotos')
  assert.equal(last(), 'translateY(6px)')
})

test('Offene Tabs nennen nach dem Umzug den Ort statt nur des Ordnernamens', async () => {
  bothPlaces()
  await drives(...moved)
  await visit('/DATA')
  await click(find('button', 'Neuer Tab'))
  await visit(OWN)
  assert.ok(find('button', 'Tab 1 „SSD · DATA“ schließen'))
  assert.ok(find('button', 'Tab 2 „SSD · Files“ schließen'))
  await open(SSD)
  assert.ok(find('button', 'Tab 2 „SSD“ schließen'))
  await visit('/DATA/AppData')
  assert.ok(find('button', 'Tab 2 „AppData“ schließen'))
  // Gleichnamige Ordner an verschiedenen Orten sagen, wo sie liegen.
  await click(tabs()[0])
  await visit(OWN + '/AppData')
  assert.ok(find('button', 'Tab 1 „SSD · Files · AppData“ schließen'))
  assert.ok(find('button', 'Tab 2 „SSD · DATA · AppData“ schließen'))
})

test('Geteilt wechselt nur eine Seite, die Platte selbst ist nie ein Ziel zum Verschieben', async () => {
  bothPlaces(file('eigen.txt'))
  await drives(...moved)
  await open(SSD)
  await click(find('button', 'Ansicht teilen'))
  assert.deepEqual(headings(), ['SSD', 'SSD'])
  const offer = () => nodes((node) => node.tag === 'button' && node.own.includes('In den anderen Ordner verschieben'))
  await follow(leads(OWN)[1])
  assert.deepEqual(headings(), ['Files', 'SSD'], 'nur eine Seite wechselt')
  await openActions('eigen.txt')
  assert.equal(offer().length, 0, 'keine Übersicht und kein anderer Ordner als Ziel')
  await click(find('button', 'Schließen'))
  await follow(leads('/DATA')[0])
  assert.deepEqual(headings(), ['DATA', 'Files'])
  await openActions('eigen.txt')
  assert.equal(offer().length, 1)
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
  assert.deepEqual(seen('500 B frei von 1 KB', '400 B frei von 1 KB'), ['400 B frei von 1 KB'])
  await act(async () => root.render(createElement(WindowActive.Provider, { value: false }, createElement(FilesPage))))
  assert.equal(poll, undefined, 'ein verborgenes Fenster fragt nicht')
})

test('Nach einem Verbindungsausfall laden Laufwerke, Ordner und Papierkorb neu', async (t) => {
  const asked = []
  for (const [path, answer] of Object.entries(answers)) answers[path] = { ...answer, reload: async () => void asked.push(path) }
  await redraw()
  const sockets = []
  globalThis.WebSocket = class {
    constructor() {
      sockets.push(this)
    }
    close() {}
  }
  t.mock.timers.enable({ apis: ['setTimeout'] })
  try {
    startEvents()
    await act(async () => sockets[0].onopen())
    assert.deepEqual(asked, [], 'das erste Verbinden lädt nichts doppelt')
    await act(async () => sockets[0].onclose())
    t.mock.timers.tick(1000)
    assert.deepEqual(asked, [])
    await act(async () => sockets[1].onopen())
    assert.deepEqual(asked.sort(), ['/files/roots?usb=1', '/files/trash', '/files?path=' + encodeURIComponent('/mnt/a/Fotos')].sort(), 'jede Liste genau einmal')
  } finally {
    stopEvents()
    t.mock.timers.reset()
    delete globalThis.WebSocket
  }
})

test('Die regelmäßige Abfrage holt gescheiterte Laufwerke nach, ein laufendes Laden stört sie nicht', async () => {
  const before = answers['/files/roots?usb=1']
  let asked = 0
  const reload = async () => void asked++
  const turn = async (answer) => {
    answers['/files/roots?usb=1'] = { ...answer, reload }
    await redraw()
    await act(async () => poll())
    return asked
  }
  assert.equal(await turn({ data: undefined, error: '', loading: true }), 0, 'lädt noch')
  assert.equal(await turn({ data: undefined, error: 'Nicht erreichbar', loading: false }), 1)
  assert.equal(await turn({ ...before, error: 'Nicht erreichbar' }), 2, 'auch ein Fehler neben alten Daten vergeht')
  assert.equal(await turn({ ...before, error: '' }), 2)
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
const starts = () => requests.filter(({ call }) => call === '/files/copy-jobs').map(({ body }) => body)
const copies = () => starts().flatMap(({ paths, destination }) => paths.map((path) => `${path} → ${destination}`))
// tick holt den nächsten Stand des Auftrags.
const tick = () => act(async () => {
  copyPoll?.()
  await new Promise(setImmediate)
})
const paste = async () => {
  await press('v')
  await tick()
}
// reopen schließt den Browser und öffnet „Dateien“ neu, dazwischen läuft away.
const reopen = async (away = () => {}) => {
  await act(async () => root.unmount())
  await away()
  root = createRoot(Object.assign(new EventTarget(), { nodeType: 1, nodeName: 'DIV', tagName: 'DIV', ownerDocument: document }))
  await redraw()
  await tick()
}
const resume = () => {
  service.paused = false
  advance(service.jobs[0])
}
const answered = () => requests.filter(({ call }) => call.endsWith('/answer')).map(({ body: { id, choice, all } }) => [id, choice, all && 'alle'].filter(Boolean).join(' '))
const question = () => nodes((node) => node.tag === 'dialog' && node.element.open)[0]
const radios = () => nodes((node) => node.tag === 'input' && node.attrs.type === 'radio')
const choose = (value) => act(async () => radios().find((node) => node.attrs.value === value).attrs.onChange())
const confirm = () => act(async () => {
  nodes((node) => node.tag === 'form').at(-1).attrs.onSubmit(event())
  await new Promise(setImmediate)
})

test('Markieren, Kopieren und mehrfach Einfügen gehen über Ordner und Tabs hinweg', async () => {
  assert.equal(buttons(PASTE).length, 0)
  await mark('Urlaub')
  await mark('bild.png')
  assert.deepEqual(marked(), ['Urlaub', 'bild.png'])
  await click(find('button', 'Kopieren'))
  assert.deepEqual(marked(), [])
  assert.deepEqual(requests, [], 'Kopieren merkt nur vor')
  await visit('/mnt/a/Briefe')
  await click(find('button', PASTE))
  await tick()
  const all = ['/mnt/a/Fotos/Urlaub → /mnt/a/Briefe', '/mnt/a/Fotos/bild.png → /mnt/a/Briefe']
  assert.deepEqual(copies(), all)
  assert.equal(starts().length, 1, 'ein Auftrag für die ganze Auswahl')
  assert.deepEqual(seen('2 Elemente nach „Briefe“ kopiert'), ['2 Elemente nach „Briefe“ kopiert'])
  await click(find('button', 'Neuer Tab'))
  await click(find('button', PASTE))
  await tick()
  assert.deepEqual(copies(), [...all, ...all])
  await click(find('button', 'Zwischenablage leeren'))
  assert.equal(buttons(PASTE).length, 0)
  assert.equal(await press('v'), false)
})

test('Strg und Cmd mit A, C und V sowie Escape', async () => {
  service.taken = { 'bild.png': { kind: 'file' } }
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
  await tick()
  await confirm()
  assert.ok(seen('bild.png (2)').length, 'der neue Name wird genannt')
})

test('Während der Server kopiert, löst nichts ein zweites Mal aus und der Browser darf zu', async () => {
  const reports = []
  await act(async () => root.render(createElement(UploadActivity.Provider, { value: (on) => reports.push(on) }, createElement(FilesPage))))
  service.paused = true
  await press('a')
  await press('c')
  await visit('/mnt/a/Briefe')
  await paste()
  assert.equal(find('button', PASTE).attrs.disabled, true)
  await paste()
  assert.equal(starts().length, 1)
  const bar = () => find('progress').attrs.value
  assert.equal(bar(), undefined, 'beim Vorbereiten steht der Umfang noch nicht fest')
  assert.ok(seen('Kopieren nach „Briefe“ wird vorbereitet').length)
  Object.assign(service.jobs[0], { progress: 0.429 })
  Object.assign(service.jobs[0].copy, { phase: 'copying', path: '/mnt/a/Fotos/Urlaub', bytes: 3e6, totalBytes: 7e6 })
  await tick()
  assert.equal(bar(), 42)
  assert.ok(seen('42 %').length)
  assert.ok(seen('„Urlaub“ wird nach „Briefe“ kopiert').length)
  assert.equal(nodes((node) => node.own.includes('0 von 2 Elementen'))[0].own, '0 von 2 Elementen · 3 MB von 7 MB')
  assert.ok(seen('der Browser kann geschlossen werden').length)
  assert.deepEqual(reports, [], 'nur Uploads halten das Fenster offen')
  const leave = new Event('beforeunload', { cancelable: true })
  dispatchEvent(leave)
  assert.equal(leave.defaultPrevented, false)
  // Weiterarbeiten geht: Der Rest landet trotzdem im Ordner, in dem eingefügt wurde.
  await visit('/mnt/a/Fotos')
  resume()
  await tick()
  assert.deepEqual(copies(), ['/mnt/a/Fotos/Urlaub → /mnt/a/Briefe', '/mnt/a/Fotos/bild.png → /mnt/a/Briefe'])
  assert.ok(seen('2 Elemente nach „Briefe“ kopiert').length)
  assert.equal(find('button', PASTE).attrs.disabled, false)
  assert.equal(copyPoll, undefined, 'danach wird nicht weiter abgefragt')
})

test('Fehler bleiben stehen, bis sie geschlossen werden, und nur Gescheitertes wird wiederholt', async () => {
  answers = { ...answers, ...Object.fromEntries([listing('/mnt/a/Fotos', folder('Urlaub'), file('a.txt'), file('b.txt'))]) }
  await redraw()
  service.broken = { 'a.txt': 'Nicht genug Platz.' }
  await press('a')
  await press('c')
  await visit('/mnt/a/Fotos/Urlaub')
  await paste()
  assert.ok(seen('1 von 3 Elementen nach „Urlaub“ kopiert').length)
  assert.ok(seen('Nicht genug Platz.').length)
  assert.ok(seen('nicht in sich selbst').length)
  service.broken = {}
  requests.length = 0
  await click(find('button', 'Erneut versuchen'))
  await tick()
  assert.deepEqual(copies(), ['/mnt/a/Fotos/a.txt → /mnt/a/Fotos/Urlaub'])
  assert.deepEqual(seen('Nicht genug Platz.'), [])
})

test('Nach dem Schließen zeigt „Dateien“ den laufenden Auftrag und später sein Ergebnis', async () => {
  service.paused = true
  await press('a')
  await press('c')
  await visit('/mnt/a/Briefe')
  await paste()
  await reopen()
  assert.ok(seen('Kopieren nach „Briefe“ wird vorbereitet').length)
  service.broken = { Urlaub: 'Nicht lesbar.' }
  await reopen(resume)
  assert.ok(seen('1 von 2 Elementen nach „Briefe“ kopiert').length)
  assert.ok(seen('Nicht lesbar.').length)
  assert.equal(starts().length, 1, 'Öffnen startet nichts neu')
  await click(find('button', 'Schließen'))
  await reopen()
  assert.deepEqual(seen('Nicht lesbar.'), [], 'Geschlossenes kommt nicht wieder')
  assert.doesNotMatch([...stored].join(), /mnt|Urlaub|Briefe/, 'im Browser bleiben keine Pfade')
})

test('Ein Abbruch des Dienstes behauptet keinen Erfolg und bietet keine Wiederholung an', async () => {
  service.paused = true
  await press('a')
  await press('c')
  await visit('/mnt/a/Briefe')
  await paste()
  const [job] = service.jobs
  Object.assign(job, { state: 'failed', error: 'Der Dienst wurde beendet.', finishedAt: new Date().toISOString() })
  Object.assign(job.copy, { phase: 'finished', outcome: undefined })
  await tick()
  assert.ok(seen('Kopieren nach „Briefe“ wurde unterbrochen').length)
  assert.ok(seen('Der Dienst wurde beendet.').length)
  assert.ok(seen('prüfe den Zielordner').length)
  assert.equal(buttons('Erneut versuchen').length, 0)
  assert.equal(find('button', PASTE).attrs.disabled, false)
})

test('Kopiert schon ein anderes Fenster, erscheint dessen Auftrag statt eines zweiten', async () => {
  copyService('/files/copy-jobs', { paths: ['/mnt/a/Briefe/brief.txt'], destination: '/mnt/a/Fotos' })
  Object.assign(service.jobs[0], { state: 'running', finishedAt: undefined })
  service.jobs[0].copy.phase = 'copying'
  await press('a')
  await press('c')
  await visit('/mnt/a/Briefe')
  await paste()
  assert.equal(service.jobs.length, 1)
  assert.ok(seen('„brief.txt“ wird nach „Fotos“ kopiert').length)
  assert.ok(seen('Kopieren nach „Briefe“ wurde nicht gestartet').length)
  assert.ok(seen('Es wird schon kopiert.').length)
  assert.equal(find('button', 'Erneut versuchen').attrs.disabled, true)
})

test('Ein Bereich zeigt nach dem Einfügen den neuen Inhalt', async () => {
  await openStick(STICK, file('sicherung.tar'))
  await mark('sicherung.tar')
  await press('c')
  loads = {}
  await paste()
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

/* ---------------------------------------------------------------- Konflikte beim Einfügen */

const both = { Urlaub: { kind: 'dir', replaceToken: 't1' }, 'bild.png': { kind: 'file', replaceToken: 't2' } }
const pasteBoth = async (taken) => {
  service.taken = taken
  await press('a')
  await press('c')
  await visit('/mnt/a/Briefe')
  await paste()
}

test('Gibt es den Ordner schon, nennt der Dialog Ziel und Folgen und ersetzt nur auf Wunsch', async () => {
  await pasteBoth(both)
  assert.ok(question(), 'Strg+V fragt nach')
  assert.ok(seen('„Urlaub“ gibt es schon').length)
  assert.ok(targets().includes('/mnt/a/Briefe'))
  assert.deepEqual(radios().map(({ attrs }) => [attrs.value, attrs.checked]), [['keep', true], ['replace', false], ['skip', false]])
  assert.ok(radios()[0].attrs['data-autofocus'], 'der Fokus liegt auf der harmlosen Wahl')
  assert.ok(seen('nicht zusammengeführt').length)
  assert.ok(seen('kommt samt Inhalt in den Papierkorb').length)
  assert.ok(seen('Ohne Antwort endet der Auftrag nach 30 Minuten').length)
  await choose('replace')
  assert.equal(find('button', 'Ersetzen').attrs.type, 'submit')
  assert.deepEqual(answered(), [], 'die Auswahl allein löst nichts aus')
  await confirm()
  assert.deepEqual(answered(), ['q1 replace'])
  assert.ok(seen('„bild.png“ gibt es schon').length)
  assert.equal(radios().find(({ attrs }) => attrs.checked).attrs.value, 'keep', 'die nächste Rückfrage beginnt wieder harmlos')
  await choose('skip')
  await confirm()
  assert.equal(question(), undefined)
  assert.deepEqual(answered(), ['q1 replace', 'q2 skip'])
  assert.ok(seen('1 Element nach „Briefe“ kopiert').length)
  assert.ok(seen('1 Element ersetzt').length)
  assert.ok(seen('1 Element übersprungen').length)
  assert.equal(find('button', PASTE).attrs.disabled, false)
})

test('Escape bricht den Rest ab, ohne ihn erneut anzubieten', async () => {
  await pasteBoth(both)
  await act(async () => question().attrs.onCancel(event()))
  await tick()
  assert.equal(question(), undefined)
  assert.deepEqual(answered(), ['q1 stop'])
  assert.ok(seen('Nach „Briefe“ wurde nichts kopiert').length)
  assert.ok(seen('Abgebrochen, 2 Elemente nicht kopiert').length)
  assert.equal(buttons('Erneut versuchen').length, 0)
})

test('Ohne Token fehlt „Ersetzen“, und ein geändertes Ziel wird neu gefragt', async () => {
  const taken = { Urlaub: { kind: 'dir', replaceToken: 'alt' } }
  await pasteBoth(taken)
  await choose('replace')
  taken.Urlaub = { kind: 'file' }
  await confirm()
  assert.deepEqual(answered(), ['q1 replace'])
  assert.ok(question())
  assert.ok(seen('inzwischen geändert').length)
  assert.deepEqual(radios().map(({ attrs }) => attrs.value), ['keep', 'skip'])
  await confirm()
  assert.deepEqual(answered(), ['q1 replace', 'q2 keep'])
  assert.ok(seen('Urlaub (2)').length)
})

test('„Für weitere“ spart gleiche Rückfragen und fehlt beim letzten Eintrag', async () => {
  answers = { ...answers, ...Object.fromEntries([listing('/mnt/a/Fotos', folder('A'), folder('B'), file('c.txt'))]) }
  await redraw()
  await pasteBoth({ A: { kind: 'dir', replaceToken: '1' }, B: { kind: 'dir', replaceToken: '2' }, 'c.txt': { kind: 'file', replaceToken: '3' } })
  await choose('skip')
  await click(nodes((node) => node.attrs.role === 'switch').at(-1))
  await confirm()
  assert.deepEqual(answered(), ['q1 skip alle'])
  assert.ok(seen('„c.txt“ gibt es schon').length)
  assert.equal(nodes((node) => node.attrs.role === 'switch').length, 0)
  await confirm()
  assert.ok(seen('2 Elemente übersprungen').length)
})

test('Geteilt fragt „Hier einfügen“ einmal und behält seinen Zielordner', async () => {
  service.taken = { 'brief.txt': { kind: 'file', replaceToken: 't' } }
  await click(find('button', 'Ansicht teilen'))
  await visit('/mnt/a/Briefe')
  await press('a')
  await press('c')
  const other = panes().find((node) => !node.attrs['data-current'])
  await act(async () => other.attrs.onPointerDownCapture())
  await paste()
  assert.equal(nodes((node) => node.tag === 'dialog').length, 1)
  assert.ok(targets().includes('/mnt/a/Fotos'))
  assert.equal(await press('v'), false, 'hinter dem Dialog wirkt keine Taste')
  await choose('replace')
  await confirm()
  assert.deepEqual(copies(), ['/mnt/a/Briefe/brief.txt → /mnt/a/Fotos'])
  assert.deepEqual(answered(), ['q1 replace'])
})

test('Schließen beantwortet keine Rückfrage, nach dem Öffnen steht sie wieder da', async () => {
  await pasteBoth(both)
  const before = requests.length
  let changed = 0
  const count = () => changed++
  document.addEventListener('oraos:files-moved', count)
  await reopen(() => {
    const leave = new Event('beforeunload', { cancelable: true })
    dispatchEvent(leave)
    assert.equal(leave.defaultPrevented, false)
  })
  document.removeEventListener('oraos:files-moved', count)
  assert.deepEqual([requests.length, changed], [before, 0])
  assert.ok(question())
  assert.ok(seen('„Urlaub“ gibt es schon').length)
  assert.equal(radios().find(({ attrs }) => attrs.checked).attrs.value, 'keep')
  await confirm()
  assert.ok(seen('„bild.png“ gibt es schon').length)
  assert.deepEqual(answered(), ['q1 keep'])
})

test('Eine gescheiterte Antwort bleibt im Dialog, eine veraltete zeigt den neuen Stand', async () => {
  await pasteBoth(both)
  await choose('skip')
  reply = { status: 500, json: { error: { code: 'internal', message: 'Gerade nicht möglich.' } } }
  await confirm()
  assert.ok(question())
  assert.ok(seen('Gerade nicht möglich.').length)
  assert.equal(radios().find(({ attrs }) => attrs.checked).attrs.value, 'skip', 'die Wahl bleibt stehen')
  reply = undefined
  // Ein anderes Fenster war schneller.
  copyService('/files/copy-jobs/copy1/answer', { id: 'q1', choice: 'keep' })
  await confirm()
  assert.deepEqual(answered(), ['q1 skip', 'q1 skip'])
  assert.ok(seen('„bild.png“ gibt es schon').length)
  assert.deepEqual(seen('Gerade nicht möglich.'), [])
})

const CANCEL = 'Kopieren abbrechen'
const NOW = 'Jetzt abbrechen'
const GO_ON = 'Weiter kopieren'
const cancels = () => requests.filter(({ call }) => call.endsWith('/cancel'))
// cleared: Der Server hat aufgeräumt, made war vorher schon fertig.
const cleared = (...made) => {
  const [job] = service.jobs
  const { copy, work } = job
  copy.outcome.made = made.map((name) => `${copy.dest}/${name}`)
  copy.outcome.stopped = work.rest.splice(0).slice(made.length)
  copy.phase = 'finished'
  Object.assign(job, { state: 'done', finishedAt: new Date().toISOString() })
}
const copying = async () => {
  service.paused = true
  await press('a')
  await press('c')
  await visit('/mnt/a/Briefe')
  await paste()
  Object.assign(service.jobs[0], { progress: 0.4 })
  Object.assign(service.jobs[0].copy, { phase: 'copying', path: '/mnt/a/Fotos/bild.png', done: 1 })
  await tick()
}

test('Kopieren abbrechen fragt nach, nennt die Folgen und zeigt erst am Ende ein Ergebnis', async () => {
  await copying()
  await click(find('button', CANCEL))
  assert.deepEqual(cancels(), [], 'erst die Bestätigung bricht ab')
  assert.equal(buttons(CANCEL).length, 0)
  assert.ok(seen('Vollständig eingefügte Elemente bleiben').length)
  assert.ok(seen('der ganze ausgewählte Ordner').length)
  assert.equal(find('button', GO_ON).attrs.autoFocus, true, 'vorgewählt ist, was nichts verwirft')
  await click(find('button', GO_ON))
  assert.equal(find('button', CANCEL).attrs.autoFocus, true, 'der Fokus kehrt zurück')

  await click(find('button', CANCEL))
  const escape = event({ key: 'Escape', preventDefault: () => (escape.done = true) })
  await act(async () => nodes((node) => node.attrs.role === 'group' && node.attrs.onKeyDown).at(-1).attrs.onKeyDown(escape))
  assert.equal(escape.done, true)
  assert.equal(buttons(NOW).length, 0)

  // Ein Doppelklick auf den ersten Knopf landet nicht auf der Bestätigung.
  await act(async () => find('button', CANCEL).attrs.onClick(event({ timeStamp: 1000, detail: 1, clientX: 10, clientY: 10 })))
  await act(async () => find('button', NOW).attrs.onClick(event({ timeStamp: 1200, detail: 1, clientX: 11, clientY: 10 })))
  assert.deepEqual(cancels(), [])
  const now = find('button', NOW)
  await act(async () => {
    // Ein schneller, gezielter Klick auf eine andere Stelle gilt sofort.
    now.attrs.onClick(event({ timeStamp: 1300, detail: 1, clientX: 150, clientY: 50 }))
    now.attrs.onClick(event({ timeStamp: 1350, detail: 1, clientX: 150, clientY: 50 }))
    await new Promise(setImmediate)
  })
  assert.deepEqual(cancels(), [{ call: '/files/copy-jobs/copy1/cancel', body: {} }])

  for (const again of [tick, reopen]) {
    await again()
    assert.ok(seen('Kopieren nach „Briefe“ wird abgebrochen').length)
    assert.equal(find('progress').attrs.value, undefined)
    assert.deepEqual([CANCEL, NOW, GO_ON].flatMap(buttons), [])
    assert.deepEqual(seen('Abgebrochen,'), [], 'noch steht das Ergebnis nicht fest')
  }
  cleared('Urlaub')
  await tick()
  assert.ok(seen('1 Element nach „Briefe“ kopiert').length)
  assert.ok(seen('Abgebrochen, 1 Element nicht kopiert.').length)
  assert.equal(buttons('Erneut versuchen').length, 0)
  assert.equal(copyPoll, undefined)
})

test('Ein gescheiterter Abbruch bleibt offen, ein veralteter zeigt das wirkliche Ergebnis', async () => {
  await copying()
  await click(find('button', CANCEL))
  reply = { status: 503, json: { error: { code: 'busy', message: 'Gerade nicht möglich.' } } }
  await click(find('button', NOW))
  await tick()
  assert.ok(seen('Gerade nicht möglich.').length)
  assert.ok(seen('„bild.png“ wird nach „Briefe“ kopiert').length)
  reply = undefined
  // Inzwischen ist alles kopiert.
  resume()
  await click(find('button', NOW))
  await tick()
  assert.equal(cancels().length, 2)
  assert.ok(seen('2 Elemente nach „Briefe“ kopiert').length)
  assert.deepEqual(seen('Abgebrochen', 'Gerade nicht möglich.'), [])
})

test('Eine offene Bestätigung gilt nicht für den nächsten Auftrag', async () => {
  await copying()
  await click(find('button', CANCEL))
  resume()
  await tick()
  service.paused = true
  copyService('/files/copy-jobs', { paths: ['/mnt/a/Briefe/brief.txt'], destination: '/mnt/a/Fotos' })
  await reopen()
  assert.ok(seen('Kopieren nach „Fotos“ wird vorbereitet').length)
  assert.equal(buttons(NOW).length, 0)
  assert.equal(buttons(CANCEL).length, 1, 'auch beim Vorbereiten')
})

test('Im Aktivitätszentrum lässt sich auch ein wartender Auftrag abbrechen', async () => {
  const JOBS = '/jobs?limit=20&includeActive=true'
  let loaded = 0
  const serve = () => (answers[JOBS] = { ...ready({ jobs: service.jobs.map((job) => jobView(job)) }), reload: async () => void loaded++ })
  service.taken = { 'brief.txt': { kind: 'file', replaceToken: 't' } }
  copyService('/files/copy-jobs', { paths: ['/mnt/a/Briefe/brief.txt'], destination: '/mnt/a/Fotos' })
  assert.equal(service.jobs[0].copy.phase, 'waiting')
  serve()
  const draw = () => act(async () => root.render(createElement(ActivityCenter, { className: '' })))
  await draw()
  await click(find('button', CANCEL))
  assert.ok(seen('Vollständig eingefügte Elemente bleiben').length)
  reply = { status: 503, json: { error: { code: 'busy', message: 'Gerade nicht möglich.' } } }
  await click(find('button', NOW))
  assert.ok(seen('Gerade nicht möglich.').length)
  assert.ok(seen('Entscheidung nötig').length)
  reply = undefined
  await click(find('button', NOW))
  assert.deepEqual(cancels().map(({ call }) => call), Array(2).fill('/files/copy-jobs/copy1/cancel'))
  assert.equal(loaded, 1)
  // Bis die neue Liste da ist, steht der alte Stand nicht wieder da.
  assert.ok(seen('Wird abgebrochen').length)
  assert.deepEqual(seen('Entscheidung nötig'), [])
  assert.equal(buttons(CANCEL).length, 0)

  // Der nächste Auftrag ist davon unberührt. Ist er schon zu Ende, wird nur neu geladen.
  cleared()
  service.taken = {}
  service.paused = true
  copyService('/files/copy-jobs', { paths: ['/mnt/a/Briefe/brief.txt'], destination: '/mnt/a/Fotos' })
  serve()
  await draw()
  await click(find('button', CANCEL))
  resume()
  await click(find('button', NOW))
  assert.equal(cancels().at(-1).call, '/files/copy-jobs/copy2/cancel')
  assert.equal(loaded, 2)
  assert.deepEqual(seen('Wird abgebrochen'), [])
})

// Explorer-Bedienung. Der Host hat kein Layout, deshalb liefern die Tests die
// Maustaste und das angeklickte Element direkt an die Zeile bzw. Kachel.
const entryNode = (name) => nodes((node) => node.attrs['data-entry'] === name)[0]
const point = (name, keys = {}, action = 'onClickCapture') => act(async () => {
  const row = entryNode(name)
  assert.ok(row, name)
  assert.equal(typeof row.attrs[action], 'function', action)
  row.attrs[action](event({ currentTarget: row.element, detail: 1, button: 0, nativeEvent: { pointerType: 'mouse' }, ...keys }))
})
const context = (name) => point(name, { button: 2 }, 'onContextMenu')
const many = async () => {
  answers = { ...answers, ...Object.fromEntries([listing('/mnt/a/Fotos', folder('A'), folder('B'), { ...folder('C'), protected: true }, file('D.png'), file('E.txt'))]) }
  await redraw()
}

test('Explorer – Klick ersetzt, Strg/Cmd schaltet um, Umschalt erweitert und verkürzt auch rückwärts', async () => {
  await many()
  await point('B')
  assert.deepEqual(marked(), ['B'])
  await point('E.txt', { shiftKey: true })
  assert.deepEqual(marked(), ['B', 'D.png', 'E.txt'])
  await point('D.png', { shiftKey: true })
  assert.deepEqual(marked(), ['B', 'D.png'])
  await point('A', { shiftKey: true })
  assert.deepEqual(marked(), ['A', 'B'])
  await point('A', { ctrlKey: true })
  await point('E.txt', { metaKey: true })
  assert.deepEqual(marked(), ['B', 'E.txt'])
  await point('D.png', { ctrlKey: true, shiftKey: true })
  assert.deepEqual(marked(), ['B', 'D.png', 'E.txt'])
  await point('B')
  assert.deepEqual(marked(), ['B'])
  await point('A', { nativeEvent: { pointerType: 'touch' } })
  await point('A', { detail: 0 })
  assert.deepEqual(marked(), ['B'], 'Tippen und Aktivierung per Tastatur gehen direkt an den Link')
})

test('Explorer – Tastatur und Kontextmenü arbeiten auf der Auswahl, Dialoge behalten ihre Tasten', async () => {
  await many()
  await point('A')
  assert.equal(await press('ArrowRight', { shiftKey: true }), true)
  assert.deepEqual(marked(), ['A', 'B'])
  assert.equal(await press('F2', {}), false)
  await context('A')
  assert.ok(question())
  assert.equal(await press('Delete', {}), false)
  await click(find('button', 'Auswahl kopieren'))
  assert.deepEqual(marked(), [])
  await visit('/mnt/a/Briefe')
  await paste()
  assert.deepEqual(starts()[0].paths, ['/mnt/a/Fotos/A', '/mnt/a/Fotos/B'])
  await point('brief.txt')
  assert.equal(await press('F2', {}), true)
  assert.deepEqual(seen('„brief.txt“ umbenennen'), ['„brief.txt“ umbenennen'])
})

test('Explorer – Rechtsklick außerhalb der Auswahl und neuer Ordner über Tastatur', async () => {
  await mark('Urlaub')
  await context('bild.png')
  assert.deepEqual(marked(), ['bild.png'])
  assert.ok(question())
  await click(find('button', 'Kopieren'))
  assert.equal(await press('N', { ctrlKey: true, shiftKey: true }), true)
  assert.ok(question())
  assert.ok(seen('Wird angelegt in').length)
  assert.deepEqual(requests, [])
})

test('Explorer – Ausschneiden verschiebt erst nach Bestätigung, auch beim Ordnerwechsel', async () => {
  await press('a')
  assert.equal(await press('x'), true)
  await visit('/mnt/a/Briefe')
  assert.equal(await press('v'), true)
  assert.ok(question())
  assert.deepEqual(requests, [])
  await click(find('button', 'Verschieben'))
  assert.deepEqual(requests.map(({ call, body }) => [call, body.path, body.destination]), [
    ['/files/move', '/mnt/a/Fotos/Urlaub', '/mnt/a/Briefe'],
    ['/files/move', '/mnt/a/Fotos/bild.png', '/mnt/a/Briefe'],
  ])
  assert.equal(await press('v'), false, 'erfolgreich verschobene Pfade nicht erneut verwenden')
})

test('Explorer – Mehrfachauswahl nur in den Papierkorb, bei Fehler bleiben die übrigen markiert', async () => {
  await press('a')
  assert.equal(await press('Delete', {}), true)
  assert.deepEqual(requests, [])
  reply = ({ body }) => body.path.endsWith('bild.png') && { status: 409, json: { error: { code: 'no_trash', message: 'Kein Papierkorb' } } }
  await click(find('button', 'In den Papierkorb'))
  assert.deepEqual(requests.map(({ body }) => body), [{ path: '/mnt/a/Fotos/Urlaub' }, { path: '/mnt/a/Fotos/bild.png' }])
  assert.deepEqual(marked(), ['bild.png'])
  assert.equal(buttons('Endgültig löschen').length, 0)
  assert.ok(seen('Kein Papierkorb').length)
})

test('Explorer – kein Ausschneiden oder Löschen geschützter Dateien und kein stilles Löschen ausgeblendeter Treffer', async () => {
  answers = { ...answers, ...Object.fromEntries([listing('/mnt/a/Fotos', { ...file('readonly.txt'), protected: true }, file('bild.png'))]) }
  await redraw()
  await press('a')
  assert.deepEqual([await press('x'), await press('Delete', {})], [false, false])
  await many()
  await press('a')
  await click(find('button', 'In diesem Ordner suchen'))
  await act(async () => find('input', 'In diesem Ordner suchen').attrs.onChange({ target: { value: 'png' } }))
  assert.equal(await press('Delete', {}), false)
  await point('D.png')
  assert.deepEqual(marked(), ['D.png'])
  assert.equal(await press('Delete', {}), true)
  assert.ok(question())
  assert.deepEqual(requests, [])
})

const dragItems = async (source, dest, keys = {}, external = false) => {
  const section = () => nodes((node) => node.tag === 'section' && node.attrs.onDrop)[0]
  const dataTransfer = {
    types: [], items: [], clearData() { this.types = [] },
    setData(type, data) {
      this.types.push(type)
      assert.ok(!data.includes('/mnt/'), 'keine Pfade nach außen')
    },
  }
  const item = (name) => ({ closest: (selector) => selector === '[data-entry]' ? { dataset: { entry: name } } : null })
  if (!external) {
    assert.equal(typeof section().attrs.onDragStart, 'function')
    await act(async () => section().attrs.onDragStart(event({ dataTransfer, target: item(source) })))
  } else dataTransfer.types.push('application/x-oraos-selection')
  await act(async () => section().attrs.onDrop(event({ dataTransfer, target: item(dest), ...keys })))
}

test('Explorer – Ziehen auf einen Ordner verschiebt nur nach Bestätigung', async () => {
  await many()
  await point('D.png')
  await point('E.txt', { ctrlKey: true })
  await dragItems('E.txt', 'B')
  assert.deepEqual(requests, [])
  assert.ok(question())
  await click(find('button', 'Verschieben'))
  assert.deepEqual(requests.map(({ body }) => body), [
    { path: '/mnt/a/Fotos/D.png', destination: '/mnt/a/Fotos/B' },
    { path: '/mnt/a/Fotos/E.txt', destination: '/mnt/a/Fotos/B' },
  ])
})

test('Explorer – Strg beim Ziehen kopiert ohne die Zwischenablage zu ersetzen', async () => {
  await point('Urlaub')
  await press('c')
  await dragItems('bild.png', 'Urlaub', { ctrlKey: true })
  await tick()
  assert.deepEqual(copies(), ['/mnt/a/Fotos/bild.png → /mnt/a/Fotos/Urlaub'])
  await visit('/mnt/a/Briefe')
  await paste()
  assert.deepEqual(copies().slice(1), ['/mnt/a/Fotos/Urlaub → /mnt/a/Briefe'])
})

test('Explorer – kein Ablegen auf sich selbst oder aus fremden Fenstern', async () => {
  await dragItems('Urlaub', 'Urlaub')
  await dragItems('bild.png', 'Urlaub', {}, true)
  assert.deepEqual(requests, [])
  assert.ok(!question())
})

test('Explorer – bei einem Namenskonflikt nur den Rest erneut verschieben', async () => {
  await press('a')
  await press('x')
  await visit('/mnt/a/Briefe')
  await press('v')
  reply = ({ body }) => body.path.endsWith('bild.png') && { status: 409, json: { error: { code: 'name_taken', message: 'Name belegt' } } }
  await click(find('button', 'Verschieben'))
  assert.ok(seen('Name belegt').length)
  reply = undefined
  await press('v')
  await click(find('button', 'Verschieben'))
  assert.deepEqual(requests.map(({ body }) => body.path), ['/mnt/a/Fotos/Urlaub', '/mnt/a/Fotos/bild.png', '/mnt/a/Fotos/bild.png'])
})

test('Explorer – über das Kontextmenü direkt in einen Unterordner kopieren', async () => {
  await point('bild.png')
  await press('c')
  await context('Urlaub')
  await click(find('button', 'In diesen Ordner einfügen'))
  await tick()
  assert.deepEqual(copies(), ['/mnt/a/Fotos/bild.png → /mnt/a/Fotos/Urlaub'])
})

test('Explorer – Einfügen in einen Unterordner fragt nach dem Ausschneiden nach und vermeidet Selbstbezüge', async () => {
  await point('Urlaub')
  await press('x')
  await context('Urlaub')
  assert.equal(buttons('In diesen Ordner verschieben …').length, 0)
  await click(find('button', 'Kopieren'))
  await point('bild.png')
  await press('x')
  await context('Urlaub')
  await click(find('button', 'In diesen Ordner verschieben …'))
  assert.deepEqual(requests, [])
  await click(find('button', 'Verschieben'))
  assert.deepEqual(requests.map(({ body }) => body), [{ path: '/mnt/a/Fotos/bild.png', destination: '/mnt/a/Fotos/Urlaub' }])
  assert.equal(await press('v'), false)
})

test('Explorer – Ziehen auf einen anderen Speicherbereich kopiert, die Quelle bleibt erhalten', async () => {
  answers['/files/roots?usb=1'].data.roots.push({ path: '/mnt/a/Fotos/Urlaub', name: 'SSD', kind: 'single' })
  await redraw()
  await dragItems('bild.png', 'Urlaub')
  await tick()
  assert.deepEqual(copies(), ['/mnt/a/Fotos/bild.png → /mnt/a/Fotos/Urlaub'])
  assert.ok(requests.every(({ call }) => call === '/files/copy-jobs'))
})
