// Berechtigungen einer installierten App: automatisch beim Speichern oder über den
// Reiter mit einem Knopf, ohne Neustart und immer mit der gerade geladenen Liste.
import assert from 'node:assert/strict'
import { registerHooks } from 'node:module'
import { afterEach, beforeEach, test } from 'node:test'
import { registerComponents } from './components.mjs'
import { click, document, input } from './dom.mjs'

registerComponents({
  '/components/JobProgress.tsx': 'export const JobProgress = ({ jobId, onDone }) => { store.job = { jobId, onDone }; return "Auftrag " + jobId }',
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

const PATH = '/apps/sonarr/permissions'
const store = {}
let calls, root, round, folders, config, start
Object.assign(globalThis, {
  store,
  IS_REACT_ACT_ENVIRONMENT: true,
  async fetch(url, { method = 'GET', body } = {}) {
    const call = `${method} ${url.replace('/api/v1', '')}`
    calls.push({ call, body: body && JSON.parse(body) })
    if (call === `GET ${PATH}`) return folders()
    if (call === 'GET /apps/sonarr/config') return Response.json(config)
    if (call === 'GET /files/roots') return Response.json({ roots: [] })
    return method === 'GET' ? Response.json({}) : start(call)
  },
})
globalThis.location ??= { pathname: '/apps', search: '' }

const { act, createElement } = await import('react')
const { createRoot } = await import('react-dom/client')
const { EditModal } = await import('../src/pages/Apps.tsx')

// Jede Abfrage vergibt neue IDs – so fällt jede übernommene alte ID auf.
const offer = () => {
  round++
  return Response.json({ permissionFolders: [{ id: `a${round}`, path: '/mnt/raid/Serien', uid: 1000 }, { id: `b${round}`, path: '/mnt/raid/Downloads', uid: 1000 }] })
}
const refuse = (status, message) => Response.json({ error: { code: 'conflict', message } }, { status })
const storeApp = { custom: false, compose: 'services: {}\n', env: '', ports: [], variables: [], extraPorts: [], extraFolders: [], settings: [{ key: 'tv', title: 'tv', titleEn: 'tv', type: 'folder', required: false, default: '/DATA/tv', value: '/mnt/raid/Serien', path: '/tv' }] }
const ownApp = { ...storeApp, custom: true, compose: 'services:\n  web:\n    image: nginx\n    volumes:\n      - /mnt/raid/Serien:/tv\n', settings: [] }

beforeEach(() => {
  calls = []
  round = 0
  folders = offer
  config = storeApp
  start = () => Response.json({ jobId: 'j1' }, { status: 202 })
  store.lang = 'de'
  store.job = null
})
afterEach(async () => {
  await act(async () => root?.unmount())
  root = null
  document.body.textContent = ''
})

const settle = () => act(async () => { for (let i = 0; i < 5; i++) await new Promise((done) => setImmediate(done)) })
const all = (selector) => document.body.querySelectorAll(selector)
const text = () => document.body.textContent
const button = (label) => all('button').find((b) => b.textContent.trim() === label)
const press = async (label) => {
  assert.equal(button(label)?.disabled, false, `${label} ist nicht bereit`)
  await act(async () => click(button(label)))
  await settle()
}
const open = async (tab = 'Berechtigungen') => {
  await act(async () => {
    const host = document.createElement('div')
    document.body.appendChild(host)
    root = createRoot(host)
    root.render(createElement(EditModal, { app: { id: 'sonarr', name: 'Sonarr', catalogId: 'sonarr', custom: config.custom, version: '1', pool: '', containers: [] }, onClose() {}, onDone() {} }))
  })
  await settle()
  if (tab) await press(tab)
}
const group = () => all('[data-permissions]')[0]?.getAttribute('data-permissions')
const paths = () => all('[data-permissions]').flatMap((g) => g.querySelectorAll('li')).map((li) => li.textContent)
const noBoxes = () => assert.equal(all('input').filter((i) => i.getAttribute('type') === 'checkbox').length, 0, 'keine Haken')
const count = (call) => calls.filter((c) => c.call === call).length
const writes = () => calls.filter((c) => !c.call.startsWith('GET')).map((c) => [c.call, c.body])
const SET = 'Berechtigungen aktualisieren'
const SAVE = 'Speichern und neu starten'

const both = (n) => ({ setPermissions: [`a${n}`, `b${n}`], recursivePermissions: [`a${n}`, `b${n}`] })

test('Ordner lädt erst der Reiter, das Öffnen allein setzt nichts', async () => {
  await open(null)
  assert.equal(count(`GET ${PATH}`), 0)
  await press('Berechtigungen')
  assert.equal(count(`GET ${PATH}`), 1)
  assert.deepEqual(writes(), [])
  noBoxes()
  assert.deepEqual(paths(), ['/mnt/raid/Serienoraos-share · UID 1000', '/mnt/raid/Downloadsoraos-share · UID 1000'])
  assert.equal(button(SET).disabled, false)
  assert.equal(button(SAVE), undefined, 'hier wird nichts gespeichert oder neu gestartet')
  for (const part of ['startet dabei nicht neu', 'Gespeicherte Ordner', 'UID von oraos-share', 'auch auf vorhandene Inhalte', 'dauerhaft', 'andere Dienste mit derselben UID', 'Geschützte Pfade und Links']) assert.ok(text().includes(part), part)
  assert.doesNotMatch(text(), /ungespeicherte Änderungen|Vorprüfung/)
})

test('Store-App und eigene App: ein Klick schickt alle Ordner samt Inhalt, sonst nichts', async () => {
  for (const c of [storeApp, ownApp]) {
    calls = []
    round = 0
    config = c
    await open()
    await press(SET)
    assert.deepEqual(writes(), [[`POST ${PATH}`, both(1)]])
    assert.match(text(), /Auftrag j1/)
    await act(async () => root.unmount())
    document.body.textContent = ''
  }
})

test('Speichern setzt die Berechtigungen automatisch, aus Einstellungen und aus Compose, ohne IDs', async () => {
  const note = /beim Speichern automatisch.*auch auf vorhandene Inhalte.*dauerhaft/
  await open(null)
  assert.match(text(), note)
  await act(async () => input(all('input').find((i) => i.value === '/mnt/raid/Serien'), '/mnt/raid/Neu'))
  await press(SAVE)
  assert.deepEqual(writes(), [['PUT /apps/sonarr/settings', { ports: {}, settings: { tv: '/mnt/raid/Neu' }, autoPermissions: true }]])
  await act(async () => root.unmount())
  document.body.textContent = ''

  for (const [c, label] of [[storeApp, 'Als eigene App speichern'], [ownApp, SAVE]]) {
    calls = []
    config = c
    await open('Docker Compose')
    assert.match(text(), note)
    const compose = `${c.compose}# neu\n`
    await act(async () => input(all('textarea').find((a) => a.value === c.compose), compose))
    await press(label)
    assert.deepEqual(writes(), [['PUT /apps/sonarr/compose', { compose, env: '', autoPermissions: true }]])
    assert.equal(count(`GET ${PATH}`), 0)
    await act(async () => root.unmount())
    document.body.textContent = ''
  }
})

test('Ungespeicherte Änderungen bleiben liegen und werden genannt', async () => {
  await open(null)
  await act(async () => input(all('input').find((i) => i.value === '/mnt/raid/Serien'), '/mnt/raid/Neu'))
  await press('Berechtigungen')
  assert.match(text(), /ungespeicherte Änderungen/)
  assert.ok(!text().includes('/mnt/raid/Neu'))
  await press(SET)
  assert.deepEqual(writes(), [[`POST ${PATH}`, both(1)]])
  // Auch nach Erfolg geht es zurück, sonst wären die Änderungen verloren.
  await act(async () => store.job.onDone(true))
  await press('Zurück zum Bearbeiten')
  await press('Einstellungen')
  assert.ok(all('input').some((i) => i.value === '/mnt/raid/Neu'))
  assert.equal(button(SAVE).disabled, false)
})

test('Nach einer Absage: Meldung und neue Ordnerliste, kein zweiter Versuch von allein', async () => {
  start = () => refuse(409, 'Ordner hat sich geändert.')
  await open()
  await press(SET)
  assert.match(text(), /Ordner hat sich geändert\./)
  assert.equal(count(`GET ${PATH}`), 2)
  assert.equal(count(`POST ${PATH}`), 1)
  await press(SET)
  assert.deepEqual(writes().map(([, body]) => body), [both(1), both(2)])
})

test('Bis die neue Liste da ist, ist der Knopf gesperrt', async () => {
  start = () => refuse(409, 'Ordner hat sich geändert.')
  await open()
  let answer
  folders = () => new Promise((done) => { answer = () => done(offer()) })
  await press(SET)
  assert.equal(group(), 'waiting')
  assert.equal(button(SET).disabled, true)
  await act(async () => answer())
  await settle()
  assert.equal(group(), 'ready')
  assert.equal(button(SET).disabled, false)
})

test('Nach einem gescheiterten Auftrag und nach einem Reiterwechsel gelten nur neu geladene Ordner', async () => {
  await open()
  await press(SET)
  await act(async () => store.job.onDone(false))
  let answer
  folders = () => new Promise((done) => { answer = () => done(offer()) })
  await press('Zurück zum Bearbeiten')
  assert.deepEqual(paths(), [], 'die alte Liste ist weg')
  assert.equal(button(SET).disabled, true)
  await act(async () => answer())
  await settle()
  assert.equal(button(SET).disabled, false)
  folders = offer
  await press('Docker Compose')
  await press('Berechtigungen')
  assert.equal(count(`POST ${PATH}`), 1, 'der Wechsel setzt nichts')
  await press(SET)
  assert.deepEqual(writes().at(-1), [`POST ${PATH}`, both(3)])
})

test('Ladefehler und leere Liste sind erklärt, erneut laden geht', async () => {
  folders = () => refuse(503, 'Speicher ist nicht erreichbar.')
  await open()
  assert.match(text(), /Speicher ist nicht erreichbar\./)
  assert.doesNotMatch(text(), /Keine passenden Ordner/)
  assert.equal(button(SET).disabled, true)
  folders = () => Response.json({ permissionFolders: [] })
  await press('Erneut laden')
  assert.doesNotMatch(text(), /Speicher ist nicht erreichbar\./)
  assert.match(text(), /Keine passenden Ordner/)
  assert.equal(button(SET).disabled, true)
})

test('Scheitert auch das Neuladen, gilt die alte Liste nicht mehr', async () => {
  start = () => refuse(409, 'Ordner hat sich geändert.')
  await open()
  folders = () => refuse(503, 'Speicher ist nicht erreichbar.')
  await press(SET)
  assert.match(text(), /Speicher ist nicht erreichbar\./)
  assert.deepEqual(paths(), [])
  assert.equal(button(SET).disabled, true)
  folders = offer
  await press('Erneut laden')
  assert.equal(button(SET).disabled, false)
})

test('Englisch', async () => {
  store.lang = 'en'
  await open(null)
  for (const part of ['automatically when you save', 'including existing contents', 'permanent', 'other services with the same UID', 'Protected paths and links']) assert.ok(text().includes(part), part)
  await press('Permissions')
  for (const part of ['with “Update permissions”', 'does not restart', 'Saved folders of the app', 'permanent']) assert.ok(text().includes(part), part)
  await press('Update permissions')
  assert.deepEqual(writes(), [[`POST ${PATH}`, both(1)]])
})
