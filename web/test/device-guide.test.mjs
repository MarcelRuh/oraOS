import test, { beforeEach } from 'node:test'
import assert from 'node:assert/strict'
import { registerHooks } from 'node:module'
import { createElement as h } from 'react'
import { renderToStaticMarkup } from 'react-dom/server'
import { registerComponents } from './components.mjs'

const net = (globalThis.netGuide = { calls: [], data: {}, sync: undefined, lang: 'de' })
const store = new Map()
globalThis.localStorage = { getItem: (k) => store.get(k) ?? null, setItem: (k, v) => void store.set(k, String(v)), removeItem: (k) => void store.delete(k) }
globalThis.location = { pathname: '/', search: '' }
registerComponents({
  '/api/client.ts': `
    const net = globalThis.netGuide
    const ask = (verb) => async (path, body) => { net.calls.push([verb, path, body]); return net.data[path] }
    export class ApiError extends Error {}
    export const api = { get: ask('GET'), post: ask('POST'), put: ask('PUT'), del: ask('DELETE') }
    export const errorText = (e) => e.message
    export const enc = encodeURIComponent
    export const sessionEnd = () => new AbortController().signal`,
  '/lib/useApi.ts': `
    export const useApi = (path) => ({ data: path ? globalThis.netGuide.data[path] : undefined, error: '', loading: false, reload: async () => {}, set: () => {} })
    export function useInterval() {}`,
  '/lib/events.ts': `export function useEvents() {}; export const onEvent = () => () => {}`,
  '/lib/useFileSync.ts': `export const useFileSync = () => ({ data: globalThis.netGuide.sync, error: '', busy: '', act: async () => {} })`,
  '/lib/prefs.tsx': `
    export const usePrefs = () => ({ lang: globalThis.netGuide.lang, t: (de, en) => (globalThis.netGuide.lang === 'de' ? de : en) })
    export const useT = () => usePrefs().t`,
  '/lib/session.tsx': `export const useSession = () => ({ isAdmin: true, user: { name: 'test' } })`,
})
// Zuletzt angemeldet, zuerst gefragt: Stile werden übersprungen, bevor components.mjs sie als Quelltext sucht.
registerHooks({ resolve: (name, context, next) => (name.endsWith('.css') ? { url: 'data:text/javascript,export default ""', shortCircuit: true } : next(name, context)) })
const guide = await import('../src/lib/deviceGuide.ts')
const { StoragePage } = await import('../src/pages/Storage.tsx')
const { NotificationsPage } = await import('../src/pages/Notifications.tsx')
const { SyncProgress } = await import('../src/pages/FileSyncProgress.tsx')
const { TransfersBody } = await import('../src/components/HomeCards.tsx')
const { PiCard, PiNotice } = await import('../src/components/PiHealth.tsx')

const de = (text) => text
const plain = (s) => s.replace(/[\u00a0\u202f]/g, ' ')
const show = (component, props) => plain(renderToStaticMarkup(h(component, props)))
beforeEach(() => {
  Object.assign(net, { calls: [], data: {}, sync: undefined, lang: 'de' })
  store.clear()
  location.search = ''
})

/* ------------------------------------------------------------ Plattentausch */

const disk = (guid, state = 'ONLINE', id = `/dev/disk/by-id/ata-${guid}`) => ({ name: id, type: 'disk', guid, path: `${id}-part1`, state, readErrors: 0, writeErrors: 0, checksumErrors: 0 })
const group = (type, children, name = `${type}-0`) => ({ name, type, state: 'ONLINE', readErrors: 0, writeErrors: 0, checksumErrors: 0, children })
const pool = (vdevs, scan) => ({ name: 'tank', sizeBytes: 4e12, allocatedBytes: 1e12, freeBytes: 3e12, fragmentationPercent: 0, capacityPercent: 25, health: 'ONLINE', vdevs, scan })
const resilver = (state, errors = 0) => ({ function: 'resilver', state, errors, progress: 0.4 })
const memory = { pool: 'tank', old: 'A', oldName: 'Alpha · 4 TB', oldSerial: 'SER-ALT', next: '/dev/disk/by-id/ata-C', nextName: 'Gamma · 4 TB', at: Date.now() }
const states = (p, memories = [memory]) => guide.swapNews([p], memories).map((n) => n.state)

