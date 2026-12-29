// Sicherung auf dem Smartphone: Alle vier Bereiche stehen auf schmaler Fläche als 2x2-Raster,
// ab @lg wieder in einer Reihe – die Reiter anderer Seiten bleiben eine scrollbare Leiste.
// Die Unterseiten eines Bereichs stecken in einer beschrifteten nativen Auswahl.
import assert from 'node:assert/strict'
import { readdirSync, readFileSync } from 'node:fs'
import { registerHooks } from 'node:module'
import { beforeEach, test } from 'node:test'
import { registerComponents } from './components.mjs'

// Hier zählt nur die Navigation: Die Seiten darunter melden bloß ihren Namen.
const page = (name) => `import { createElement } from "react"; export const ${name} = () => createElement("section", { "data-page": "${name}" })`
registerComponents({
  '/lib/useApi.ts': 'export const useApi = (path) => ({ data: path === "/apps" ? { apps: [] } : undefined, error: "", loading: path !== "/apps", reload: async () => {} }); export const useInterval = () => {}',
  '/lib/prefs.tsx': 'export const usePrefs = () => ({ lang: store.lang, t: (de, en) => (store.lang === "en" ? en : de) }); export const useT = () => usePrefs().t',
  '/lib/session.tsx': 'export const useSession = () => ({ isAdmin: true })',
  '/lib/events.tsx': 'export const useEvents = () => ({ tasks: [] })',
  '/apps/Backups.tsx': page('Backups'),
  '/vms/Backups.tsx': page('VmBackups'),
  ...Object.fromEntries(['BackupProtection', 'DeviceSync', 'DriveAtlas', 'FileSync', 'FolderBackups', 'Recovery', 'Migration'].map((name) => [`/pages/${name}.tsx`, page(name)])),
})
registerHooks({ resolve: (name, context, next) => (name.endsWith('.css') ? { url: 'data:text/javascript,export default ""', shortCircuit: true } : next(name, context)) })

const store = {}
Object.assign(globalThis, { store, location: { pathname: '/backup', search: '' } })
const { createElement: h } = await import('react')
const { renderToStaticMarkup } = await import('react-dom/server')
const { Tabs } = await import('../src/components/ui.tsx')
const { BackupPage } = await import('../src/pages/Backup.tsx')

beforeEach(() => Object.assign(store, { lang: 'de' }))

const plain = (html) => html.replace(/<[^>]*>/g, '').replaceAll('&amp;', '&').trim()
const classes = (tag) => new Set(tag.match(/class="([^"]*)"/)[1].replaceAll('&amp;', '&').split(' '))
const has = (set, names, message) => names.split(' ').forEach((name) => assert.ok(set.has(name), `${message}: ${name} fehlt`))
const lacks = (set, names, message) => names.split(' ').forEach((name) => assert.ok(!set.has(name), `${message}: ${name} ist zu viel`))

// read liest Leiste, Reiter und Unterseiten so aus, wie der Browser sie bekommt.
function read(html) {
  const [, bar, body] = html.match(/(<div[^>]*role="tablist"[^>]*>)(.*?)<\/div>/s)
  const tabs = [...body.matchAll(/(<button[^>]*role="tab"[^>]*>)(.*?)<\/button>/gs)].map(([, tag, inner]) => ({
    label: plain(inner), on: tag.includes('aria-selected="true"'), stop: tag.includes('tabindex="0"'), classes: classes(tag),
  }))
  // Nur der Kopf: Die Seite darunter darf eigene Auswahlfelder haben.
  const head = html.slice(html.indexOf(body) + body.length).split('<div class="@container">')[0]
  const [, select, options] = head.match(/(<select[^>]*>)(.*?)<\/select>/s) ?? []
  const pages = [...(options ?? '').matchAll(/(<option[^>]*>)(.*?)<\/option>/gs)].map(([, tag, inner]) => ({ label: plain(inner), on: tag.includes('selected') }))
  const [, label, name] = head.match(/(<label[^>]*>)(.*?)<\/label>/s) ?? []
  const choice = select && { name: label.match(/for="([^"]+)"/)[1] === select.match(/id="([^"]+)"/)[1] ? plain(name) : '', label: classes(label), classes: classes(select) }
  return { bar: classes(bar), tabs, head, choice, pages, shown: html.match(/data-page="(\w+)"/)?.[1] }
}
const open = (search = '') => {
  location.search = search
  return renderToStaticMarkup(h(BackupPage))
}
const areas = { de: ['Sichern', 'Synchronisation', 'Schutz', 'Wiederherstellen'], en: ['Back up', 'Sync', 'Protection', 'Restore'] }

test('Reiter anderer Seiten bleiben eine scrollbare Leiste in einer Zeile', () => {
  const { bar, tabs } = read(renderToStaticMarkup(h(Tabs, { value: 'b', onChange() {}, tabs: [{ id: 'a', label: 'A' }, { id: 'b', label: 'B' }] })))
  has(bar, 'flex overflow-x-auto', 'Leiste')
  assert.ok(![...bar].some((name) => /grid|@/.test(name)), 'kein Raster ohne grid')
  for (const tab of tabs) {
    has(tab.classes, 'shrink-0 px-4 whitespace-nowrap min-h-10 pointer-coarse:min-h-11', tab.label)
    assert.ok(![...tab.classes].some((name) => name.startsWith('@') || name === 'wrap-break-word'), tab.label)
  }
})

