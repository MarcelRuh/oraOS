// Rettung fortsetzen, Reihenfolge, Plattenübersicht, LUKS-Dialog und neue Planoptionen.
import assert from 'node:assert/strict'
import test, { beforeEach } from 'node:test'
import { createElement as h } from 'react'
import { renderToStaticMarkup } from 'react-dom/server'
import { registerComponents } from './components.mjs'

const net = (globalThis.netSalvage = { lang: 'de', data: {} })
registerComponents({
  '/api/client.ts': 'export const api = {}; export const enc = encodeURIComponent; export const errorText = (e) => e.message; export class ApiError extends Error {}',
  '/lib/useApi.ts': 'export const useApi = (path) => ({ data: globalThis.netSalvage.data[path], error: "", loading: false, reload: async () => {}, set() {} }); export const useInterval = () => {}',
  '/lib/events.ts': 'export function useEvents() {}; export const onEvent = () => () => {}',
  '/lib/prefs.tsx': 'export const usePrefs = () => ({ lang: globalThis.netSalvage.lang, t: (de, en) => (globalThis.netSalvage.lang === "de" ? de : en) }); export const useT = () => usePrefs().t',
  '/lib/session.tsx': 'export const useSession = () => ({ isAdmin: true, user: { name: "test" } })',
})
const lib = await import('../src/lib/rescue.ts')
const sync = await import('../src/lib/fileSync.ts')
const { driveMap, locate } = await import('../src/lib/driveOverview.ts')
const { RescueAssistant } = await import('../src/pages/RescueAssistant.tsx')
const { DriveOverview } = await import('../src/pages/DriveOverview.tsx')
const { DriveKeys } = await import('../src/pages/DriveKeys.tsx')
const { SyncProgress } = await import('../src/pages/FileSyncProgress.tsx')
const de = (text) => text
const route = (patch = {}) => ({ name: 'Archiv A', revision: 'r1', plan: 'Fotos', target: '@backup:a', source: '/tank/fotos', kind: 'disk', online: true, catalog: true, stamp: 1766800000, success: 1766800000, files: 1200, bytes: 5e9, ...patch })
const match = (patch = {}) => ({ revision: 'r1', target: '@backup:a', path: 'Urlaub/1.jpg', bytes: 5, stamp: 1766800000, digest: 'aa', ...patch })
const request = (patch = {}) => ({ mode: 'salvage', confirm: true, token: 'alt', revision: 'r1', target: '', path: '.', prefix: '.', stamp: 0, digest: '', folder: '/tank/neu', strategy: 'both', ...patch })
const session = (patch = {}) => ({ id: 's1', recovered: '/tank/neu/Recovered-abc', created: 1766800000, complete: false, request: request(), ...patch })
const inventory = (patch = {}) => ({ routes: [route()], matches: [], limited: false, activeRevision: 'aktiv', rescue: [{ id: '@backup:a', name: 'A' }, { id: '@backup:c', name: 'C' }], ...patch })
const plan = (patch = {}) => ({ source: '/tank/fotos', targets: ['@backup:a'], mode: 'mirror', ...patch })
const html = (node) => renderToStaticMarkup(node)
beforeEach(() => { net.lang = 'de'; net.data = {} })

test('Reihenfolge: relative Ordner, höchstens 16, leere Angabe ändert den Auftrag nicht', () => {
  assert.deepEqual(lib.priorityFolders(' Dokumente/ \n\n./Familie/Fotos\nDokumente'), { folders: ['Dokumente', 'Familie/Fotos'] })
  for (const bad of ['/etc', '../x', 'a/../b', 'a//b', 'a\\b', '.', '/', 'ä'.repeat(300)]) assert.ok(lib.priorityFolders(bad).bad !== undefined, bad)
  const many = Array.from({ length: 17 }, (_, i) => 'o' + i)
  assert.equal(lib.priorityFolders(many.join('\n')).many, true)
  assert.ok(!lib.priorityFolders(many.slice(1).join('\n')).many)
  const docs = lib.addFolders('Eigenes\n', lib.IMPORTANT.documents)
  assert.equal(docs, 'Eigenes\nDokumente\nDocuments')
  assert.equal(lib.addFolders(docs, lib.IMPORTANT.documents), docs)
  const base = { revision: 'r1', folder: '/x', strategy: 'both' }
  assert.deepEqual(lib.inspectBody({ ...base, priority: ['Fotos'] }).priority, ['Fotos'])
  assert.ok(!('priority' in lib.inspectBody({ ...base, priority: [] })))
})

