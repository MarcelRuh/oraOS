import test, { beforeEach } from 'node:test'
import assert from 'node:assert/strict'
import { registerHooks } from 'node:module'
import { createElement as h } from 'react'
import { renderToStaticMarkup } from 'react-dom/server'
import { registerComponents } from './components.mjs'

// „Dateien“: je Festplatte ein Name, darunter die Ordner, die wirklich darauf liegen.
const net = (globalThis.netDrives = { data: {}, asked: [], lang: 'de' })
globalThis.localStorage = { getItem: () => null, setItem: () => {}, removeItem: () => {} }
globalThis.location = { pathname: '/files', search: '' }
registerComponents({
  '/api/client.ts': `
    export class ApiError extends Error {}
    const ask = async () => ({})
    export const api = { get: ask, post: ask, put: ask, del: ask }
    export const errorText = (e) => e.message
    export const upload = ask
    export const enc = encodeURIComponent
    export const sessionEnd = () => new AbortController().signal`,
  '/lib/useApi.ts': `
    export const useApi = (path) => {
      const net = globalThis.netDrives
      if (path) net.asked.push(path)
      return { data: path ? net.data[path] : undefined, error: '', loading: false, reload: async () => {}, set: () => {} }
    }
    export function useInterval() {}`,
  '/lib/events.ts': `export function useEvents() {}; export const onEvent = () => () => {}`,
  '/lib/prefs.tsx': `
    export const usePrefs = () => ({ lang: globalThis.netDrives.lang, t: (de, en) => (globalThis.netDrives.lang === 'de' ? de : en) })
    export const useT = () => usePrefs().t`,
  '/lib/session.tsx': `export const useSession = () => ({ isAdmin: true, user: { name: 'test' } })`,
  '/components/Power.tsx': `export const openPower = () => {}`,
})
registerHooks({ resolve: (name, context, next) => (name.endsWith('.css') ? { url: 'data:text/javascript,export default ""', shortCircuit: true } : next(name, context)) })
const { favPlace, fileDrives, placeName, rootFor } = await import('../src/lib/fileRoots.ts')
const { FilesPage } = await import('../src/pages/Files.tsx')

const de = (text) => text
const en = (_, text) => text
const SYS = '/srv/oraos-system/Files'
const OWN = '/srv/oraos-disk/Files'
const root = (kind, path, name, over) => ({ kind, path, name, totalBytes: 0, availableBytes: 0, ...over })
const data = root('system', '/DATA', 'Systemplatte')
const own = root('single', OWN, 'SSD')
const sys = root('system', SYS, 'Systemplatte')
const tank = root('pool', '/mnt/tank', 'tank')
const stick = root('usb', '/mnt/oraos/stick-21a3', 'stick')
const legacy = root('legacy', '/var/lib/oraos/apps', 'App-Daten')
const onDrive = { ...data, name: 'SSD · /DATA', dataDrive: 'SSD' }
const ownMoved = { ...own, dataDrive: 'SSD' }
// So liefert der Server die Orte: vor dem Umzug, danach und nach dem Rückweg.
const before = [data, own, tank, stick]
const after = [onDrive, ownMoved, sys, tank, stick]
const again = [data, sys, own, tank, stick]
const shape = (roots, t = de) => fileDrives(roots, t).map((drive) => [drive.label, ...drive.folders.map((folder) => folder.path)])

beforeEach(() => Object.assign(net, { data: {}, asked: [], lang: 'de' }))

test('je Festplatte ein Eintrag: Systemplatte zuerst, dann SSD, Pools und USB', () => {
  assert.deepEqual(shape(before), [['Systemplatte', '/DATA'], ['SSD', OWN], ['tank', '/mnt/tank'], ['stick', stick.path]])
  assert.deepEqual(shape(after), [['Systemplatte', SYS], ['SSD', '/DATA', OWN], ['tank', '/mnt/tank'], ['stick', stick.path]])
  assert.deepEqual(shape(again), [['Systemplatte', '/DATA', SYS], ['SSD', OWN], ['tank', '/mnt/tank'], ['stick', stick.path]])
  assert.deepEqual(shape(after, en).map(([label]) => label), ['System disk', 'SSD', 'tank', 'stick'])
  // Die Reihenfolge der Antwort ändert nichts.
  for (const roots of [before, after, again]) assert.deepEqual(shape([...roots].reverse()), shape(roots))
  assert.deepEqual(shape([]), [])
})

