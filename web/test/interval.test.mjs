// Prüft den Takt der Abfragen mit echtem React, auch in der VM-Seite und bei
// laufenden Aufträgen. Gezeichnet wird nichts: JSX merkt sich nur die Angaben.
import assert from 'node:assert/strict'
import { existsSync, readFileSync } from 'node:fs'
import { registerHooks } from 'node:module'
import { afterEach, beforeEach, mock, test } from 'node:test'
import ts from 'typescript'

const prefs = 'export const usePrefs = () => ({ t: (de) => de, lang: "de" }); export const useT = () => usePrefs().t'
const compilerOptions = { target: ts.ScriptTarget.ESNext, module: ts.ModuleKind.ESNext, jsx: ts.JsxEmit.React, jsxFactory: 'draw', jsxFragmentFactory: 'draw' }

// Vite löst Importe ohne Endung auf und übersetzt JSX, Node nicht.
registerHooks({
  resolve(name, context, next) {
    if (!name.startsWith('.') || !/\.tsx?$/.test(context.parentURL ?? '')) return next(name, context)
    if (name.endsWith('.svg')) return { url: 'data:text/javascript,export default ""', shortCircuit: true }
    return next(name + (existsSync(new URL(name + '.ts', context.parentURL)) ? '.ts' : '.tsx'), context)
  },
  load(url, context, next) {
    if (!url.endsWith('.tsx')) return next(url, context)
    const source = url.endsWith('/lib/prefs.tsx') ? prefs : ts.transpileModule(readFileSync(new URL(url), 'utf8'), { compilerOptions }).outputText
    return { format: 'module', source, shortCircuit: true }
  },
})

const drawn = new Map() // zuletzt gezeichnete Angaben je Komponente
const requests = [] // offene Anfragen
const timers = new Set()
const watchers = new Set()
const events = new EventTarget()
let socket
const document = Object.assign(new EventTarget(), { visibilityState: 'visible', activeElement: null, nodeType: 9, getElementById: () => null })
const { addEventListener, removeEventListener } = document
document.addEventListener = (type, fn, options) => {
  if (type === 'visibilitychange') watchers.add(fn)
  addEventListener.call(document, type, fn, options)
}
document.removeEventListener = (type, fn, options) => {
  if (type === 'visibilitychange') watchers.delete(fn)
  removeEventListener.call(document, type, fn, options)
}
Object.assign(globalThis, {
  window: globalThis,
  document,
  addEventListener: events.addEventListener.bind(events),
  removeEventListener: events.removeEventListener.bind(events),
  dispatchEvent: events.dispatchEvent.bind(events),
  scrollTo: () => {},
  location: { protocol: 'https:', host: 'oraos.test', pathname: '/vms', search: '' },
  history: { pushState: (_state, _title, to) => { location.pathname = to } },
  HTMLIFrameElement: class {},
  IS_REACT_ACT_ENVIRONMENT: true,
  WebSocket: class {
    constructor() { socket = this }
    close() {}
  },
  fetch: (url, { method = 'GET', signal } = {}) => new Promise((resolve, reject) => {
    if (url.endsWith('/auth/csrf')) return resolve(Response.json({ csrfToken: 'x' }))
    const entry = { call: `${method} ${String(url).replace('/api/v1', '')}`, answer: (body) => resolve(Response.json(body)) }
    requests.push(entry)
    signal?.addEventListener('abort', () => reject(signal.reason))
  }),
  draw: (type, props) => {
    if (type?.name) drawn.set(type.name, props)
    return null
  },
})

const { act, createElement } = await import('react')
const { createRoot } = await import('react-dom/client')
const { startEvents } = await import('../src/lib/events.ts')
const { useInterval } = await import('../src/lib/useApi.ts')
const { navigate } = await import('../src/lib/router.tsx')
const { RunningJobs } = await import('../src/components/JobProgress.tsx')
const { VmsPage } = await import('../src/pages/Vms.tsx')
startEvents()

const wait = (ms) => act(async () => mock.timers.tick(ms))
const go = (path) => act(async () => navigate(path))
const show = (visibilityState) => act(async () => {
  document.visibilityState = visibilityState
  document.dispatchEvent(new Event('visibilitychange'))
})
// answer beantwortet genau die erwarteten offenen Anfragen.
const answer = (call, body) => act(async () => {
  assert.deepEqual(requests.map((r) => r.call), [call])
  requests.pop().answer(body)
})

