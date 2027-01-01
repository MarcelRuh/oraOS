// Ordnerberechtigungen beim Installieren und Speichern: ganz ohne Haken, für
// Store-Apps und eigene Apps. Geprüft wird vor allem, dass keine alten IDs mitgehen.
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
const { installPermissions, updatePermissions } = await import('../src/lib/preflight.ts')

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
const group = () => all('[data-permissions]')[0]?.getAttribute('data-permissions')
const paths = () => all('[data-permissions]').flatMap((g) => g.querySelectorAll('li')).map((li) => li.textContent)
const noBoxes = () => assert.equal(all('input').filter((i) => i.getAttribute('type') === 'checkbox').length, 0, 'keine Haken')
const sent = (call) => calls.filter((c) => c.call === call).map((c) => c.body)
const noneInPreflight = () => {
  for (const c of calls.filter((c) => c.call.endsWith('/preflight'))) assert.doesNotMatch(JSON.stringify(c.body), /ermissions/, 'Vorprüfung ohne Berechtigungen')
}

const catalog = {
  id: 'sonarr', name: 'Sonarr', category: ['media'], description: '', descriptionEn: '', version: '1', variables: [], memoryMB: 256, supported: true, architectures: ['amd64'], installed: false, hostNetwork: false,
  ports: [{ name: 'web', title: 'Web', titleEn: 'Web', default: 8989, suggested: 8989, protocol: 'tcp', web: true, fixed: false }],
  settings: [{ key: 'tv', title: 'tv', titleEn: 'tv', type: 'folder', required: false, default: '/DATA/tv', path: '/tv' }],
}
const YAML = 'services:\n  web:\n    image: nginx # bleibt so\n    volumes:\n      - /mnt/raid/Filme:/filme\n'

test('IDs: alle Ordner der aktuellen Prüfung, ohne sie nur der Schalter', () => {
  const permissionFolders = [{ id: 'a', path: '/a', uid: 1 }, { id: 'b', path: '/b', uid: 1 }]
  const done = { key: '1', result: { warnings: [], permissionFolders } }
  assert.deepEqual(installPermissions('1', done), { autoPermissions: true, setPermissions: ['a', 'b'] })
  for (const [key, d] of [['2', done], [null, done], ['1', undefined], ['1', { key: '1', error: '' }], ['1', { key: '1', result: { warnings: [] } }]]) {
    assert.deepEqual(installPermissions(key, d), { autoPermissions: true }, JSON.stringify([key, d]))
  }
  assert.deepEqual(updatePermissions(permissionFolders), { setPermissions: ['a', 'b'], recursivePermissions: ['a', 'b'] })
  assert.equal(updatePermissions([]), null)
})

test('Store-App: alle Ordner gehen ohne Haken und ohne zusätzliche Anfrage mit', async () => {
  for (const [lang, label, parts] of [
    ['de', 'Installieren', ['UID von oraos-share', 'beim Installieren automatisch', 'auch auf vorhandene Inhalte', 'dauerhaft', 'andere Dienste mit derselben UID', 'Geschützte Pfade und Links', 'Mögliche Ordner', 'prüft oraOS beim Installieren']],
    ['en', 'Install', ['UID of oraos-share', 'automatically during installation', 'including existing contents', 'permanent', 'other services with the same UID', 'Protected paths and links', 'Possible folders', 'checks during installation']],
  ]) {
    store.lang = lang
    calls = []
    round = 0
    await show(InstallModal, { app: catalog })
    assert.equal(group(), 'waiting')
    await settle()
    assert.equal(group(), 'ready')
    noBoxes()
    assert.deepEqual(paths(), ['/mnt/raid/Filmeoraos-share · UID 1000', '/mnt/pool/Serienoraos-share · UID 1000'])
    for (const part of parts) assert.ok(text().includes(part), part)
    await press(label)
    const [body] = sent('POST /apps')
    assert.equal(body.autoPermissions, true)
    assert.deepEqual(body.setPermissions, ['a1', 'b1'])
    assert.ok(!('recursivePermissions' in body), 'Inhalte übernimmt der Server')
    assert.deepEqual(calls.map((c) => c.call).filter((c) => c !== 'GET /auth/csrf'), ['POST /apps/preflight', 'POST /apps'])
    noneInPreflight()
    await act(async () => root.unmount())
    document.body.textContent = ''
  }
})

