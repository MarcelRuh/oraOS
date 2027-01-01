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
    if (/\.(svg|webp|png|css)$/.test(name)) return { url: 'data:text/javascript,export default ""', shortCircuit: true }
    return next(name + (existsSync(new URL(name + '.ts', context.parentURL)) ? '.ts' : '.tsx'), context)
  },
  load(url, context, next) {
    if (!url.endsWith('.tsx')) return next(url, context)
    const source = url.endsWith('/lib/prefs.tsx') ? prefs : ts.transpileModule(readFileSync(new URL(url), 'utf8'), { compilerOptions }).outputText
    return { format: 'module', source, shortCircuit: true }
  },
})

const drawn = new Map() // zuletzt gezeichnete Angaben je Komponente
const kinds = new Map() // gezeichnete Komponenten, um auch nicht exportierte einzeln zu prüfen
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
  matchMedia: () => ({ matches: true }),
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
    const entry = { call: `${method} ${String(url).replace('/api/v1', '')}`, answer: (body) => resolve(Response.json(body)), fail: () => reject(new TypeError('Failed to fetch')) }
    requests.push(entry)
    signal?.addEventListener('abort', () => reject(signal.reason))
  }),
  draw: (type, props) => {
    if (type?.name) {
      drawn.set(type.name, props)
      kinds.set(type.name, type)
    }
    return null
  },
})

const { act, createElement } = await import('react')
const { createRoot } = await import('react-dom/client')
const { startEvents, onEvent } = await import('../src/lib/events.ts')
const { useApi, useInterval } = await import('../src/lib/useApi.ts')
const { navigate } = await import('../src/lib/router.tsx')
const { RunningJobs } = await import('../src/components/JobProgress.tsx')
const { VmsPage } = await import('../src/pages/Vms.tsx')
const { NetworkTab } = await import('../src/pages/Network.tsx')
const { AppsPage } = await import('../src/pages/Apps.tsx')
const { AutostartModal } = await import('../src/pages/apps/Autostart.tsx')
const { BackupPage } = await import('../src/pages/Backup.tsx')
const { DashboardPage } = await import('../src/pages/Dashboard.tsx')
const { DisksPage } = await import('../src/pages/Disks.tsx')
const { NotificationsPage } = await import('../src/pages/Notifications.tsx')
const { SharesPage } = await import('../src/pages/Shares.tsx')
const { StoragePage } = await import('../src/pages/Storage.tsx')
const { RecoveryDialog } = await import('../src/pages/FileProtection.tsx')
const { TransfersBody } = await import('../src/components/HomeCards.tsx')
const { SessionContext } = await import('../src/lib/session.tsx')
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

// Poller zeigt den letzten Stand einer Abfrage im Sekundentakt.
async function poller() {
  const seen = []
  const Poller = () => {
    const { data, reload } = useApi('/langsam')
    useInterval(() => reload(), 1000)
    if (data && seen.at(-1) !== data.n) seen.push(data.n)
    return null
  }
  return { seen, ...(await mount(Poller)) }
}

test('Eine Antwort, die länger als der Takt braucht, kommt trotzdem an', async () => {
  const { seen, unmount } = await poller()
  await answer('GET /langsam', { n: 1 })
  await wait(1000)
  await wait(1000)
  await wait(3500)
  await answer('GET /langsam', { n: 2 })
  assert.deepEqual(seen, [1, 2])
  // Danach geht es im gewohnten Takt weiter.
  await wait(1000)
  await answer('GET /langsam', { n: 3 })
  assert.deepEqual(seen, [1, 2, 3])
  await unmount()
})

test('Eine hängende Abfrage wird nach zehn Sekunden ersetzt', async () => {
  const { seen, unmount } = await poller()
  await answer('GET /langsam', { n: 1 })
  for (let i = 0; i < 10; i++) await wait(1000)
  assert.equal(requests.length, 1)
  await wait(1000)
  assert.equal(requests.length, 2)
  requests.shift()
  await answer('GET /langsam', { n: 2 })
  assert.deepEqual(seen, [1, 2])
  await unmount()
})

test('Die VM-Seite zeigt auch bei langsamem Server den neuen Zustand', async () => {
  const page = await mount(Page)
  await answer('GET /vms', vms('starting'))
  for (let i = 0; i < 4; i++) await wait(2000)
  await answer('GET /vms', vms('running'))
  assert.equal(card().vm.state, 'running')
  await page.unmount()
})

