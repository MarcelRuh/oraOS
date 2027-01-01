// Prüft die Hooks mit echtem React und dem echten Ereignis-Kanal. Statt eines
// Browsers reichen ein paar Attrappen, weil die Komponenten nichts zeichnen.
import assert from 'node:assert/strict'
import { registerHooks } from 'node:module'
import { mock, test } from 'node:test'

// Vite löst Importe ohne Endung auf, Node nicht.
registerHooks({
  resolve: (name, context, next) => next(name.startsWith('.') && context.parentURL?.split('?')[0].endsWith('.ts') ? `${name}.ts` : name, context),
})

let socket
const watchers = new Set()
const document = Object.assign(new EventTarget(), { visibilityState: 'visible', activeElement: null, nodeType: 9 })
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
  location: { protocol: 'https:', host: 'oraos.test' },
  HTMLIFrameElement: class {},
  IS_REACT_ACT_ENVIRONMENT: true,
  WebSocket: class {
    constructor() { socket = this }
    close() {}
  },
})
let answer
globalThis.fetch = () => new Promise((resolve) => { answer = (s) => resolve(Response.json(s)) })

const { act, createElement } = await import('react')
const { createRoot } = await import('react-dom/client')
const { startEvents } = await import('../src/lib/events.ts')
const { HISTORY, health, memory, setEnergy, useLiveHealth, useLiveStats } = await import('../src/lib/liveStats.ts')
const { useNow } = await import('../src/lib/useNow.ts')

const stats = (cpuPercent, more) => ({ cpuPercent, memTotalBytes: 100, memUsedBytes: 10, temps: [], net: [], ...more })
const receive = (s) => act(async () => socket.onmessage({ data: JSON.stringify({ type: 'stats', data: s }) }))
const show = (visibilityState) => act(async () => {
  document.visibilityState = visibilityState
  document.dispatchEvent(new Event('visibilitychange'))
})

// mount sammelt, was der Hook bei jedem Rendern liefert.
async function mount(hook, arg) {
  const seen = []
  const Probe = ({ value }) => {
    seen.push(hook(value))
    return null
  }
  const root = createRoot(Object.assign(new EventTarget(), { nodeType: 1, nodeName: 'DIV', tagName: 'DIV', ownerDocument: document }))
  const render = (value) => act(async () => root.render(createElement(Probe, { value })))
  await render(arg)
  return { seen, render, unmount: () => act(async () => root.unmount()) }
}

startEvents()

test('Ohne Messwerte gibt es keinen Zustand, der erste Stand kommt per API', async () => {
  const state = await mount(useLiveHealth, [{ name: 'tank', health: 'DEGRADED' }])
  assert.deepEqual(state.seen, [undefined])
  await act(async () => answer(stats(5)))
  assert.deepEqual(state.seen.slice(1), [{ level: 'warn', reason: 'pool', pool: 'tank' }])
  await state.unmount()
})

test('Versteckt wird nicht gerendert, bei der Rückkehr einmal mit vollem Verlauf', async () => {
  const live = await mount(useLiveStats)
  await receive(stats(7))
  assert.equal(live.seen.length, 2)
  await show('hidden')
  for (let i = 1; i <= HISTORY + 5; i++) await receive(stats(i))
  assert.equal(live.seen.length, 2)
  await show('visible')
  assert.equal(live.seen.length, 3)
  const { s, hist } = live.seen.at(-1)
  assert.equal(s.cpuPercent, HISTORY + 5)
  assert.deepEqual(hist.map((x) => x.cpu), Array.from({ length: HISTORY }, (_, i) => i + 6))
  // ohne neue Messung bleibt die Rückkehr folgenlos
  await show('hidden')
  await show('visible')
  assert.equal(live.seen.length, 3)
  await receive(stats(8))
  assert.equal(live.seen.length, 4)
  await live.unmount()
})

test('Verdeckte Fenster setzen die Anzeige aus, Warnungen und Verlauf bleiben aktuell', async () => {
  const bar = await mount(useLiveHealth)
  const panel = await mount((active) => useLiveStats(undefined, active), true)
  await receive(stats(10))
  await panel.render(false)
  const before = panel.seen.length
  await receive(stats(20))
  await receive(stats(30, { temps: [{ celsius: 85 }] }))
  assert.equal(panel.seen.length, before)
  assert.deepEqual(bar.seen.at(-1), { level: 'warn', reason: 'temp' })
  await panel.render(true)
  assert.equal(panel.seen.length, before + 1)
  assert.deepEqual(panel.seen.at(-1).hist.slice(-3).map((x) => x.cpu), [10, 20, 30])
  await receive(stats(15))
  assert.equal(panel.seen.at(-1).s.cpuPercent, 15)
  await panel.unmount()
  await bar.unmount()
})