test('Tausch-Risiko: Ausfallsicherheit und gestörte Nachbarn im selben Verbund', () => {
  const vdevs = [group('mirror', [disk('A'), disk('B', 'FAULTED')]), group('mirror', [disk('X', 'OFFLINE'), disk('Y')], 'mirror-1'), disk('S')]
  assert.deepEqual({ ...guide.swapRisk(vdevs, 'A'), others: guide.swapRisk(vdevs, 'A').others.map((v) => v.guid) }, { redundant: true, others: ['B'] })
  assert.deepEqual(guide.swapRisk(vdevs, 'B').others, [])
  assert.deepEqual(guide.swapRisk(vdevs, 'S'), { redundant: false, others: [] })
  assert.equal(guide.swapRisk(vdevs, 'unbekannt'), undefined)
  // Eine laufende Ersatzgruppe ist selbst keine Ausfallsicherheit.
  assert.equal(guide.swapRisk([group('replacing', [disk('A'), disk('C')])], 'A').redundant, false)
})

test('Tausch-Stand: nur vorbereitet, läuft, hängt, fertig, mit Fehlern', () => {
  const during = [group('mirror', [group('replacing', [disk('A'), disk('C')]), disk('B')])]
  const after = [group('mirror', [disk('C'), disk('B')])]
  assert.deepEqual(states(pool([group('mirror', [disk('A'), disk('B')])])), [])
  assert.deepEqual(states(pool(during, resilver('scanning'))), ['running'])
  assert.deepEqual(states(pool(during, resilver('scanning')), []), ['running'])
  assert.deepEqual(states(pool(during, resilver('finished', 3))), ['open'])
  assert.deepEqual(states(pool(after, resilver('finished'))), ['done'])
  assert.deepEqual(states(pool(after, resilver('finished', 2))), ['check'])
  assert.deepEqual(states(pool([group('mirror', [disk('C', 'FAULTED'), disk('B')])], resilver('finished'))), ['check'])
  // Alte Platte weg, neue nicht zu finden: lieber nichts behaupten.
  assert.deepEqual(states(pool([group('mirror', [disk('Z'), disk('B')])])), [])
  assert.deepEqual(states({ ...pool(after), name: 'anderer' }), [])
  assert.equal(guide.isSwapping(pool(during)), true)
  assert.equal(guide.isSwapping(pool(after)), false)
})

test('Merkhilfe: fremde, alte und kaputte Einträge fallen weg', () => {
  const now = Date.now()
  assert.deepEqual(guide.parseSwaps(null), [])
  assert.deepEqual(guide.parseSwaps('{kaputt'), [])
  assert.deepEqual(guide.parseSwaps(JSON.stringify([memory, { ...memory, at: now - 90 * 86_400_000 }, { pool: 'tank' }, null]), now), [memory])
  const list = guide.rememberSwap([memory], { ...memory, nextName: 'Delta' })
  assert.deepEqual(list.map((m) => m.nextName), ['Delta'])
  assert.deepEqual(guide.loadSwaps(guide.saveSwaps(list)), list)
  assert.deepEqual(guide.saveSwaps(guide.forgetSwap(list, memory)), [])
  assert.equal(store.size, 0)
})

const storagePage = (p) => {
  net.data = { '/pools': { zfsAvailable: true, pools: [p] }, '/disks': { disks: [] } }
  return show(StoragePage)
}