test('Die laufende Netzwerkänderung fragt versteckt nicht ab und wartet auf langsame Antworten', async () => {
  const net = (pending) => ({ interfaces: [], pending })
  const page = await mount(NetworkTab)
  await answer('GET /system/network', net({ seconds: 60 }))
  for (let i = 0; i < 3; i++) await wait(3000)
  await answer('GET /system/network', net({ seconds: 50 }))
  await show('hidden')
  await wait(60_000)
  assert.equal(requests.length, 0)
  await show('visible')
  await wait(0)
  await answer('GET /system/network', net())
  await wait(60_000)
  assert.equal(requests.length, 0)
  await page.unmount()
})

test('Die Wiederherstellung wird nach einem Verbindungsfehler weiter verfolgt', async () => {
  const view = (phase) => ({ plan: { revision: 'r1' }, status: { phase, started: 5, copies: 0 } })
  const choice = { match: { revision: 'r1', target: 'a', digest: 'd', path: 'x/y.txt', stamp: 1, bytes: 1 }, route: { name: 'R', source: '/tank' }, mode: 'repair' }
  const dialog = await mount(() => {
    drawn.clear()
    return RecoveryDialog({ choice, close() {} })
  })
  await act(async () => drawn.get('Button').onClick())
  await answer('POST /file-sync/recover', view('copying'))
  await wait(1500)
  await act(async () => requests.pop().fail())
  assert.equal(drawn.get('ErrorText'), undefined)
  assert.equal(drawn.get('Alert').tone, 'warn')
  await wait(1500)
  await answer('GET /file-sync', view('done'))
  assert.equal(drawn.get('Alert').tone, 'ok')
  await wait(60_000)
  assert.equal(requests.length, 0)
  await dialog.unmount()
})

test('Die Übertragungskarte bündelt Auftragsereignisse und holt verpasste einmal nach', async () => {
  const jobs = { jobs: [{ id: 'j', kind: 'pool.create', state: 'running', progress: 0, createdAt: '2026-01-01T00:00:00Z' }] }
  const path = 'GET /jobs?limit=20&includeActive=true'
  const burst = async () => {
    for (let i = 0; i < 5; i++) await act(async () => socket.onmessage({ data: JSON.stringify({ type: 'job', data: jobs.jobs[0] }) }))
  }
  const Card = (props) => createElement(SessionContext.Provider, { value: { isAdmin: true } }, createElement(TransfersBody, props))
  const page = await mount(Card, { active: true })
  await answer(path, jobs)
  await burst()
  await wait(900)
  await answer(path, jobs)
  await page.render({ active: false })
  await burst()
  await wait(5000)
  assert.equal(requests.length, 0)
  await page.render({ active: true })
  await wait(0)
  await answer(path, jobs)
  await wait(5000)
  assert.equal(requests.length, 0)
  await page.unmount()
})

test('Ein fehlerhafter Empfänger blockiert weder andere Anzeigen noch die Wiederverbindung', async (t) => {
  const calls = []
  const before = socket
  const types = ['ws.closed', 'ws.reconnected']
  const error = t.mock.method(console, 'error', () => {})
  const remove = onEvent(types, () => { throw new Error('Anzeige nicht mehr verfügbar') })
  const unsubscribe = onEvent(types, (msg) => calls.push(msg.type))
  try {
    before.onclose()
    await wait(1000)
    assert.notEqual(socket, before)
    socket.onopen()
    assert.deepEqual(calls, types)
    assert.equal(error.mock.callCount(), 2)
  } finally {
    remove()
    unsubscribe()
  }
})

test('Nach einer fehlgeschlagenen Abfrage läuft der nächste Takt ohne unbehandelte Ablehnung', async (t) => {
  const logged = t.mock.method(console, 'error', () => {})
  let calls = 0
  const failure = new Error('test')
  function Poll() {
    useInterval(async () => {
      if (++calls === 1) throw failure
    }, 1000)
    return null
  }
  const page = await mount(Poll)
  await wait(1000)
  await wait(1000)
  await page.unmount()
  assert.equal(calls, 2)
  assert.equal(logged.mock.callCount(), 1)
  assert.ok(logged.mock.calls[0].arguments.includes(failure))
})

