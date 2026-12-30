import test, { beforeEach } from 'node:test'
import assert from 'node:assert/strict'
import { registerHooks } from 'node:module'
import { createElement as h } from 'react'
import { renderToStaticMarkup } from 'react-dom/server'
import { registerComponents } from './components.mjs'

const net = (globalThis.netSingle = { data: {}, errors: {}, asked: [], lang: 'de' })
globalThis.localStorage = { getItem: () => null, setItem: () => {}, removeItem: () => {} }
globalThis.location = { pathname: '/', search: '' }
registerComponents({
  '/api/client.ts': `
    export class ApiError extends Error {}
    const ask = async () => ({})
    export const api = { get: ask, post: ask, put: ask, del: ask }
    export const errorText = (e) => e.message
    export const enc = encodeURIComponent
    export const sessionEnd = () => new AbortController().signal`,
  '/lib/useApi.ts': `
    export const useApi = (path) => {
      const net = globalThis.netSingle
      if (path) net.asked.push(path)
      return { data: path ? net.data[path] : undefined, error: (path && net.errors[path]) || '', loading: false, reload: async () => {}, set: () => {} }
    }
    export function useInterval() {}`,
  '/lib/events.ts': `export function useEvents() {}; export const onEvent = () => () => {}`,
  '/lib/useFileSync.ts': `export const useFileSync = () => ({ data: undefined, error: '', busy: '', act: async () => {} })`,
  '/lib/prefs.tsx': `
    export const usePrefs = () => ({ lang: globalThis.netSingle.lang, t: (de, en) => (globalThis.netSingle.lang === 'de' ? de : en) })
    export const useT = () => usePrefs().t`,
  '/lib/session.tsx': `export const useSession = () => ({ isAdmin: true, user: { name: 'test' } })`,
  '/components/Power.tsx': `export const openPower = () => {}`,
})
registerHooks({ resolve: (name, context, next) => (name.endsWith('.css') ? { url: 'data:text/javascript,export default ""', shortCircuit: true } : next(name, context)) })
const lib = await import('../src/lib/singleStorage.ts')
const { rootLabel, rootIcon } = await import('../src/lib/fileRoots.ts')
const { driveGroups, driveState } = await import('../src/components/DriveMap.tsx')
const { SingleDrive } = await import('../src/components/SingleDrive.tsx')
const { StoragePage } = await import('../src/pages/Storage.tsx')
const { StorageWidget } = await import('../src/pages/Dashboard.tsx')

const de = (text) => text
const en = (_, text) => text
const GB = 1e9
const text = (html) => html.replace(/<[^>]+>/g, ' ').replace(/[\u00a0\u202f]/g, ' ').replace(/\s+/g, ' ')
const show = (component, props) => renderToStaticMarkup(h(component, props))
const disk = (over = {}) => ({ devPath: '/dev/sdb', byId: 'ata-ssd', model: 'Test SSD', serial: 'SER-1', sizeBytes: 1000 * GB, role: 'available', hasData: false, rotational: false, removable: false, transport: 'sata', ...over })
const single = (over = {}) => ({ name: 'SSD', byId: 'ata-ssd', path: '/srv/oraos-disk/Files', online: true, totalBytes: 1000 * GB, availableBytes: 700 * GB, state: 'ready', ...over })
const view = (...disks) => ({ system: { totalBytes: 200 * GB, availableBytes: 150 * GB }, disks })
const root = (over = {}) => ({ path: '/DATA', name: 'Systemplatte', kind: 'system', totalBytes: 200 * GB, availableBytes: 150 * GB, ...over })
const pool = (over = {}) => ({ name: 'tank', health: 'ONLINE', layout: 'mirror', sizeBytes: 2000 * GB, usedBytes: 500 * GB, availableBytes: 1500 * GB, vdevs: [], ...over })

beforeEach(() => Object.assign(net, { data: {}, errors: {}, asked: [], lang: 'de' }))

test('zur Einrichtung stehen nur leere, eindeutig erkennbare Platten', () => {
  const good = disk()
  const bad = [disk({ role: 'system' }), disk({ role: 'pool' }), disk({ role: 'in_use' }), disk({ hasData: true }), disk({ serial: '' }), disk({ byId: '' })]
  assert.deepEqual(lib.eligibleDisks([good, ...bad]), [good])
  assert.deepEqual(lib.eligibleDisks(undefined), [])
})