test('Fortsetzen: gleicher Auftrag mit resume, weitere Platten nur hinten, Ziel bleibt', () => {
  const byPlan = session({ request: request({ at: 5, priority: ['Fotos'] }) })
  const body = lib.resumeBody(byPlan, ['@backup:c'])
  const { token, ...rest } = byPlan.request
  assert.deepEqual(body, { ...rest, mode: 'inspect', confirm: false, resume: 's1' })
  assert.equal(token, 'alt')
  const byDisk = session({ request: request({ disks: ['@backup:b', '@backup:a'] }) })
  assert.deepEqual(lib.resumeBody(byDisk, ['@backup:a', '@backup:c']).disks, ['@backup:b', '@backup:a', '@backup:c'])
  assert.deepEqual(byDisk.request.disks, ['@backup:b', '@backup:a'])
  const saved = lib.salvageBody(body, 'neu')
  assert.deepEqual([saved.mode, saved.resume, saved.token, saved.folder], ['salvage', 's1', 'neu', '/tank/neu'])
})

test('Fortsetzen: nur mit gleichem Plan und erreichbarer Quelle', () => {
  const state = (s, i) => lib.sessionState(session(s), inventory(i))
  assert.equal(state(), 'ready')
  assert.equal(state({ complete: true }), 'complete')
  assert.equal(state({}, { routes: [route({ online: false })] }), 'offline')
  assert.equal(state({}, { routes: [route({ revision: 'r9' })] }), 'plan')
  const disks = { request: request({ revision: 'aktiv', disks: ['@backup:a'] }) }
  assert.equal(state(disks), 'ready')
  assert.equal(state(disks, { activeRevision: 'anders' }), 'plan')
  assert.equal(state(disks, { rescue: [] }), 'offline')
})

test('Abschluss: schon Gerettetes zählt, leeres Ergebnis nie', () => {
  const found = { files: 0, missing: 0, conflicts: 0, verified: true }
  assert.equal(lib.complete({ ...found, already: 7 }), true)
  assert.equal(lib.complete({ ...found, already: 7, missing: 1 }), false)
  assert.equal(lib.recoverable(found), false)
})

test('Rettungsliste: Protokoll bei jeder Rettung, Fortsetzen nur wenn möglich, DE und EN', () => {
  const sessions = [session({ id: 'a&b' }), session({ id: 'fertig', complete: true })]
  const card = html(h(RescueAssistant, { inventory: inventory({ sessions }), done() {} }))
  assert.equal(card.match(/file-sync\/rescue-log\?id=/g).length, 2)
  assert.ok(card.includes('id=a%26b'))
  assert.equal(card.match(/<button[^>]*Fehlendes nachholen/g).length, 1)
  assert.ok(!card.includes('undefined'))
  net.lang = 'en'
  const english = html(h(RescueAssistant, { inventory: inventory({ sessions }), done() {} }))
  assert.ok(english.includes('Continue or fetch missing files') && !english.includes('Rettung'))
})