// Ereignisse aus der Zeit ohne Verbindung liefert der Server nicht nach.
// child: Weg zu einer nicht exportierten Ansicht, tab: Reiter, auf dem sie liegt.
const replies = {
  '/apps': { apps: [] },
  '/apps/catalog': { apps: [] },
  '/app-backups/settings': { revision: 1, folder: '/DATA/Backup', apps: [] },
  '/app-backups?folder=%2FDATA%2FBackup': { folder: '/DATA/Backup', backups: [] },
  '/datasets': { datasets: [] },
  '/disks': { disks: [] },
  '/notify/log?limit=100': { notifications: [] },
  '/pools': { pools: [] },
  '/resources/autostart': { enabled: true, delaySeconds: 0, apps: [] },
  '/shares': { shares: [] },
  '/jobs?limit=20&includeActive=true': { jobs: [] },
  '/storage/drive-map': { disks: [] },
  '/storage/raid': { available: true, arrays: [] },
  '/storage/single': { disks: [] },
  '/system/network': { interfaces: [] },
  '/system/update': { available: false },
  '/system/webports': { https: 443, http: 80, tls: true },
}
const settle = async () => {
  const asked = []
  while (requests.length) {
    const { call, answer: reply } = requests.shift()
    const path = call.replace('GET ', '')
    asked.push(path)
    await act(async () => reply(replies[path] ?? {}))
  }
  return asked.sort()
}

test('Freigaben werden nach einer Änderung in einem anderen Fenster aktualisiert', async () => {
  const page = await mount(() => createElement(SessionContext.Provider, { value: { isAdmin: false } }, createElement(SharesPage)))
  try {
    await settle()
    await act(async () => socket.onmessage({ data: JSON.stringify({ type: 'shares.changed' }) }))
    assert.deepEqual(await settle(), ['/shares'])
  } finally {
    await page.unmount()
  }
})

test('Ein langsamer Abruf überschreibt weder einen neuen noch einen fertigen Auftrag', async () => {
  const page = await mount(RunningJobs, { prefix: 'pool.' })
  const job = { id: 'a', kind: 'pool.create', state: 'running', progress: 0.1, message: 'start' }
  const receive = (data) => act(async () => socket.onmessage({ data: JSON.stringify({ type: 'job', data }) }))
  try {
    await receive(job)
    await answer('GET /jobs?limit=20&includeActive=true', { jobs: [] })
    await wait(3000)
    await receive({ ...job, state: 'succeeded' })
    await answer('GET /jobs?limit=20&includeActive=true', { jobs: [job] })
    await wait(3000)
    assert.equal(requests.length, 0)
  } finally {
    await page.unmount()
    await settle()
  }
})

for (const [event, child] of [['network'], ['webports', 'WebPortsCard']]) {
  test(`${event} zeigt eine Warnung, wenn das Nachladen fehlschlägt`, async () => {
    let page = await mount(NetworkTab)
    try {
      await settle()
      if (child) {
        await page.unmount()
        page = await mount(kinds.get(child))
        await settle()
      }
      drawn.delete('Alert')
      await act(async () => socket.onmessage({ data: JSON.stringify({ type: event }) }))
      await act(async () => requests.pop().fail())
      assert.equal(drawn.get('Alert')?.tone, 'warn')
    } finally {
      await page.unmount()
    }
  })
}