async function mount(Page, props) {
  const root = createRoot(Object.assign(new EventTarget(), { nodeType: 1, nodeName: 'DIV', tagName: 'DIV', ownerDocument: document }))
  const render = (next) => act(async () => root.render(createElement(Page, next)))
  await render(props)
  return { render, unmount: () => act(async () => root.unmount()) }
}

async function ticker(ms, active) {
  const calls = []
  const Ticker = (p) => {
    useInterval(() => calls.push(p.name ?? Date.now()), p.ms, p.active)
    return null
  }
  return { calls, ...(await mount(Ticker, { ms, active })) }
}

beforeEach(() => {
  mock.timers.enable({ apis: ['setTimeout', 'setInterval', 'Date'], now: 0 })
  for (const [start, stop] of [['setTimeout', 'clearTimeout'], ['setInterval', 'clearInterval']]) {
    const [set, clear] = [globalThis[start], globalThis[stop]]
    globalThis[start] = (fn, ms) => {
      const id = set(() => {
        if (start === 'setTimeout') timers.delete(id)
        fn()
      }, ms)
      timers.add(id)
      return id
    }
    globalThis[stop] = (id) => {
      timers.delete(id)
      clear(id)
    }
  }
  document.visibilityState = 'visible'
  location.pathname = '/vms'
  drawn.clear()
})

afterEach(() => {
  mock.timers.reset()
  assert.deepEqual([requests.splice(0).length, timers.size, watchers.size], [0, 0, 0])
})

test('Versteckt läuft kein Timer, bei der Rückkehr folgt genau ein Aufruf', async () => {
  const { calls, unmount } = await ticker(1000)
  await wait(1000)
  await wait(1000)
  assert.deepEqual(calls, [1000, 2000])
  await show('hidden')
  assert.equal(timers.size, 0)
  await wait(10_500)
  assert.equal(calls.length, 2)
  await show('visible')
  await show('visible')
  await wait(0)
  assert.deepEqual(calls.slice(2), [12_500])
  await wait(999)
  assert.equal(calls.length, 3)
  await wait(1)
  assert.deepEqual(calls.slice(3), [13_500])
  assert.equal(timers.size, 1)
  await unmount()
})

test('Kurze Wechsel verschieben den Takt nicht und lösen nichts aus', async () => {
  const { calls, unmount } = await ticker(1000)
  for (let i = 0; i < 4; i++) {
    await wait(100)
    await show('hidden')
    await wait(100)
    await show('visible')
  }
  await wait(199)
  assert.deepEqual(calls, [])
  await wait(1)
  assert.deepEqual(calls, [1000])
  await unmount()
})

test('active hält den Takt an, danach läuft die neueste Funktion', async () => {
  const { calls, render, unmount } = await ticker(1000, false)
  assert.deepEqual([timers.size, watchers.size], [0, 0])
  await wait(5000)
  await show('hidden')
  await render({ ms: 1000, active: true, name: 'versteckt' })
  await wait(5000)
  assert.deepEqual([calls.length, timers.size], [0, 0])
  await render({ ms: 1000, active: true, name: 'neu' })
  await show('visible')
  await wait(0)
  assert.deepEqual(calls, ['neu'])
  await render({ ms: 1000, active: false, name: 'aus' })
  await wait(5000)
  assert.deepEqual([calls.length, timers.size], [1, 0])
  await unmount()
})

test('Ein neuer Takt beginnt von vorn, auch in der Pause', async () => {
  const { calls, render, unmount } = await ticker(8000)
  await wait(5000)
  await render({ ms: 2000 })
  await wait(1999)
  assert.deepEqual(calls, [])
  await wait(1)
  assert.deepEqual(calls, [7000])
  await show('hidden')
  await wait(3000)
  await render({ ms: 8000 })
  await wait(1000)
  await show('visible')
  await wait(6999)
  assert.equal(calls.length, 1)
  await wait(1)
  assert.deepEqual(calls.slice(1), [18_000])
  await unmount()
})

