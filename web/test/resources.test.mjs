import test, { beforeEach } from 'node:test'
import assert from 'node:assert/strict'
import { createElement as h } from 'react'
import { renderToStaticMarkup } from 'react-dom/server'
import { registerComponents } from './components.mjs'

// Nur Server und Datenabruf sind ersetzt: data legt je Pfad fest, was schon geladen ist.
const net = (globalThis.netRes = { calls: [], data: {}, admin: true, lang: 'de' })
registerComponents({
  '/api/client.ts': `
    const net = globalThis.netRes
    const ask = (verb) => async (path, body) => { net.calls.push([verb, path, body]); return net.data[path] }
    export class ApiError extends Error { constructor(status, code, message) { super(message); this.status = status; this.code = code } }
    export const api = { get: ask('GET'), post: ask('POST'), put: ask('PUT'), del: ask('DELETE') }
    export const errorText = (e) => e.message
    export const enc = encodeURIComponent
    export const sessionEnd = () => new AbortController().signal`,
  '/lib/useApi.ts': `
    const net = globalThis.netRes
    export function useApi(path) {
      if (path) net.calls.push(['GET', path])
      return { data: path ? net.data[path] : undefined, error: path && !(path in net.data) ? net.error ?? '' : '', loading: false, reload: async () => {}, set: () => {} }
    }
    export function useInterval() {}`,
  '/lib/events.ts': `export function useEvents() {}; export const onEvent = () => () => {}`,
  '/lib/useFileSync.ts': `export const useFileSync = () => { globalThis.netRes.calls.push(['SYNC']); return { data: globalThis.netRes.sync } }`,
  '/lib/prefs.tsx': `
    export const usePrefs = () => ({ lang: globalThis.netRes.lang, t: (de, en) => (globalThis.netRes.lang === 'de' ? de : en) })
    export const useT = () => usePrefs().t`,
  '/lib/session.tsx': `export const useSession = () => ({ isAdmin: globalThis.netRes.admin, user: { name: 'test' } })`,
})
const lib = await import('../src/lib/resources.ts')

const de = (text) => text
const en = (_, text) => text
const plain = (s) => s.replace(/[\u00a0\u202f]/g, ' ')
const show = (component, props) => plain(renderToStaticMarkup(h(component, props)))
const GiB = 1024 ** 3

beforeEach(() => Object.assign(net, { calls: [], data: {}, admin: true, lang: 'de', error: '', sync: undefined }))

/* ------------------------------------------------------------------ Rechnen */

const capacity = { totalBytes: 4 * GiB, freeBytes: 3 * GiB, reserveBytes: GiB / 2, usableBytes: 2.5 * GiB, cores: 4, loadPercent: 20, celsius: 50, small: 10, medium: 3, large: 1, level: 'good', limits: [] }

test('Kapazität: größte passende Klasse, Grenzen und unbekannter Stand', () => {
  assert.deepEqual(lib.capacityView(capacity, de), { tone: 'ok', badge: 'Gut', text: 'Platz für 1 große oder 3 mittlere Apps' })
  assert.equal(lib.capacityView({ ...capacity, small: 20, medium: 20, large: 20 }, en).text, 'Room for more than 19 large or more than 19 medium apps')
  assert.deepEqual(lib.capacityView({ ...capacity, level: 'tight', small: 1, medium: 0, large: 0 }, de), { tone: 'warn', badge: 'Knapp', text: 'Platz für 1 kleine App' })
  assert.equal(lib.capacityView({ ...capacity, small: 4, medium: 1, large: 0 }, de).text, 'Platz für 1 mittlere oder 4 kleine Apps')
  assert.equal(lib.capacityView({ ...capacity, level: 'full' }, de).tone, 'crit')
  assert.equal(lib.capacityView({ ...capacity, level: 'unknown' }, en).tone, 'neutral')
})

test('Startreihenfolge: verschieben, ohne am Rand etwas zu verlieren', () => {
  const list = ['a', 'b', 'c']
  assert.deepEqual(lib.moveBy(list, 1, -1), ['b', 'a', 'c'])
  assert.deepEqual(lib.moveBy(list, 1, 1), ['a', 'c', 'b'])
  assert.equal(lib.moveBy(list, 0, -1), list)
  assert.equal(lib.moveBy(list, 2, 1), list)
  assert.equal(lib.moveBy(list, -1, 1), list)
  assert.deepEqual(list, ['a', 'b', 'c'])
})