test('Home bündelt nur im Leerlauf, bewahrt den Verlauf und zeigt Warnungen sofort', async (t) => {
  t.mock.timers.enable({ apis: ['Date'], now: 1 })
  const home = await mount(() => useLiveStats(undefined, true, 'home'))
  const network = await mount(() => useLiveStats(undefined, true, 'home'))
  const tasks = await mount(useLiveStats)
  try {
    const cpu = () => home.seen.at(-1).s.cpuPercent
    const input = (type) => act(async () => document.dispatchEvent(new Event(type)))
    await receive(stats(8))
    t.mock.timers.tick(30_000)
    for (let n = 9; n <= 12; n++) await receive(stats(n))
    assert.equal(cpu(), 8)
    assert.equal(network.seen.at(-1).s.cpuPercent, 8)
    assert.equal(tasks.seen.at(-1).s.cpuPercent, 12)
    await receive(stats(13))
    assert.deepEqual(home.seen.at(-1).hist.slice(-5).map((x) => x.cpu), [9, 10, 11, 12, 13])
    assert.equal(network.seen.at(-1).s.cpuPercent, 13)
    await receive(stats(14, { memUsedBytes: 92 }))
    assert.deepEqual(home.seen.at(-1).health, { level: 'warn', reason: 'mem' })
    await receive(stats(15, { temps: [{ celsius: 81 }] }))
    assert.deepEqual(home.seen.at(-1).health, { level: 'warn', reason: 'temp' })
    await receive(stats(16))
    assert.equal(home.seen.at(-1).health.level, 'ok')
    await receive(stats(17))
    assert.equal(cpu(), 16)
    await input('pointermove')
    assert.equal(cpu(), 17)
    await receive(stats(18))
    assert.equal(cpu(), 18)
    t.mock.timers.tick(31_000)
    await receive(stats(19))
    assert.equal(cpu(), 18)
    await input('keydown')
    assert.equal(cpu(), 19)
    t.mock.timers.tick(31_000)
    await show('hidden')
    await receive(stats(20))
    await input('pointerdown')
    assert.equal(cpu(), 19)
    await show('visible')
    assert.equal(cpu(), 20)
    await receive(stats(21))
    assert.equal(cpu(), 21)
  } finally {
    await home.unmount()
    await network.unmount()
    await tasks.unmount()
  }
  assert.equal(watchers.size, 0)
})

test('Der Zustand rendert nur bei einer Änderung', async () => {
  const state = await mount(useLiveHealth)
  const last = () => state.seen.at(-1)
  await receive(stats(10))
  assert.deepEqual(last(), { level: 'ok' })
  const start = state.seen.length
  const changes = () => state.seen.slice(start)
  for (const cpu of [20, 30]) await receive(stats(cpu))
  assert.deepEqual(changes(), [])
  await receive(stats(10, { memUsedBytes: 92 }))
  await receive(stats(12, { memUsedBytes: 93 }))
  assert.deepEqual(changes(), [{ level: 'warn', reason: 'mem' }])
  // gleiche Stufe, anderer Grund
  await receive(stats(10, { temps: [{ celsius: 85 }] }))
  assert.deepEqual(changes().slice(1), [{ level: 'warn', reason: 'temp' }])

  await show('hidden')
  await receive(stats(10, { temps: [{ celsius: 95 }] }))
  assert.equal(changes().length, 2)
  await show('visible')
  assert.deepEqual(changes().slice(2), [{ level: 'crit', reason: 'temp' }])
  // versteckt gekommen und gegangen: nichts zu tun
  await show('hidden')
  await receive(stats(10))
  await receive(stats(10, { temps: [{ celsius: 95 }] }))
  await show('visible')
  assert.equal(changes().length, 3)

  await receive(stats(10))
  assert.deepEqual(last(), { level: 'ok' })
  await state.render([{ name: 'tank', health: 'FAULTED' }])
  assert.deepEqual(last(), { level: 'crit', reason: 'pool', pool: 'tank' })
  const before = last()
  await state.render([{ name: 'tank', health: 'FAULTED' }])
  assert.equal(last(), before)
  await state.render([{ name: 'tank', health: 'ONLINE' }])
  assert.deepEqual(last(), { level: 'ok' })
  await state.unmount()
})

