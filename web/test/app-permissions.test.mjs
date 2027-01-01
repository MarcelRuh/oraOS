// „Berechtigung setzen“ beim Installieren: Haken je Ordner für Store-Apps und
// eigene Apps. Geprüft wird vor allem, dass keine alte Zustimmung mitgeht.
import assert from 'node:assert/strict'
import { registerHooks } from 'node:module'
import { afterEach, beforeEach, mock, test } from 'node:test'
import { registerComponents } from './components.mjs'
import { click, document, input } from './dom.mjs'

registerComponents({
  '/components/JobProgress.tsx': 'export const JobProgress = () => null',
  '/lib/useApi.ts': 'export const useApi = (path) => ({ data: store.data[path], error: "", loading: !store.data[path], reload: async () => {} }); export const useInterval = () => {}',
  '/lib/prefs.tsx': 'export const usePrefs = () => ({ lang: store.lang, t: (de, en) => (store.lang === "en" ? en : de) }); export const useT = () => usePrefs().t',
  '/lib/session.tsx': 'export const useSession = () => ({ isAdmin: true })',
})
registerHooks({
  resolve: (name, context, next) => (name.endsWith('.css') ? { url: 'data:text/javascript,export default ""', shortCircuit: true } : next(name, context)),
  load(url, context, next) {
    const got = next(url, context)
    return url.endsWith('/pages/Apps.tsx') ? { ...got, source: `${got.source}\nexport { EditModal }` } : got
  },
})

const store = {}
let calls, root, answer, round
Object.assign(globalThis, {
  store,
  IS_REACT_ACT_ENVIRONMENT: true,
  async fetch(url, { method = 'GET', body } = {}) {
    const call = `${method} ${url.replace('/api/v1', '')}`
    calls.push({ call, body: body && JSON.parse(body) })
    return answer(call)
  },
})
globalThis.location ??= { pathname: '/apps', search: '' }

const { act, createElement } = await import('react')
const { createRoot } = await import('react-dom/client')
const { EditModal, InstallModal } = await import('../src/pages/Apps.tsx')
const { CustomModal } = await import('../src/pages/apps/CustomForm.tsx')
const { permissionBody } = await import('../src/lib/preflight.ts')

// Jede Prüfung vergibt neue IDs – so fällt jede übernommene alte ID auf.
const offer = () => {
  round++
  return Response.json({ warnings: [], permissionFolders: [{ id: `a${round}`, path: '/mnt/raid/Filme', uid: 1000 }, { id: `b${round}`, path: '/mnt/pool/Serien', uid: 1000 }] })
}
const refuse = (status) => Response.json({ error: { code: 'conflict', message: 'Ordner hat sich geändert.' } }, { status })

beforeEach(() => {
  mock.timers.enable({ apis: ['setTimeout'] })
  calls = []
  round = 0
  answer = (call) => (call.endsWith('/preflight') ? offer() : Response.json({ jobId: 'j1' }))
  Object.assign(store, { lang: 'de', data: {} })
})
afterEach(async () => {
  await act(async () => root?.unmount())
  root = null
  document.body.textContent = ''
  mock.timers.reset()
})

const show = (Component, props = {}) => act(async () => {
  const host = document.createElement('div')
  document.body.appendChild(host)
  root = createRoot(host)
  root.render(createElement(Component, { onClose() {}, onDone() {}, ...props }))
})
const all = (selector) => document.body.querySelectorAll(selector)
const text = () => document.body.textContent
const button = (label) => all('button').find((b) => b.textContent.trim() === label)
const press = (label) => act(async () => click(button(label)))
const type = (el, value) => act(async () => input(el, value))
const field = (value) => all('input').find((i) => i.value === value)
const settle = async () => {
  await act(async () => mock.timers.tick(600))
  await act(async () => new Promise((done) => setImmediate(done)))
}
const boxes = () => all('[data-permissions]').flatMap((g) => g.querySelectorAll('input'))
const marks = () => boxes().map((b) => !!b.checked)
const mark = (n, on = true) => act(async () => {
  const box = boxes()[n]
  assert.equal(box.disabled, false, 'Haken ist gesperrt')
  box.checked = on
  click(box)
})
const sent = (call) => calls.filter((c) => c.call === call).map((c) => c.body)
const noneInPreflight = () => {
  for (const c of calls.filter((c) => c.call.endsWith('/preflight'))) assert.ok(!JSON.stringify(c.body).includes('setPermissions'), 'Vorprüfung ohne Auswahl')
}

