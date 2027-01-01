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
    export const upload = ask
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
const lib = await import('../src/lib/raidStorage.ts')
const { health } = await import('../src/lib/liveStats.ts')
const { eligibleDisks } = await import('../src/lib/singleStorage.ts')
const { fileDrives, rootIcon, storageRoots } = await import('../src/lib/fileRoots.ts')
const { driveGroups, driveLevel, driveState, needsAttention } = await import('../src/components/DriveMap.tsx')
const { RaidArrayCard, RaidSetupModal } = await import('../src/components/RaidStorage.tsx')
const { ConfirmPlan } = await import('../src/components/ConfirmPlan.tsx')
const { StoragePage } = await import('../src/pages/Storage.tsx')
const { DisksPage } = await import('../src/pages/Disks.tsx')
const { FilesPage } = await import('../src/pages/Files.tsx')
const { StorageWidget } = await import('../src/pages/Dashboard.tsx')

const de = (text) => text
const en = (_, text) => text
const GB = 1e9
const text = (html) => html.replace(/<[^>]+>/g, ' ').replace(/[\u00a0\u202f]/g, ' ').replace(/\s+/g, ' ')
const show = (component, props) => renderToStaticMarkup(h(component, props))
const disk = (nr = 1, over = {}) => ({ devPath: `/dev/sd${'abcdefghij'[nr]}`, byId: `ata-${nr}`, model: 'Test HDD', serial: `SER-${nr}`, sizeBytes: 1000 * GB, role: 'available', hasData: false, rotational: true, removable: false, transport: 'sata', ...over })
const disks = (count, over = {}) => Array.from({ length: count }, (_, i) => disk(i + 1, over))
const array = (over = {}) => ({ name: 'Archiv', level: 'raid1', state: 'online', members: ['ata-1', 'ata-2'], totalBytes: 1000 * GB, availableBytes: 600 * GB, ...over })
const root = (over = {}) => ({ path: '/DATA', name: 'Systemplatte', kind: 'system', totalBytes: 200 * GB, availableBytes: 150 * GB, ...over })
const raidRoot = (over = {}) => root({ path: '/srv/raid/Archiv', name: 'Archiv', kind: 'raid', totalBytes: 1000 * GB, availableBytes: 600 * GB, ...over })
const pool = (over = {}) => ({ name: 'tank', health: 'ONLINE', layout: 'mirror', capacityPercent: 25, usableBytes: 2000 * GB, usableFreeBytes: 1500 * GB, sizeBytes: 2000 * GB, usedBytes: 500 * GB, availableBytes: 1500 * GB, vdevs: [], ...over })
const raid = (...arrays) => ({ available: true, arrays })

beforeEach(() => Object.assign(net, { data: {}, errors: {}, asked: [], lang: 'de' }))

test('für RAID stehen nur freie, eindeutig erkennbare Platten ohne Daten bereit', () => {
  const good = disk(1)
  const bad = [disk(2, { hasData: true }), disk(3, { role: 'system' }), disk(4, { role: 'in_use' }), disk(5, { serial: '' }), disk(6, { byId: '' })]
  assert.deepEqual(lib.raidDisks(eligibleDisks({ disks: [...bad, good], failClosed: false })), [good])
  assert.deepEqual(lib.raidDisks(eligibleDisks({ disks: [good], failClosed: true })), [])
})

test('Anzahl der Platten je Aufbau folgt der Regel des Servers', () => {
  const ok = (level) => Array.from({ length: 35 }, (_, n) => n).filter((n) => !lib.countProblem(level, n, de))
  assert.deepEqual(ok('raid1'), [2])
  assert.deepEqual([ok('raid5')[0], ok('raid5').at(-1), ok('raid5').length], [3, 32, 30])
  assert.deepEqual([ok('raid6')[0], ok('raid6').at(-1), ok('raid6').length], [4, 32, 29])
  assert.deepEqual(ok('raid10'), [4, 6, 8, 10, 12, 14, 16, 18, 20, 22, 24, 26, 28, 30, 32])
  assert.match(lib.countProblem('raid1', 3, de), /genau 2/)
  assert.match(lib.countProblem('raid10', 5, en), /even number/)
})