test('Speicherseite: erst nach dem Ende heißt es „alte Platte ausbauen“, mit Seriennummer', () => {
  guide.saveSwaps([memory])
  const running = storagePage(pool([group('mirror', [group('replacing', [disk('A'), disk('C')]), disk('B')])], resilver('scanning')))
  assert.match(running, /data-swap="running"/)
  assert.match(running, /aria-current="step"[^>]*>(?:(?!<\/li>).)*Wiederherstellung abwarten/)
  assert.doesNotMatch(running, /Du kannst die alte jetzt ausbauen/)
  const done = storagePage(pool([group('mirror', [disk('C'), disk('B')])], resilver('finished')))
  assert.match(done, /data-swap="done"[\s\S]*SER-ALT[\s\S]*Du kannst die alte jetzt ausbauen/)
  const check = storagePage(pool([group('mirror', [disk('C'), disk('B')])], resilver('finished', 1)))
  assert.match(check, /data-swap="check"[\s\S]*Bewahre die alte Platte unverändert auf/)
  assert.doesNotMatch(check, /jetzt ausbauen/)
  store.clear()
  assert.doesNotMatch(storagePage(pool([group('mirror', [disk('C'), disk('B')])])), /data-swap/)
})

/* ------------------------------------------------------------ Handy */

const form = { kind: 'ntfy', successes: true, name: ' Handy ', topic: 'oraos-abc', server: '', token: 'rest', chatId: '5' }

test('Handy: Thema zufällig, Eingaben geprüft, nur passende Angaben gesendet', () => {
  assert.match(guide.randomTopic(), /^oraos-[a-z2-9]{20}$/)
  assert.notEqual(guide.randomTopic(), guide.randomTopic())
  assert.deepEqual(guide.phoneErrors(form, de), {})
  assert.deepEqual(Object.keys(guide.phoneErrors({ ...form, name: ' ', topic: 'mit leer', server: 'ntfy.sh' }, de)), ['name', 'topic', 'server'])
  assert.deepEqual(guide.phoneInput(form), { kind: 'ntfy', name: 'Handy', minLevel: 'info', enabled: true, config: { topic: 'oraos-abc' } })
  const telegram = { ...form, kind: 'telegram', successes: false, token: `123456789:${'A'.repeat(35)}`, chatId: '42' }
  assert.deepEqual(guide.phoneErrors(telegram, de), {})
  assert.deepEqual(Object.keys(guide.phoneErrors({ ...telegram, token: 'x', chatId: '' }, de)), ['token', 'chatId'])
  assert.deepEqual(guide.phoneInput(telegram), { kind: 'telegram', name: 'Handy', minLevel: 'warning', enabled: true, config: { chatId: '42' }, secret: telegram.token })
})

test('Handy-Karte: zeigt, was ankommt, und sendet beim Öffnen nichts', () => {
  const channel = (more) => ({ id: 1, name: 'x', kind: 'ntfy', minLevel: 'warning', enabled: true, config: {}, hasSecret: false, ...more })
  const page = (...channels) => {
    net.data = { '/notify/channels': { channels } }
    return show(NotificationsPage)
  }
  assert.match(page(), /data-phone-reach="none"[\s\S]*Handy einrichten/)
  assert.match(page(channel({ enabled: false }), channel({ kind: 'email' })), /data-phone-reach="none"/)
  assert.match(page(channel({ minLevel: 'critical' })), /data-phone-reach="critical"/)
  assert.match(page(channel()), /data-phone-reach="problems"/)
  const all = page(channel(), channel({ id: 2, kind: 'telegram', minLevel: 'info' }))
  assert.match(all, /data-phone-reach="all"[\s\S]*Dateiabgleich und Sicherungen von Apps, VMs, LXC und Ordnern melden auch erfolgreiche Läufe/)
  // Themenfilter: Ohne Sicherungen auf dem Handy wird das gesagt, statt Ruhe vorzutäuschen.
  const quiet = page(channel({ categories: ['storage', 'apps'] }), channel({ id: 2, kind: 'email', categories: ['backup'] }))
  assert.match(quiet, /data-phone-reach="filtered"/)
  assert.match(quiet, /Nur: Speicher, Apps/)
  assert.match(page(channel({ categories: ['storage'] }), channel({ id: 2, minLevel: 'critical', categories: ['backup'] })), /data-phone-reach="critical"/)
  const every = page(channel({ categories: ['backup', 'storage', 'apps', 'update', 'system'] }))
  assert.match(every, /data-phone-reach="problems"/)
  assert.doesNotMatch(every, /Nur: /)
  net.lang = 'en'
  assert.match(page(), /Set up phone/)
  assert.match(page(channel({ categories: ['update'] })), /Only: Updates/)
  assert.deepEqual(net.calls, [])
})