test('Name folgt der Regel des Servers', () => {
  for (const ok of ['SSD', 'Meine SSD 2', 'Größe', 'ä'.repeat(48), '日本']) assert.equal(lib.nameProblem(ok, ['tank'], de), '', ok)
  for (const bad of ['', '.', '..', 'a/b', 'a\\b', 'a\nb', 'a\u00a0b', 'a\u200bb', 'x'.repeat(49), 'TANK']) assert.notEqual(lib.nameProblem(bad, ['tank'], de), '', JSON.stringify(bad))
  assert.match(lib.nameProblem('', [], en), /Enter a name/)
})

test('nach dem Umzug tragen Ordner und @system den Namen des Laufwerks', () => {
  const moved = root({ name: 'SSD · /DATA' })
  assert.equal(rootLabel(root(), en), 'System disk')
  assert.equal(rootLabel(moved, en), 'SSD · /DATA')
  assert.equal(lib.systemStorage([root()], en), 'System disk')
  assert.equal(lib.systemStorage([moved], de), 'SSD')
  assert.equal(lib.systemStorage(undefined, de), 'Systemplatte')
  assert.ok(rootIcon.single.icon)
})

test('jede Platte zählt auf der Startseite genau einmal', () => {
  const pools = [pool()]
  const before = lib.homeTotal(lib.homeDrives(view(single()), [root()], de), pools)
  assert.equal(before.size, 3200 * GB)
  // Nach dem Umzug meldet /DATA die SSD, die Summe darf sich dadurch nicht ändern.
  const moved = lib.homeDrives(view(single({ state: 'active' })), [root({ name: 'SSD · /DATA', totalBytes: 1000 * GB, availableBytes: 700 * GB })], de)
  assert.deepEqual(moved.map((d) => d.name), ['Systemplatte', 'SSD'])
  assert.deepEqual(lib.homeTotal(moved, pools), before)
  // Ohne Verbindung bleibt es sichtbar, zählt aber nicht mit.
  const off = lib.homeDrives(view(single({ online: false })), undefined, de)
  assert.equal(off[1].offline, true)
  assert.equal(lib.homeTotal(off, []).size, 200 * GB)
  // Ersatz, solange die Auskunft fehlt
  assert.deepEqual(lib.homeDrives(undefined, [root(), root({ kind: 'pool', name: 'tank' })], de).map((d) => d.totalBytes), [200 * GB])
})

test('Systemplatte nimmt nach dem Umzug nicht den Platz von /DATA an', () => {
  const none = { totalBytes: 0, availableBytes: 0 }
  assert.equal(lib.systemRoom(view(), root()).totalBytes, 200 * GB)
  assert.equal(lib.systemRoom({ system: none, disks: [] }, root()).totalBytes, 200 * GB)
  assert.equal(lib.systemRoom({ system: none, disks: [single({ state: 'active' })] }, root()), undefined)
  assert.equal(lib.systemRoom(undefined, undefined), undefined)
})

const card = (v, ...free) => show(SingleDrive, { view: v, freeCount: free.length ? free[0] : 1, onSetup() {}, onView() {} })

test('ohne Einzellaufwerk: einrichten, ohne leere Platte mit Begründung gesperrt', () => {
  assert.doesNotMatch(card(view()), /disabled=""/)
  assert.match(card(view(), 0), /disabled=""/)
  assert.match(text(card(view(), 0)), /Laufwerke mit Daten werden hier nicht angeboten/)
  // Plattenliste fehlt noch: gesperrt, aber ohne falsche Aussage
  assert.match(card(view(), undefined), /disabled=""/)
  assert.doesNotMatch(text(card(view(), undefined)), /leeres Laufwerk/)
})

for (const lang of ['de', 'en']) test(`jeder Stand sagt, wo die Daten liegen (${lang})`, () => {
  net.lang = lang
  const cases = [
    [single(), 'ready', /noch auf der Systemplatte|still on the system disk/, /hierher umziehen|Move \/DATA here/],
    [single({ state: 'pending' }), 'pending', /normal weiter nutzen|keep using everything/, /Jetzt neu starten|Restart now/],
    [single({ state: 'active' }), 'active', /als Kopie auf der Systemplatte|as a copy on the system disk/, /\/DATA öffnen|Open \/DATA/],
    [single({ state: 'failed', error: 'rsync 23' }), 'failed', /unverändert auf der Systemplatte|unchanged on the system disk/, /erneut versuchen|Try the move again/],
  ]
  for (const [d, state, where, action] of cases) {
    const html = card(view(d))
    assert.match(html, new RegExp(`data-single="${state}"`))
    assert.match(text(html), where)
    assert.match(text(html), action)
  }
  assert.match(text(card(view(cases[3][0]))), /rsync 23/)
  for (const i of [1, 2]) assert.doesNotMatch(text(card(view(cases[i][0]))), /umziehen …|Move \/DATA here|erneut|again/)
})

