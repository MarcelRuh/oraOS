// Versionen in den App-Karten: Ist und Ziel stehen immer vollständig da, nie gekürzt oder nur im Tooltip.
import assert from 'node:assert/strict'
import { registerHooks } from 'node:module'
import { beforeEach, test } from 'node:test'
import { registerComponents } from './components.mjs'

registerComponents({
  '/lib/useApi.ts': 'export const useApi = (path) => ({ data: store.data[path], error: "", loading: !!path && !store.data[path], reload: async () => {} }); export const useInterval = () => {}',
  '/lib/prefs.tsx': 'export const usePrefs = () => ({ lang: store.lang, t: (de, en) => (store.lang === "en" ? en : de) }); export const useT = () => usePrefs().t',
  '/lib/session.tsx': 'export const useSession = () => ({ isAdmin: true })',
})
registerHooks({ resolve: (name, context, next) => (name.endsWith('.css') ? { url: 'data:text/javascript,export default ""', shortCircuit: true } : next(name, context)) })

const store = {}
Object.assign(globalThis, { store, location: { pathname: '/apps', search: '' } })
const { createElement } = await import('react')
const { renderToStaticMarkup } = await import('react-dom/server')
const { AppsPage } = await import('../src/pages/Apps.tsx')

const app = (id, more) => ({ id, name: id, catalogId: id, state: 'running', updateAvailable: false, custom: false, version: 'latest-1', pool: '', dataset: '', ports: {}, links: [], containers: [], busy: false, createdAt: '2026-01-01T00:00:00Z', hasIcon: false, ...more })
const update = (id, imageVersion, newVersion, more) => app(id, { imageVersion, newVersion, updateAvailable: true, imageUpdate: true, ...more })
const long = { now: '14-vectorchord0.4.3-pgvectors0.2.0', next: 'sha256.0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef' }
const apps = [
  update('sonarr', '4.0.20.3014-ls11', '4.0.20.3014-ls12'),
  update('lang', long.now, long.next),
  update('unbekannt', '1.2.3', undefined),
  update('gleich', '1.2.3', '1.2.3'),
  update('store', undefined, undefined, { imageUpdate: false, version: '2.0.0-1', latestVersion: '2.1.0-1' }),
  update('revision', undefined, undefined, { imageUpdate: false, version: '2.0.0-1', latestVersion: '2.0.0-2' }),
  app('aktuell', { imageVersion: '10.11.0-rc.5-ubuntu-amd64-2026123001', newVersion: '99.0' }),
  app('ohne', { version: '' }),
]
beforeEach(() => Object.assign(store, { lang: 'de', data: { '/apps': { apps }, '/apps/catalog': { apps: [] } } }))

const plain = (html) => html.replace(/<[^>]*>/g, '')
const visible = (html) => plain(html).replaceAll('\u00a0', ' ')
// fields liest je Karte die Felder Version und Speicher: Klassen des Kastens und der Wert als Markup.
function fields(view) {
  location.search = `?view=${view}`
  const html = renderToStaticMarkup(createElement(AppsPage))
  return Object.fromEntries([...html.matchAll(/<article[^>]*data-app="([^"]*)".*?<\/article>/gs)].map(([card, id]) => {
    const [version, storage] = [/Version/, /Speicher|Storage/].map((name) => {
      const box = [...card.matchAll(/<div class="([^"]*)"><dt[^>]*>([^<]*)<\/dt>(<dd.*?<\/dd>)/gs)].find((m) => name.test(m[2]))
      assert.ok(box, `${id}: Feld ${name} fehlt`)
      return { box: box[1].split(' '), dd: box[3] }
    })
    return [id, { version, storage, card }]
  }))
}

test('Installiert und Updates zeigen Ist- und Zielversion ganz', () => {
  for (const view of ['installed', 'updates']) {
    for (const lang of ['de', 'en']) {
      store.lang = lang
      const got = fields(view)
      assert.equal(visible(got.sonarr.version.dd), '4.0.20.3014-ls11 → 4.0.20.3014-ls12')
      assert.equal(visible(got.lang.version.dd), `${long.now} → ${long.next}`)
      assert.equal(visible(got.store.version.dd), '2.0.0 → 2.1.0')
    }
  }
})

test('Unbekannte oder gleiche Zielversion: nur die Ist-Version, kein Pfeil', () => {
  const got = fields('installed')
  const shown = Object.fromEntries(['unbekannt', 'gleich', 'revision', 'aktuell', 'ohne'].map((id) => [id, visible(got[id].version.dd)]))
  assert.deepEqual(shown, { unbekannt: '1.2.3', gleich: '1.2.3', revision: '2.0.0', aktuell: '10.11.0-rc.5-ubuntu-amd64-2026123001', ohne: '–' })
  assert.match(got.unbekannt.card, /Update verfügbar/)
  assert.doesNotMatch(got.aktuell.card, /Update verfügbar/)
})

test('Nichts kürzt die Version, lange Tags brechen im Kasten um', () => {
  for (const [id, { version }] of Object.entries(fields('installed'))) {
    const all = [...version.box, ...[...version.dd.matchAll(/class="([^"]*)"/g)].flatMap((m) => m[1].split(' '))]
    assert.deepEqual(all.filter((c) => /truncate|ellipsis|line-clamp|overflow|nowrap|^(max-)?h-|^text-/.test(c)), [], id)
    assert.ok(all.includes('wrap-anywhere') && version.box.includes('min-w-0'), id)
    assert.doesNotMatch(version.dd, /title=/, id)
  }
})

test('Umbruch nur vor dem Pfeil: Pfeil und Ziel bleiben zusammen', () => {
  const { sonarr, lang } = fields('installed')
  for (const [{ version }, now, next] of [[sonarr, '4.0.20.3014-ls11', '4.0.20.3014-ls12'], [lang, long.now, long.next]]) {
    const [, before, classes, target] = version.dd.match(/^<dd[^>]*>(.*?)<span class="([^"]*)">(.*?)<\/span><\/dd>$/s)
    assert.equal(before, `${now} `)
    assert.equal(target, `→\u00a0${next}`)
    assert.deepEqual(classes.split(' ').sort(), ['inline-block', 'max-w-full'])
  }
})

test('Nur mit Zielversion nutzt eine schmale Karte die volle Breite, sonst bleibt alles wie gehabt', () => {
  const got = fields('installed')
  for (const [id, { version, storage, card }] of Object.entries(got)) {
    const wide = ['sonarr', 'lang', 'store'].includes(id)
    for (const { box } of [version, storage]) assert.deepEqual(box.filter((c) => c.includes('col-span')), wide ? ['col-span-2', '@xs:col-span-1'] : [], id)
    assert.match(card, /<div class="@container"><dl class="grid grid-cols-2 gap-2 text-xs">/, id)
  }
})
