// Notfallassistent, Notfallbericht und Ampel: Regeln ohne Oberfläche und erste Ansicht.
import assert from 'node:assert/strict'
import test, { beforeEach } from 'node:test'
import { createElement as h } from 'react'
import { renderToStaticMarkup } from 'react-dom/server'
import { registerComponents } from './components.mjs'

const net = (globalThis.netRescue = { lang: 'de' })
registerComponents({
  '/api/client.ts': 'export const api = {}; export const enc = encodeURIComponent; export const errorText = (e) => e.message; export class ApiError extends Error {}',
  '/lib/useApi.ts': 'export const useApi = () => ({ data: undefined, error: "", loading: false, reload: async () => {}, set() {} }); export const useInterval = () => {}',
  '/lib/events.ts': 'export function useEvents() {}; export const onEvent = () => () => {}',
  '/lib/prefs.tsx': 'export const usePrefs = () => ({ lang: globalThis.netRescue.lang, t: (de, en) => (globalThis.netRescue.lang === "de" ? de : en) }); export const useT = () => usePrefs().t',
  '/lib/session.tsx': 'export const useSession = () => ({ isAdmin: true, user: { name: "test" } })',
})
const lib = await import('../src/lib/rescue.ts')
const { RescueAssistant } = await import('../src/pages/RescueAssistant.tsx')
const de = (text) => text
const en = (_, text) => text
const HASH = 'ab'.repeat(32)
const route = (patch = {}) => ({ name: 'Archiv A', revision: 'r1', plan: 'Fotos', target: '@backup:a', source: '/tank/fotos', kind: 'disk', online: true, catalog: true, stamp: 1766800000, files: 1200, bytes: 5e9, copied: 0, verified: 1766800000, restored: 0, seen: 1766800000, success: 1766800000, missing: false, ...patch })
const quota = (patch = {}) => ({ state: 'ready', files: 10, short: 0, unprotected: 0, unknown: 0, percent: 100, ...patch })
const found = (patch = {}) => ({ token: 't', files: 5, bytes: 9, free: 99, seconds: 60, missing: 0, conflicts: 0, offline: [], stamp: 1, verified: true, spaceOK: true, ...patch })
beforeEach(() => { net.lang = 'de' })

test('Pläne: Ziele nach Revision gruppiert, angehaltene und kataloglose Pläne fehlen', () => {
  const groups = lib.planGroups([route(), route({ target: '@backup:b', name: 'B', online: false }), route({ revision: 'r2', plan: '' }), route({ revision: 'r3', held: true }), route({ revision: 'r4', catalog: false }), route({ revision: '' })])
  assert.deepEqual(groups.map(g => [g.revision, g.name, g.online.length, g.offline.length]), [['r1', 'Fotos', 1, 1], ['r2', '/tank/fotos', 1, 0]])
})

test('Prüfauftrag: Plan mit Zeitpunkt, Platten mit Reihenfolge und Prüfsumme, nie vermischt', () => {
  const fixed = { mode: 'inspect', path: '.', prefix: '.', stamp: 0, digest: '', target: '', confirm: false, folder: '/tank/neu' }
  const plan = lib.inspectBody({ revision: 'r1', folder: '/tank/neu', strategy: 'first', at: 1766800000, portableHash: HASH })
  assert.deepEqual(plan, { ...fixed, revision: 'r1', strategy: 'both', at: 1766800000 })
  assert.ok(!('at' in lib.inspectBody({ revision: 'r1', folder: '/x', strategy: 'both', at: 0 })))
  const disks = lib.inspectBody({ revision: 'aktiv', folder: '/tank/neu', strategy: 'first', disks: ['b', 'a'], portableHash: HASH, at: 5 })
  assert.deepEqual(disks, { ...fixed, revision: 'aktiv', strategy: 'first', disks: ['b', 'a'], portableHash: HASH })
  assert.ok(!('portableHash' in lib.inspectBody({ revision: 'a', folder: '/x', strategy: 'both', disks: ['a'], portableHash: '' })))
  assert.deepEqual(lib.salvageBody(disks, 'tok'), { ...disks, mode: 'salvage', confirm: true, token: 'tok' })
})

test('Eingaben: Prüfsumme, Zeitpunkt und getrennter Ordner', () => {
  assert.equal(lib.sha256(''), '')
  assert.equal(lib.sha256(`  ${HASH.toUpperCase()}\n`), HASH)
  for (const bad of [HASH.slice(1), HASH + 'a', 'g'.repeat(64)]) assert.equal(lib.sha256(bad), undefined)
  const now = new Date('2026-12-28T12:00').getTime()
  assert.equal(lib.pointInTime('', now), 0)
  assert.equal(lib.pointInTime('2026-12-28T11:00', now), (now - 3_600_000) / 1000)
  for (const bad of ['2026-12-28T13:00', 'x', '1960-01-01T00:00']) assert.equal(lib.pointInTime(bad, now), undefined)
  const own = ['/tank/fotos', '/tank/kopie/', '@backup:a']
  for (const bad of ['/tank/fotos', '/tank/fotos/neu', '/tank/kopie/x']) assert.equal(lib.insideOf(bad, own), true, bad)
  for (const good of ['/tank/fotos2', '/tank/neu', '/tank']) assert.equal(lib.insideOf(good, own), false, good)
})

