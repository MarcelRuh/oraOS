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
const lib = await import('../src/lib/singleStorage.ts')
const { rootLabel, rootIcon, favView, dataLocation } = await import('../src/lib/fileRoots.ts')
const { driveGroups, driveState } = await import('../src/components/DriveMap.tsx')
const { SingleDrive, SingleSetupModal, MoveDataModal } = await import('../src/components/SingleDrive.tsx')
const { ConfirmPlan } = await import('../src/components/ConfirmPlan.tsx')
const { StoragePage } = await import('../src/pages/Storage.tsx')
const { FilesPage } = await import('../src/pages/Files.tsx')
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
const pool = (over = {}) => ({ name: 'tank', health: 'ONLINE', layout: 'mirror', capacityPercent: 25, usableBytes: 2000 * GB, usableFreeBytes: 1500 * GB, sizeBytes: 2000 * GB, usedBytes: 500 * GB, availableBytes: 1500 * GB, vdevs: [], ...over })

beforeEach(() => Object.assign(net, { data: {}, errors: {}, asked: [], lang: 'de' }))

test('zur Einrichtung stehen nur freie, eindeutig erkennbare Platten, leere zuerst', () => {
  const good = disk()
  const full = disk({ byId: 'ata-alt', serial: 'SER-2', hasData: true })
  const bad = [disk({ role: 'system' }), disk({ role: 'pool' }), disk({ role: 'in_use' }), disk({ serial: '' }), disk({ byId: '' }), disk({ sizeBytes: 0 })]
  assert.deepEqual(lib.eligibleDisks({ disks: [full, good, ...bad], failClosed: false }), [good, full])
  assert.deepEqual(lib.eligibleDisks({ disks: [good, full], failClosed: true }), [], 'Systemplatte nicht sicher erkannt')
  assert.deepEqual(lib.eligibleDisks(undefined), [])
})

test('gelöscht wird nur mit Zustimmung für genau diese Platte', () => {
  const full = disk({ hasData: true, dataHints: ['ntfs'] })
  const wipe = (d, approved) => lib.singlePlan(d, 'SSD', approved).diskCreate.wipe
  assert.deepEqual(lib.singlePlan(full, 'SSD', lib.wipeKey(full)), { action: 'disk.create', diskCreate: { byId: 'ata-ssd', name: 'SSD', wipe: true } })
  assert.equal(wipe(full, ''), undefined)
  for (const other of [{ byId: 'ata-2' }, { serial: 'SER-2' }, { wwn: '0x1234' }, { sizeBytes: 1 }, { dataHints: ['ntfs', 'ext4'] }]) assert.equal(wipe({ ...full, ...other }, lib.wipeKey(full)), undefined, JSON.stringify(other))
  // Eine leere Platte fordert nie das Löschen an, auch nicht mit alter Zustimmung.
  const empty = disk()
  assert.deepEqual(lib.singlePlan(empty, 'SSD', lib.wipeKey(empty)), { action: 'disk.create', diskCreate: { byId: 'ata-ssd', name: 'SSD' } })
})

for (const lang of ['de', 'en']) test(`Auswahl: Platten mit Daten sind gekennzeichnet und nie vorausgewählt (${lang})`, () => {
  net.lang = lang
  const setup = (...disks) => show(SingleSetupModal, { disks, taken: [], busy: false, error: '', onClose() {}, onPlan: async () => {} })
  const next = (html) => html.match(/<button[^>]*type="submit"[^>]*>/)[0]
  const full = disk({ byId: 'ata-alt', serial: 'SER-2', hasData: true, dataHints: ['ntfs'] })
  const only = setup(full)
  assert.match(text(only), /SER-2.*(Enthält Daten|Contains data)/)
  assert.doesNotMatch(only, /checked=""/)
  assert.match(next(only), /disabled=""/)
  const both = setup(disk(), full)
  assert.equal(both.match(/checked=""/g).length, 1)
  assert.match(both, /value="ata-ssd"[^>]*checked=""|checked=""[^>]*value="ata-ssd"/)
  assert.doesNotMatch(next(both), /disabled=""/)
  assert.doesNotMatch(setup(disk(), disk({ byId: 'ata-3', serial: 'SER-3' })), /checked=""/)
  assert.match(text(setup()), /Kein freies Laufwerk vorhanden|No drive available/)
})