test('zusammen steht nur, was der Server derselben Platte zuordnet', () => {
  const twin = { ...tank, name: 'SSD' }
  const usb = { ...stick, name: 'SSD' }
  assert.deepEqual(shape([onDrive, ownMoved, twin, usb]), [['SSD', '/DATA', OWN], ['SSD', twin.path], ['SSD', usb.path]], 'gleicher Name, andere Platte')
  // Fehlt eine Seite, bleibt die andere erreichbar.
  assert.deepEqual(shape([onDrive]), [['SSD', '/DATA']])
  assert.deepEqual(shape([sys, tank]), [['Systemplatte', SYS], ['tank', '/mnt/tank']])
  // Ältere Server nennen das Laufwerk nur im Namen von /DATA.
  assert.deepEqual(shape([{ ...data, name: 'SSD · /DATA' }, own]), [['SSD', '/DATA', OWN]])
  assert.deepEqual(shape([{ ...data, name: 'Archiv · /DATA' }, own]), [['Archiv', '/DATA'], ['SSD', OWN]])
  // Kein Ort geht verloren oder steht doppelt da, der alte Datenordner bleibt wie bisher außen vor.
  for (const roots of [before, after, again]) {
    const shown = fileDrives([...roots, legacy], de).flatMap((drive) => drive.folders)
    assert.deepEqual(new Set(shown), new Set(roots))
    assert.equal(shown.length, roots.length)
  }
})

test('außerhalb der Übersicht nennt ein Ort auch seine Platte, wenn sie mehrere Ordner hat', () => {
  const names = (roots, t = de) => roots.map((r) => placeName(r, fileDrives(roots, t), t))
  assert.deepEqual(names(before), ['Systemplatte', 'SSD', 'tank', 'stick'])
  assert.deepEqual(names(after), ['SSD · DATA', 'SSD · Files', 'Systemplatte', 'tank', 'stick'])
  assert.deepEqual(names(again, en), ['System disk · DATA', 'System disk · Files', 'SSD', 'tank', 'stick'])
  assert.equal(placeName(legacy, fileDrives(after, de), de), 'App-Daten (oraOS 0.3)')
  assert.equal(placeName(stick, [], de), 'stick', 'ausgeworfen')
  assert.equal(favPlace({ path: OWN, name: 'Files' }, after, de).label, 'SSD · Files')
  assert.equal(favPlace({ path: '/DATA/AppData', name: 'AppData', key: 'appdata' }, after, de).label, 'AppData')
  assert.equal(favPlace({ path: '/mnt/tank/Bilder', name: 'Bilder' }, after, de).label, 'Bilder')
  assert.equal(rootFor(OWN + '/AppData', after).path, OWN, 'gleichnamige Ordner bleiben getrennt')
})