test('nicht verbunden: kein Umzug, kein Ordner, Warnung vor dem Formatieren', () => {
  for (const state of ['ready', 'pending', 'active', 'failed']) {
    const html = card(view(single({ state, online: false, totalBytes: 0, availableBytes: 0 })))
    assert.match(html, /data-single="offline"/)
    assert.match(text(html), /Nicht verbunden.*Formatiere das Laufwerk nicht neu/)
    assert.doesNotMatch(html, /<button|<a /, state)
  }
})

test('Laufwerkskarte führt das Einzellaufwerk mit Namen statt unter „Andere“', () => {
  const disks = [disk({ devPath: '/dev/sda', byId: 'sys', role: 'system' }), disk({ role: 'in_use' })]
  assert.deepEqual(driveGroups(disks, []).map((g) => g.kind).sort(), ['other', 'system'])
  const own = driveGroups(disks, [], single()).find((g) => g.kind === 'single')
  assert.equal(own.drives[0].disk.byId, 'ata-ssd')
  assert.equal(driveGroups(disks, [], single()).flatMap((g) => g.drives).length, 2)
  assert.equal(driveState(own.drives[0], de).tone, 'ok')
  assert.equal(driveState(driveGroups(disks, [], single({ online: false })).find((g) => g.kind === 'single').drives[0], en).tone, 'crit')
})

const page = (over = {}) => {
  net.data = { '/pools': { zfsAvailable: true, pools: [] }, '/disks': { disks: [disk()] }, '/files/roots': { roots: [root()] }, '/storage/single': view(), ...over }
  return show(StoragePage)
}

test('Speicher zeigt das Einzellaufwerk mit und ohne ZFS, nicht im Container', () => {
  assert.match(text(page()), /Einzellaufwerk.*Laufwerk einrichten.*Noch kein Speicher angelegt/)
  assert.match(page({ '/pools': { zfsAvailable: false, pools: [] } }), /data-single="none"/)
  assert.doesNotMatch(page({ '/disks': { disks: [], container: true } }), /data-single/)
  const has = text(page({ '/storage/single': view(single()), '/disks': { disks: [disk({ role: 'in_use' })] } }))
  assert.match(has, /SSD/)
  assert.doesNotMatch(has, /Noch kein Speicher angelegt|Laufwerk einrichten/)
})

test('Speicher: nach dem Umzug führt die Systemplatte nicht mehr zu /DATA', () => {
  const links = (html) => (html.match(/href="[^"]*%2FDATA(?:"|&)/g) ?? []).length
  assert.equal(links(page()), 1)
  const html = page({ '/storage/single': view(single({ state: 'active' })), '/files/roots': { roots: [root({ name: 'SSD · /DATA' })] } })
  assert.equal(links(html), 1)
  assert.match(text(html), /Systemplatte.*200 GB/)
})

test('Speicher: Fehler beim Laden bleibt sichtbar und lässt den Rest stehen', () => {
  net.errors = { '/storage/single': 'weg' }
  const html = text(page({ '/storage/single': undefined }))
  assert.match(html, /Das Einzellaufwerk konnte nicht geladen werden\. weg Erneut versuchen/)
  assert.match(html, /Systemplatte/)
})

const home = (over = {}, pools = []) => {
  net.data = { '/storage/single': view(single()), '/files/roots': { roots: [root()] }, ...over }
  net.asked = []
  return text(show(StorageWidget, { pools: { data: { pools }, error: '' } }))
}

test('Startseite: System, Einzellaufwerk, dann Pools', () => {
  assert.match(home({}, [pool()]), /Systemplatte.*SSD.*tank/)
  assert.ok(!net.asked.includes('/files/roots'), 'Hauptordner nicht zusätzlich geladen')
  assert.doesNotMatch(home(), /Speicherbereich für Daten einrichten/)
  assert.match(home({ '/storage/single': view() }), /Speicherbereich für Daten einrichten/)
  assert.match(home({ '/storage/single': view(single({ online: false })) }), /SSD Nicht verbunden/)
})

test('Startseite: ohne Laufwerksauskunft gilt der Hauptordner als Ersatz', () => {
  net.errors = { '/storage/single': 'weg' }
  const html = home({ '/storage/single': undefined })
  assert.ok(net.asked.includes('/files/roots'))
  assert.match(html, /möglicherweise unvollständig weg.*Systemplatte/)
})
