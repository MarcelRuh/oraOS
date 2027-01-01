// Pfade im Container bei Apps aus dem Store ändern (Installieren und Bearbeiten)
// und der Reiter „Einstellungen“ eigener Apps. Fenster und Felder sind echt,
// nur der Server ist nachgebaut.
import assert from 'node:assert/strict'
import { registerHooks } from 'node:module'
import { afterEach, beforeEach, test } from 'node:test'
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
let calls, root
Object.assign(globalThis, {
  store,
  IS_REACT_ACT_ENVIRONMENT: true,
  async fetch(url, { method = 'GET', body } = {}) {
    calls.push({ call: `${method} ${url.replace('/api/v1', '')}`, body: body && JSON.parse(body) })
    return Response.json({ jobId: 'j1', ok: true, checks: [], problems: [], warnings: [] })
  },
})
globalThis.location ??= { pathname: '/apps', search: '' }

const { act, createElement } = await import('react')
const { createRoot } = await import('react-dom/client')
const { EditModal, InstallModal } = await import('../src/pages/Apps.tsx')

beforeEach(() => {
  calls = []
  Object.assign(store, { lang: 'de', data: {} })
})
afterEach(async () => {
  await act(async () => root?.unmount())
  root = null
  document.body.textContent = ''
})

const show = (Component, app) => act(async () => {
  const host = document.createElement('div')
  document.body.appendChild(host)
  root = createRoot(host)
  root.render(createElement(Component, { app, onClose() {}, onDone() {} }))
})
const all = (selector) => document.body.querySelectorAll(selector)
const text = () => document.body.textContent
const button = (label) => all('button').find((b) => b.textContent.trim() === label || b.getAttribute('aria-label') === label)
const press = (label) => act(async () => click(button(label)))
const type = (el, value) => act(async () => input(el, value))
const field = (value) => all('input').find((i) => i.value === value)
const last = (call) => calls.findLast((c) => c.call === call)?.body

const folder = (key, path, value) => ({ key, title: key, titleEn: key, type: 'folder', required: false, default: '', value, path })
const catalog = { id: 'sonarr', name: 'Sonarr', category: ['media'], description: '', descriptionEn: '', version: '1', ports: [], variables: [], memoryMB: 256, supported: true, architectures: ['amd64'], installed: false, hostNetwork: false, settings: [folder('config', '/config'), folder('tv', '/tv'), folder('alt')].map((f) => ({ ...f, default: `/DATA/${f.key}` })) }
const installed = { id: 'sonarr', name: 'Sonarr', catalogId: 'sonarr', custom: false, version: '1', pool: '', containers: [] }
const config = { custom: false, compose: 'services: {}\n', env: '', ports: [], variables: [], extraPorts: [], extraFolders: [{ folder: '/DATA/X', path: '/x', readOnly: true }], settings: [folder('config', '/config', '/DATA/c'), folder('tv', '/tv', '/DATA/t')] }
const SAVE = 'Speichern und neu starten'

test('Bearbeiten: geänderte Containerpfade gehen mit allen Extras an den Server', async () => {
  store.data['/apps/sonarr/config'] = config
  await show(EditModal, installed)
  assert.match(text(), /feste Pfade wie \/config/)
  assert.equal(button(SAVE).disabled, true)
  await type(field('/tv'), '/media/serien/')
  await press(SAVE)
  assert.deepEqual(last('PUT /apps/sonarr/settings'), { ports: {}, settings: {}, extra: { ports: [], folders: [{ folder: '/DATA/X', path: '/x', readOnly: true }], env: [], targets: { tv: '/media/serien' } }, autoPermissions: true })
})