test('nutzbarer Platz richtet sich nach der kleinsten Platte', () => {
  const sizes = [4, 3, 5, 4]
  assert.equal(lib.raidCapacity('raid1', [4, 3]), 3)
  assert.equal(lib.raidCapacity('raid5', sizes), 9)
  assert.equal(lib.raidCapacity('raid6', sizes), 6)
  assert.equal(lib.raidCapacity('raid10', sizes), 6)
  assert.equal(lib.raidCapacity('raid1', []), 0)
})

test('Name folgt der Regel des Servers und ist noch nicht vergeben', () => {
  for (const ok of ['a', 'Archiv', 'raid_1-b', 'x' + '1'.repeat(30)]) assert.equal(lib.raidNameProblem(ok, ['tank'], de), '', ok)
  for (const bad of ['', '1a', '-a', '_a', 'a b', 'a.b', 'a/b', 'Größe', 'x'.repeat(32), 'TANK']) assert.notEqual(lib.raidNameProblem(bad, ['tank'], de), '', JSON.stringify(bad))
  assert.equal(lib.freeRaidName([]), 'RAID')
  assert.equal(lib.freeRaidName(['raid', 'RAID2']), 'RAID3')
  assert.equal(lib.raidNameProblem(lib.freeRaidName(['raid']), ['raid'], de), '')
})

test('Plan enthält genau Name, Aufbau und Kennungen', () => {
  assert.deepEqual(lib.raidPlan('Archiv', 'raid5', disks(3)), { action: 'raid.create', raidCreate: { name: 'Archiv', level: 'raid5', byIds: ['ata-1', 'ata-2', 'ata-3'] } })
})

for (const lang of ['de', 'en']) test(`Einrichten: nichts vorausgewählt, unpassender Aufbau gesperrt (${lang})`, () => {
  net.lang = lang
  const setup = (list, taken = []) => show(RaidSetupModal, { disks: list, taken, busy: false, error: '', onClose() {}, onPlan: async () => {} })
  const radio = (html, level) => html.match(new RegExp(`<input[^>]*value="${level}"[^>]*>`))[0]
  const html = setup(disks(3))
  assert.equal(html.match(/type="checkbox"/g).length, 3)
  assert.doesNotMatch(html, /type="checkbox"[^>]*checked=""|checked=""[^>]*type="checkbox"/)
  assert.match(radio(html, 'raid1'), /checked=""/)
  assert.doesNotMatch(radio(html, 'raid5'), /disabled=""/)
  assert.match(radio(html, 'raid6'), /disabled=""/)
  assert.match(radio(html, 'raid10'), /disabled=""/)
  assert.match(html.match(/<button[^>]*type="submit"[^>]*>/)[0], /disabled=""/)
  assert.match(text(html), lang === 'de' ? /Schritt 1 von 2.*ZFS.*RAID 1 .*genau 2 Laufwerke.*SER-1.*SER-3/ : /Step 1 of 2.*ZFS.*RAID 1 .*exactly 2 drives.*SER-1.*SER-3/)
  assert.match(html, /value="RAID"/)
  assert.match(setup(disks(2), ['RAID']), /value="RAID2"/)
})