const settings = '/app-backups/settings'
const backups = '/app-backups?folder=%2FDATA%2FBackup'
for (const { name, Page, path = '/', tab, child = [], props, reloads } of [
  { name: 'Freigaben', Page: SharesPage, path: '/shares', reloads: ['/shares'] },
  { name: 'Laufende Aufträge', Page: RunningJobs, props: { prefix: 'pool.' }, reloads: ['/jobs?limit=20&includeActive=true'] },
  { name: 'App-Store', Page: AppsPage, path: '/apps', reloads: ['/apps', '/apps/catalog'] },
  { name: 'Autostart', Page: AutostartModal, props: { onClose() {} }, reloads: ['/resources/autostart'] },
  { name: 'App-Daten', Page: BackupPage, path: '/backup', child: ['AppData'], reloads: ['/apps'] },
  { name: 'App-Sicherungen', Page: BackupPage, path: '/backup', child: ['AppData', 'Backups'], reloads: [backups, settings] },
  { name: 'Festplatten', Page: DisksPage, path: '/disks', reloads: ['/disks', '/pools', '/storage/drive-map', '/storage/raid', '/storage/single'] },
  { name: 'Ordner', Page: StoragePage, path: '/storage', tab: 'folders', child: ['FoldersTab'], reloads: ['/datasets', '/pools'] },
  { name: 'Netzwerk', Page: NetworkTab, reloads: ['/system/network'] },
  { name: 'Weboberfläche', Page: NetworkTab, child: ['WebPortsCard'], reloads: ['/system/webports'] },
  { name: 'Letzte Meldungen', Page: NotificationsPage, path: '/notifications?tab=log', child: ['Log'], reloads: ['/notify/log?limit=100'] },
  { name: 'Update-Hinweis', Page: DashboardPage, props: { apps: { data: { apps: [] } }, pools: { states: [], data: { pools: [] } }, active: true }, child: ['UpdateBanner'], reloads: ['/system/update'] },
]) test(`${name}: Nach einem Verbindungsausfall wird der Stand einmal nachgeladen`, async () => {
  const [pathname, search] = path.split('?')
  Object.assign(location, { pathname, search: search ? `?${search}` : '' })
  let page
  const open = async (type, given) => {
    await page?.unmount()
    page = await mount((p) => createElement(SessionContext.Provider, { value: { isAdmin: true, user: { name: 'test' } } }, createElement(type, p)), given)
    await settle()
  }
  try {
    await open(Page, props)
    if (tab) await act(async () => drawn.get('Tabs').onChange(tab))
    for (const next of child) await open(kinds.get(next), drawn.get(next) ?? {})
    await act(async () => socket.onclose())
    await wait(1000)
    assert.deepEqual(requests.map((r) => r.call), [])
    await act(async () => socket.onopen())
    assert.deepEqual(await settle(), reloads.sort())
  } finally {
    location.search = ''
    await page?.unmount()
  }
})

test('Startseite behauptet ohne Verbindung nicht, alles sei in Ordnung', async () => {
  location.pathname = '/'
  let page
  const open = async (type, props) => {
    await page?.unmount()
    page = await mount((p) => createElement(SessionContext.Provider, { value: { isAdmin: true, user: { name: 'test' } } }, createElement(type, p)), props)
    await settle()
  }
  const receive = () => act(async () => socket.onmessage({ data: JSON.stringify({ type: 'stats', data: { cpuPercent: 5, memTotalBytes: 100, memUsedBytes: 10, temps: [], net: [] } }) }))
  // Zeichnet neu, damit ein fehlender Zustand nicht bloß ausgebliebenes Zeichnen ist.
  const pill = async (health = 'ONLINE') => {
    drawn.clear()
    await page.render({ pools: [{ name: 'tank', health }], active: true })
    return drawn.get('HealthPill')?.health
  }
  try {
    await open(DashboardPage, { apps: { data: { apps: [] } }, pools: { states: [], data: { pools: [] } }, active: true })
    for (const next of ['Hero', 'HeroState']) await open(kinds.get(next), { ...drawn.get(next), pools: [] })
    await receive()
    assert.deepEqual(await pill(), { level: 'ok' })
    await act(async () => socket.onclose())
    assert.equal(await pill(), undefined)
    // Ein bekanntes Speicherproblem bleibt auch jetzt sichtbar.
    assert.deepEqual(await pill('DEGRADED'), { level: 'warn', reason: 'pool', pool: 'tank' })
    await wait(1000)
    await act(async () => socket.onopen())
    assert.equal(await pill(), undefined)
    await receive()
    assert.deepEqual(await pill(), { level: 'ok' })
  } finally {
    await page?.unmount()
  }
})

test('Ordner: Entsteht anderswo ein Speicher, lässt sich darauf gleich ein Ordner anlegen', async () => {
  const create = () => drawn.get('Button').disabled
  const parent = await mount(StoragePage)
  await act(async () => drawn.get('Tabs').onChange('folders'))
  await parent.unmount()
  const page = await mount(kinds.get('FoldersTab'))
  await settle()
  assert.equal(create(), true)
  replies['/pools'] = { pools: [{ name: 'tank' }] }
  try {
    await act(async () => socket.onmessage({ data: JSON.stringify({ type: 'pool.changed' }) }))
    assert.deepEqual(await settle(), ['/datasets', '/pools'])
    assert.equal(create(), false)
  } finally {
    replies['/pools'] = { pools: [] }
    await page.unmount()
  }
})