const text = (html) => html.replace(/<[^>]+>/g, ' ').replace(/[\u00a0\u202f]/g, ' ').replace(/\s+/g, ' ').trim()
const page = (roots, search = '', favorites = []) => {
  net.asked = []
  net.data = { '/files/roots?usb=1': { roots, favorites } }
  for (const path of ['/DATA', '/DATA/AppData', OWN, OWN + '/AppData', SYS, '/mnt/tank']) net.data['/files?path=' + encodeURIComponent(path)] = { path, entries: [] }
  location.search = search
  try {
    const html = renderToStaticMarkup(h(FilesPage))
    const places = html.match(/<nav aria-label="(?:Orte|Places)".*?<\/nav>/s)[0]
    const links = (part) => [...part.matchAll(/<a\b([^>]*)>(.*?)<\/a>/gs)].map(([, attrs, inner]) => ({ to: decodeURIComponent(attrs.match(/href="([^"]*)"/)[1]), label: text(inner), on: /aria-current="page"/.test(attrs) }))
    const crumbs = html.match(/<nav aria-label="(?:Pfad|Path)".*?<\/nav>/s)?.[0] ?? ''
    return {
      drives: links(places).filter((a) => /^\/files\?(path|drive)=/.test(a.to)),
      folders: links(html.split(places)[1].match(/<section\b.*?<\/section>/s)[0]).map(({ to, label }) => [label, to]),
      title: text(html.match(/<h1.*?<\/h1>/s)[0]),
      crumbs: text(crumbs),
      up: links(crumbs).map(({ to, label }) => [label, to]),
      // Der Verlauf rendert die Ansicht beim ersten Mal doppelt.
      asked: [...new Set(net.asked)].filter((path) => path.startsWith('/files?path=')).map((path) => decodeURIComponent(path.slice(12))),
    }
  } finally {
    location.search = ''
  }
}
const at = (path) => '?path=' + encodeURIComponent(path)
const on = (path) => '?drive=' + encodeURIComponent(path)

test('Speicherplatz je Platte nach dem Umzug von /DATA, auch bei voller Platte und fehlender Größe', () => {
  const roots = [
    onDrive,
    { ...ownMoved, totalBytes: 1e12, availableBytes: 700e9 },
    { ...sys, totalBytes: 256e9, availableBytes: 42.5e9 },
    { ...tank, totalBytes: 8e12, availableBytes: 0 },
    { ...stick, totalBytes: 32e9, availableBytes: 12e9 },
  ]
  const labels = () => page(roots, on(OWN)).drives.map((a) => a.label)
  assert.deepEqual(labels(), ['Systemplatte 42,5 GB frei von 256 GB', 'SSD 700 GB frei von 1 TB', 'tank 0 B frei von 8 TB', 'stick 12 GB frei von 32 GB'])
  net.lang = 'en'
  assert.deepEqual(labels(), ['System disk 42.5 GB free of 256 GB', 'SSD 700 GB free of 1 TB', 'tank 0 B free of 8 TB', 'stick 12 GB free of 32 GB'])
})

for (const lang of ['de', 'en']) test(`ohne Größenangabe zeigt die Seitenleiste nur Namen und führt auf die Platte (${lang})`, () => {
  net.lang = lang
  const disk = lang === 'de' ? 'Systemplatte' : 'System disk'
  const list = (roots) => page(roots, at('/mnt/tank')).drives.map(({ label, to }) => [label, to])
  assert.deepEqual(list(before), [[disk, '/files?path=/DATA'], ['SSD', '/files?path=' + OWN], ['tank', '/files?path=/mnt/tank'], ['stick', '/files?path=' + stick.path]])
  assert.deepEqual(list(after), [[disk, '/files?path=' + SYS], ['SSD', '/files?drive=' + OWN], ['tank', '/files?path=/mnt/tank'], ['stick', '/files?path=' + stick.path]])
  assert.deepEqual(list(again), [[disk, '/files?drive=' + SYS], ['SSD', '/files?path=' + OWN], ['tank', '/files?path=/mnt/tank'], ['stick', '/files?path=' + stick.path]])
})

for (const lang of ['de', 'en']) test(`die Platte zeigt ihre beiden Ordner, ohne dafür einen Ordner zu lesen (${lang})`, () => {
  net.lang = lang
  const disk = lang === 'de' ? 'Systemplatte' : 'System disk'
  const ssd = page(after, on(OWN))
  assert.deepEqual(ssd.folders, [['DATA', '/files?path=/DATA'], ['Files', '/files?path=' + OWN]])
  assert.deepEqual([ssd.title, ssd.crumbs, ssd.asked], ['SSD', '/ SSD', []])
  assert.deepEqual(ssd.drives.filter((a) => a.on).map((a) => a.label), ['SSD'])
  const system = page(again, on(SYS))
  assert.deepEqual(system.folders, [['DATA', '/files?path=/DATA'], ['Files', '/files?path=' + SYS]])
  assert.deepEqual([system.title, system.crumbs, system.asked], [disk, '/ ' + disk, []])
})

test('Brotkrumen führen vom Ordner über DATA oder Files zurück auf die Platte', () => {
  const deep = page(after, at('/DATA/AppData'))
  assert.equal(deep.crumbs, '/ SSD / DATA / AppData')
  assert.deepEqual(deep.up, [['SSD', '/files?drive=' + OWN], ['DATA', '/files?path=/DATA']])
  assert.deepEqual(deep.asked, ['/DATA/AppData'])
  const mine = page(after, at(OWN + '/AppData'))
  assert.equal(mine.crumbs, '/ SSD / Files / AppData')
  assert.deepEqual(mine.up, [['SSD', '/files?drive=' + OWN], ['Files', '/files?path=' + OWN]])
  assert.deepEqual([page(after, at('/DATA')).title, page(after, at(OWN)).title], ['DATA', 'Files'])
  // Nur ein Ordner auf der Platte: kein Zwischenschritt.
  assert.equal(page(before, at('/DATA/AppData')).crumbs, '/ Systemplatte / AppData')
  assert.equal(page(after, at(SYS)).crumbs, '/ Systemplatte')
})

test('markiert ist immer die Platte, auf der man gerade ist', () => {
  const marked = (roots, search, favs) => page(roots, search, favs).drives.filter((a) => a.on).map((a) => a.label)
  for (const place of [on(OWN), at('/DATA'), at('/DATA/AppData'), at(OWN), at(OWN + '/AppData')]) assert.deepEqual(marked(after, place), ['SSD'], place)
  assert.deepEqual(marked(after, at(SYS)), ['Systemplatte'])
  assert.deepEqual(marked(again, at('/DATA')), ['Systemplatte'])
  assert.deepEqual(marked(after, at(OWN), [{ path: OWN, name: 'Files' }]), ['SSD · Files'], 'der Favorit geht vor')
})

test('direkte Links öffnen auch nach einem Umzug den richtigen Ort', () => {
  // „Dateien“ ohne Ort beginnt auf der ersten Platte.
  assert.equal(page(before).title, 'Systemplatte')
  assert.deepEqual(page(before).asked, ['/DATA'])
  assert.deepEqual(page(again).folders.map(([label]) => label), ['DATA', 'Files'])
  assert.deepEqual(page([onDrive, ownMoved]).folders.map(([label]) => label), ['DATA', 'Files'])
  // Jeder Ordner der Platte findet sie, auch wenn nur noch einer da ist.
  assert.equal(page(after, on('/DATA')).title, 'SSD')
  assert.deepEqual([page(before, on(OWN)).title, page(before, on(OWN)).asked], ['SSD', [OWN]])
  assert.deepEqual(page(after, on(SYS)).asked, [SYS])
  // Eine fehlende Platte wird nie still durch eine andere ersetzt.
  assert.deepEqual(page([data, tank], on(OWN)).asked, [OWN])
  assert.deepEqual(page([legacy]).asked, [legacy.path])
  assert.deepEqual(page([stick]).asked, [])
})
