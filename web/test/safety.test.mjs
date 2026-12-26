// Sitzung, Aufträge und Dialoge: Späte Antworten, Kontowechsel und verborgene
// Fenster dürfen nie das Falsche treffen. Gezeichnet wird nichts, <dialog> ist nachgebaut.
import assert from 'node:assert/strict'
import { existsSync, readFileSync } from 'node:fs'
import { registerHooks } from 'node:module'
import { afterEach, test } from 'node:test'
import ts from 'typescript'

const stubs = {
  '/lib/prefs.tsx': 'export const usePrefs = () => ({ t: (de) => de, lang: "de" }); export const useT = () => usePrefs().t',
  '/lib/session.tsx': 'export const useSession = () => ({ isAdmin: true })',
}
const compilerOptions = { target: ts.ScriptTarget.ESNext, module: ts.ModuleKind.ESNext, jsx: ts.JsxEmit.React, jsxFactory: 'draw', jsxFragmentFactory: 'draw' }

registerHooks({
  resolve(name, context, next) {
    if (!name.startsWith('.') || !/\.tsx?$/.test(context.parentURL ?? '')) return next(name, context)
    if (name.endsWith('.svg')) return { url: 'data:text/javascript,export default ""', shortCircuit: true }
    return next(name + (existsSync(new URL(name + '.ts', context.parentURL)) ? '.ts' : '.tsx'), context)
  },
  load(url, context, next) {
    const stub = Object.keys(stubs).find((path) => url.endsWith(path))
    if (stub) return { format: 'module', source: stubs[stub], shortCircuit: true }
    if (!url.endsWith('.tsx')) return next(url, context)
    return { format: 'module', source: ts.transpileModule(readFileSync(new URL(url), 'utf8'), { compilerOptions }).outputText, shortCircuit: true }
  },
})

const requests = [] // offene Anfragen
const sockets = []
const document = Object.assign(new EventTarget(), { visibilityState: 'visible', activeElement: null, nodeType: 9, getElementById: () => null })
const events = new EventTarget()
let element // das eine <dialog> eines Tests
let searchInput
let powerStep
let shown // seine zuletzt gezeichneten Angaben
Object.assign(globalThis, {
  window: globalThis,
  document,
  addEventListener: events.addEventListener.bind(events),
  removeEventListener: events.removeEventListener.bind(events),
  dispatchEvent: events.dispatchEvent.bind(events),
  location: { protocol: 'https:', host: 'oraos.test', pathname: '/', search: '' },
  HTMLIFrameElement: class {},
  IS_REACT_ACT_ENVIRONMENT: true,
  WebSocket: class {
    constructor() { sockets.push(this) }
    close() {}
  },
  fetch: (url, { method = 'GET', headers = {}, body } = {}) => new Promise((resolve) => {
    requests.push({
      call: `${method} ${String(url).replace('/api/v1', '')}`,
      token: headers['X-CSRF-Token'],
      background: headers['X-OraOS-Background'],
      body: body && JSON.parse(body),
      answer: (json, status = 200) => resolve(Response.json(json, { status })),
    })
  }),
  draw: (type, props) => {
    if (type === 'input' && props.type === 'search') searchInput = props
    if (type?.name === 'PowerDialog') powerStep = props.step
    if (type === 'dialog') {
      shown = props
      props.ref.current = element
    }
    return null
  },
})

const { act, createElement } = await import('react')
const { createRoot } = await import('react-dom/client')
const { api, checkSession, sessionEnd, setSession, setSessionHandler } = await import('../src/api/client.ts')
const { onEvent, startEvents, stopEvents } = await import('../src/lib/events.ts')
const { useDock } = await import('../src/lib/dock.ts')
const { setHomeIcon, useHomeIcons } = await import('../src/lib/homeIcons.ts')
const { WindowActive } = await import('../src/lib/windowActive.ts')
const { Modal } = await import('../src/components/ui.tsx')
const { useJob } = await import('../src/components/JobProgress.tsx')
const { usePlan } = await import('../src/components/ConfirmPlan.tsx')