test('Meldungen: Link öffnet den genannten Reiter', () => {
  net.data = { '/notify/channels': { channels: [] } }
  location.search = '?tab=log'
  assert.doesNotMatch(show(NotificationsPage), /data-phone-reach/)
  location.search = '?tab=quatsch'
  assert.match(show(NotificationsPage), /data-phone-reach/)
})

/* ------------------------------------------------------------ Übertragung */

const status = { phase: 'copying', started: '2026-12-28T10:00:00Z', bytes: 1000e6, transferred: 250e6, done: 1, total: 4, current: 'Fotos/Sommer/IMG_1.jpg', speed: 10e6, eta: 75 }

test('Dateiabgleich: aktuelle Datei, Tempo und Restzeit auf Seite und Schreibtisch', () => {
  const page = show(SyncProgress, { status })
  assert.match(page, /IMG_1\.jpg/)
  assert.match(page, /MB\/s/)
  assert.match(page, /noch etwa/)
  net.sync = { status, plan: { revision: 1 } }
  net.data = { '/jobs?limit=20&includeActive=true': { jobs: [] } }
  const home = show(TransfersBody, { active: true })
  assert.match(home, /IMG_1\.jpg/)
  assert.match(home, /MB\/s/)
  assert.match(home, /<progress[^>]*value="25"/)
  for (const html of [page, home]) assert.doesNotMatch(html, /NaN|undefined|Infinity/)
  assert.doesNotMatch(show(SyncProgress, { status: { ...status, phase: 'paused' } }), /noch etwa|MB\/s/)
})

/* ------------------------------------------------------------ Raspberry Pi */

const now = Date.now() / 1000
const pi = { pi: true, undervoltage: false, throttled: false, powerHistory: false, usbDisconnects: 0, observedSince: now - 3 * 86_400, advice: [] }

test('Pi-Hinweise: häufige USB-Trennung und Strom, kein Alarm bei einzelnem Abziehen', () => {
  const ids = (more) => guide.piHints({ ...pi, ...more }, de, now).map((x) => x.id)
  assert.deepEqual(guide.piHints(undefined, de), [])
  assert.deepEqual(ids({}), [])
  assert.deepEqual(ids({ pi: false, powerHistory: true }), [])
  assert.deepEqual(ids({ usbDisconnects: 2, usbLast: now - 60 }), [])
  assert.deepEqual(ids({ usbDisconnects: 8, usbLast: now - 60 }), [])
  assert.deepEqual(ids({ usbDisconnects: 9, usbLast: now - 60 }), ['usb'])
  assert.deepEqual(ids({ usbDisconnects: 50, usbLast: now - 2 * 86_400 }), [])
  assert.deepEqual(ids({ powerHistory: true }), ['powerPast'])
  assert.deepEqual(ids({ powerHistory: true, undervoltage: true }), [])
  const both = guide.piHints({ ...pi, powerHistory: true, usbDisconnects: 9, usbLast: now - 7200 }, de, now)
  assert.match(both[1].text, /zuerst das Netzteil/)
  assert.equal(both[1].recent, false)
})

test('Pi-Karte zeigt die Hinweise, die Startseite nur frische USB-Trennungen', () => {
  const path = '/system/pi'
  net.data[path] = { ...pi, powerHistory: true, usbDisconnects: 12, usbLast: now - 60 }
  const card = show(PiCard)
  assert.match(card, /data-pi-tip="powerPast"/)
  assert.match(card, /data-pi-tip="usb"/)
  assert.match(card, /href="\/notifications\?tab=channels"/)
  assert.match(show(PiNotice, { active: true }), /USB-Geräte trennen sich häufig/)
  net.data[path] = { ...pi, usbDisconnects: 12, usbLast: now - 7200 }
  assert.doesNotMatch(show(PiNotice, { active: true }), /USB-Geräte/)
})