// Wie im echten Katalog: config gehört der App, tv und downloads sind geteilte Ordner.
const sonarr = {
  ...catalog,
  settings: [['config', '/DATA/AppData/sonarr/config'], ['tv', '/DATA/tv'], ['downloads', '/DATA/downloads']].map(([name, host]) => (
    { key: `folder_${name}`, title: name, titleEn: name, type: 'folder', required: false, default: host, path: `/${name}` }
  )),
}

test('Store-App: geänderte Ordner und Containerpfade gehen zusammen mit ihren Berechtigungen mit', async () => {
  // Die Vorprüfung bietet genau die Ordner an, die sie bekommen hat.
  answer = (call) => {
    if (!call.endsWith('/preflight')) return Response.json({ jobId: 'j1' })
    round++
    const { settings } = calls.at(-1).body
    return Response.json({ warnings: [], permissionFolders: ['folder_tv', 'folder_downloads'].filter((k) => settings[k]).map((k) => ({ id: `${k}-${round}`, path: settings[k], uid: 1000 })) })
  }
  await show(InstallModal, { app: sonarr })
  await settle()
  await type(field('/DATA/tv'), '/mnt/test/Serien/')
  await type(field('/DATA/downloads'), '/mnt/test/Downloads')
  await settle()
  // Auch ein nur im Container geänderter Pfad prüft neu.
  await type(field('/tv'), '/media/serien/')
  await type(field('/downloads'), '/media/downloads')
  assert.equal(group(), 'waiting')
  await settle()
  for (const path of ['/mnt/test/Serien', '/mnt/test/Downloads']) assert.ok(text().includes(path), path)
  await press('Installieren')

  const body = {
    catalogId: 'sonarr',
    ports: { web: 8989 },
    settings: { folder_tv: '/mnt/test/Serien', folder_downloads: '/mnt/test/Downloads' },
    extra: { ports: [], folders: [], env: [], targets: { folder_tv: '/media/serien', folder_downloads: '/media/downloads' } },
  }
  assert.deepEqual(sent('POST /apps'), [{ ...body, autoPermissions: true, setPermissions: ['folder_tv-3', 'folder_downloads-3'] }])
  assert.deepEqual(sent('POST /apps/preflight').at(-1), body, 'geprüft wurde genau der installierte Stand')
  noneInPreflight()
})

test('Nach jeder Änderung wird neu geprüft, auch beim Zurückändern', async () => {
  await show(InstallModal, { app: catalog })
  await settle()
  await type(field('8989'), '8990')
  assert.equal(group(), 'waiting')
  assert.equal(button('Installieren').disabled, true)
  // Zurück zum schon geprüften Stand, noch bevor die neue Prüfung lief.
  await type(field('8990'), '8989')
  assert.equal(group(), 'waiting', 'altes Ergebnis gilt nicht wieder')
  assert.equal(button('Installieren').disabled, true)
  await settle()
  await press('Installieren')
  assert.deepEqual(sent('POST /apps')[0].setPermissions, ['a2', 'b2'])
})

test('Eine späte Antwort zum alten Stand zählt nicht', async () => {
  const open = []
  answer = (call) => (call.endsWith('/preflight') ? new Promise((done) => open.push(() => done(offer()))) : Response.json({ jobId: 'j1' }))
  await show(InstallModal, { app: catalog })
  await settle()
  await type(field('8989'), '8990')
  open[0]()
  await settle()
  assert.deepEqual(paths(), [])
  assert.equal(button('Installieren').disabled, true)
  open[1]()
  await settle()
  await press('Installieren')
  assert.deepEqual(sent('POST /apps')[0].setPermissions, ['a2', 'b2'])
})

