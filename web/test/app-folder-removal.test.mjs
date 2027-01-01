// Voreingestellte Ordner von Store-Apps entfernen und wieder einbinden –
// beim Installieren und Bearbeiten. Fenster und Felder sind echt, nur der
// Server ist nachgebaut.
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
let calls, root, closed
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
  closed = 0
  Object.assign(store, { lang: 'de', data: {} })
})
const hide = async () => {
  await act(async () => root?.unmount())
  root = null
  document.body.textContent = ''
}
afterEach(hide)

const show = (Component, app) => act(async () => {
  const host = document.createElement('div')
  document.body.appendChild(host)
  root = createRoot(host)
  root.render(createElement(Component, { app, onClose: () => closed++, onDone() {} }))
})
const all = (selector) => document.body.querySelectorAll(selector)
const text = () => document.body.textContent
const button = (label) => all('button').find((b) => b.textContent.trim() === label || b.getAttribute('aria-label') === label)
const press = (label) => act(async () => {
  assert.ok(button(label), `Knopf fehlt: ${label}`)
  click(button(label))
})
const type = (el, value) => act(async () => input(el, value))
const field = (value) => all('input').find((i) => i.value === value)
const last = (call) => calls.findLast((c) => c.call === call)?.body
const checked = () => act(async () => new Promise((done) => setTimeout(done, 700)))
const focused = () => document.activeElement.getAttribute('aria-label')

const SAVE = 'Speichern und neu starten'
const DISCARD = 'Änderungen verwerfen'
const REMOVE = 'Ordner entfernen: Fertige Downloads'
const RESTORE = 'Wieder einbinden: Fertige Downloads'
const PUT = 'PUT /apps/sabnzbd/settings'

// Wie im Katalog: config, downloads und incomplete.
const DATA = '/DATA/AppData/sabnzbd'
const folder = (name, title, titleEn, path, more) => ({ key: `folder_${name}`, title, titleEn, type: 'folder', required: false, default: `${DATA}/${name}`, value: '', path, ...more })
const folders = (more = {}) => [
  folder('config', 'Ordner „config“', 'Folder “config”', '/config', more.config),
  folder('downloads', 'Fertige Downloads', 'Finished downloads', '/downloads', more.downloads),
  folder('incomplete', 'Unfertige Downloads', 'Incomplete downloads', '/incomplete-downloads', more.incomplete),
]
const catalog = { id: 'sabnzbd', name: 'SABnzbd', category: ['media'], description: '', descriptionEn: '', version: '1', ports: [], variables: [], memoryMB: 512, supported: true, architectures: ['amd64'], installed: false, hostNetwork: false, settings: folders() }
const installed = { id: 'sabnzbd', name: 'SABnzbd', catalogId: 'sabnzbd', custom: false, version: '1', pool: '', containers: [] }
const extraFolders = [{ folder: '/DATA/X', path: '/x', readOnly: true }]
const edit = async (more, config) => {
  await hide()
  store.data['/apps/sabnzbd/config'] = {
    custom: false, compose: 'services: {}\n', env: '', hostNetwork: false, extraFolders,
    ports: [{ name: 'web', title: 'Web', titleEn: 'Web', protocol: 'tcp', value: 8080, default: 8080, fixed: false, web: true }],
    extraPorts: [{ container: 90, host: 9090, protocol: 'tcp' }], variables: [{ key: 'MODE', value: 'a', catalog: false }],
    settings: folders(more), ...config,
  }
  await show(EditModal, installed)
}
// Was neben den Ordnern schon eingetragen ist, geht immer vollständig mit.
const extra = (more) => ({ ports: [{ container: 90, host: 9090, protocol: 'tcp' }], folders: extraFolders, env: [{ key: 'MODE', value: 'a' }], ...more })