test('Bestätigen: nur das Einzellaufwerk mit Daten nennt das Löschen im Knopf', () => {
  const confirm = (action, d, lang = 'de') => {
    net.lang = lang
    const preview = { id: 'p1', action, state: 'open', commands: [], impact: [], warnings: [], confirmKind: 'serial', confirmText: 'SER-1', expiresAt: '2099-01-01T00:00:00Z', summary: { disks: [{ byId: 'ata-ssd', label: 'Test SSD', serial: 'SER-1', sizeBytes: 1, ...d }] } }
    return text(show(ConfirmPlan, { title: 'x', preview, onClose() {}, onDone() {} }))
  }
  const full = { hasData: true, dataHints: ['ntfs', 'Partitionstabelle'] }
  assert.match(confirm('disk.create', full), /Befund: ntfs · Partitionstabelle.*Laufwerk löschen und einrichten/)
  assert.match(confirm('disk.create', full, 'en'), /Findings: ntfs.*Erase and set up drive/)
  assert.match(confirm('disk.create', { hasData: false }), /Jetzt ausführen/)
  for (const action of ['pool.create', 'pool.expand', 'pool.replace']) {
    assert.match(confirm(action, full), /Jetzt ausführen/, action)
    assert.doesNotMatch(confirm(action, full), /löschen und einrichten|Befund/, action)
  }
})

test('Name folgt der Regel des Servers', () => {
  for (const ok of ['SSD', 'Meine SSD 2', 'Größe', 'ä'.repeat(48), '日本']) assert.equal(lib.nameProblem(ok, ['tank'], de), '', ok)
  for (const bad of ['', '.', '..', 'a/b', 'a\\b', 'a\nb', 'a\u00a0b', 'a\u200bb', 'x'.repeat(49), 'TANK']) assert.notEqual(lib.nameProblem(bad, ['tank'], de), '', JSON.stringify(bad))
  assert.match(lib.nameProblem('', [], en), /Enter a name/)
})

// So meldet der Server die Hauptordner, solange /DATA auf dem verbundenen Laufwerk liegt.
const onDrive = () => [
  root({ name: 'SSD · /DATA', dataDrive: 'SSD', totalBytes: 1000 * GB, availableBytes: 700 * GB }),
  single({ kind: 'single', dataDrive: 'SSD' }),
]

test('Dateien: nach dem Umzug heißt /DATA wie das Laufwerk, die eigene Ablage bleibt unterscheidbar', () => {
  const roots = onDrive()
  const [data, own] = roots
  assert.deepEqual(roots.map((r) => rootLabel(r, de)), ['SSD', 'SSD · Eigene Dateien'])
  assert.deepEqual(roots.map((r) => rootLabel(r, en)), ['SSD', 'SSD · My files'])
  // Favoriten heißen wie der Hauptordner, auch wenn der Server einen anderen Namen dafür kennt.
  assert.deepEqual(roots.map((r) => favView({ path: r.path, name: 'x' }, roots, de).label), ['SSD', 'SSD · Eigene Dateien'])
  assert.equal(favView({ path: '/DATA/AppData', name: 'AppData', key: 'appdata' }, roots, de).label, 'AppData')
  // Der freie Platz gilt für beide zusammen, nur /DATA nennt ihn.
  assert.equal(dataLocation(data, de), undefined)
  assert.equal(dataLocation(own, de), 'Außerhalb von /DATA')
  assert.equal(dataLocation(own, en), 'Outside /DATA')
  assert.equal(lib.systemRoom(undefined, data), undefined)
  assert.equal(lib.systemStorage(roots, de), 'SSD')
  assert.deepEqual(lib.homeDrives(undefined, roots, de).map((d) => d.name), ['SSD'])
  assert.ok(rootIcon.single.icon)
})

test('Dateien: vor dem Umzug und nach dem Rückumzug heißen beide Orte wie bisher', () => {
  const roots = [root(), single({ kind: 'single' })]
  assert.deepEqual(roots.map((r) => rootLabel(r, de)), ['Systemplatte', 'SSD'])
  assert.deepEqual(roots.map((r) => rootLabel(r, en)), ['System disk', 'SSD'])
  assert.deepEqual(roots.map((r) => dataLocation(r, de)), [undefined, undefined])
  assert.equal(lib.systemStorage(roots, en), 'System disk')
  assert.equal(lib.systemStorage(undefined, de), 'Systemplatte')
})