test('Mit der letzten Komponente enden Messung und Beobachtung', async () => {
  assert.equal(watchers.size, 0)
  const live = await mount(useLiveStats)
  const state = await mount(useLiveHealth)
  await receive(stats(14))
  assert.equal(watchers.size, 1)
  await live.unmount()
  assert.equal(watchers.size, 1)
  await state.unmount()
  assert.equal(watchers.size, 0)
  await receive(stats(99))
  const again = await mount(useLiveStats)
  assert.equal(again.seen[0].s.cpuPercent, 14)
  await again.unmount()
})

test('Sparsam bündelt trotz Bewegung und Echtzeit zeichnet auch im Leerlauf', async (t) => {
  t.mock.timers.enable({ apis: ['Date'], now: 1 })
  const panel = await mount(() => useLiveStats(undefined, true, 'home'))
  const cpu = () => panel.seen.at(-1).s.cpuPercent
  try {
    await receive(stats(10))
    await act(async () => setEnergy('eco'))
    for (let i = 11; i < 20; i++) await receive(stats(i))
    await act(async () => document.dispatchEvent(new Event('pointermove')))
    assert.equal(cpu(), 10)
    await receive(stats(20))
    assert.equal(cpu(), 20)
    await receive(stats(21, { memUsedBytes: 92 }))
    assert.equal(cpu(), 21)
    await act(async () => setEnergy('live'))
    t.mock.timers.tick(60_000)
    await receive(stats(22))
    await receive(stats(23))
    assert.equal(cpu(), 23)
  } finally {
    await panel.unmount()
    setEnergy('balanced')
  }
})

test('Die Uhr steht im versteckten Tab und stimmt sofort bei der Rückkehr', async () => {
  mock.timers.enable({ apis: ['setTimeout', 'Date'], now: Date.parse('2026-01-01T12:00:10Z') })
  try {
    const wait = (ms) => act(async () => mock.timers.tick(ms))
    const clock = await mount(useNow)
    const times = () => clock.seen.map((d) => d.toISOString().slice(11, 19))
    await wait(50_030)
    assert.deepEqual(times(), ['12:00:10', '12:01:00'])
    await show('hidden')
    await wait(150_000)
    assert.equal(clock.seen.length, 2)
    await show('visible')
    assert.deepEqual(times().slice(2), ['12:03:30'])
    await wait(30_000)
    assert.deepEqual(times().slice(3), ['12:04:00'])
    await clock.unmount()
    assert.equal(watchers.size, 0)
    await wait(120_000)
    assert.equal(clock.seen.length, 4)

    // versteckt geöffnet: kein Takt bis zur ersten Anzeige
    document.visibilityState = 'hidden'
    const hidden = await mount(useNow)
    await wait(120_000)
    assert.equal(hidden.seen.length, 1)
    await show('visible')
    assert.equal(hidden.seen.length, 2)
    await hidden.unmount()
  } finally {
    mock.timers.reset()
  }
})

test('Der ZFS-Cache ist ein Teil des belegten Speichers und ändert weder Verfügbares noch Warnungen', () => {
  const at = (memUsedBytes, zfsArcBytes) => stats(1, { memTotalBytes: 1000, memUsedBytes, zfsArcBytes })
  assert.deepEqual(memory(at(700, 300)), { total: 1000, used: 700, available: 300, arc: { size: 300, max: undefined, hit: undefined, note: undefined }, level: 'ok' })
  assert.deepEqual(memory(at(700)), { total: 1000, used: 700, available: 300, arc: undefined, level: 'ok' })
  assert.equal(memory(at(700, 700)).arc.size, 700)
  // Kein ZFS, kaum genutzt oder unpassend (etwa der Cache des Hosts in einem Container): nicht zeigen.
  for (const arc of [0, -5, 9, 701]) assert.equal(memory(at(700, arc)).arc, undefined, String(arc))
  for (const [used, level] of [[899, 'ok'], [900, 'warn'], [950, 'crit']]) {
    assert.equal(memory(at(used, 500)).level, level)
    assert.deepEqual(health(at(used, 500), []), health(at(used), []))
  }
  assert.equal(memory(at(1200)).available, 0)
  assert.deepEqual(memory(stats(1, { memTotalBytes: 0, memUsedBytes: 5, zfsArcBytes: 5 })), { total: 0, used: 0, available: 0, arc: undefined, level: 'ok' })
})