test('App-Speicher: Summe und Reihenfolge, auch wenn Werte fehlen', () => {
  const apps = [
    { id: 'b', name: 'B', pool: '', imagesShared: false, dataBytes: 5 },
    { id: 'c', name: 'C', pool: '', imagesShared: false },
    { id: 'a', name: 'A', pool: '', imagesShared: false, imageBytes: 3, logBytes: 2 },
    { id: 'd', name: 'D', pool: '', imagesShared: false, dataBytes: 9 },
  ]
  assert.equal(lib.storageSum(apps[2]), 5)
  assert.deepEqual(lib.byStorage(apps).map((a) => a.id), ['d', 'a', 'b', 'c'])
})

test('Dateitreffer öffnen den richtigen Ordner und maskieren Sonderzeichen', () => {
  assert.equal(lib.hitLink({ path: '/tank/Fotos & Co/a#1.jpg', kind: 'file' }), '/files?path=%2Ftank%2FFotos%20%26%20Co')
  assert.equal(lib.hitLink({ path: '/tank/Fotos', kind: 'dir' }), '/files?path=%2Ftank%2FFotos')
  assert.equal(lib.parentOf('/a'), '/')
})

test('Sicherungsampel: rot bei Fehlern, gelb ohne aktuelle Prüfung, sonst grün', () => {
  const now = 1_800_000_000
  const day = 86_400
  const check = (ok, days) => ({ kind: 'app', folder: 'x', file: 'y', mode: 'quick', ok, checkedAt: now - days * day })
  assert.equal(lib.backupLight({ last: null, checks: [] }, now).tone, 'warn')
  assert.deepEqual(lib.backupLight({ last: null, checks: [check(true, 1), check(true, 60)] }, now), { tone: 'ok', failed: 0, good: 2, newest: now - day })
  assert.equal(lib.backupLight({ last: null, checks: [check(true, 36)] }, now).tone, 'warn')
  assert.deepEqual(lib.backupLight({ last: null, checks: [check(true, 1), check(false, 9)] }, now), { tone: 'crit', failed: 1, good: 1, newest: now - day })
  const last = { at: now, scheduled: true, checked: 1, failed: 0, restored: 0 }
  assert.equal(lib.backupLight({ last: { ...last, error: 'Platte fehlt' }, checks: [check(true, 1)] }, now).tone, 'crit')
  assert.equal(lib.backupLight({ last: { ...last, failed: 1 }, checks: [check(true, 1)] }, now).tone, 'crit')
})

test('Uploads: nur laufende Übertragungen ergeben eine Zeile', () => {
  assert.equal(lib.uploadRow(''), null)
  assert.equal(lib.uploadRow('3,3,100,0,0'), null)
  assert.equal(lib.uploadRow('2,3,80,1,0'), null)
  assert.deepEqual(lib.uploadRow('1,4,40,1,2'), { left: 2, percent: 40, paused: 2, errors: 1 })
})

test('Texte für Gründe und Hindernisse gibt es in beiden Sprachen', () => {
  for (const r of ['load', 'heat', 'memory']) assert.notEqual(lib.saverReason(r, de), lib.saverReason(r, en))
  for (const b of ['own_folder', 'data_missing', 'app_files_missing']) assert.notEqual(lib.moveBlocked(b, de), lib.moveBlocked(b, en))
  for (const p of ['offline', 'space', 'occupied']) assert.notEqual(lib.moveProblem(p, de), lib.moveProblem(p, en))
})

/* ----------------------------------------------------------------- Anzeigen */

const { CapacityBody, SaverCard } = await import('../src/components/Saver.tsx')
const { BackupBody, TransfersBody } = await import('../src/components/HomeCards.tsx')
const { FileHits } = await import('../src/components/FileHits.tsx')
const { AutostartModal } = await import('../src/pages/apps/Autostart.tsx')
const { CompareTable } = await import('../src/pages/apps/UsageCompare.tsx')
const { UnusedList } = await import('../src/pages/apps/Unused.tsx')
const { AppMoveModal } = await import('../src/pages/apps/Move.tsx')
const { AppSpace, StorageModal, StorageSplit } = await import('../src/pages/apps/Storage.tsx')

