// App-Fehler ohne Protokoll: Karte und Startseite nennen die Ursache, der Dialog erklärt sie.
import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import { registerHooks } from 'node:module'
import { beforeEach, test } from 'node:test'
import { registerComponents } from './components.mjs'

registerComponents({
  '/lib/useApi.ts': 'export const useApi = (path) => ({ data: store.data[path], error: store.errors[path] ?? "", loading: !!path && !store.data[path] && !store.errors[path], reload: async () => {} }); export const useInterval = () => {}',
  '/lib/prefs.tsx': 'export const usePrefs = () => ({ lang: store.lang, t: (de, en) => (store.lang === "en" ? en : de) }); export const useT = () => usePrefs().t',
  '/lib/session.tsx': 'export const useSession = () => ({ isAdmin: store.admin })',
  '/pages/WidgetLayout.tsx': 'export const WidgetLayout = ({ banner }) => banner',
})
registerHooks({ resolve: (name, context, next) => (name.endsWith('.css') ? { url: 'data:text/javascript,export default ""', shortCircuit: true } : next(name, context)) })

const store = {}
Object.assign(globalThis, { store, location: { pathname: '/apps', search: '' } })
const { createElement: h } = await import('react')
const { renderToStaticMarkup } = await import('react-dom/server')
const { AppsPage } = await import('../src/pages/Apps.tsx')
const { AppNotice, DashboardPage } = await import('../src/pages/Dashboard.tsx')
const { appCause, byUrgency, issueHref, needsAttention, withoutLogHint } = await import('../src/pages/apps/attention.ts')

const de = (text) => text
const en = (_, text) => text
const issue = (code, title, titleEn, more) => ({ code, title, titleEn, detail: `Einzelheit ${code}`, detailEn: `Detail ${code}`, hint: `Abhilfe ${code}`, hintEn: `Fix ${code}`, ...more })
const port = issue('port_busy', 'Port 8096 ist belegt', 'Port 8096 is in use', { container: 'jellyfin-web', exitCode: 125 })
const fixed = issue('ok', 'Kein Fehler gefunden', 'No error found')
const app = (id, state, more) => ({ id, name: id, catalogId: id, state, updateAvailable: false, custom: false, version: '1', pool: '', dataset: '', ports: {}, links: [], containers: [], busy: false, createdAt: '2026-01-01T00:00:00Z', hasIcon: false, webUrl: `http://nas/${id}`, ...more })
const apps = [app('Ruhig', 'running'), app('Läuft', 'running', { issue: port }), app('Aus', 'stopped', { issue: port }), app('Teil', 'partial'), app('Kaputt', 'error', { message: 'Die App konnte nicht gestartet werden. Oft ist ein Port doch belegt – die Protokolle der App zeigen mehr.' })]
beforeEach(() => Object.assign(store, { admin: true, lang: 'de', errors: {}, data: { '/apps': { apps }, '/apps/catalog': { apps: [] } } }))