const settle = () => new Promise((done) => setImmediate(done))
const failure = (code, message = code) => ({ error: { code, message } })
const who = (id, csrfToken) => ({ user: { id, name: 'k' + id, role: 'admin', lang: 'de' }, csrfToken })
// next nimmt die älteste offene Anfrage und prüft, dass es die erwartete ist.
async function next(call) {
  await act(settle)
  assert.equal(requests[0]?.call, call)
  return requests.shift()
}
const answer = async (call, json, status) => {
  const r = await next(call)
  await act(async () => {
    r.answer(json, status)
    await settle()
  })
  return r
}
async function mount(tree) {
  const root = createRoot(Object.assign(new EventTarget(), { nodeType: 1, nodeName: 'DIV', tagName: 'DIV', ownerDocument: document }))
  await act(async () => root.render(tree))
  return { render: (t) => act(async () => root.render(t)), unmount: () => act(async () => root.unmount()) }
}
async function hook(use) {
  const out = {}
  const Host = () => {
    out.now = use()
    return null
  }
  return Object.assign(out, await mount(createElement(Host)))
}

afterEach(() => {
  setSessionHandler(null)
  setSession(null)
  assert.deepEqual(requests.splice(0).map((r) => r.call), [])
})

test('App-Installation ohne Fehlertext enthält HTTP-Status und Handlungshinweis', async () => {
  setSession(who(1, 'a'))
  for (const status of [500, 502, 503, 504]) {
    const path = status % 2 ? '/apps' : '/apps/custom'
    const checked = assert.rejects(api.post(path, {}), err => {
      assert.match(err.message, new RegExp('HTTP ' + status))
      assert.match(err.message, /prüfe/i)
      assert.doesNotMatch(err.message, /Protokoll/i)
      return true
    })
    await answer('POST ' + path, {}, status)
    await checked
  }
})

test('Hintergrundabfragen und Eingaben unterscheiden sich beim Sitzungsabgleich', async () => {
  const account = who(1, 'a')
  setSession(account)
  const read = api.get('/system/stats')
  assert.equal((await answer('GET /system/stats', {})).background, '1')
  await read
  const passive = checkSession()
  assert.equal((await answer('GET /auth/session', account)).background, '1')
  await passive
  const active = checkSession(undefined, true)
  assert.equal((await answer('GET /auth/session', account)).background, undefined)
  await active
  const write = api.post('/plans', {})
  assert.equal((await answer('POST /plans', {})).background, undefined)
  await write
})

test('Enter in der Suche öffnet nur ein Ziel mit Suchbegriff, nie bei laufender Texteingabe', async () => {
  const { LauncherBar } = await import('../src/components/LauncherSearch.tsx')
  const opened = []
  const bar = (value) => createElement(LauncherBar, { value, onEnter: () => opened.push(value) })
  const view = await mount(bar(''))
  for (const [value, isComposing] of [['', false], [' … ', false], ['Apps', true], ['Updates', false]]) {
    await view.render(bar(value))
    searchInput.onKeyDown({ key: 'Enter', nativeEvent: { isComposing }, preventDefault() {} })
  }
  await view.unmount()
  assert.deepEqual(opened, ['Updates'])
})

test('Ein spätes 401 der alten Sitzung meldet die neue nicht ab', async () => {
  const seen = []
  setSessionHandler((s) => seen.push(s))
  setSession(who(1, 'a'))
  const ended = sessionEnd()
  const old = assert.rejects(api.get('/pools'))
  setSession(who(2, 'b'))
  assert.equal(ended.aborted, true)
  await answer('GET /pools', failure('unauthorized'), 401)
  await old
  assert.deepEqual(seen, [])

  const now = assert.rejects(api.get('/pools'))
  await answer('GET /pools', failure('unauthorized'), 401)
  await now
  assert.deepEqual(seen, [null])
})