test('Grenze und Anteil des ZFS-Caches gelten nur, wenn sie plausibel sind', () => {
  const arc = (more, total = 1000) => memory(stats(1, { memTotalBytes: total, memUsedBytes: total * 0.7, zfsArcBytes: 300, ...more })).arc
  for (const [value, max] of [[undefined, undefined], [0, undefined], [1, 1], [1000, 1000], [1001, undefined]]) assert.equal(arc({ zfsArcMaxBytes: value }).max, max, `max ${value}`)
  for (const [value, hit] of [[undefined, undefined], [null, undefined], [-1, undefined], [0, 0], [100, 100], [100.1, undefined]]) assert.equal(arc({ zfsArcHitPercent: value }).hit, hit, `hit ${value}`)

  // Knapp über der Grenze pendelt der Cache im normalen Betrieb.
  for (const [size, note] of [[299, undefined], [306, undefined], [307, 'over']]) assert.equal(arc({ zfsArcBytes: size, zfsArcMaxBytes: 300 }).note, note, String(size))

  // Auf großen Systemen zählt der Cache ab 64 MB statt ab 1 %.
  const big = (zfsArcBytes, zfsArcMaxBytes) => arc({ zfsArcBytes, zfsArcMaxBytes }, 64e9)
  assert.equal(big(64e6 - 1), undefined)
  assert.deepEqual(big(64e6), { size: 64e6, max: undefined, hit: undefined, note: undefined })
  assert.equal(big(64e6, 8e9).note, 'small')
  assert.equal(big(640e6, 8e9).note, undefined)
  // Klein, weil die Grenze klein ist: Er wächst nicht mehr, also auch kein Hinweis darauf.
  assert.equal(big(500e6, 512e6).note, undefined)
})

test('Grenze und Anteil des ZFS-Caches lösen nie eine Warnung aus', () => {
  const s = stats(1, { memTotalBytes: 1000, memUsedBytes: 700, zfsArcBytes: 600, zfsArcMaxBytes: 300, zfsArcHitPercent: 0 })
  assert.equal(memory(s).level, 'ok')
  assert.deepEqual(health(s, []), { level: 'ok' })
})

test('Späte Antwort beim Seitenstart hebt die Offline-Meldung nicht auf', async () => {
  // Eigener Store ohne Messungen aus den vorigen Tests.
  const fresh = await import('../src/lib/liveStats.ts?startup')
  const home = await mount(fresh.useLiveStats)
  mock.timers.enable({ apis: ['setTimeout'] })
  try {
    await act(async () => socket.onclose())
    await act(async () => answer(stats(2)))
    assert.equal(home.seen.at(-1).offline, true)
  } finally {
    await act(async () => mock.timers.tick(1000))
    await act(async () => socket.onopen())
    mock.timers.reset()
    await home.unmount()
  }
})

for (const energy of ['balanced', 'eco']) test(`Ohne Verbindung gilt der letzte Stand sofort als veraltet, bis neue Werte kommen (${energy})`, async () => {
  setEnergy(energy)
  const home = await mount((active) => useLiveStats(undefined, active, 'home'), true)
  const bar = await mount(useLiveHealth)
  await receive(stats(12))
  assert.equal(home.seen.at(-1).offline, false)
  const drawn = home.seen.length
  mock.timers.enable({ apis: ['setTimeout'] })
  try {
    // Jeder erfolglose Versuch meldet sich erneut, gezeichnet wird nur einmal.
    await act(async () => socket.onclose())
    await act(async () => mock.timers.tick(1000))
    await act(async () => socket.onclose())
    assert.equal(home.seen.length, drawn + 1)
    assert.deepEqual([home.seen.at(-1).offline, home.seen.at(-1).s.cpuPercent], [true, 12])
    await act(async () => mock.timers.tick(2000))
    await act(async () => socket.onopen())
    assert.equal(home.seen.at(-1).offline, true)
    assert.equal(bar.seen.at(-1), undefined)
    await receive(stats(13))
    assert.deepEqual(bar.seen.at(-1), { level: 'ok' })
    assert.deepEqual([home.seen.at(-1).offline, home.seen.at(-1).s.cpuPercent], [false, 13])
  } finally {
    mock.timers.reset()
    setEnergy('balanced')
    await bar.unmount()
    await home.unmount()
  }
})
