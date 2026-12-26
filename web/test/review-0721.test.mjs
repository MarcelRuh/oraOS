// Übersicht im Alltag: Zustand führt zur Ursache, gestörte Apps stehen vorn, Knöpfe nennen ihre App.
import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import { registerHooks } from 'node:module'
import { beforeEach, test } from 'node:test'
import { registerComponents } from './components.mjs'

registerComponents({
  '/lib/useApi.ts': 'export const useApi = (path) => ({ data: store.data[path], error: "", loading: !store.data[path], reload: async () => {} }); export const useInterval = () => {}',
  '/lib/prefs.tsx': 'export const usePrefs = () => ({ lang: store.lang, t: (de, en) => (store.lang === "en" ? en : de) }); export const useT = () => usePrefs().t',
  '/lib/session.tsx': 'export const useSession = () => ({ isAdmin: store.admin })',
})
registerHooks({ resolve: (name, context, next) => (name.endsWith('.css') ? { url: 'data:text/javascript,export default ""', shortCircuit: true } : next(name, context)) })

const app = (id, state, more) => ({ id, name: id, catalogId: id, state, updateAvailable: false, custom: false, version: '1', pool: '', dataset: '', ports: {}, links: [], containers: [], busy: false, createdAt: '2026-01-01T00:00:00Z', hasIcon: false, webUrl: `http://nas/${id}`, ...more })
const store = {}
Object.assign(globalThis, { store, location: { pathname: '/apps', search: '' } })

const { createElement: h } = await import('react')
const { renderToStaticMarkup } = await import('react-dom/server')
const { AppsPage } = await import('../src/pages/Apps.tsx')
const { AppNotice } = await import('../src/pages/Dashboard.tsx')
const { HealthPill, healthLabel, healthShort, healthTarget } = await import('../src/components/Pulse.tsx')
const source = (path) => readFileSync(new URL(path, import.meta.url), 'utf8')

const apps = [app('Alpha', 'running'), app('Beta', 'partial'), app('Gamma', 'stopped'), app('Delta', 'error', { updateAvailable: true })]
beforeEach(() => Object.assign(store, { lang: 'de', admin: true, data: { '/apps': { apps }, '/apps/catalog': { apps: [] } } }))

const page = (search) => {
  location.search = search
  return renderToStaticMarkup(h(AppsPage))
}
const cards = (html) => Object.fromEntries([...html.matchAll(/<article[^>]*aria-label="([^"]*)".*?<\/article>/gs)].map((m) => [m[1], m[0]]))

test('Zustand: Jede Störung führt Admins zur passenden Seite, sonst bleibt es Text', () => {
  const levels = ['warn', 'crit'].flatMap((level) => ['pool', 'mem', 'temp', 'cpu'].map((reason) => ({ level, reason, pool: 'tank' })))
  assert.equal(healthTarget({ level: 'ok' }), undefined)
  for (const health of levels) {
    assert.equal(healthTarget(health), health.reason === 'pool' ? '/storage' : '/tasks')
    // Sichtbare Kurzform und vorgelesener Satz müssen zusammenpassen.
    for (const t of [(de) => de, (_, en) => en]) assert.ok(healthLabel(health, t).toLowerCase().includes(healthShort(health, t).toLowerCase()), healthLabel(health, t))
  }
  const pill = (health) => renderToStaticMarkup(h(HealthPill, { health }, 'x'))
  assert.match(pill(levels[0]), /^<a href="\/storage"/)
  assert.match(pill({ level: 'ok' }), /^<span/)
  store.admin = false
  assert.match(pill(levels[0]), /^<span/)
})

test('Startseite: Hinweis nur bei gestörten Apps, die schlimmste zuerst', () => {
  const notice = (list) => renderToStaticMarkup(h(AppNotice, { apps: list }))
  assert.equal(notice(undefined), '')
  assert.equal(notice([apps[0], apps[2], app('Neu', 'installing')]), '')
  assert.match(notice([apps[0], apps[1]]), /role="status".*Beta: Teilweise gestartet.*href="\/apps\?view=installed&amp;issue=Beta"/s)
  const both = notice(apps)
  assert.match(both, /role="alert".*2 Apps brauchen Aufmerksamkeit.*Delta: Fehler · Beta: Teilweise gestartet/s)
  assert.match(notice(Array.from({ length: 5 }, (_, i) => app(`A${i}`, 'error'))), /A2: Fehler und 2 weitere/)
  store.lang = 'en'
  assert.match(notice(apps), /2 apps need attention.*View apps/s)
})

test('Startseite: Karten richten sich nach ihrer eigenen Breite', () => {
  // Ohne diesen Container blieb die Übersicht am Desktop im Handy-Aufbau.
  assert.match(source('../src/pages/WidgetLayout.tsx'), /inert=\{editing\} className=\{cx\('peer @container'/)
})

test('Installiert: Gestörte Apps vorn, passende Aktionen, eindeutige Namen', () => {
  const html = page('?view=installed')
  const got = cards(html)
  assert.deepEqual(Object.keys(got), ['Delta', 'Beta', 'Alpha', 'Gamma'])
  assert.match(got.Delta, /Die App läuft nicht richtig\..*aria-label="Fehler anzeigen: Delta"/s)
  assert.doesNotMatch(got.Alpha, /Fehler anzeigen/)
  assert.match(got.Alpha, /aria-label="Öffnen: Alpha \(neuer Tab\)"/)
  // Gestoppt: starten statt eine tote Seite öffnen, und nur ein Startknopf.
  assert.doesNotMatch(got.Gamma, /Öffnen: |Neu starten: /)
  assert.equal(got.Gamma.match(/aria-label="Starten: Gamma"/g).length, 1)
  const names = [...html.matchAll(/<article.*?<\/article>/gs)].flatMap((m) => [...m[0].matchAll(/<(?:button|a)[^>]*aria-label="([^"]*)"/g)].map((x) => x[1]))
  assert.equal(new Set(names).size, names.length)
  assert.deepEqual(Object.keys(cards(page('?view=updates'))), ['Delta'])
})

test('Installiert: Automatik zeigt ihren Stand zugeklappt und nur Admins', () => {
  store.data['/apps'] = { apps: [app('Eins', 'running', { autoUpdate: true, healthCheck: { enabled: true, restarts: 0, lastRestart: 0, gaveUp: false } }), app('Zwei', 'running')] }
  const got = cards(page('?view=installed'))
  assert.match(got.Eins, /Automatik: Updates, Neustart/)
  assert.match(got.Zwei, /Automatik: aus/)
  assert.equal(got.Eins.match(/role="switch" aria-checked="true"/g).length, 2)
  store.admin = false
  assert.doesNotMatch(page('?view=installed'), /Automatik|role="switch"|Grenzen: /)
})

test('Mobile Leiste: „Mehr“ ist markiert, wenn die offene Seite keinen eigenen Platz hat', () => {
  const shell = source('../src/components/Shell.tsx')
  assert.match(shell, /const elsewhere = !!current && !entries\.some\(\(e\) => e\.app\?\.path === current\)/)
  assert.match(shell, /aria-current=\{elsewhere \? 'true' : undefined\}[^\n]*\n\s*\{elsewhere && mark\}/)
})
