// Prüft die Rubriken im App-Store: „Alle“ und „ora“ oben in den Kategorien,
// Anzahl, Adresse und Inhalt – ohne die übrigen Bereiche zu verändern.
import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import { registerHooks } from 'node:module'
import { beforeEach, test } from 'node:test'
import { registerComponents } from './components.mjs'

// Daten, Sprache und Rechte kommen aus dem Test statt vom Server.
const stubs = {
  '/lib/useApi.ts': 'export const useApi = (path) => ({ data: store.data[path], error: "", loading: !store.data[path], reload: async () => {} }); export const useInterval = () => {}',
  '/lib/prefs.tsx': 'export const usePrefs = () => ({ lang: store.lang, t: (de, en) => (store.lang === "en" ? en : de) }); export const useT = () => usePrefs().t',
  '/lib/session.tsx': 'export const useSession = () => ({ isAdmin: store.admin })',
}
registerComponents(stubs)
// Vite bindet die Gestaltung ein, für Node zählt nur das Markup.
registerHooks({ resolve: (name, context, next) => (name.endsWith('.css') ? { url: 'data:text/javascript,export default ""', shortCircuit: true } : next(name, context)) })

const app = (id, name, category) => ({ id, name, category, description: name, descriptionEn: name, version: '1', ports: [], settings: [], variables: [], memoryMB: 256, supported: true, installed: false, hostNetwork: false })
const catalog = [app('jellyfin', 'Jellyfin', ['media']), app('ora-music', 'ora-music', ['ora', 'media']), app('immich', 'Immich', ['photos', 'media']), app('vaultwarden', 'Vaultwarden', ['security'])]
const installed = [{ id: 'jf', name: 'Mein Jellyfin', catalogId: 'jellyfin', state: 'running', updateAvailable: false, custom: false, version: '1', pool: '', dataset: '', ports: {}, links: [], containers: [], busy: false, createdAt: '2026-01-01T00:00:00Z', hasIcon: false }]

const store = {}
Object.assign(globalThis, { store, location: { pathname: '/apps', search: '' } })

const { createElement } = await import('react')
const { renderToStaticMarkup } = await import('react-dom/server')
const { AppsPage } = await import('../src/pages/Apps.tsx')

beforeEach(() => Object.assign(store, { lang: 'de', admin: true, data: { '/apps': { apps: installed }, '/apps/catalog': { apps: catalog } } }))

const text = (html) => html.replace(/<[^>]*>/g, ' ').replaceAll('&amp;', '&').replace(/\s+/g, ' ').trim()

// open zeichnet eine Adresse und liest Titel, Navigation und App-Karten aus.
function open(search = '') {
  location.search = search
  const html = renderToStaticMarkup(createElement(AppsPage))
  const nav = [...html.match(/<nav.*?<\/nav>/s)[0].matchAll(/<a href="([^"]*)"([^>]*)>(.*?)<\/a>/gs)].map(([, to, attrs, body]) => ({ to, active: attrs.includes('aria-current="page"'), label: text(body) }))
  return {
    title: text(html.match(/<h1.*?<\/h1>/s)[0]),
    nav: nav.map((n) => [n.label, n.to]),
    active: nav.filter((n) => n.active).map((n) => n.to),
    cards: [...html.matchAll(/<article.*?<h3[^>]*>(.*?)<\/h3>/gs)].map((m) => m[1]),
    hero: html.includes('aria-roledescription'),
    text: text(html),
    html,
  }
}

const categories = (page) => page.nav.filter(([, to]) => to === '/apps?view=all' || to.startsWith('/apps?cat='))

test('„Alle“ und „ora“ stehen oben in den Kategorien', () => {
  assert.deepEqual(categories(open()), [
    ['Alle 4', '/apps?view=all'],
    ['ora 1', '/apps?cat=ora'],
    ['Filme & Musik 3', '/apps?cat=media'],
    ['Fotos 1', '/apps?cat=photos'],
    ['Sicherheit 1', '/apps?cat=security'],
  ])
  store.lang = 'en'
  assert.deepEqual(categories(open()).slice(0, 3).map(([label]) => label), ['All 4', 'ora 1', 'Media 3'])
})

test('„Alle“ zeigt jede App genau einmal, auch mit mehreren Kategorien', () => {
  const page = open('?view=all')
  assert.equal(page.title, 'Alle')
  assert.deepEqual(page.cards, catalog.map((a) => a.name))
  assert.deepEqual(page.active, ['/apps?view=all'])
  assert.equal(page.hero, false)
  store.lang = 'en'
  assert.equal(open('?view=all').title, 'All')
})