test('Plattenübersicht: Ziele und Quellen einmalig, Treffer je Datei mit allen Platten', () => {
  const routes = [route(), route({ target: '@backup:b', name: 'B', online: false }), route({ revision: 'r2', source: '/tank/doks', plan: 'Doks', mode: 'both' })]
  const map = driveMap(routes)
  assert.deepEqual(map.sources, ['/tank/fotos', '/tank/doks'])
  assert.deepEqual(map.drives.map(d => [d.id, d.online, d.routes.length]), [['@backup:a', true, 2], ['@backup:b', false, 1]])
  assert.deepEqual(map.links.map(l => [l.source, l.drive, l.online, l.both]), [[0, 0, true, false], [0, 1, false, false], [1, 0, true, true]])
  const files = locate([match(), match({ target: '@backup:b', digest: 'bb' }), match({ path: 'x', revision: 'weg' }), match({ revision: 'r2' })], routes)
  assert.deepEqual(files.map(f => [f.plan, f.path, f.places.map(p => p.name), f.differs]), [['Fotos', 'Urlaub/1.jpg', ['Archiv A', 'B'], true], ['Doks', 'Urlaub/1.jpg', ['Archiv A'], false]])
  const view = html(h(DriveOverview, { inventory: inventory({ routes, matches: [match(), match({ target: '@backup:b' })], limited: true }), query: 'Urlaub' }))
  assert.equal(view.match(/<button[^>]*aria-pressed="false"/g).length, 2)
  assert.equal(view.match(/<path[^>]*C55/g).length, 3)
  assert.ok(view.includes('Urlaub/1.jpg') && view.includes('ersten 100 Treffer'))
  assert.equal(html(h(DriveOverview, { inventory: inventory({ routes: [] }), query: '' })), '')
})

test('LUKS: Zustand und passende Aktion, kein Schlüsselfeld in der Karte', () => {
  net.data['/file-sync/luks'] = { available: true, disks: [{ id: 'u1', name: 'Tresor', open: false }, { id: 'u2', name: 'Safe', open: true }] }
  const card = html(h(DriveKeys, { changed() {} }))
  assert.ok(card.includes('aria-label="Öffnen: Tresor"') && card.includes('aria-label="Sperren: Safe"') && !card.includes('type="password"'))
  net.data['/file-sync/luks'] = { available: false, disks: [] }
  net.lang = 'en'
  assert.ok(html(h(DriveKeys, { changed() {} })).includes('not available on this server'))
})

test('Planoptionen: Verschlüsselung nur für USB und nie still abgeschaltet, Bericht getrennt', () => {
  const secure = plan({ requireEncrypted: true })
  assert.equal(sync.planProblem(secure, de), undefined)
  assert.equal(sync.planProblem(secure, de, true)?.field, 'targets')
  const mixed = sync.normalize({ ...secure, targets: ['@backup:a', '/tank/kopie'] })
  assert.equal(mixed.requireEncrypted, true)
  assert.equal(sync.planProblem(mixed, de)?.field, 'targets')
  for (const reportFolder of ['/tank/fotos/bericht', '/tank', '/tank/kopie', 'relativ']) assert.ok(sync.planProblem(plan({ targets: ['/tank/kopie'], reportFolder }), de), reportFolder)
  assert.equal(sync.planProblem(plan({ targets: ['/tank/kopie'], reportFolder: '/tank/berichte' }), de), undefined)
  assert.equal(sync.samePlan(sync.normalize(plan()), sync.normalize(secure)), false)
  assert.equal(sync.samePlan(sync.normalize(plan()), sync.normalize(plan({ reportFolder: '/b' }))), false)
  assert.equal(sync.samePlan(sync.normalize(plan()), sync.normalize(plan({ reportFolder: '', requireEncrypted: false }))), true)
})

test('Fortschritt: Tempo und Restzeit vom Server, solange der Browser nichts gemessen hat', () => {
  const text = html(h(SyncProgress, { status: { phase: 'copying', done: 1, total: 4, transferred: 1e6, bytes: 1e9, speed: 5e6, eta: 200, started: 1 } }))
  assert.match(text, /MB\/s/)
  assert.match(text, /noch etwa/)
})
