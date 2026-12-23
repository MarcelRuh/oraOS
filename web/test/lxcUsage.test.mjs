// LXC-Verbrauch im Aufgabenmanager, im Verlauf und auf der Container-Karte.
// Die Seiten laufen mit echtem React; JSX bleibt ein einfacher Baum, der sich durchsuchen lässt.
import assert from 'node:assert/strict'
import { existsSync, readFileSync } from 'node:fs'
import { registerHooks } from 'node:module'
import { afterEach, beforeEach, mock, test } from 'node:test'
import ts from 'typescript'

const prefs = 'const t = (de) => de; export const usePrefs = () => ({ t, lang: "de" }); export const useT = () => t'
const compilerOptions = { target: ts.ScriptTarget.ESNext, module: ts.ModuleKind.ESNext, jsx: ts.JsxEmit.React, jsxFactory: 'draw', jsxFragmentFactory: 'draw' }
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

const requests = [] // offene Anfragen
const events = new EventTarget()
const document = Object.assign(new EventTarget(), { visibilityState: 'visible', activeElement: null, nodeType: 9, getElementById: () => null })
Object.assign(globalThis, {
  window: globalThis,
  document,
  addEventListener: events.addEventListener.bind(events),
  removeEventListener: events.removeEventListener.bind(events),
  dispatchEvent: events.dispatchEvent.bind(events),
  scrollTo: () => {},
  location: { protocol: 'https:', host: 'oraos.test', pathname: '/tasks', search: '' },
  history: { pushState: (_state, _title, to) => { location.pathname = to } },
  localStorage: { getItem: () => null, setItem: () => {} },
  HTMLIFrameElement: class {},
  IS_REACT_ACT_ENVIRONMENT: true,
  fetch: (url, { signal } = {}) => new Promise((resolve, reject) => {
    const entry = { path: String(url).replace('/api/v1', ''), answer: (body, status = 200) => resolve(Response.json(body, { status })) }
    requests.push(entry)
    signal?.addEventListener('abort', () => {
      requests.splice(requests.indexOf(entry), 1)
      reject(signal.reason)
    })
  }),
  draw: (type, props, ...children) => ({ type, props: props ?? {}, children: children.flat(Infinity).filter((child) => child != null) }),
})

const { act, createElement } = await import('react')
const { createRoot } = await import('react-dom/client')
const { navigate } = await import('../src/lib/router.tsx')
const { TasksPage } = await import('../src/pages/Tasks.tsx')
const { default: UsageHistory } = await import('../src/pages/UsageHistory.tsx')
const { measured } = await import('../src/pages/lxc/types.ts')
const { useLxc } = await import('../src/pages/lxc/useLxc.ts')

let tree
let unmount
async function mount(Page, props = {}) {
  const root = createRoot(Object.assign(new EventTarget(), { nodeType: 1, nodeName: 'DIV', tagName: 'DIV', ownerDocument: document }))
  unmount = () => act(async () => root.unmount())
  await act(async () => root.render(createElement(() => {
    tree = Page(props)
    return null
  })))
}

const all = (match, node = tree) => (node?.type ? [...(match(node) ? [node] : []), ...node.children.flatMap((child) => all(match, child))] : [])
const named = (name) => all((node) => (node.type.name ?? node.type) === name)
const text = (node) => (node?.type ? node.children.map(text).join('') : typeof node === 'string' || typeof node === 'number' ? String(node) : '')
const rows = () => named('li').map((li) => ({
  name: text(all((n) => n.type === 'p', li)[0]),
  status: text(all((n) => n.type === 'p', li)[1]),
  template: all((n) => n.type.name === 'LxcIcon', li)[0]?.props.template,
  values: all((n) => n.type === 'dd', li).map(text),
}))
const names = () => rows().map((row) => row.name)
const wait = (ms) => act(async () => mock.timers.tick(ms))
const open = async (tab) => {
  await act(async () => named('Tabs')[0].props.onChange(tab))
  await wait(0)
}
const sortBy = (value) => act(async () => named('Select')[0].props.onChange({ target: { value } }))
const show = (visibilityState) => act(async () => {
  document.visibilityState = visibilityState
  document.dispatchEvent(new Event('visibilitychange'))
})
const usagePaths = () => requests.map((r) => r.path).filter((path) => /usage|\/vms|processes|^\/lxc$/.test(path))
async function answer(path, body, status) {
  assert.deepEqual(usagePaths(), [path])
  const [request] = requests.splice(requests.findIndex((r) => r.path === path), 1)
  await act(async () => request.answer(body, status))
}

const MIB = 1024 ** 2
const items = [
  { name: 'web', template: 'debian', running: true, state: 'Running', cpuPercent: 12.5, memoryBytes: 200 * MIB, readBytes: 5 * MIB, writeBytes: 6 * MIB, rxBytes: 7 * MIB, txBytes: 90 * MIB },
  { name: 'neu', template: 'alpine', running: true, state: 'Running', cpuPending: true, memoryBytes: 50 * MIB, rxBytes: 80 * MIB, txBytes: MIB },
  { name: 'alt', template: 'custom-basis', running: false, state: 'Stopped' },
  { name: 'db', template: 'ubuntu', running: true, state: 'Running', cpuPercent: 150, memoryBytes: 900 * MIB, readBytes: 0, writeBytes: 0, rxBytes: 0, txBytes: 0 },
]

beforeEach(() => {
  mock.timers.enable({ apis: ['setTimeout', 'setInterval', 'Date'], now: 0 })
  document.visibilityState = 'visible'
  location.pathname = '/tasks'
})
afterEach(async () => {
  await unmount?.()
  unmount = undefined
  requests.length = 0
  mock.timers.reset()
})