for (const lang of ['de', 'en']) test(`Karte zeigt Stand, Platz und Abgleich (${lang})`, () => {
  net.lang = lang
  const card = (over, at = raidRoot()) => show(RaidArrayCard, { array: array(over), root: at })
  const say = (a, b) => (lang === 'de' ? a : b)
  const online = card()
  assert.match(text(online), say(/Archiv.*In Ordnung.*RAID 1 · ext4 · 2 Laufwerke.*600 GB/, /Archiv.*Healthy.*RAID 1 · ext4 · 2 drives.*600 GB/))
  assert.match(online, /href="[^"]*Archiv/)
  assert.doesNotMatch(card({}, null), /href=/)
  const sync = card({ state: 'syncing', syncPercent: 96.4 })
  assert.match(text(sync), say(/Abgleich.*96 %.*nutzbar/, /Syncing.*96%.*usable/))
  // Ein fast fertiger Abgleich ist keine Warnung.
  assert.match(sync, /<progress[^>]*class="bar"[^>]*value="96.4"|<progress[^>]*value="96.4"[^>]*class="bar"/)
  assert.match(text(card({ state: 'syncing' })), say(/Abgleich läuft\./, /Syncing\./))
  assert.match(text(card({ state: 'degraded' })), say(/Eingeschränkt.*Sichere/, /Degraded.*Back up/))
  const check = card({ state: 'syncing', syncAction: 'check', syncPercent: 0, syncBytesPerSecond: 128000000 })
  assert.match(text(check), say(/Prüfung.*0 %.*128 MB\/s/, /Checking.*0%.*128 MB\/s/))
  assert.match(check, say(/aria-label="[^"]*prüfung [^"]*Archiv/i, /aria-label="Checking [^"]*Archiv/))
  assert.doesNotMatch(text(check), /voll geschützt|fully protected|Abgleich|Syncing/)
  const recovery = card({ state: 'degraded', syncAction: 'recover' })
  assert.match(text(recovery), say(/Eingeschränkt.*Wiederaufbau.*Sichere/, /Degraded.*Rebuilding.*Back up/))
  assert.doesNotMatch(recovery, /<progress[^>]*aria-label=|MB\/s|voll geschützt|fully protected/)
  const offline = card({ state: 'offline', totalBytes: 0, availableBytes: 0, syncAction: 'resync', syncPercent: 1, syncBytesPerSecond: 128000000 })
  assert.doesNotMatch(offline, /<progress|MB\/s/)
  assert.match(text(offline), say(/Nicht verbunden.*nicht neu/, /Not connected.*Do not/))
  assert.doesNotMatch(offline, /href=|0 GB|0 B/)
})

test('Bestätigung verlangt den Namen', () => {
  const preview = { id: 'p1', action: 'raid.create', state: 'open', commands: [], impact: [], warnings: [], confirmKind: 'pool', confirmText: 'Archiv', expiresAt: '2099-01-01T00:00:00Z', summary: { disks: disks(2).map((d) => ({ ...d, label: d.model })) } }
  const html = show(ConfirmPlan, { title: 'x', preview, onClose() {}, onDone() {} })
  assert.match(text(html), /Archiv.*Jetzt ausführen/)
  assert.match(html, /<button[^>]*disabled=""[^>]*>(?:(?!<\/button>).)*Jetzt ausführen/s)
})

const page = (over = {}) => {
  net.data = { '/pools': { zfsAvailable: true, pools: [] }, '/disks': { disks: disks(2) }, '/files/roots': { roots: [root()] }, '/storage/single': { system: { totalBytes: 200 * GB, availableBytes: 150 * GB }, disks: [] }, '/storage/raid': raid(), ...over }
  return show(StoragePage)
}
const raidButton = (html) => html.match(/<button[^>]*>(?:(?!<\/button>).)*RAID anlegen/s)?.[0]

test('Speicher bietet RAID zusätzlich an, ZFS bleibt an erster Stelle', () => {
  const html = page()
  assert.match(text(html), /Speicher anlegen.*Linux-RAID mit ext4.*ZFS.*RAID anlegen/)
  assert.doesNotMatch(raidButton(html), /disabled=""/)
  for (const over of [{ '/storage/raid': undefined }, { '/storage/raid': { available: false, arrays: [] } }, { '/disks': { disks: disks(2), container: true } }]) assert.equal(raidButton(page(over)), undefined, JSON.stringify(over))
})

test('Speicher: RAID ist ohne zwei leere Platten gesperrt und sagt warum', () => {
  for (const list of [disks(1), [disk(1), disk(2, { hasData: true })]]) {
    const html = page({ '/disks': { disks: list } })
    assert.match(raidButton(html), /disabled=""/)
    assert.match(text(html), /mindestens zwei leere Laufwerke/)
  }
  for (const inv of [undefined, { disks: disks(2), failClosed: true }]) {
    const html = page({ '/disks': inv })
    assert.match(raidButton(html), /disabled=""/)
    assert.doesNotMatch(text(html), /mindestens zwei leere Laufwerke/, 'keine falsche Begründung')
  }
})

test('Speicher: ohne ZFS bleibt RAID möglich, der Hinweis nennt nur ZFS', () => {
  const html = page({ '/pools': { zfsAvailable: false, pools: [] } })
  assert.ok(raidButton(html))
  assert.match(text(html), /ZFS nicht verfügbar/)
  assert.doesNotMatch(text(html), /Speicherverwaltung nicht verfügbar/)
  assert.match(text(page({ '/pools': { zfsAvailable: false, pools: [] }, '/storage/raid': { available: false, arrays: [] } })), /Speicherverwaltung nicht verfügbar/)
})

test('Speicher: vorhandene Verbünde stehen unter „Aktive Speicher“, auch ohne mdadm', () => {
  const used = { '/disks': { disks: disks(2, { role: 'in_use', hasData: true }) }, '/files/roots': { roots: [root(), raidRoot()] } }
  const html = text(page({ ...used, '/storage/raid': raid(array()), '/pools': { zfsAvailable: true, pools: [pool()] } }))
  assert.match(html, /Aktive Speicher.*Systemplatte.*tank.*Archiv.*In Ordnung.*Speicher einrichten/)
  assert.doesNotMatch(text(page({ ...used, '/storage/raid': raid(array()) })), /Noch kein Speicher angelegt/)
  assert.match(text(page({ ...used, '/storage/raid': { available: false, arrays: [array({ state: 'offline' })] } })), /Archiv.*Nicht verbunden/)
  net.errors = { '/storage/raid': 'weg' }
  assert.match(text(page({ '/storage/raid': undefined })), /Linux-RAID konnte nicht geladen werden\. weg Erneut versuchen/)
})

test('Laufwerke: Mitglieder stehen beim Verbund, fehlende fallen auf', () => {
  const list = disks(3, { role: 'in_use' })
  const groups = (over) => driveGroups(list, [], undefined, [array(over)])
  const [own, other] = groups()
  assert.deepEqual([own.kind, own.drives.map((d) => d.key)], ['raid', ['ata-1', 'ata-2']])
  assert.deepEqual(other.drives.map((d) => d.key), ['ata-3'])
  assert.equal(driveState(own.drives[0], de).tone, 'ok')
  assert.match(driveState(own.drives[0], de).text, /„Archiv“/)
  assert.equal(driveLevel(own.drives[0]), 0.4)
  assert.equal(driveState(groups({ state: 'syncing' })[0].drives[0], en).tone, 'info')
  const checking = driveState(groups({ state: 'syncing', syncAction: 'check' })[0].drives[0], de)
  assert.match(checking.text, /Konsistenzprüfung läuft/)
  assert.doesNotMatch(checking.text, /voll geschützt|Abgleich/)
  assert.equal(driveState(groups({ state: 'degraded' })[0].drives[0], de).tone, 'warn')
  const off = groups({ state: 'offline' })[0].drives[0]
  assert.equal(driveState(off, de).tone, 'crit')
  assert.equal(driveLevel(off), undefined)
  const lost = groups({ state: 'degraded', members: ['ata-1', 'ata-9'] })[0].drives[1]
  assert.equal(lost.condition, 'missing')
  assert.ok(needsAttention(lost))
  assert.match(driveState(lost, de).text, /„Archiv“.*Kabel/)
  // Ersetzen bietet oraOS für RAID nicht an, also steht es auch nicht da.
  assert.doesNotMatch(driveState(lost, de).text, /ersetze/i)
  // Die Festplattenseite kennt den Verbund ebenfalls.
  net.data = { '/disks': { disks: list }, '/pools': { pools: [] }, '/storage/raid': raid(array()) }
  assert.match(text(show(DisksPage)), /Archiv/)
})

test('Festplatten verschweigen nicht, wenn der Stand eines Speichers fehlt oder alt ist', () => {
  const data = { '/disks': { disks: disks(2) }, '/pools': { pools: [] }, '/storage/raid': raid(array()), '/storage/single': { disks: [] } }
  const notice = /Der Zustand mancher Laufwerke ist möglicherweise unvollständig oder veraltet/
  net.data = data
  assert.doesNotMatch(text(show(DisksPage)), notice)
  for (const path of ['/pools', '/storage/raid', '/storage/single']) {
    net.errors = { [path]: 'Zeitüberschreitung' }
    for (const known of [data, { ...data, [path]: undefined }]) {
      net.data = known
      const page = text(show(DisksPage))
      assert.match(page, notice, path)
      assert.match(page, /Zeitüberschreitung Erneut versuchen/, path)
      assert.match(page, /SER-1/, path)
    }
  }
  // Ist der Server gar nicht erreichbar, steht derselbe Grund nur einmal da.
  net.errors = { '/pools': 'Offline', '/storage/raid': 'Offline', '/storage/single': 'Offline' }
  assert.equal(text(show(DisksPage)).match(/Offline/g).length, 1)
  net.lang = 'en'
  assert.match(text(show(DisksPage)), /The state of some drives may be incomplete or out of date/)
})

test('Dateien zeigen den Verbund als eigenes Laufwerk', () => {
  const roots = [root(), raidRoot()]
  assert.ok(rootIcon.raid.icon)
  assert.deepEqual(storageRoots(roots).map((r) => r.kind), ['system', 'raid'])
  assert.deepEqual(fileDrives(roots, de).map((d) => [d.kind, d.label]), [['system', 'Systemplatte'], ['raid', 'Archiv']])
  net.data = { '/files/roots?usb=1': { roots }, ['/files?path=' + encodeURIComponent('/DATA')]: { path: '/DATA', entries: [] } }
  location.search = '?path=' + encodeURIComponent('/DATA')
  try { assert.match(text(show(FilesPage, {})), /Archiv 600 GB frei von 1 TB/) } finally { location.search = '' }
})

test('Statusanzeige: eingeschränkter Verbund warnt, getrennter ist kritisch', () => {
  assert.deepEqual(lib.raidHealth([array(), array({ state: 'syncing' })]).map((p) => health(undefined, [], [p]).level), ['ok', 'ok'])
  assert.deepEqual(health(undefined, [], lib.raidHealth([array(), array({ state: 'degraded' })])), { level: 'warn', reason: 'pool', pool: 'Archiv' })
  assert.equal(health(undefined, [], lib.raidHealth([array({ state: 'offline' })])).level, 'crit')
})

test('Startseite zählt den Verbund mit und zeigt seinen Stand', () => {
  const home = (arrays, over = {}) => {
    net.data = { '/storage/single': { system: { totalBytes: 200 * GB, availableBytes: 150 * GB }, disks: [] }, '/storage/raid': raid(...arrays), ...over }
    return text(show(StorageWidget, { pools: { data: { pools: [] }, error: '' } }))
  }
  assert.match(home([array()]), /450 GB von 1,2 TB belegt.*Systemplatte.*Archiv.*600 GB frei von 1 TB/)
  assert.doesNotMatch(home([array()]), /Speicherbereich für Daten einrichten|In Ordnung/)
  assert.match(home([]), /Speicherbereich für Daten einrichten/)
  assert.match(home([array({ state: 'syncing', syncPercent: 42 })]), /Archiv.*Abgleich 42 %/)
  assert.match(home([array({ state: 'syncing', syncAction: 'check', syncPercent: 0 })]), /Archiv.*Prüfung 0 %/)
  assert.match(home([array({ state: 'syncing', syncAction: 'reshape' })]), /Archiv.*RAID wird umgebaut/)
  assert.match(home([array({ state: 'degraded', syncAction: 'repair' })]), /Archiv Eingeschränkt.*Reparatur läuft/)
  assert.match(home([array({ state: 'degraded' })]), /Archiv Eingeschränkt/)
  const off = home([array({ state: 'offline' })])
  assert.match(off, /50 GB von 200 GB belegt.*Archiv Nicht verbunden/)
  assert.doesNotMatch(off, /600 GB/)
})