test('Nach einer Absage wird neu geprüft, aber nicht von allein installiert', async () => {
  answer = (call) => (call.endsWith('/preflight') ? offer() : refuse(409))
  await show(InstallModal, { app: catalog })
  await settle()
  await press('Installieren')
  assert.match(text(), /Ordner hat sich geändert\./)
  assert.equal(group(), 'waiting')
  assert.equal(button('Installieren').disabled, true)
  await settle()
  assert.equal(sent('POST /apps').length, 1)
  await press('Installieren')
  assert.deepEqual(sent('POST /apps').map((b) => b.setPermissions), [['a1', 'b1'], ['a2', 'b2']])
})

test('Ohne passende Ordner oder ohne Vorprüfung gehen keine IDs mit, und das steht da', async () => {
  for (const [lang, label, reply, state, messages] of [
    ['de', 'Installieren', () => Response.json({ warnings: [] }), 'none', [/Keine passenden Ordner/]],
    ['de', 'Installieren', () => refuse(503), 'skipped', [/Ohne Vorprüfung setzt oraOS beim Installieren keine Berechtigungen/, /setzt dann aber keine Ordnerberechtigungen/]],
    ['en', 'Install', () => refuse(503), 'skipped', [/Without the pre-check, oraOS sets no permissions/, /then sets no folder permissions/]],
  ]) {
    calls = []
    store.lang = lang
    answer = (call) => (call.endsWith('/preflight') ? reply() : Response.json({ jobId: 'j1' }))
    await show(InstallModal, { app: catalog })
    await settle()
    assert.equal(group(), state)
    for (const message of messages) assert.match(text(), message)
    assert.doesNotMatch(text(), /beim Installieren automatisch|automatically during installation/, 'keine falsche Zusage')
    await press(label)
    const [body] = sent('POST /apps')
    assert.equal(body.autoPermissions, true)
    assert.ok(!('setPermissions' in body))
    await act(async () => root.unmount())
    document.body.textContent = ''
  }
})

test('Scheitert die Prüfung nach einer Änderung, gehen die alten IDs nicht mit', async () => {
  await show(InstallModal, { app: catalog })
  await settle()
  const before = answer
  answer = (call) => (call.endsWith('/preflight') ? refuse(503) : before(call))
  await type(field('8989'), '8990')
  await settle()
  assert.equal(group(), 'skipped')
  assert.deepEqual(paths(), [])
  await press('Installieren')
  assert.ok(!('setPermissions' in sent('POST /apps')[0]))
})

const openCustom = async () => {
  await show(CustomModal)
  await press('Docker Compose')
  await type(all('input').find((i) => i.getAttribute('maxLength') === '31' || i.getAttribute('maxlength') === '31'), 'web')
  await type(all('textarea').find((a) => a.id === 'custom-compose'), YAML)
}

test('Eigene App: aus beiden Ansichten gehen alle Ordner mit, die Datei bleibt unverändert', async () => {
  for (const view of ['Formular', 'Docker Compose']) {
    calls = []
    round = 0
    await openCustom()
    if (view === 'Formular') await press(view)
    await settle()
    noBoxes()
    assert.match(text(), /beim Installieren automatisch/)
    await press('Installieren')
    assert.deepEqual(sent('POST /apps/custom'), [{ name: 'web', compose: YAML, env: '', autoPermissions: true, setPermissions: ['a1', 'b1'] }], view)
    noneInPreflight()
    await act(async () => root.unmount())
    document.body.textContent = ''
  }
})

test('Eigene App: ein Ansichtswechsel ohne Änderung prüft nicht noch einmal', async () => {
  await openCustom()
  await settle()
  const before = calls.length
  await press('Formular')
  await press('Docker Compose')
  await settle()
  assert.equal(calls.length, before)
  assert.equal(group(), 'ready')
  await press('Installieren')
  assert.deepEqual(sent('POST /apps/custom')[0].setPermissions, ['a1', 'b1'])
})