test('Bearbeiten: doppelte und gesperrte Pfade lassen sich nicht speichern, leer bleibt beim Alten', async () => {
  store.data['/apps/sonarr/config'] = config
  await show(EditModal, installed)
  for (const [path, message] of [['/config', /Doppelt eingetragen/], ['/x', /Doppelt eingetragen/], ['/etc', /reserviert/], ['tv', /Beginnt mit \//]]) {
    await type(all('input').find((i) => i.value === '/tv' || i.getAttribute('placeholder') === '/tv'), path)
    assert.match(text(), message, path)
    assert.equal(button(SAVE).disabled, true, path)
    await press('Änderungen verwerfen')
  }
  await type(field('/tv'), '')
  assert.equal(button(SAVE).disabled, true)
  assert.doesNotMatch(text(), /Beginnt mit \//)
  // Tauschen ist erlaubt: am Ende ist kein Pfad doppelt.
  await type(all('input').find((i) => i.getAttribute('placeholder') === '/tv'), '/config')
  await type(all('input').find((i) => i.getAttribute('placeholder') === '/config'), '/tv')
  await press(SAVE)
  assert.deepEqual(last('PUT /apps/sonarr/settings').extra.targets, { config: '/tv', tv: '/config' })
})

test('Installieren: Pfad im Container änderbar, ohne bekannten Pfad bleibt er fest', async () => {
  store.lang = 'en'
  await show(InstallModal, catalog)
  assert.match(text(), /fixed paths such as \/config/)
  const paths = all('input').filter((i) => ['/config', '/tv', ''].includes(i.value) && !i.getAttribute('placeholder')?.startsWith('/DATA'))
  assert.equal(paths.filter((i) => i.hasAttribute('readOnly')).length, 1)
  await type(field('/tv'), '/config')
  assert.match(text(), /Listed twice/)
  await type(all('input').filter((i) => i.value === '/config')[1], '/series')
  assert.doesNotMatch(text(), /Listed twice/)
  await act(async () => new Promise((done) => setTimeout(done, 900)))
  assert.deepEqual(last('POST /apps/preflight')?.extra, { ports: [], folders: [], env: [], targets: { tv: '/series' } })
})

const own = { ...installed, id: 'own', name: 'Eigene', catalogId: '', custom: true }
const COMPOSE = `services:
  web:
    image: nginx # Kommentar
    user: "\${PUID}:\${PGID}"
    volumes:
      - /DATA/Web:/web:ro
    ports:
      - "8080:80"
  db:
    image: postgres
    environment:
      MODE: "0440"
`
const openOwn = (compose = COMPOSE) => {
  store.data['/apps/own/config'] = { custom: true, compose, env: 'A=1\n', ports: [], settings: [], variables: [], extraPorts: [], extraFolders: [] }
  return show(EditModal, own)
}
const yaml = () => document.getElementById('edit-compose').value

test('Eigene App: Einstellungen und Compose-Datei zeigen denselben Stand', async () => {
  await openOwn()
  assert.ok(button('Einstellungen') && button('Docker Compose'))
  assert.deepEqual(all('[data-service]').map((s) => s.dataset.service), ['web', 'db'])
  assert.equal(button(SAVE).disabled, true)
  await type(field('/web'), '/srv/web')
  await type(field('8080'), '8081')
  await type(document.getElementById('edit-env'), 'A=2\n')
  const want = COMPOSE.replace('/DATA/Web:/web:ro', '/DATA/Web:/srv/web:ro').replace('8080', '8081')
  await press('Docker Compose')
  assert.equal(yaml(), want)
  assert.equal(document.getElementById('edit-env').value, 'A=2\n')
  // Änderung im Text erscheint im Formular – und umgekehrt noch einmal.
  await type(document.getElementById('edit-compose'), want.replace('"0440"', '"0644"'))
  await press('Einstellungen')
  assert.ok(field('0644') && field('/srv/web') && field('8081'))
  await type(field('0644'), '0600')
  await press(SAVE)
  assert.deepEqual(last('PUT /apps/own/compose'), { compose: want.replace('"0440"', '"0600"'), env: 'A=2\n', autoPermissions: true })
})

test('Eigene App: unfertige Zeilen sperren das Speichern, Verwerfen stellt alles zurück', async () => {
  await openOwn()
  await type(field('/web'), '/www')
  await press('Port hinzufügen')
  assert.equal(button(SAVE).disabled, true)
  await press('Docker Compose')
  assert.equal(yaml(), COMPOSE.replace(':/web:', ':/www:'))
  assert.equal(button(SAVE).disabled, true)
  await press('Änderungen verwerfen')
  assert.equal(yaml(), COMPOSE)
  await press('Einstellungen')
  assert.ok(field('/web'))
  assert.equal(button('Änderungen verwerfen'), undefined)
})

test('Eigene App: fehlerhafte Datei verweist auf den Reiter Docker Compose', async () => {
  await openOwn('services:\n  web: [\n')
  assert.match(text(), /lässt sich so nicht lesen/)
  await press('Docker Compose')
  await type(document.getElementById('edit-compose'), COMPOSE)
  await press('Einstellungen')
  assert.ok(field('/web'))
  assert.equal(button(SAVE).disabled, false)
})

test('Eigene App zeigt Hinweise zum gespeicherten Ordner und verbirgt sensible Werte', async () => {
  const compose = COMPOSE.replace('MODE: "0440"', 'DB_PASSWORD: "test-secret"\n      PRIVATE_KEY: |\n        hidden-text')
  store.data['/apps/own/config'] = {
    ...config, custom: true, compose, settings: [], extraFolders: [],
    folderHints: [{ de: 'Ordner ist schreibgeschützt', en: 'Folder is read-only' }],
  }
  await show(EditModal, own)
  assert.match(text(), /Ordner ist schreibgeschützt/)
  assert.doesNotMatch(text(), /hidden-text/)
  assert.equal(field('test-secret').getAttribute('type'), 'password')
  await type(field('/web'), '/srv/web')
  assert.doesNotMatch(text(), /Ordner ist schreibgeschützt/)
  await press('Änderungen verwerfen')
  assert.match(text(), /Ordner ist schreibgeschützt/)
  await press('Docker Compose')
  assert.equal(yaml(), compose)
})