const page = (search) => {
  location.search = search
  return renderToStaticMarkup(h(AppsPage))
}
const cards = (html) => Object.fromEntries([...html.matchAll(/<article[^>]*aria-label="([^"]*)".*?<\/article>/gs)].map((m) => [m[1], m[0]]))
const dialog = (html) => [...html.matchAll(/<dialog.*?<\/dialog>/gs)].map((m) => m[0]).find((d) => /Fehler: |Error: /.test(d)) ?? ''
const diagnosis = (id) => `/apps/${encodeURIComponent(id)}/diagnosis`

test('Aufmerksamkeit: auch laufende oder gestoppte Apps mit Befund, „ok“ zählt nicht', () => {
  assert.deepEqual(apps.filter(needsAttention).map((a) => a.id), ['Läuft', 'Aus', 'Teil', 'Kaputt'])
  assert.equal(needsAttention(app('x', 'running', { issue: fixed })), false)
  assert.deepEqual(byUrgency(apps).map((a) => a.id), ['Kaputt', 'Läuft', 'Aus', 'Teil', 'Ruhig'])
})

test('Ursache: Befund vor Meldung, nie ein Verweis aufs Protokoll', () => {
  assert.equal(appCause(app('x', 'error', { issue: port, message: 'Alt.' }), de), port.title)
  assert.equal(appCause(app('x', 'error', { issue: port, message: 'Alt.' }), en), port.titleEn)
  for (const hint of ['Details stehen im Systemprotokoll.', 'Einzelheiten stehen im Systemprotokoll.', 'Die Protokolle der App zeigen mehr.', 'Details stehen im Protokoll.', 'Oft ist ein Port doch belegt – die Protokolle der App zeigen mehr.']) {
    assert.equal(withoutLogHint(`Das ging schief. ${hint}`), 'Das ging schief.')
    assert.equal(withoutLogHint(hint), '')
    assert.equal(appCause(app('x', 'error', { message: hint }), de), 'Die App läuft nicht richtig.')
    assert.equal(appCause(app('x', 'running', { message: hint }), de), '')
  }
  for (const text of ['Als Protokoll gehen nur TCP und UDP.', 'Das Protokoll der Wiederherstellung ist nicht lesbar. Bitte den Speicher prüfen.']) assert.equal(withoutLogHint(text), text)
  assert.equal(appCause(app('x', 'partial'), en), 'Some parts of the app are not running.')
  assert.equal(appCause(app('x', 'running'), de), '')
})

test('Karte: Ursache und „Fehler anzeigen“, Protokoll bleibt der eigene Knopf', () => {
  const got = cards(page('?view=installed'))
  for (const id of ['Läuft', 'Aus', 'Teil', 'Kaputt']) assert.match(got[id], new RegExp(`aria-label="Fehler anzeigen: ${id}"`))
  for (const id of Object.keys(got)) assert.match(got[id], new RegExp(`aria-label="Protokoll: ${id}"`))
  assert.match(got.Kaputt, /<h2[^>]*>Kaputt<\/h2>/)
  assert.doesNotMatch(got.Ruhig, /Fehler anzeigen/)
  assert.match(got['Läuft'], /Port 8096 ist belegt/)
  assert.match(got.Kaputt, />Die App konnte nicht gestartet werden\.</)
  store.lang = 'en'
  assert.match(cards(page('?view=installed'))['Läuft'], /Port 8096 is in use.*aria-label="Show error: Läuft"/s)
})

test('Aufgegebene Neustarts verweisen nicht mehr ins Protokoll', () => {
  store.data['/apps'] = { apps: [app('Eins', 'running', { issue: port, healthCheck: { enabled: true, restarts: 3, lastRestart: 1, gaveUp: true } })] }
  const got = cards(page('?view=installed')).Eins
  assert.match(got, /oraOS versucht es nicht weiter/)
  assert.doesNotMatch(got, /ins Protokoll/)
})

test('Startseite: Eine betroffene App führt direkt zu ihrem Fehler', () => {
  const notice = (list) => renderToStaticMarkup(h(AppNotice, { apps: list }))
  assert.equal(notice([app('x', 'running', { issue: fixed })]), '')
  const one = notice([apps[0], app('a&b', 'running', { issue: port })])
  assert.match(one, /role="status".*a&amp;b: Port 8096 ist belegt.*href="\/apps\?view=installed&amp;issue=a%26b"[^>]*>Fehler anzeigen</s)
  assert.match(notice(apps), /role="alert".*4 Apps brauchen Aufmerksamkeit.*Kaputt: Fehler · Läuft: Port 8096 ist belegt · Aus: .*href="\/apps\?view=installed"[^>]*>Apps ansehen</s)
  store.lang = 'en'
  assert.match(notice([apps[3]]), /Teil: .*>Show error</s)
})

const home = (list) => renderToStaticMarkup(h(DashboardPage, {
  apps: { data: list && { apps: list } }, pools: { states: [] }, active: true,
}))
const sonarr = app('Sonarr', 'running', { updateAvailable: true, imageUpdate: true })

test('Home zeigt ein verfügbares App-Update unabhängig von den Kacheln nur für Admins', () => {
  const hint = /href="\/apps\?view=updates"/
  assert.doesNotMatch(home(), hint)
  assert.doesNotMatch(home([]), hint)
  const html = home([apps[0], sonarr])
  assert.match(html, /role="status".*Update für Sonarr verfügbar.*href="\/apps\?view=updates"[^>]*>Zu den App-Updates</s)
  assert.doesNotMatch(home([{ ...sonarr, updateAvailable: false }]), hint)
  store.admin = false
  assert.doesNotMatch(home([sonarr]), hint)
})

test('Home zählt alle App-Updates einmal und zeigt weiterhin App-Fehler an', () => {
  const list = [apps[0], apps[4], sonarr, app('Zwei', 'stopped', { updateAvailable: true })]
  const html = home(list)
  assert.match(html, /Fehler anzeigen/)
  assert.match(html, /2 App-Updates verfügbar/)
  assert.equal(html.match(/href="\/apps\?view=updates"/g)?.length, 1)
  store.lang = 'en'
  assert.match(home(list), /2 app updates available.*View app updates/s)
  assert.match(home([sonarr]), /Update available for Sonarr/)
})

test('Dialog: Adresse öffnet ihn, erklärt Ursache und Abhilfe in beiden Sprachen', () => {
  store.data[diagnosis('Läuft')] = port
  const href = issueHref('Läuft')
  assert.equal(href, '/apps?view=installed&issue=L%C3%A4uft')
  const got = dialog(page(href.slice(5)))
  assert.match(got, /Fehler: Läuft.*Port 8096 ist belegt.*Einzelheit port_busy.*Das hilft.*Abhilfe port_busy.*jellyfin-web.*125.*Erneut prüfen/s)
  assert.doesNotMatch(got, /Protokoll/)
  store.lang = 'en'
  assert.match(dialog(page(href.slice(5))), /Error: Läuft.*Port 8096 is in use.*Detail port_busy.*What to do.*Fix port_busy.*Exit code.*Check again/s)
  assert.equal(issueHref('x', 'updates'), '/apps?view=updates&issue=x')
  // Ohne oder mit fremder Kennung bleibt die Liste einfach stehen.
  assert.equal(dialog(page('?view=installed')), '')
  assert.equal(dialog(page('?view=installed&issue=weg')), '')
})

test('Dialog: Laden, Ladefehler und inzwischen behoben', () => {
  const open = (id) => dialog(page(`?view=installed&issue=${encodeURIComponent(id)}`))
  assert.match(open('Teil'), /Wird geladen/)
  // Den bekannten Befund gibt es sofort, die Prüfung läuft daneben.
  assert.match(open('Läuft'), /Wird geprüft.*Abhilfe port_busy/s)
  store.errors[diagnosis('Teil')] = 'Auf dem Server ist ein Fehler passiert. Details stehen im Protokoll.'
  const failed = open('Teil')
  assert.match(failed, /role="alert".*Die Prüfung ist fehlgeschlagen.*Auf dem Server ist ein Fehler passiert\./s)
  assert.doesNotMatch(failed, /Protokoll|zuletzt bekannte/)
  store.errors[diagnosis('Läuft')] = 'Keine Verbindung.'
  assert.match(open('Läuft'), /role="alert".*Keine Verbindung\..*zuletzt bekannte.*Abhilfe port_busy/s)
  store.errors = {}
  store.data[diagnosis('Läuft')] = fixed
  const ok = open('Läuft')
  assert.match(ok, /role="status".*Kein Fehler gefunden.*Einzelheit ok/s)
  assert.doesNotMatch(ok, /port_busy|Das hilft/)
})

test('Dialog fragt nur die Diagnose ab, nie das Protokoll', () => {
  const src = readFileSync(new URL('../src/pages/apps/Issue.tsx', import.meta.url), 'utf8')
  assert.match(src, /\/diagnosis`/)
  assert.doesNotMatch(src, /\/logs/)
})