const saver = { enabled: true, loadPercent: 85, temperature: 75, memoryMiB: 0, active: false, reasons: [], since: null, recommended: true, load: 20, celsius: 51.6, freeMiB: 900, limitMiB: 100 }
const asked = () => net.calls.map((c) => c[1])

test('Sparmodus: Stand, Gründe und Empfehlung', () => {
  net.data = { '/resources/capacity': { ...capacity, level: 'tight', limits: ['memory'] }, '/resources/saver': saver }
  const ready = show(SaverCard)
  assert.match(ready, /Bereit/)
  assert.match(ready, /52 °C/)
  assert.match(ready, /automatisch, zurzeit 100/)
  assert.doesNotMatch(ready, /Für dieses Gerät empfohlen/)

  net.data['/resources/saver'] = { ...saver, active: true, reasons: ['load', 'heat'], celsius: null, freeMiB: null }
  const held = show(SaverCard)
  assert.match(held, /Bremst gerade/)
  assert.ok(held.includes(`${lib.saverReason('load', de)}, ${lib.saverReason('heat', de)}`))
  assert.doesNotMatch(held, /°C ·|NaN|null/)

  net.data['/resources/saver'] = { ...saver, enabled: false }
  const off = show(SaverCard)
  assert.match(off, /Für dieses Gerät empfohlen/)
  assert.doesNotMatch(off, /Schwellen anpassen/)
})

test('Kapazität und Sparmodus: ein Abruffehler bietet einen neuen Versuch an', () => {
  net.error = 'Server nicht erreichbar'
  const html = show(SaverCard)
  assert.equal(html.match(/Erneut versuchen/g).length, 2)
  net.data = { '/resources/capacity': { ...capacity, totalBytes: 0, freeBytes: 0, usableBytes: 0, level: 'unknown' } }
  assert.doesNotMatch(show(CapacityBody), /progressbar|NaN/)
})

test('Übertragungen: Aufträge und Abgleich, aber nur für Admins', () => {
  const job = (id, state, progress) => ({ id, kind: 'app.move', state, progress, message: `Auftrag ${id}` })
  net.data = { '/jobs?limit=20&includeActive=true': { jobs: [job('eins', 'running', 0.42), job('zwei', 'queued', 0), job('drei', 'done', 1)] } }
  const html = show(TransfersBody, { active: true })
  assert.match(html, /Auftrag eins/)
  assert.match(html, /42/)
  assert.match(html, /Auftrag zwei[\s\S]*Wartet/)
  assert.doesNotMatch(html, /Auftrag drei/)

  Object.assign(net, { admin: false, calls: [] })
  assert.match(show(TransfersBody, { active: true }), /läuft keine Übertragung/)
  assert.deepEqual(net.calls, [])
})

test('Sicherungsampel nennt Farbe, Zahl und den Weg zu Handy-Meldungen', () => {
  const now = Date.now() / 1000
  const checks = (list) => ({ checks: list, last: null, running: false })
  const path = '/backup-checks'
  net.data = { [path]: checks([{ ok: true, checkedAt: now - 60 }]), '/notify/channels': { channels: [{ enabled: false }] } }
  const ok = show(BackupBody, { active: true })
  assert.match(ok, /Grün/)
  assert.match(ok, /1 Sicherung geprüft/)
  assert.match(ok, /href="\/notifications\?tab=channels"/)

  net.data['/notify/channels'].channels[0].enabled = true
  net.data[path] = checks([{ ok: true, checkedAt: now }, { ok: false, checkedAt: now }])
  const bad = show(BackupBody, { active: true })
  assert.match(bad, /Rot[\s\S]*1 von 2 Sicherungen fehlerhaft/)
  assert.doesNotMatch(bad, /Jetzt einrichten/)

  net.data[path] = checks([])
  net.lang = 'en'
  assert.match(show(BackupBody, { active: true }), /Yellow[\s\S]*No backup has been checked yet/)
})