test('Nur Sicherung, System und dessen Berichte nutzen das Raster', () => {
  const src = new URL('../src/', import.meta.url)
  const users = readdirSync(src, { recursive: true }).filter((file) => file.endsWith('.tsx') && /<Tabs(<[^>]*>)?\s[^>]*?\bgrid\b/.test(readFileSync(new URL(file.replaceAll('\\', '/'), src), 'utf8')))
  assert.deepEqual(users.map((file) => file.replaceAll('\\', '/')).sort(), ['pages/Backup.tsx', 'pages/Reports.tsx', 'pages/System.tsx'])
})

test('Sicherung: schmal zwei Spalten ohne Scrollen, breit eine Reihe', () => {
  const html = open()
  const { bar, tabs } = read(html)
  has(bar, 'grid grid-cols-2 @lg:flex @lg:overflow-x-auto', 'Leiste')
  lacks(bar, 'flex overflow-x-auto', 'Leiste')
  for (const tab of tabs) {
    has(tab.classes, 'min-w-0 wrap-break-word @lg:whitespace-nowrap min-h-10 pointer-coarse:min-h-11', tab.label)
    lacks(tab.classes, 'whitespace-nowrap px-4', tab.label)
  }
  // @lg misst die Fläche der Seite, nicht den Bildschirm: Ohne Container davor bliebe das Raster immer stehen.
  assert.ok(html.indexOf('class="@container"') >= 0 && html.indexOf('class="@container"') < html.indexOf('role="tablist"'))
})

test('Vier Bereiche ohne neue Menüpunkte, in beiden Sprachen', () => {
  for (const lang of ['de', 'en']) {
    store.lang = lang
    const { tabs, pages } = read(open())
    assert.deepEqual(tabs.map((tab) => tab.label), areas[lang])
    assert.deepEqual(pages.map((entry) => entry.label), lang === 'de' ? ['App-Daten', 'VMs', 'Ordner', 'Einstellungen'] : ['App data', 'VMs', 'Folders', 'Settings'])
  }
})

test('Jeder bisherige Link öffnet Bereich und Unterseite, genau ein Reiter ist gewählt und per Tab erreichbar', () => {
  const links = {
    apps: ['Sichern', 'App-Daten', 'Backups'], vms: ['Sichern', 'VMs', 'VmBackups'], folders: ['Sichern', 'Ordner', 'FolderBackups'], settings: ['Sichern', 'Einstellungen'],
    sync: ['Synchronisation', 'Dateien', 'FileSync'], devices: ['Synchronisation', 'Geräte', 'DeviceSync'], protection: ['Schutz', undefined, 'BackupProtection'],
    recovery: ['Wiederherstellen', 'Notfallhilfe', 'Recovery'], atlas: ['Wiederherstellen', 'Datenwege', 'DriveAtlas'], move: ['Wiederherstellen', 'Serverumzug', 'Migration'],
  }
  for (const [tab, [area, sub, shown]] of Object.entries(links)) {
    const view = read(open('?tab=' + tab))
    assert.deepEqual(view.tabs.filter((entry) => entry.on).map((entry) => entry.label), [area], tab)
    assert.deepEqual(view.tabs.filter((entry) => entry.stop).map((entry) => entry.label), [area], tab)
    assert.deepEqual(view.pages.filter((entry) => entry.on).map((entry) => entry.label), sub ? [sub] : [], tab)
    assert.equal(view.shown, shown, tab)
  }
})

test('Unterseiten: eine beschriftete Auswahl in einer Zeile, groß genug zum Tippen und ohne Knopfreihe', () => {
  for (const lang of ['de', 'en']) {
    store.lang = lang
    for (const [index, tab] of ['folders', 'devices', 'protection', 'move'].entries()) {
      const { head, choice } = read(open('?tab=' + tab))
      assert.equal([...head.matchAll(/<select/g)].length, tab === 'protection' ? 0 : 1, tab)
      assert.doesNotMatch(head, /<button|<label[^>]*sr-only/, tab)
      if (tab === 'protection') continue
      assert.equal(choice.name, areas[lang][index], tab)
      has(choice.label, 'shrink-0', 'Beschriftung')
      // min-w-0: neben der Beschriftung darf die Auswahl auf 320 px schrumpfen, text-base verhindert das Heranzoomen in iOS.
      // @max-sm:pr-2: Neben „Wiederherstellen“ schnitt der breite Rand vor dem Pfeil sonst „Serverumzug“ ab.
      has(choice.classes, 'min-w-0 w-full min-h-11 text-base @max-sm:pr-2 @lg:max-w-xs', tab)
    }
  }
})

test('Kopf: Untertitel weicht nur auf schmaler Fläche, Titel und Sicherungsübersicht bleiben', () => {
  const html = open()
  const head = html.slice(html.indexOf('@max-lg:'), html.indexOf('role="tablist"')).replaceAll('&amp;', '&')
  assert.ok(head.startsWith('@max-lg:[&_p]:hidden'))
  assert.match(head, /<h1[^>]*>.*Sicherung.*<\/h1>/s)
  assert.match(head, /<button[^>]*>.*Sicherungsübersicht.*<\/button>/s)
  assert.equal([...head.matchAll(/<p[ >]/g)].length, 1, 'nur der Untertitel ist ein Absatz')
})