test('Installieren: entfernter Ordner fehlt in Vorprüfung und Installation gleich', async () => {
  await show(InstallModal, catalog)
  await type(field(`${DATA}/downloads`), 'ohne-schrägstrich')
  await type(field('/downloads'), '/config')
  await type(field('/incomplete-downloads'), '/tmp/neu')
  assert.match(text(), /Doppelt eingetragen/)
  assert.equal(button('Installieren').disabled, true)

  await press(REMOVE)
  assert.equal(button(REMOVE), undefined)
  assert.equal(field('ohne-schrägstrich'), undefined)
  assert.doesNotMatch(text(), /Doppelt eingetragen|vollständigen Pfad/)
  await checked()
  await press('Installieren')
  const want = { catalogId: 'sabnzbd', ports: {}, settings: {}, extra: { ports: [], folders: [], env: [], targets: { folder_incomplete: '/tmp/neu' }, disabledFolders: { folder_downloads: true } } }
  assert.deepEqual(last('POST /apps/preflight'), want)
  const { catalogId, ports, settings, extra } = last('POST /apps')
  assert.deepEqual({ catalogId, ports, settings, extra }, want)
})

test('Installieren: wieder einbinden stellt die Eingaben her und sendet nichts Überflüssiges', async () => {
  await show(InstallModal, catalog)
  await type(field(`${DATA}/downloads`), '/DATA/Downloads')
  await press(REMOVE)
  await checked()
  assert.deepEqual(last('POST /apps/preflight').settings, {})
  await press(RESTORE)
  assert.ok(field('/DATA/Downloads') && field('/downloads'))
  await checked()
  const body = last('POST /apps/preflight')
  assert.deepEqual(body.settings, { folder_downloads: '/DATA/Downloads' })
  assert.equal(body.extra, undefined)
})

test('Installieren: alle Ordner und zusätzliche Zeilen lassen sich entfernen, ein fester Pfad nicht', async () => {
  store.lang = 'en'
  await show(InstallModal, { ...catalog, settings: [...folders(), folder('alt', 'Alt', 'Old', undefined)] })
  assert.equal(button('Remove folder: Old'), undefined)
  for (const label of ['Remove Folder “config”', 'Remove folder: Finished downloads', 'Remove folder: Incomplete downloads']) await press(label)
  assert.match(text(), /files on the host are kept/i)
  assert.match(text(), /can be lost/)
  // Der frei gewordene Pfad gehört jetzt einem eigenen Ordner.
  await press('Add folder')
  const [host, path] = all('input').slice(-2)
  await type(host, '/DATA/Own')
  await type(path, '/downloads')
  assert.doesNotMatch(text(), /Listed twice/)
  await checked()
  assert.deepEqual(last('POST /apps/preflight').extra, {
    ports: [], folders: [{ folder: '/DATA/Own', path: '/downloads', readOnly: false }], env: [],
    disabledFolders: { folder_config: true, folder_downloads: true, folder_incomplete: true },
  })
  // Kommt der Ordner zurück, ist der Pfad doppelt.
  await press('Mount again: Finished downloads')
  assert.match(text(), /Listed twice/)
  assert.equal(button('Install').disabled, true)
  await press('Remove Additional folder 1')
  assert.doesNotMatch(text(), /Listed twice/)
})

test('Bearbeiten: Entfernen allein ist eine Änderung und nimmt alle Extras mit', async () => {
  await edit({ downloads: { value: '/DATA/Downloads' } })
  assert.equal(button(SAVE).disabled, true)
  assert.equal(button(DISCARD), undefined)
  assert.doesNotMatch(text(), /Nicht eingebunden/)
  await type(field('/DATA/Downloads'), 'falsch')
  await type(field('/downloads'), '/etc')
  assert.equal(button(SAVE).disabled, true)
  await press(REMOVE)
  assert.match(text(), /Nicht eingebunden/)
  assert.match(text(), /Dateien auf dem Rechner bleiben erhalten/)
  assert.match(text(), /\/config/)
  assert.doesNotMatch(text(), /reserviert|vollständigen Pfad/)
  await press(SAVE)
  assert.deepEqual(last(PUT), { ports: {}, settings: {}, extra: extra({ disabledFolders: { folder_downloads: true } }), autoPermissions: true })
})