test('Eine zurückgestellte Uhr verlängert die Wartezeit höchstens auf einen Takt', async () => {
  const { calls, unmount } = await ticker(1000)
  await wait(100_000)
  await show('hidden')
  mock.timers.setTime(5000)
  calls.length = 0
  await show('visible')
  await wait(1000)
  assert.deepEqual(calls, [6000])
  await unmount()
})

test('Aufträge: versteckt nur Ereignisse, bei der Rückkehr eine Abfrage, ohne Auftrag keine', async () => {
  const jobs = await mount(RunningJobs, { prefix: 'pool.' })
  const job = (state) => ({ id: 'a', kind: 'pool.create', state, progress: 0.5, message: state })
  const receive = (data) => act(async () => socket.onmessage({ data: JSON.stringify({ type: 'job', data }) }))
  await answer('GET /jobs?limit=20&includeActive=true', { jobs: [job('running')] })
  await wait(3000)
  await answer('GET /jobs?limit=20&includeActive=true', { jobs: [job('running')] })
  await show('hidden')
  await receive({ ...job('running'), message: 'weiter' })
  assert.equal(drawn.get('Alert').title, 'weiter')
  await wait(60_000)
  assert.equal(requests.length, 0)
  await show('visible')
  await wait(0)
  await answer('GET /jobs?limit=20&includeActive=true', { jobs: [job('succeeded')] })
  assert.equal(timers.size, 0)
  await wait(60_000)
  assert.equal(requests.length, 0)
  await receive(job('running'))
  await wait(0)
  await answer('GET /jobs?limit=20&includeActive=true', { jobs: [job('running')] })
  assert.equal(timers.size, 1)
  await receive(job('succeeded'))
  assert.equal(timers.size, 0)
  await jobs.unmount()
})

const vms = (state) => ({ available: true, kvm: true, maxCpus: 4, maxMemoryMiB: 4096, freeBytes: 0, items: [{ id: 'a', name: 'Test', state }] })
const card = () => drawn.get('VmCard')
// Mit der echten Seite, aber ohne Reste vom vorigen Rendern.
const Page = () => {
  drawn.clear()
  return VmsPage()
}

test('Die minimierte VM-Seite fragt nicht ab und ist beim Öffnen sofort aktuell', async () => {
  const page = await mount(Page)
  await answer('GET /vms', vms('stopped'))
  await wait(8000)
  await answer('GET /vms', vms('starting'))
  await go('/tasks')
  await wait(60_000)
  assert.equal(requests.length, 0)
  await go('/vms/')
  await wait(0)
  await answer('GET /vms', vms('starting'))
  assert.equal(card().vm.state, 'starting')
  // Übergänge laufen im schnellen Takt weiter, danach wieder langsam
  await wait(2000)
  await answer('GET /vms', vms('running'))
  await wait(7999)
  assert.equal(requests.length, 0)
  await wait(1)
  await answer('GET /vms', vms('running'))
  await page.unmount()
})

test('Eine laufende Aktion endet auch minimiert mit dem neuen Zustand', async () => {
  const page = await mount(Page)
  await answer('GET /vms', vms('stopped'))
  await act(async () => card().onRun('start'))
  assert.equal(card().pending, 'start')
  await go('/')
  await wait(60_000)
  await answer('POST /vms/a/action', {})
  await answer('GET /vms', vms('starting'))
  assert.deepEqual([card().vm.state, card().pending], ['starting', undefined])
  await wait(60_000)
  assert.equal(requests.length, 0)
  await go('/vms')
  await wait(0)
  await answer('GET /vms', vms('running'))
  assert.equal(card().vm.state, 'running')
  await page.unmount()
})

test('Die offene Konsole bekommt den Zustand auch über der minimierten Seite', async () => {
  const page = await mount(Page)
  await answer('GET /vms', vms('running'))
  await act(async () => card().onConsole())
  await go('/')
  await wait(8000)
  await answer('GET /vms', vms('stopped'))
  const { vm, onClose } = drawn.get('VmConsole')
  assert.equal(vm.state, 'stopped')
  await act(async () => onClose())
  await answer('GET /vms', vms('stopped'))
  await wait(60_000)
  assert.equal(requests.length, 0)
  await page.unmount()
})