test('„ora“ bleibt in beiden Sprachen klein und zeigt nur eigene Apps', () => {
  for (const lang of ['de', 'en']) {
    store.lang = lang
    const page = open('?cat=ora')
    assert.equal(page.title, 'ora')
    assert.deepEqual(page.cards, ['ora-music'])
    assert.deepEqual(page.active, ['/apps?cat=ora'])
  }
  assert.ok(open('?cat=media').cards.includes('ora-music'))
})

test('Entdecken, Kategorien und installierte Apps bleiben wie bisher', () => {
  const discover = open()
  assert.equal(discover.title, 'Entdecken')
  assert.equal(discover.hero, true)
  assert.deepEqual(discover.cards, catalog.map((a) => a.name))
  assert.deepEqual(discover.active, ['/apps'])
  assert.deepEqual(open('?cat=photos').cards, ['Immich'])
  assert.equal(open('?cat=unbekannt').title, 'Entdecken')
  const mine = open('?view=installed')
  assert.equal(mine.title, 'Installiert')
  assert.deepEqual(mine.active, ['/apps?view=installed'])
  assert.match(mine.text, /Mein Jellyfin/)
})

test('Ohne passende Einträge fehlen leere Rubriken', () => {
  store.data['/apps/catalog'] = { apps: catalog.filter((a) => a.id !== 'ora-music') }
  assert.deepEqual(categories(open()).slice(0, 2).map(([label]) => label), ['Alle 3', 'Filme & Musik 2'])
  store.data['/apps/catalog'] = undefined
  assert.deepEqual(categories(open()), [])
})

const tabs = (page) => [...page.html.matchAll(/<button[^>]*role="tab"[^>]*>.*?<\/button>/gs)].map(([tab]) => ({ name: text(tab), on: tab.includes('aria-selected="true"'), focus: tab.includes('tabindex="0"') }))

test('Empfehlungen: höchstens sieben, Bekanntes zuerst, Installiertes nicht', () => {
  const many = Array.from({ length: 20 }, (_, i) => app(`extra-${i}`, `Extra ${i}`, ['media']))
  store.data['/apps/catalog'] = { apps: [...many, ...catalog, { ...app('nextcloud', 'Nextcloud', ['media']), supported: false }] }
  const list = tabs(open())
  assert.equal(list.length, 7)
  assert.deepEqual(list.slice(0, 3).map((x) => x.name), ['Immich', 'Vaultwarden', 'Extra 0'])
  assert.deepEqual(list.filter((x) => x.on || x.focus), [{ name: 'Immich', on: true, focus: true }])
  // Alle übrigen Apps stehen weiterhin genau einmal in der Liste darunter.
  assert.equal(open().cards.length, 25)
})

test('Schnellwahl führt zu denselben Kategorien wie die Seitenleiste', () => {
  const rail = (page) => [...(page.html.match(/<div[^>]*class="store-rail.*?<\/ul>/s)?.[0] ?? '').matchAll(/<a href="([^"]*)"([^>]*)>(.*?)<\/a>/gs)].map(([, to, attrs, body]) => [text(body), to, attrs.includes('aria-current="page"')])
  assert.deepEqual(rail(open('?cat=photos')), [
    ['Entdecken', '/apps', false],
    ['Alle', '/apps?view=all', false],
    ['ora', '/apps?cat=ora', false],
    ['Filme & Musik', '/apps?cat=media', false],
    ['Fotos', '/apps?cat=photos', true],
    ['Sicherheit', '/apps?cat=security', false],
  ])
  assert.deepEqual(rail(open('?view=installed')), [])
})

test('Knöpfe nennen ihre App, Laden und Fehler behaupten keinen Status', () => {
  const page = open('?view=all')
  assert.match(page.html, /aria-label="Installieren: Immich"/)
  assert.doesNotMatch(page.html, /aria-label="Installieren: Jellyfin"/)
  store.lang = 'en'
  assert.match(open('?view=all').html, /aria-label="Install: Immich"/)
  store.data['/apps'] = undefined
  const waiting = open()
  assert.deepEqual(tabs(waiting), [])
  assert.doesNotMatch(waiting.html, /aria-label="Install: /)
})

test('apps.css: nur eigene Klassen, Bewegung nur ohne reduzierte Bewegung', () => {
  const css = readFileSync(new URL('../src/pages/apps.css', import.meta.url), 'utf8').replace(/\/\*.*?\*\//gs, '')
  assert.doesNotMatch(css, /@import|url\(|infinite|@keyframes|transition:\s*all/)
  const at = css.indexOf('@media (prefers-reduced-motion: no-preference)')
  assert.ok(at > 0)
  assert.doesNotMatch(css.slice(0, at), /transition|animation/)
  for (const [, selectors] of css.matchAll(/([^{};]+)\{/g)) {
    if (selectors.trim().startsWith('@')) continue
    for (const one of selectors.split(',')) assert.match(one.trim(), /^(\.dark )?\.store-/)
  }
})