test('Dateien: ein Server ohne dataDrive ergibt weder „Systemplatte“ noch zwei gleiche Namen', () => {
  const data = root({ name: 'SSD · /DATA', totalBytes: 1000 * GB, availableBytes: 700 * GB })
  const roots = [data, single({ kind: 'single' })]
  assert.deepEqual(roots.map((r) => rootLabel(r, de)), ['SSD · /DATA', 'SSD'])
  assert.equal(dataLocation(data, de), '/DATA auf „SSD“')
  assert.equal(dataLocation(data, en), '/DATA on “SSD”')
  assert.equal(lib.systemRoom(undefined, data), undefined)
  assert.equal(lib.systemStorage(roots, de), 'SSD')
})

const linksOf = (html) => [...html.matchAll(/<a\b[^>]*href="([^"]*)"[^>]*>(.*?)<\/a>/gs)].map((m) => ({ to: m[1], label: text(m[2]).trim() }))
const files = (roots, path = '/DATA', entries = []) => {
  net.data = { '/files/roots?usb=1': { roots }, ['/files?path=' + encodeURIComponent(path)]: { path, entries } }
  location.search = '?path=' + encodeURIComponent(path)
  try { return show(FilesPage, {}) } finally { location.search = '' }
}

for (const lang of ['de', 'en']) test(`Dateien: die Laufwerksliste zeigt Name und Speicherplatz vor und nach dem Umzug (${lang})`, () => {
  net.lang = lang
  const drive = single({ kind: 'single' })
  const local = root({ path: '/srv/oraos-system/Files' })
  const system = lang === 'de' ? 'Systemplatte 150 GB frei von 200 GB' : 'System disk 150 GB free of 200 GB'
  const ssd = lang === 'de' ? 'SSD 700 GB frei von 1 TB' : 'SSD 700 GB free of 1 TB'
  const labels = (html, query) => {
    const places = html.match(/<nav aria-label="(?:Orte|Places)".*?<\/nav>/s)[0]
    return linksOf(places).filter((a) => a.to === '/files?' + query).map((a) => a.label)
  }
  const before = files([root(), drive])
  assert.deepEqual(labels(before, 'path=%2FDATA'), [system])
  assert.deepEqual(labels(before, 'path=' + encodeURIComponent(drive.path)), [ssd])
  const usb = { name: 'USB-Backup', kind: 'usb', path: '/mnt/oraos/temp-backup-21a3501d38c7' }
  const after = files([local, ...onDrive(), usb], drive.path)
  assert.deepEqual(labels(after, 'path=' + encodeURIComponent(usb.path)), [usb.name])
  assert.doesNotMatch(text(after), /USB-Laufwerke verbindest du|Connect USB drives/)
  assert.deepEqual(labels(after, 'path=' + encodeURIComponent(local.path)), [system])
  assert.deepEqual(labels(after, 'drive=' + encodeURIComponent(drive.path)), [ssd])
  assert.doesNotMatch(text(after), /Außerhalb von|Outside \/DATA|SSD · (Eigene Dateien|My files)|AppData und mehr|Open AppData and more/)
  const returned = files([root(), local, drive])
  assert.deepEqual(labels(returned, 'drive=' + encodeURIComponent(local.path)), [system])
  assert.deepEqual(labels(returned, 'path=' + encodeURIComponent(drive.path)), [ssd])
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

const card = (v, ...disks) => show(SingleDrive, { view: v, disks: disks.length ? disks[0] : [disk()], onSetup() {}, onView() {} })

test('ohne Einzellaufwerk: einrichten, ohne freie Platte mit Begründung gesperrt', () => {
  assert.doesNotMatch(card(view()), /disabled=""/)
  assert.match(card(view(), []), /disabled=""/)
  assert.match(text(card(view(), [])), /Dafür brauchst du ein freies Laufwerk/)
  const full = card(view(), [disk({ hasData: true })])
  assert.doesNotMatch(full, /disabled=""/)
  assert.match(text(full), /noch Daten.*auswählen und löschen/)
  // Plattenliste fehlt noch: gesperrt, aber ohne falsche Aussage
  assert.match(card(view(), undefined), /disabled=""/)
  assert.doesNotMatch(text(card(view(), undefined)), /freies Laufwerk|freien Laufwerk/)
})

for (const lang of ['de', 'en']) test(`jeder Stand sagt, wo die Daten liegen (${lang})`, () => {
  net.lang = lang
  const cases = [
    [single(), 'ready', /noch auf der Systemplatte|still on the system disk/, /hierher umziehen|Move \/DATA here/],
    [single({ state: 'pending' }), 'pending', /normal weiter nutzen|keep using everything/, /Jetzt neu starten|Restart now/],
    [single({ state: 'active' }), 'active', /als Kopie auf der Systemplatte|as a copy on the system disk/, /„SSD · Eigene Dateien“ öffnen|Open “SSD · My files”/],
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

test('das Ordnersymbol öffnet /DATA, solange es auf dem Laufwerk liegt, die eigene Ablage hat ihren Link', () => {
  const own = '/files?path=' + encodeURIComponent('/srv/oraos-disk/Files')
  const to = (over) => linksOf(card(view(single(over)))).map((a) => a.to)
  for (const over of [{}, { returnPending: true }, { error: 'x' }]) assert.deepEqual(to({ state: 'active', ...over }), ['/files?path=%2FDATA', own], JSON.stringify(over))
  for (const over of [{}, { state: 'pending' }, { state: 'failed' }, { returned: true }]) assert.deepEqual(to(over), [own], JSON.stringify(over))
})

test('Richtung: zurück nur vom verbundenen, aktiven Laufwerk, hin wie bisher', () => {
  const offer = (over) => lib.moveOffer(single(over))
  assert.equal(offer(), 'here')
  assert.equal(offer({ returned: true }), 'here', 'nach dem Rückumzug geht es wieder vorwärts')
  assert.equal(offer({ state: 'failed', error: 'x' }), 'here')
  assert.equal(offer({ state: 'active' }), 'back')
  assert.equal(offer({ state: 'active', error: 'x' }), 'back', 'erneuter Versuch')
  assert.equal(offer({ state: 'pending' }), undefined)
  assert.equal(offer({ state: 'active', returnPending: true }), undefined)
  for (const state of ['ready', 'pending', 'active', 'failed']) assert.equal(offer({ state, online: false }), undefined, state)
})

test('jede Richtung hat ihre eigene Anfrage und bestätigt den Laufwerksnamen', () => {
  const body = { byId: 'ata-ssd', confirm: 'Meine SSD' }
  assert.deepEqual(lib.moveRequest(single({ name: 'Meine SSD' }), 'here'), ['/storage/single/migrate', body])
  assert.deepEqual(lib.moveRequest(single({ name: 'Meine SSD', state: 'active' }), 'back'), ['/storage/single/return', body])
})

for (const lang of ['de', 'en']) test(`Rückumzug: jeder Stand sagt, wo die aktuellen Daten liegen (${lang})`, () => {
  net.lang = lang
  const back = /Zurück auf die Systemplatte …|Move back to system disk …/
  const here = /hierher umziehen …|Move \/DATA here …/
  const open = /„SSD · Eigene Dateien“ öffnen|Open “SSD · My files”/
  const show = (over) => card(view(single(over)))

  const active = text(show({ state: 'active' }))
  assert.match(active, back)
  assert.match(active, open)

  const waiting = show({ state: 'active', returnPending: true })
  assert.match(waiting, /data-single="returning"/)
  assert.match(text(waiting), /Rückumzug vorgemerkt|Move back scheduled/)
  assert.match(text(waiting), /beim nächsten Neustart auf die Systemplatte zurück|back to the system disk on the next restart/)
  assert.match(text(waiting), /Jetzt neu starten …|Restart now …/)
  assert.match(text(waiting), open)
  for (const no of [back, here, /erneut|again/]) assert.doesNotMatch(text(waiting), no)

  const failed = show({ state: 'active', error: 'Zu wenig Platz' })
  assert.match(failed, /data-single="return-failed"/)
  assert.match(text(failed), /Rückumzug fehlgeschlagen|Move back failed/)
  assert.match(text(failed), /Zu wenig Platz/)
  assert.match(text(failed), /weiter auf „SSD“|still on “SSD”/)
  assert.match(text(failed), /Rückumzug wiederholen …|Try moving back again …/)
  assert.match(text(failed), open)
  assert.doesNotMatch(text(failed), here)

  const done = show({ returned: true })
  assert.match(done, /data-single="returned"/)
  assert.match(text(done), /wieder auf der Systemplatte|back on the system disk/)
  assert.match(text(done), /Kopie auf diesem Laufwerk|copy on this drive/)
  assert.match(text(done), here)
  assert.doesNotMatch(text(done), back)
  // Ein späterer Umzug zählt mehr als der frühere Rückumzug.
  assert.match(show({ state: 'pending', returned: true }), /data-single="pending"/)
  assert.match(show({ state: 'failed', returned: true, error: 'x' }), /data-single="failed"/)
  assert.match(show({ state: 'active', returned: true }), /data-single="active"/)
})

for (const lang of ['de', 'en']) test(`Rückumzug: Rückfrage nennt Laufwerk, Platz, Neustart und Kopien (${lang})`, () => {
  net.lang = lang
  const ask = (v, move = 'back') => show(MoveDataModal, { view: v, drive: v.disks[0], move, onClose() {}, onDone() {} })
  const html = ask(view(single({ name: 'Backup', state: 'active', availableBytes: 900 * GB })))
  const said = text(html)
  assert.match(said, /von „Backup“ zurück auf die Systemplatte|from “Backup” back to the system disk/)
  assert.match(said, /AppData/)
  assert.match(said, /löst oraOS nicht selbst aus|does not restart by itself/)
  assert.match(said, /Frei sind dort 150 GB|150 GB are free there/)
  assert.match(said, /alte Kopie auf der Systemplatte|old copy on the system disk/)
  assert.match(said, /Dateien außerhalb von \/DATA|files outside \/DATA/)
  assert.match(said, /„Backup“ eingeben|Type “Backup” to confirm/)
  assert.doesNotMatch(said, /vielleicht nicht|may not be enough/)
  // Ohne eingegebenen Namen bleibt der Knopf gesperrt.
  assert.match(html.match(/<button[^>]*type="submit"[^>]*>/)[0], /disabled=""/)

  const tight = text(ask(view(single({ state: 'active', availableBytes: 700 * GB }))))
  assert.match(tight, /Der Platz reicht vielleicht nicht|may not be enough space/)
  assert.match(tight, /300 GB.*150 GB.*bleibt alles auf „SSD“|300 GB.*150 GB.*everything stays on “SSD”/)

  // Unbekannter Platz wird nicht als „0 frei“ ausgegeben.
  const unknown = text(ask({ system: { totalBytes: 0, availableBytes: 0 }, disks: [single({ state: 'active' })] }))
  assert.doesNotMatch(unknown, /Frei sind dort|are free|vielleicht nicht|may not be enough/)

  const there = text(ask(view(single()), 'here'))
  assert.match(there, /auf „SSD“ umziehen|Move \/DATA to “SSD”/)
  assert.doesNotMatch(there, /zurück|back to/)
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
  assert.match(text(page()), /Noch kein Speicher angelegt.*Einzellaufwerk.*Laufwerk einrichten.*Speicher anlegen/)
  assert.match(page({ '/pools': { zfsAvailable: false, pools: [] } }), /data-single="none"/)
  assert.doesNotMatch(page({ '/disks': { disks: [], container: true } }), /data-single/)
  const has = text(page({ '/storage/single': view(single()), '/disks': { disks: [disk({ role: 'in_use' })] } }))
  assert.match(has, /SSD/)
  assert.doesNotMatch(has, /Noch kein Speicher angelegt|Laufwerk einrichten/)
})

test('Speicher ist nach Aufgabe geordnet: aktiv, einrichten, Laufwerke, Papierkorb', () => {
  const heads = (html) => [...html.matchAll(/<h2[^>]*>(.*?)<\/h2>/g)].map((m) => text(m[1]).trim())
  const order = (over) => heads(page(over)).filter((name) => ['Aktive Speicher', 'Speicher einrichten', 'Laufwerke'].includes(name))
  assert.deepEqual(order(), ['Aktive Speicher', 'Speicher einrichten', 'Laufwerke'])
  const pools = { '/pools': { zfsAvailable: true, pools: [pool(), pool({ name: 'fotos' })] } }
  assert.match(text(page({ ...pools, '/storage/single': view(single()) })), /Aktive Speicher.*Systemplatte.*SSD.*Datenspeicher gesamt.*tank.*fotos.*Speicher einrichten.*Speicher anlegen.*Laufwerke/)
  // Bei nur einem Speicher steht sein Platz nicht doppelt da.
  assert.doesNotMatch(text(page({ '/pools': { zfsAvailable: true, pools: [pool()] } })), /Datenspeicher gesamt/)
})

test('Speicher: ohne sicher erkannte Systemplatte ist das Einrichten gesperrt', () => {
  const html = page({ '/disks': { disks: [disk(), disk({ byId: 'ata-alt', hasData: true })], failClosed: true } })
  assert.match(text(html), /Zur Sicherheit sind alle Platten gesperrt/)
  assert.match(html.match(/data-single="none".*?<button[^>]*>/)[0], /<button[^>]*disabled=""/)
  assert.doesNotMatch(text(html), /Dafür brauchst du ein freies Laufwerk/)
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