const catalog = {
  id: 'sonarr', name: 'Sonarr', category: ['media'], description: '', descriptionEn: '', version: '1', variables: [], memoryMB: 256, supported: true, architectures: ['amd64'], installed: false, hostNetwork: false,
  ports: [{ name: 'web', title: 'Web', titleEn: 'Web', default: 8989, suggested: 8989, protocol: 'tcp', web: true, fixed: false }],
  settings: [{ key: 'tv', title: 'tv', titleEn: 'tv', type: 'folder', required: false, default: '/DATA/tv', path: '/tv' }],
}
const YAML = 'services:\n  web:\n    image: nginx # bleibt so\n    volumes:\n      - /mnt/raid/Filme:/filme\n'

test('Auswahl: nur Ordner der aktuellen Prüfung, ohne Auswahl kein Feld', () => {
  const done = { key: '1', result: { warnings: [], permissionFolders: [{ id: 'a', path: '/a', uid: 1 }, { id: 'b', path: '/b', uid: 1 }] } }
  assert.deepEqual(permissionBody('1', done, ['b']), { setPermissions: ['b'] })
  for (const [key, d, ids] of [['1', done, []], ['1', done, ['alt']], ['2', done, ['a']], [null, done, ['a']], ['1', undefined, ['a']], ['1', { key: '1', error: '' }, ['a']], ['1', { key: '1', result: { warnings: [] } }, ['a']]]) {
    assert.deepEqual(permissionBody(key, d, ids), {}, JSON.stringify([key, ids]))
  }
})

test('Store-App: Haken sind aus, ausgeschaltet geht kein Feld mit', async () => {
  await show(InstallModal, { app: catalog })
  assert.match(text(), /Passende Ordner stehen hier nach der Vorprüfung/)
  await settle()
  assert.deepEqual(marks(), [false, false])
  for (const part of ['/mnt/raid/Filme', '/mnt/pool/Serien', 'Freigabebenutzer · UID 1000', 'nur für den gewählten Ordner selbst', 'andere Dienste mit derselben UID']) assert.ok(text().includes(part), part)
  await mark(0)
  await mark(0, false)
  await press('Installieren')
  assert.equal(sent('POST /apps').length, 1)
  assert.ok(!('setPermissions' in sent('POST /apps')[0]))
  noneInPreflight()
})

test('Store-App: nur der gewählte Ordner geht mit, ohne zusätzliche Anfrage', async () => {
  store.lang = 'en'
  await show(InstallModal, { app: catalog })
  await settle()
  assert.match(text(), /Set permissions/)
  assert.match(text(), /only on the selected folder itself/)
  await mark(1)
  assert.deepEqual(marks(), [false, true])
  await press('Install')
  assert.deepEqual(sent('POST /apps')[0].setPermissions, ['b1'])
  assert.deepEqual(calls.map((c) => c.call).filter((c) => c !== 'GET /auth/csrf'), ['POST /apps/preflight', 'POST /apps'])
  noneInPreflight()
})

test('Nach jeder Änderung sind die Haken aus, auch beim Zurückändern', async () => {
  await show(InstallModal, { app: catalog })
  await settle()
  await mark(0)
  await type(field('8989'), '8990')
  assert.deepEqual(marks(), [false, false])
  assert.ok(boxes().every((b) => b.disabled), 'während der Prüfung gesperrt')
  assert.equal(button('Installieren').disabled, true)
  assert.match(text(), /Haken sind deshalb wieder aus/)
  // Zurück zum schon geprüften Stand, noch bevor die neue Prüfung lief.
  await type(field('8990'), '8989')
  assert.ok(boxes().every((b) => b.disabled), 'altes Ergebnis gilt nicht wieder')
  await settle()
  assert.deepEqual(marks(), [false, false])
  await mark(1)
  assert.doesNotMatch(text(), /Haken sind deshalb wieder aus/)
  await press('Installieren')
  assert.deepEqual(sent('POST /apps')[0].setPermissions, ['b2'])
})

