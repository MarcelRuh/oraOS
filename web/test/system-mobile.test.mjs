// System auf dem Smartphone: Alle neun Bereiche stehen als 3x3-Raster ohne Scrollen da, breit in einer Reihe.
// Prüfung nach dem Update: Warnungen führen zu Festplatten, Speicher oder Diagnose – nur bei bekannter Ursache direkt.
import assert from 'node:assert/strict'
import { registerHooks } from 'node:module'
import { beforeEach, test } from 'node:test'
import { registerComponents } from './components.mjs'

const page = (name) => `import { createElement } from "react"; export const ${name} = () => createElement("section", { "data-page": "${name}" })`
registerComponents({
  '/lib/useApi.ts': 'export const useApi = () => ({ data: undefined, error: "", loading: true, reload: async () => {} }); export const useInterval = () => {}',
  '/lib/prefs.tsx': 'export const usePrefs = () => ({ lang: store.lang, t: (de, en) => (store.lang === "en" ? en : de) }); export const useT = () => usePrefs().t',
  '/lib/session.tsx': 'export const useSession = () => ({ isAdmin: true })',
  '/lib/events.ts': 'export const useEvents = () => {}; export const onEvent = () => () => {}',
  '/lib/uiVersion.ts': 'export const checkUi = () => false; export const reloadUi = () => false; export const useUiStale = () => false; export const useUiWatch = () => false',
  '/components/Power.tsx': 'export const openPower = () => {}',
  '/components/Saver.tsx': page('SaverCard'),
  '/components/PiHealth.tsx': page('PiCard'),
  '/pages/Network.tsx': page('NetworkTab'),
  ...Object.fromEntries(['Reports', 'SetupGuide', 'Diagnostics', 'Energy'].map((name) => [`/pages/${name}.tsx`, page(name)])),
})
registerHooks({ resolve: (name, context, next) => (name.endsWith('.css') ? { url: 'data:text/javascript,export default ""', shortCircuit: true } : next(name, context)) })

const store = {}
Object.assign(globalThis, { store, location: { pathname: '/system', search: '' } })
const { createElement: h } = await import('react')
const { renderToStaticMarkup } = await import('react-dom/server')
const { SystemPage } = await import('../src/pages/System.tsx')
const { PostCheck } = await import('../src/components/PostCheck.tsx')

beforeEach(() => { store.lang = 'de'; location.search = '' })

const labels = {
  de: ['Gerät', 'Berichte', 'Einrichten', 'Netzwerk', 'Updates', 'Energie', 'Diagnose', 'Protokoll', 'Über'],
  en: ['Device', 'Reports', 'Set up', 'Network', 'Updates', 'Energy', 'Diagnostics', 'Log', 'About'],
}
const classes = (tag) => tag.match(/class="([^"]*)"/)[1].replaceAll('&amp;', '&').split(' ')
function open(search = '') {
  location.search = search
  const html = renderToStaticMarkup(h(SystemPage))
  const [, bar, body] = html.match(/(<div[^>]*role="tablist"[^>]*>)(.*?)<\/div>/s)
  const tabs = [...body.matchAll(/(<button[^>]*role="tab"[^>]*>)(.*?)<\/button>/gs)].map(([, tag, inner]) => ({
    label: inner.replace(/<[^>]*>/g, ''), on: tag.includes('aria-selected="true"'), stop: tag.includes('tabindex="0"'), classes: classes(tag),
  }))
  return { html, bar: classes(bar), tabs, pages: [...html.matchAll(/data-page="(\w+)"/g)].map((m) => m[1]) }
}