test('Die Containerliste holt die zweite CPU-Messung nach drei Sekunden und kehrt zum normalen Takt zurück', async () => {
  await mount(() => useLxc(true, true))
  await answer('/lxc', { containers: [{ state: 'Running', cpuPending: true }] })
  await wait(2999)
  assert.deepEqual(usagePaths(), [])
  await wait(1)
  await answer('/lxc', { containers: [{ state: 'Running', cpu: 0 }] })
  await wait(7999)
  assert.deepEqual(usagePaths(), [])
  await wait(1)
  await answer('/lxc', { containers: [{ state: 'Running', cpu: 0 }] })
})

test('Der Reiter LXC folgt auf VMs und zeigt Zustand, Logo und alle sechs Werte', async () => {
  await mount(TasksPage)
  assert.deepEqual(named('Tabs')[0].props.tabs.map((x) => x.id), ['apps', 'vms', 'lxc', 'processes', 'history'])
  await open('lxc')
  await answer('/lxc/usage', { items })
  const [{ values, ...first }] = rows()
  assert.deepEqual(first, { name: 'db', status: 'Läuft', template: 'ubuntu' })
  assert.equal(values.length, 6)
  assert.ok(!values.includes('–'), 'gemessene Nullen sind keine fehlenden Werte')
  const byName = Object.fromEntries(rows().map((row) => [row.name, row]))
  assert.equal(byName.neu.values[0], '–')
  assert.notEqual(byName.neu.values[1], '–')
  assert.equal(byName.alt.status, 'Aus')
  assert.deepEqual(byName.alt.values, Array(6).fill('–'))
})

test('Sortieren und Suchen: fehlende Werte bleiben unten, Netzwerk bleibt zwischen Apps und LXC gewählt', async () => {
  await mount(TasksPage)
  await open('lxc')
  await answer('/lxc/usage', { items })
  assert.deepEqual(names(), ['db', 'web', 'alt', 'neu'])
  await act(async () => all((n) => n.props.icon === 'up')[0].props.onClick())
  assert.deepEqual(names(), ['web', 'db', 'alt', 'neu'])
  await sortBy('rxBytes')
  assert.deepEqual(names(), ['neu', 'web', 'db', 'alt'])
  await act(async () => named('Input')[0].props.onChange({ target: { value: ' WE ' } }))
  assert.deepEqual(names(), ['web'])
  await open('apps')
  assert.equal(named('Select')[0].props.value, 'rxBytes')
  await open('lxc')
  assert.equal(named('Select')[0].props.value, 'rxBytes')
  await open('vms')
  assert.equal(named('Select')[0].props.value, 'cpuPercent')
})

test('Abgefragt wird nur im offenen Reiter, im Takt der VMs und nicht im Hintergrund', async () => {
  await mount(TasksPage)
  await open('lxc')
  await answer('/lxc/usage', { items })
  await wait(3999)
  assert.deepEqual(usagePaths(), [])
  await wait(1)
  await answer('/lxc/usage', { items })
  await show('hidden')
  await wait(60_000)
  assert.deepEqual(usagePaths(), [])
  await show('visible')
  await wait(0)
  await answer('/lxc/usage', { items })
  await act(async () => navigate('/'))
  await wait(60_000)
  assert.deepEqual(usagePaths(), [])
  await act(async () => navigate('/tasks'))
  await wait(0)
  await answer('/lxc/usage', { items })
  await open('vms')
  await answer('/vms', { items: [] })
  await wait(4000)
  assert.deepEqual(usagePaths(), ['/vms'])
})

test('Ein Fehler lässt sich sofort neu versuchen, ohne Container steht „Keine Einträge“', async () => {
  await mount(TasksPage)
  await open('lxc')
  await answer('/lxc/usage', { error: { code: 'lxc_failed', message: 'LXC antwortet nicht.' } }, 503)
  assert.equal(named('Alert')[0].props.title, 'Verbrauch nicht abrufbar')
  await act(async () => named('Button').find((b) => text(b) === 'Erneut versuchen').props.onClick())
  await wait(0)
  await answer('/lxc/usage', { items: [] })
  assert.deepEqual([named('Alert').length, named('Empty')[0].props.title], [0, 'Keine Einträge'])
})

test('Der Verlauf benennt App, VM und LXC und fragt den Container ab', async () => {
  await mount(UsageHistory, { active: true })
  const sources = [['host', 'host'], ['app:web', 'Web'], ['vm:1', 'Büro'], ['lxc:web', 'web']].map(([id, name]) => ({ id, name }))
  await act(async () => requests.pop().answer({ from: 0, until: 300, interval: 300, points: [], sources }))
  assert.deepEqual(all((n) => n.type === 'option').map(text).slice(-4), ['Gesamtes Gerät', 'App · Web', 'VM · Büro', 'LXC · web'])
  await act(async () => named('Select')[1].props.onChange({ target: { value: 'lxc:web' } }))
  assert.equal(requests.at(-1).path, '/system/history?days=1&source=lxc%3Aweb')
})

test('Die Container-Karte unterscheidet gemessene Null und fehlenden Messwert', () => {
  assert.deepEqual(measured({ cpu: 0, ram: 0 }), { cpu: 0, ram: 0 })
  assert.deepEqual(measured({ cpu: 0, ram: 5, cpuPending: true }), { cpu: undefined, ram: 5 })
  assert.deepEqual(measured({ cpu: 0, ram: 0, cpuUnavailable: true, ramUnavailable: true }), { cpu: undefined, ram: undefined })
})