test('Startreihenfolge: Rand gesperrt, wartende App benannt, ohne Änderung kein Speichern', () => {
  net.data = { '/resources/autostart': { enabled: true, delaySeconds: 5, apps: [{ id: 'a', name: 'Alpha', dependencies: [] }, { id: 'b', name: 'Beta', dependencies: [] }], starting: ['b'] } }
  const html = show(AutostartModal, { onClose() {} })
  const button = (label) => html.match(new RegExp(`<button[^>]*aria-label="${label}"[^>]*>`))[0]
  assert.match(button('Alpha früher starten'), /disabled=""/)
  assert.doesNotMatch(button('Alpha später starten'), /disabled=""/)
  assert.match(button('Beta später starten'), /disabled=""/)
  assert.equal(html.match(/startet noch/g).length, 1)
  assert.match(html.match(/<button[^>]*>(?:(?!<\/button>).)*Speichern/)[0], /disabled=""/)
})

test('App verschieben: einziges freies Ziel ist gewählt, gesperrte Ziele nennen den Grund', () => {
  const plan = { pool: '@system', dataBytes: GiB, targets: [{ pool: 'tank', freeBytes: 9 * GiB }, { pool: 'alt', problem: 'offline' }] }
  net.data = { '/apps/test%20app/move': plan }
  const view = () => show(AppMoveModal, { app: { id: 'test app', name: 'Test' }, onClose() {}, onJob() {} })
  const start = (html) => html.match(/<button[^>]*>(?:(?!<\/button>).)*Anhalten und verschieben/)[0]
  const html = view()
  const radio = (pool) => html.match(new RegExp(`<input[^>]*value="${pool}"[^>]*>`))[0]
  assert.match(radio('tank'), /checked=""/)
  assert.match(radio('alt'), /disabled=""/)
  assert.match(html, /nicht verbunden/)
  assert.doesNotMatch(start(html), /disabled=""/)

  // Bei zwei freien Zielen entscheidet der Mensch.
  net.data = { '/apps/test%20app/move': { ...plan, targets: [plan.targets[0], { pool: 'zwei', freeBytes: GiB }] } }
  assert.doesNotMatch(view(), /checked=""/)
  assert.match(start(view()), /disabled=""/)

  net.data = { '/apps/test%20app/move': { ...plan, blocked: 'own_folder' } }
  assert.ok(view().includes(lib.moveBlocked('own_folder', de)))
  assert.doesNotMatch(view(), /type="radio"/)
})

test('App-Speicher: fehlende Werte heißen unbekannt, RAM-Anstieg steht bei der App', () => {
  const app = { id: 'a', name: 'Alpha', pool: 'tank', dataBytes: 3 * GiB, imageBytes: GiB, imagesShared: true }
  const split = show(StorageSplit, { app })
  assert.match(split, /width:75%/)
  assert.match(split, /Protokolle[\s\S]*unbekannt/)
  assert.match(split, /auch eine andere App/)

  net.data = { '/resources/storage': { at: 1_700_000_000, apps: [{ ...app, memoryGrowth: { fromBytes: GiB, toBytes: 2 * GiB, since: 1_700_000_000 } }], imageBytes: GiB } }
  const html = show(StorageModal, { onClose() {} })
  assert.match(html, /Alpha/)
  assert.match(html, /steigt ungewöhnlich/)

  // Messen kostet Zeit und Last, darum fragt die Einzelansicht erst auf Wunsch.
  net.calls = []
  show(AppSpace, { id: 'a' })
  assert.deepEqual(asked(), [])
})

test('Dateitreffer: Link, Ort und Hinweis auf eine abgebrochene Suche', () => {
  const items = [{ path: '/tank/Fotos/<b>.jpg', name: '<b>.jpg', kind: 'file', link: false, size: 1, modifiedAt: '', protected: false }]
  const view = (search) => show(FileHits, { search, best: true, onPick() {} })
  const html = view({ found: { items, truncated: true } })
  assert.match(html, /href="\/files\?path=%2Ftank%2FFotos"/)
  assert.match(html, /&lt;b&gt;\.jpg/)
  assert.match(html, /Nicht alles durchsucht/)
  assert.equal(view({ found: { items: [], truncated: false } }), '')
  assert.match(view({}), /werden durchsucht/)
  assert.match(view({ error: 'Zu viele Anfragen' }), /Zu viele Anfragen/)
})

/* ------------------------------------- Abhängigkeiten, Vergleich, Ungenutztes */

const app = (id, ...dependencies) => ({ id, name: id.toUpperCase(), dependencies })