test('Alle neun Bereiche: schmal drei Spalten ohne Scrollen, breit eine Reihe', () => {
  for (const lang of ['de', 'en']) {
    store.lang = lang
    const { html, bar, tabs } = open()
    assert.deepEqual(tabs.map((x) => x.label), labels[lang])
    for (const name of ['grid', 'grid-cols-3', '@3xl:flex']) assert.ok(bar.includes(name), name)
    for (const name of ['flex', 'overflow-x-auto', 'grid-cols-2']) assert.ok(!bar.includes(name), name)
    for (const { label, classes: c } of tabs) {
      for (const name of ['min-w-0', 'min-h-10', 'pointer-coarse:min-h-11']) assert.ok(c.includes(name), `${label}: ${name}`)
      assert.ok(!c.includes('whitespace-nowrap'), label)
    }
    // Ohne @container um die Leiste gälten die Breiten oben nie.
    assert.match(html, /^<div class="@container">/)
  }
})

test('Bestehende Adressen öffnen weiter ihren Bereich, genau ein Reiter ist per Tab erreichbar', () => {
  const targets = { device: 'Gerät', reports: 'Berichte', setup: 'Einrichten', network: 'Netzwerk', update: 'Updates', energy: 'Energie', diagnostics: 'Diagnose' }
  for (const [tab, label] of [...Object.entries(targets), ['unbekannt', 'Gerät']]) {
    const { tabs } = open('?tab=' + tab)
    assert.deepEqual(tabs.filter((x) => x.on).map((x) => x.label), [label], tab)
    assert.deepEqual(tabs.filter((x) => x.stop).map((x) => x.label), [label], tab)
  }
  assert.deepEqual(open('?tab=diagnostics').pages, ['PiCard', 'Diagnostics'])
})

function check(items, lang = 'de') {
  store.lang = lang
  const html = renderToStaticMarkup(h(PostCheck, { check: { version: '0.77.1', at: 1766800000, items }, current: '0.77.1' }))
  return { html, links: [...html.matchAll(/<a href="([^"]*)"[^>]*>([^<]*)<\/a>/g)].map((m) => [m[1], m[2]]), diagnosis: /<button[^>]*>(Diagnose öffnen|Open diagnostics)</.test(html) }
}
const storage = (reasons, state = 'warning') => [{ id: 'storage', state, reasons }]
const disks = ['/disks', 'Festplatten öffnen'], pools = ['/storage', 'Speicher öffnen']

test('Warnung zum Speicher führt je nach Ursache zu Festplatten oder Speicher', () => {
  for (const code of ['inventory', 'system_disk', 'drive_lock', 'mounts', 'swap_status', 'disk_ids', 'container']) assert.deepEqual(check(storage([code])).links, [disks], code)
  for (const code of ['zfs_missing', 'zfs_module', 'zfs_status', 'pool']) assert.deepEqual(check(storage([code])).links, [pools], code)
  // Mehrere Ursachen mit demselben Ziel ergeben einen Link.
  assert.deepEqual(check(storage(['system_disk', 'drive_lock', 'pool', 'zfs_status'])).links, [disks, pools])
  const english = check(storage(['drive_lock', 'pool']), 'en')
  assert.deepEqual(english.links, [['/disks', 'Open disks'], ['/storage', 'Open storage']])
  assert.ok(english.diagnosis)
})

test('Ohne bekannte Speicherursache bleibt es bei der Diagnose, ohne Warnung gibt es keinen Link', () => {
  const others = ['power', 'heat', 'throttle', 'memory', 'swap', 'sdBusy'].map((code) => [{ id: 'pi', state: 'warning', reasons: [code] }])
  for (const items of [...others, storage(undefined), storage([]), storage(['neu', 'toString', '__proto__', 7]), ...['database', 'docker', 'web'].map((id) => [{ id, state: 'warning' }])]) {
    const { links, diagnosis } = check(items)
    assert.deepEqual(links, [], JSON.stringify(items))
    assert.ok(diagnosis, JSON.stringify(items))
  }
  for (const items of [storage(['drive_lock'], 'ok'), storage(['no_disks'], 'unknown'), storage(['pool'], 'komisch')]) {
    const { links, diagnosis } = check(items)
    assert.deepEqual(links, [], JSON.stringify(items))
    assert.ok(!diagnosis, JSON.stringify(items))
  }
})