test('Bearbeiten: Verwerfen, erneutes Einbinden und Abbrechen ändern nichts', async () => {
  await edit({ downloads: { value: '/DATA/Downloads' } })
  await press(REMOVE)
  await press(RESTORE)
  assert.ok(field('/DATA/Downloads'))
  assert.equal(button(SAVE).disabled, true)
  assert.equal(button(DISCARD), undefined)
  await press(REMOVE)
  await press(DISCARD)
  assert.ok(field('/DATA/Downloads') && button(REMOVE))
  assert.equal(button(SAVE).disabled, true)
  await press(REMOVE)
  await press('Abbrechen')
  assert.equal(closed, 1)
  assert.equal(calls.length, 0)
})

test('Erneut verbinden: Standardordner und gespeicherter Zielpfad, auch mit neuem Ordner', async () => {
  const gone = { downloads: { disabled: true, path: '/finished' } }
  await edit(gone)
  assert.equal(button(SAVE).disabled, true)
  assert.match(text(), /Nicht eingebunden/)
  assert.match(text(), /Standardordner/)
  await press(RESTORE)
  assert.ok(field(`${DATA}/downloads`) && field('/finished'))
  await press(SAVE)
  assert.deepEqual(last(PUT), { ports: {}, settings: {}, extra: extra({ disabledFolders: { folder_downloads: false } }), autoPermissions: true })

  await edit(gone)
  await press(RESTORE)
  await type(field(`${DATA}/downloads`), '/DATA/Downloads')
  await type(field('/finished'), '/downloads')
  await press(SAVE)
  assert.deepEqual(last(PUT), {
    ports: {}, settings: { folder_downloads: '/DATA/Downloads' },
    extra: extra({ targets: { folder_downloads: '/downloads' }, disabledFolders: { folder_downloads: false } }), autoPermissions: true,
  })

  // Doch wieder entfernt: wie gespeichert, also keine Änderung.
  await edit(gone)
  await press(RESTORE)
  await press(REMOVE)
  assert.equal(button(SAVE).disabled, true)
  await press(RESTORE)
  await press(DISCARD)
  assert.ok(button(RESTORE))
})

test('Erneut verbinden: inzwischen vergebener Pfad wird gemeldet', async () => {
  await edit({ downloads: { disabled: true }, incomplete: { path: '/downloads' } })
  assert.doesNotMatch(text(), /Doppelt eingetragen/)
  await press(RESTORE)
  assert.match(text(), /Doppelt eingetragen/)
  assert.equal(button(SAVE).disabled, true)
  await type(all('input').filter((i) => i.value === '/downloads')[0], '/finished')
  assert.doesNotMatch(text(), /Doppelt eingetragen/)
  assert.equal(button(SAVE).disabled, false)
})

test('Andere Änderungen lassen entfernte Ordner in Ruhe', async () => {
  await edit({ downloads: { disabled: true } })
  await type(field('8080'), '8081')
  await press(SAVE)
  assert.deepEqual(last(PUT), { ports: { web: 8081 }, settings: {}, autoPermissions: true })

  await edit({ downloads: { disabled: true } })
  await type(field('a'), 'b')
  await type(field(`${DATA}/incomplete`), '/DATA/Neu')
  await type(field('/x'), '/downloads')
  await press(SAVE)
  assert.deepEqual(last(PUT), {
    ports: {}, settings: { folder_incomplete: '/DATA/Neu' },
    extra: { ...extra(), folders: [{ folder: '/DATA/X', path: '/downloads', readOnly: true }], env: [{ key: 'MODE', value: 'b' }] }, autoPermissions: true,
  })
})

test('Der Fokus bleibt beim Entfernen und Einbinden in der Zeile', async () => {
  await edit()
  await press(REMOVE)
  assert.equal(focused(), RESTORE)
  await press(RESTORE)
  assert.equal(focused(), REMOVE)
})