test('Eine späte Antwort zum alten Stand bietet nichts an', async () => {
  const open = []
  answer = (call) => (call.endsWith('/preflight') ? new Promise((done) => open.push(() => done(offer()))) : Response.json({ jobId: 'j1' }))
  await show(InstallModal, { app: catalog })
  await settle()
  await type(field('8989'), '8990')
  open[0]()
  await settle()
  assert.equal(boxes().length, 0)
  open[1]()
  await settle()
  await mark(0)
  await press('Installieren')
  assert.deepEqual(sent('POST /apps')[0].setPermissions, ['a2'])
})

test('Nach einer Absage wird neu geprüft und neu gewählt', async () => {
  answer = (call) => (call.endsWith('/preflight') ? offer() : refuse(409))
  await show(InstallModal, { app: catalog })
  await settle()
  await mark(0)
  await press('Installieren')
  assert.ok(boxes().every((b) => b.disabled))
  await settle()
  assert.deepEqual(marks(), [false, false])
  await press('Installieren')
  const [first, second] = sent('POST /apps')
  assert.deepEqual(first.setPermissions, ['a1'])
  assert.ok(!('setPermissions' in second))
  // Ohne Auswahl bleibt es beim bisherigen Verhalten: keine weitere Prüfung.
  await settle()
  assert.equal(sent('POST /apps/preflight').length, 2)
})

test('Ohne passende Ordner oder ohne Vorprüfung: kurze Erklärung, kein Feld', async () => {
  for (const [reply, message] of [[() => Response.json({ warnings: [] }), /Keine passenden Ordner/], [() => refuse(503), /Passende Ordner stehen hier nach der Vorprüfung/]]) {
    calls = []
    answer = (call) => (call.endsWith('/preflight') ? reply() : Response.json({ jobId: 'j1' }))
    await show(InstallModal, { app: catalog })
    await settle()
    assert.match(text(), message)
    assert.equal(boxes().length, 0)
    await press('Installieren')
    assert.ok(!('setPermissions' in sent('POST /apps')[0]))
    await act(async () => root.unmount())
    document.body.textContent = ''
  }
})

test('Eigene App: Formular und Compose, Ansichtswechsel verwirft die Auswahl, Datei bleibt unverändert', async () => {
  await show(CustomModal)
  await press('Docker Compose')
  await type(all('input').find((i) => i.getAttribute('maxLength') === '31' || i.getAttribute('maxlength') === '31'), 'web')
  await type(all('textarea').find((a) => a.id === 'custom-compose'), YAML)
  await settle()
  await mark(0)
  const before = calls.length
  await press('Formular')
  assert.deepEqual(marks(), [false, false], 'im Formular neu wählen')
  await press('Docker Compose')
  assert.deepEqual(marks(), [false, false], 'alte Auswahl kommt nicht zurück')
  await settle()
  assert.equal(calls.length, before, 'gleicher Inhalt, keine weitere Prüfung')
  await press('Installieren')
  assert.deepEqual(sent('POST /apps/custom')[0], { name: 'web', compose: YAML, env: '' })
  noneInPreflight()
})

test('Eigene App: gewählte Ordner gehen aus beiden Ansichten mit', async () => {
  for (const view of ['Formular', 'Docker Compose']) {
    calls = []
    round = 0
    await show(CustomModal)
    await press('Docker Compose')
    await type(all('input').find((i) => i.getAttribute('maxLength') === '31' || i.getAttribute('maxlength') === '31'), 'web')
    await type(all('textarea').find((a) => a.id === 'custom-compose'), YAML)
    if (view === 'Formular') await press(view)
    await settle()
    await mark(0)
    await mark(1)
    await press('Installieren')
    assert.deepEqual(sent('POST /apps/custom')[0], { name: 'web', compose: YAML, env: '', setPermissions: ['a1', 'b1'] }, view)
    noneInPreflight()
    await act(async () => root.unmount())
    document.body.textContent = ''
  }
})

test('Beim Bearbeiten gibt es keinen Haken', async () => {
  store.data['/apps/sonarr/config'] = { custom: false, compose: 'services: {}\n', env: '', ports: [], variables: [], extraPorts: [], extraFolders: [], settings: [{ ...catalog.settings[0], value: '/mnt/raid/Filme' }] }
  await show(EditModal, { app: { id: 'sonarr', name: 'Sonarr', catalogId: 'sonarr', custom: false, version: '1', pool: '', containers: [] } })
  await settle()
  assert.doesNotMatch(text(), /Berechtigung setzen/)
  assert.equal(sent('POST /apps/preflight').length, 0)
})
