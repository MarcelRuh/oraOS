// Nach gescheiterten Abrufen: Der Fehler steht dort, wo er hingehört, mit einem Weg
// zurück, und keine Auswahl wandert von selbst weiter. Fenster und Abrufe sind echt,
// nur der Server ist nachgebaut.
import assert from 'node:assert/strict'
import { registerHooks } from 'node:module'
import { afterEach, test } from 'node:test'
import { registerComponents } from './components.mjs'
import { click, document } from './dom.mjs'

registerComponents({
  '/lib/prefs.tsx': 'export const usePrefs = () => ({ lang: "de", t: (de) => de }); export const useT = () => usePrefs().t',
  '/lib/session.tsx': 'export const useSession = () => ({ isAdmin: true })',
})
registerHooks({
  resolve: (name, context, next) => (name.endsWith('.css') ? { url: 'data:text/javascript,export default ""', shortCircuit: true } : next(name, context)),
  load(url, context, next) {
    const got = next(url, context)
    return url.endsWith('/pages/Storage.tsx') ? { ...got, source: `${got.source}\nexport { FoldersTab, SwapBackupStatus }` } : got
  },
})

const requests = [] // offene Anfragen
Object.assign(globalThis, {
  IS_REACT_ACT_ENVIRONMENT: true,
  fetch: (url, { method = 'GET', body } = {}) => new Promise((resolve) => {
    requests.push({
      call: `${method} ${String(url).replace('/api/v1', '')}`,
      body: body && JSON.parse(body),
      answer: (json, status = 200) => resolve(Response.json(json, { status })),
    })
  }),
})
globalThis.location ??= { pathname: '/', search: '' }

const { act, createElement: h, useLayoutEffect } = await import('react')
const { createRoot } = await import('react-dom/client')
const { setSession } = await import('../src/api/client.ts')
const { useApi } = await import('../src/lib/useApi.ts')
const { AppMoveModal } = await import('../src/pages/apps/Move.tsx')
const { FoldersTab, SwapBackupStatus } = await import('../src/pages/Storage.tsx')

setSession({ csrfToken: 'x' })
let root
const show = (component, props) => act(async () => {
  const host = document.createElement('div')
  document.body.appendChild(host)
  root = createRoot(host)
  root.render(h(component, props))
})
afterEach(async () => {
  await act(async () => root.unmount())
  document.body.textContent = ''
  requests.length = 0
})

const settle = () => new Promise((done) => setTimeout(done))
const answer = (call, json, status) => act(async () => {
  const at = requests.findIndex((r) => r.call === call)
  assert.ok(at >= 0, `${call} fehlt, offen: ${requests.map((r) => r.call)}`)
  requests.splice(at, 1)[0].answer(json, status)
  await settle()
})
const failure = (message) => ({ error: { code: 'internal', message } })
const all = (selector) => document.body.querySelectorAll(selector)
const text = () => document.body.textContent
const button = (label) => all('button').find((b) => b.textContent.trim() === label)
const press = (label) => act(async () => {
  assert.ok(button(label), `Knopf fehlt: ${label}`)
  click(button(label))
})

test('Ein später Fehler der alten Adresse gilt nicht für die neue', async (t) => {
  const drawn = []
  let late
  function View({ path }) {
    const { data, error, loading } = useApi(path)
    drawn.push({ path, data, error, loading })
    // Zwischen dem Zeichnen und dem Abbruch der alten Anfrage trifft deren Antwort ein.
    useLayoutEffect(() => {
      if (path === '/b') late.reject(new TypeError('alt'))
    }, [path])
    return null
  }
  const { fetch } = globalThis
  globalThis.fetch = (url) => (url.endsWith('/a') ? new Promise((_, reject) => (late = { reject })) : fetch(url))
  globalThis.IS_REACT_ACT_ENVIRONMENT = false
  try {
    root = createRoot(document.body.appendChild(document.createElement('div')))
    root.render(h(View, { path: '/a' }))
    const wait = { interval: 5, timeout: 3000 }
    await t.waitFor(() => assert.ok(late, 'die erste Anfrage läuft'), wait)
    root.render(h(View, { path: '/b' }))
    await t.waitFor(() => assert.ok(requests.some((r) => r.call === 'GET /b'), 'die zweite Anfrage läuft'), wait)
  } finally {
    globalThis.fetch = fetch
    globalThis.IS_REACT_ACT_ENVIRONMENT = true
  }
  assert.equal(drawn.at(-1).loading, true)
  await answer('GET /b', { ok: 1 })
  assert.deepEqual(drawn.filter(({ path, error }) => path === '/b' && error), [])
  assert.deepEqual(drawn.at(-1), { path: '/b', data: { ok: 1 }, error: '', loading: false })
})