test('Abhängigkeiten: tatsächliche Startfolge und verbotene Kreise', () => {
  const apps = [app('web', 'db', 'cache'), app('cache', 'db'), app('db'), app('solo', 'fehlt')]
  assert.deepEqual(lib.startOrder(apps).map((a) => a.id), ['db', 'cache', 'web', 'solo'])
  assert.deepEqual([...lib.waitingFor(apps, 'db')].sort(), ['cache', 'db', 'web'])
  assert.deepEqual([...lib.waitingFor(apps, 'web')], ['web'])
  // Ein Kreis in alten Daten darf die Oberfläche nicht aufhängen.
  assert.deepEqual(lib.startOrder([app('a', 'b'), app('b', 'a')]).map((a) => a.id).sort(), ['a', 'b'])
})

test('Startreihenfolge: Voraussetzungen wählbar, Kreise gesperrt, abweichende Folge sichtbar', () => {
  net.data = { '/resources/autostart': { enabled: true, delaySeconds: 5, apps: [app('web', 'db'), app('db')], starting: [] } }
  const html = show(AutostartModal, { onClose() {} })
  assert.match(html, /aria-label="WEB startet nach DB"/)
  assert.match(html, /wartet selbst auf DB/)
  assert.match(html, /So wird wirklich gestartet[\s\S]*DB → WEB/)
  // Die Pfeilknöpfe bleiben die ersten beiden der Zeile, darauf verlässt sich der Fokus.
  const row = html.match(/data-row="web"[\s\S]*?<\/li>/)[0]
  assert.deepEqual([...row.matchAll(/<button[^>]*aria-label="([^"]*)"/g)].slice(0, 2).map((m) => m[1]), ['WEB früher starten', 'WEB später starten'])

  net.data = { '/resources/autostart': { enabled: true, delaySeconds: 5, apps: [app('db'), app('web', 'db')], starting: [] } }
  assert.doesNotMatch(show(AutostartModal, { onClose() {} }), /So wird wirklich gestartet/)
})

test('Verbrauchsvergleich: Trend erst mit genug Verlauf, Lücken bleiben Lücken', () => {
  const win = (days, samples, cpuAvg, ramAvg) => ({ days, samples, cpuAvg, cpuPeak: cpuAvg, ramAvg, ramPeak: ramAvg })
  const full = [win(1, 288, 30, GiB), win(7, 2016, 25, GiB), win(30, 8640, 20, 2 * GiB)]
  assert.equal(lib.usageTrend(full, 'cpuAvg'), 50)
  assert.equal(lib.usageTrend(full, 'ramAvg'), -50)
  assert.equal(lib.usageTrend([full[0], full[1], { ...full[2], samples: 575 }], 'cpuAvg'), null)
  assert.equal(lib.usageTrend([win(1, 0, null, null), full[1], full[2]], 'cpuAvg'), null)
  assert.equal(lib.usageTrend([full[0], full[1], win(30, 8640, 0, 0)], 'cpuAvg'), null)
  const html = show(CompareTable, { items: [{ id: 'app:x', name: 'Fotos', windows: full }, { id: 'app:y', name: 'Neu', windows: [win(1, 0, null, null)] }], metric: 'cpu', title: 'CPU' })
  assert.match(html, /Fotos[\s\S]*\+50 %/)
  assert.match(html.slice(html.indexOf('Neu')), /–/)
  assert.doesNotMatch(html, /NaN|undefined|null/)
})

test('Ungenutztes: nur Anzeige, unbekannte Größe und stummes Docker werden genannt', () => {
  const data = {
    dockerAvailable: true,
    images: [{ id: 'sha256:1', name: 'alt:1', tags: ['alt:1'], bytes: GiB, created: 0 }],
    volumes: [{ name: 'daten', driver: 'local', project: 'p', app: '', appName: '' }],
    data: [{ id: 'x', path: '/apps/x', pool: '', bytes: null, changed: 0 }],
    imageBytes: GiB, dataBytes: 0, limited: false,
  }
  const html = show(UnusedList, { data })
  assert.match(html, /höchstens[\s\S]*alt:1[\s\S]*gehörte zu p[\s\S]*Größe unbekannt/)
  assert.doesNotMatch(html, /<button|1970/)
  const off = show(UnusedList, { data: { ...data, dockerAvailable: false, images: [], volumes: [], data: [] } })
  assert.match(off, /Docker antwortet nicht/)
  assert.doesNotMatch(off, /Nichts Ungenutztes/)
})