test('Vollständig nur mit bestätigtem Katalog und ohne Lücken', () => {
  assert.equal(lib.complete(found()), true)
  assert.equal(lib.complete(found({ offline: ['B'] })), true) // Alle Dateien liegen nachweislich auf anderen Platten.
  for (const patch of [{ verified: false }, { missing: 1 }, { conflicts: 1 }, { files: 0 }]) assert.equal(lib.complete(found(patch)), false, JSON.stringify(patch))
  assert.equal(lib.duration(0, de), 'unbekannt')
  assert.equal(lib.duration(61, de), 'etwa 2 Min.')
  assert.equal(lib.duration(7300, en), 'about 2 h 2 min')
})

test('Ampel: Farbe und genau ein konkreter nächster Schritt', () => {
  const light = (q, routes = [route()], t = de) => lib.trafficLight(q, routes, t)
  assert.deepEqual([light(quota()).tone, light(quota()).more], ['ok', 0])
  // Ohne vollständige Angaben nie grün.
  for (const [q, r] of [[undefined, []], [quota(), undefined], [quota(), null], [{}, []]]) assert.equal(lib.trafficLight(q, r, de).tone, 'neutral')
  for (const state of ['none', 'partial', 'error', 'unscanned']) assert.equal(light(quota({ state })).tone, 'warn', state)
  assert.equal(light(quota({ state: 'running' })).tone, 'neutral')
  assert.equal(light(quota({ percent: undefined, files: 0 })).tone, 'neutral')
  for (const patch of [{ short: 1 }, { unknown: 1 }, { stale: true }]) assert.equal(light(quota(patch)).tone, 'warn')
  for (const patch of [{ held: true, failed: true }, { missing: true, online: false }, { overdue: true }, { success: 0 }]) assert.equal(light(quota(), [route(patch)]).tone, 'warn', JSON.stringify(patch))
  const red = light(quota({ unprotected: 1234 }), [route({ online: false, missing: true })])
  assert.deepEqual(red, { tone: 'crit', text: '1.234 Dateien haben keine unabhängige Kopie.', action: 'Platte „Archiv A“ anschließen und abgleichen.', more: 1 })
  assert.match(light(quota({ unprotected: 1 }), [route()], en).action, /independent target/)
  assert.equal(light(quota({ short: 3 }), [route({ failed: true })]).tone, 'crit')
})

test('Notfallbericht: Stand, Prüfsumme, Probleme, Anleitung und Vertraulichkeit in beiden Sprachen', () => {
  const inventory = { activeRevision: 'r1', limited: false, rescue: [{ id: '@backup:a', name: 'Archiv A' }], matches: [{ path: 'geheim-suchtreffer.txt' }],
    routes: [route({ portableHash: HASH, drillAt: 1766800000, drillFiles: 20, mode: 'copy' }), route({ target: '@backup:b', name: 'B', online: false, missing: true, overdue: true, success: 0, verified: 0, stamp: 0 })] }
  const german = lib.reportText(inventory, de, new Date('2026-12-28T12:00'))
  for (const part of ['VERTRAULICH', HASH, '/tank/fotos', '@backup:b', '1.200 Dateien', '20 Dateien (Stichprobe)', 'Platte fehlt seit längerem; Abgleich überfällig; Noch kein erfolgreicher Abgleich', 'kein Katalog', 'ANLEITUNG', 'beweist keine vollständige Sicherung']) assert.ok(german.includes(part), part)
  const english = lib.reportText(inventory, en, new Date('2026-12-28T12:00'))
  for (const part of ['CONFIDENTIAL', HASH, '1,200 files', 'WHAT TO DO', 'not connected']) assert.ok(english.includes(part), part)
  for (const report of [german, english]) assert.doesNotMatch(report, /undefined|null|NaN|Invalid|geheim-suchtreffer/)
  assert.doesNotMatch(english, /[äöüß]|Quelle|Platte/)
  assert.match(lib.reportText({ routes: [], matches: [], limited: false }, de), /Keine Ziele eingerichtet/)
})

test('Notfallbericht: Namen können keine Zeilen oder Leserichtung fälschen', () => {
  const evil = 'A\r\nSHA-256: falsch\u2028x\u202egnp\u2066\u0000\u200b'
  const text = lib.reportText({ limited: false, matches: [], rescue: [{ id: evil, name: evil }], routes: [route({ name: evil, plan: evil, source: evil, target: evil, portableHash: evil })] }, de)
  assert.doesNotMatch(text, /[\u2028\u202e\u2066\u0000\u200b]/)
  assert.doesNotMatch(text, /^SHA-256: falsch/m)
})

test('Karte: Start und Bericht in beiden Sprachen, Dialog erst auf Wunsch', () => {
  const show = () => renderToStaticMarkup(h(RescueAssistant, { inventory: { routes: [], matches: [], limited: false }, done() {} }))
  assert.match(show(), /Assistent starten.*Notfallbericht speichern.*Vertraulich/)
  net.lang = 'en'
  assert.match(show(), /Start assistant.*Save emergency report.*confidential/)
  assert.doesNotMatch(show(), /role="dialog"|undefined/)
})