test('App verschieben: Fällt das gewählte Ziel weg, rückt kein anderes von selbst nach', async () => {
  const plan = (...targets) => ({ pool: '@system', dataBytes: 1, targets })
  const tank = { pool: 'tank', freeBytes: 9e9 }
  const alt = { pool: 'alt', freeBytes: 9e9 }
  const gone = (target) => ({ pool: target.pool, problem: 'offline' })
  const picked = () => all('input').filter((i) => i.checked).map((i) => i.getAttribute('value'))
  const start = 'Anhalten und verschieben'
  const path = '/apps/test/move'

  await show(AppMoveModal, { app: { id: 'test', name: 'Test' }, onClose() {}, onJob() {} })
  // Das einzige freie Ziel ist vorgewählt, der Mensch hat es mit dem Start bestätigt.
  await answer('GET ' + path, plan(tank, gone(alt)))
  assert.deepEqual(picked(), ['tank'])
  await press(start)
  assert.deepEqual(requests.find((r) => r.call === 'POST ' + path).body, { pool: 'tank' })
  await answer('POST ' + path, failure('Speicher getrennt'), 409)
  await answer('GET ' + path, plan(gone(tank), alt))
  assert.match(text(), /Speicher getrennt/)
  assert.deepEqual(picked(), [], 'das andere Ziel ist nicht gewählt')
  assert.equal(button(start).disabled, true)

  // Nach eigener Wahl geht es weiter.
  await act(async () => click(all('input').find((i) => i.getAttribute('value') === 'alt')))
  assert.deepEqual(picked(), ['alt'])
  await press(start)
  assert.deepEqual(requests.find((r) => r.call === 'POST ' + path).body, { pool: 'alt' })
})

test('Plattentausch: Ein gescheiterter Abruf heißt nicht „Kein Ergebnis“', async () => {
  await show(SwapBackupStatus)
  await answer('GET /backup-checks', failure('Nicht erreichbar'), 500)
  assert.match(text(), /Nicht erreichbar/)
  assert.doesNotMatch(text(), /Kein Ergebnis/)
  assert.match(text(), /Prüfe zusätzlich/, 'der Hinweis bleibt')
  await press('Erneut versuchen')
  await answer('GET /backup-checks', {})
  assert.match(text(), /Kein Ergebnis verfügbar/)
  assert.equal(button('Erneut versuchen'), undefined)
})

test('Ordner: Ohne Speicherliste steht der Grund da, und ein neuer Versuch hilft', async () => {
  await show(FoldersTab)
  await answer('GET /datasets', { datasets: [] })
  assert.equal(button('Erneut versuchen'), undefined, 'noch lädt die Liste')
  await answer('GET /pools', failure('Speicher antwortet nicht'), 500)
  assert.equal(button('Ordner anlegen').disabled, true)
  assert.match(text(), /Speicher antwortet nicht/)
  await press('Erneut versuchen')
  await answer('GET /pools', { pools: [{ name: 'tank' }] })
  assert.equal(button('Ordner anlegen').disabled, false)
  assert.doesNotMatch(text(), /Speicher antwortet nicht/)
})

test('Ordner: Scheitert schon das erste Laden, lässt es sich wiederholen', async () => {
  await show(FoldersTab)
  await answer('GET /pools', failure('weg'), 500)
  await answer('GET /datasets', failure('Ordner nicht lesbar'), 500)
  assert.match(text(), /Ordner nicht lesbar/)
  await press('Erneut versuchen')
  await answer('GET /pools', { pools: [{ name: 'tank' }] })
  await answer('GET /datasets', { datasets: [] })
  assert.equal(button('Ordner anlegen').disabled, false)
  assert.doesNotMatch(text(), /nicht lesbar|weg/)
})