test('Ein abgelehntes CSRF-Token wird für dasselbe Konto genau einmal erneuert', async () => {
  setSession(who(1, 'a'))
  const write = api.post('/plans', { x: 1 })
  assert.equal((await answer('POST /plans', failure('csrf_failed'), 403)).token, 'a')
  await answer('GET /auth/session', who(1, 'b'))
  assert.equal((await answer('POST /plans', { ok: true })).token, 'b')
  assert.deepEqual(await write, { ok: true })
})

test('Hat sich ein anderes Konto angemeldet, wird der Schreibzugriff nicht wiederholt', async () => {
  const seen = []
  setSessionHandler((s) => seen.push(s?.user.id))
  setSession(who(1, 'a'))
  const write = assert.rejects(api.del('/apps/x'), { code: 'csrf_failed' })
  await answer('DELETE /apps/x', failure('csrf_failed'), 403)
  await answer('GET /auth/session', who(2, 'b'))
  await write
  assert.deepEqual(seen, [2])
})

test('Bei einer neuen Rolle endet der alte Kontext, ohne einen Schreibzugriff zu wiederholen', async () => {
  const seen = []
  setSessionHandler((s) => {
    seen.push(s?.user.role)
    setSession(s)
  })
  setSession(who(1, 'a'))
  const ended = sessionEnd()
  const changed = who(1, 'b')
  changed.user.role = 'user'
  const write = assert.rejects(api.del('/apps/x'), { code: 'csrf_failed' })
  await answer('DELETE /apps/x', failure('csrf_failed'), 403)
  await answer('GET /auth/session', changed)
  assert.deepEqual(requests.map((r) => r.call), [])
  await write
  assert.deepEqual(seen, ['user'])
  assert.equal(ended.aborted, true)
})

test('Ein später Sitzungsabgleich überschreibt weder neuere Anmeldedaten noch das Token', async () => {
  const seen = []
  setSessionHandler((s) => seen.push(s))
  setSession(who(1, 'a'))
  const first = checkSession()
  const second = checkSession()
  const latest = checkSession()
  const stale = await next('GET /auth/session')
  const expired = await next('GET /auth/session')
  await answer('GET /auth/session', who(1, 'c'))
  assert.equal(await latest, true)
  expired.answer(failure('unauthorized'), 401)
  stale.answer(who(1, 'b'))
  await Promise.all([first, second])
  const write = api.post('/plans')
  assert.equal((await answer('POST /plans', {})).token, 'c')
  await write
  assert.deepEqual(seen, [])
})

test('Zwei parallele Token-Erneuerungen verwenden beide den neuesten gültigen Stand', async () => {
  setSession(who(1, 'a'))
  const first = checkSession()
  const second = checkSession()
  const older = await next('GET /auth/session')
  await answer('GET /auth/session', who(1, 'c'))
  older.answer(who(1, 'b'))
  assert.deepEqual(await Promise.all([first, second]), [true, true])
  const write = api.post('/plans')
  assert.equal((await answer('POST /plans', {})).token, 'c')
  await write
})

test('Ist der Server nicht erreichbar, bleibt die Sitzung bestehen', async () => {
  const seen = []
  setSessionHandler((s) => seen.push(s))
  setSession(who(1, 'a'))
  const check = checkSession()
  await answer('GET /auth/session', failure('internal'), 502)
  assert.equal(await check, false)
  assert.deepEqual(seen, [])
})

test('Meldungen einer ersetzten Verbindung kommen nicht mehr an', () => {
  const seen = []
  const off = onEvent(['job'], (m) => seen.push(m.data))
  startEvents()
  stopEvents()
  startEvents()
  const [old, now] = sockets
  old.onmessage({ data: '{"type":"job","data":"alt"}' })
  old.onclose()
  now.onmessage({ data: '{"type":"job","data":"neu"}' })
  assert.deepEqual([seen, sockets.length], [['neu'], 2])
  off()
  stopEvents()
})

test('Ein verschwundener Auftrag endet als Fehler statt ewig zu laufen', async () => {
  const job = await hook(() => useJob('j1'))
  await answer('GET /jobs/j1', failure('job_not_found', 'Auftrag nicht gefunden.'), 404)
  assert.deepEqual([job.now.state, job.now.error], ['failed', 'Auftrag nicht gefunden.'])
  await job.unmount()
})

test('Eine zweite Vorschau ersetzt die erste nicht', async () => {
  setSession(who(1, 'a'))
  const plan = await hook(usePlan)
  let first
  let second
  await act(async () => {
    first = plan.now.start('Pool löschen', { target: 'tank' })
    second = plan.now.start('Ordner löschen', { target: 'tank/a' })
  })
  assert.equal(await second, false)
  assert.deepEqual((await answer('POST /plans', { token: 't' })).body, { target: 'tank' })
  assert.equal(await first, true)
  assert.deepEqual([plan.now.title, plan.now.preview], ['Pool löschen', { token: 't' }])
  await plan.unmount()
})

test('Keine wartenden Schreibzugriffe nach dem Kontowechsel, auch bei ausstehendem CSRF-Token', async () => {
  setSession(null)
  const write = api.post('/plans', { x: 1 }).catch((e) => e)
  const pending = await next('GET /auth/csrf')
  setSession(who(2, 'b'))
  pending.answer({ csrfToken: 'a' })
  await settle()
  const sent = requests.splice(0)
  for (const r of sent) r.answer({})
  const outcome = await write
  assert.deepEqual(sent.map((r) => r.call), [])
  assert.equal(outcome.code, 'aborted')
})

test('Kachelbilder sind schon beim ersten Rendern des anderen Kontos leer', async () => {
  setSession(who(1, 'a'))
  const first = await hook(useHomeIcons)
  await answer('GET /home/icons', { icons: { x: 'privat' } })
  assert.deepEqual(first.now, { x: 'privat' })
  await first.unmount()
  setSession(who(2, 'b'))
  const second = await hook(useHomeIcons)
  const before = second.now
  await answer('GET /home/icons', { icons: {} })
  await second.unmount()
  assert.deepEqual(before, {})
})

test('Späte Kachelbilder der letzten Sitzung überschreiben die eigenen nicht', async () => {
  setSession(who(1, 'a'))
  const first = await hook(useHomeIcons)
  const old = await next('GET /home/icons')
  await first.unmount()
  setSession(who(2, 'b'))
  const second = await hook(useHomeIcons)
  await answer('GET /home/icons', { icons: { x: 'neu' } })
  await act(async () => { old.answer({ icons: { x: 'alt' } }); await settle() })
  await second.unmount()
  assert.deepEqual(second.now, { x: 'neu' })
})

test('Eine verspätete Abfrage setzt das neu gespeicherte Bild nicht zurück', async () => {
  setSession(who(1, 'a'))
  const tiles = await hook(useHomeIcons)
  const old = await next('GET /home/icons')
  const save = setHomeIcon('x', 'neu')
  await answer('PUT /home/icons', { icons: { x: 'neu' } })
  await save
  await act(async () => { old.answer({ icons: { x: 'alt' } }); await settle() })
  await tiles.unmount()
  assert.deepEqual(tiles.now, { x: 'neu' })
})

test('Eine wartende Dock-Änderung wird nicht für das nächste Konto abgeschickt', async () => {
  setSession(who(1, 'a'))
  const dock = await hook(() => useDock([]))
  await act(settle)
  requests.sort((a, b) => a.call.localeCompare(b.call))
  await answer('GET /home/dock', { custom: true, keys: ['sys:/files', 'sys:/apps'] })
  await answer('GET /home/icons', { icons: {} })
  await act(async () => dock.now.unpin('sys:/files'))
  await act(async () => dock.now.unpin('sys:/apps'))
  await dock.unmount()
  setSession(who(2, 'b'))
  await answer('PUT /home/dock', {})
  assert.deepEqual(requests.splice(0).map((r) => r.call), [])
})

test('Dock-Änderungen gehen nacheinander raus, die letzte gewinnt', async () => {
  setSession(who(1, 'a'))
  const dock = await hook(() => useDock([]))
  await act(settle)
  requests.sort((a, b) => a.call.localeCompare(b.call))
  await answer('GET /home/dock', { custom: true, keys: ['sys:/files', 'sys:/apps', 'sys:/storage'] })
  if (requests[0]) await answer('GET /home/icons', { icons: {} })
  await act(async () => dock.now.unpin('sys:/files'))
  await act(async () => dock.now.unpin('sys:/apps'))
  await act(settle)
  assert.equal(requests.length, 1)
  assert.deepEqual((await answer('PUT /home/dock', {})).body.keys, ['sys:/apps', 'sys:/storage'])
  await answer('GET /home/dock', { custom: true, keys: ['sys:/apps', 'sys:/storage'] })
  assert.deepEqual((await answer('PUT /home/dock', {})).body.keys, ['sys:/storage'])
  await answer('GET /home/dock', { custom: true, keys: ['sys:/storage'] })
  assert.deepEqual(dock.now.pinned.map((e) => e.key), ['sys:/storage'])
  await dock.unmount()
})

test('Die offene Ausschaltbestätigung wird nicht vom nächsten Konto übernommen', async () => {
  const { openPower, PowerHost } = await import('../src/components/Power.tsx')
  setSession(who(1, 'a'))
  const first = await mount(createElement(PowerHost))
  await act(async () => openPower('poweroff'))
  assert.equal(powerStep, 'poweroff')
  await first.unmount()
  setSession(who(2, 'b'))
  const second = await mount(createElement(PowerHost))
  await second.unmount()
  assert.equal(powerStep, null)
})

// Ein <dialog> wie im Browser: „close“ kommt erst nach dem Schließen.
function fakeDialog() {
  const d = {
    open: false,
    showModal: () => { d.open = true },
    close: () => {
      if (!d.open) return
      d.open = false
      queueMicrotask(() => shown.onClose({ target: d, currentTarget: d, stopPropagation() {} }))
    },
    querySelector: () => null,
    querySelectorAll: () => [],
  }
  element = d
  return d
}
async function dialog(start) {
  const d = fakeDialog()
  let closed = 0
  const tree = ({ active = true, ...props }) => createElement(WindowActive.Provider, { value: active }, createElement(Modal, { title: 'x', open: true, onClose: () => closed++, ...props }))
  const page = await mount(tree(start))
  return { d, closed: () => closed, set: (p) => page.render(tree(p)), unmount: page.unmount }
}

test('Ein Dialog verschwindet mit seinem Fenster und kommt wieder, ohne als geschlossen zu gelten', async () => {
  for (const closeDisabled of [false, true]) {
    const m = await dialog({ closeDisabled })
    assert.equal(m.d.open, true)
    await m.set({ closeDisabled, active: false })
    assert.deepEqual([m.d.open, m.closed()], [false, 0])
    await m.set({ closeDisabled })
    assert.deepEqual([m.d.open, m.closed()], [true, 0])
    await m.unmount()
  }
})

test('Schließt der Browser den Dialog selbst, folgt die Seite, außer eine Aktion läuft', async () => {
  const free = await dialog({})
  await act(async () => free.d.close())
  assert.deepEqual([free.d.open, free.closed()], [false, 1])
  await free.unmount()

  const locked = await dialog({ closeDisabled: true })
  await act(async () => locked.d.close())
  assert.deepEqual([locked.d.open, locked.closed()], [true, 0])
  await locked.unmount()
})
