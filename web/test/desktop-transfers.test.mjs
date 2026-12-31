// Freie Anordnung des Schreibtischs und Tempo laufender Übertragungen.
import assert from 'node:assert/strict'
import { registerHooks } from 'node:module'
import { beforeEach, test } from 'node:test'
import { registerComponents } from './components.mjs'

const net = { calls: [], data: {}, admin: true, lang: 'de' }
Object.assign(globalThis, { netTransfers: net, location: { pathname: '/', search: '' } })
registerComponents({
  '/lib/useApi.ts': `
    const net = globalThis.netTransfers
    export const useApi = (path) => { if (path) net.calls.push(path); return { data: net.data[path], error: '', loading: false, reload: async () => {}, set: () => {} } }
    export const useInterval = () => {}`,
  '/lib/events.ts': 'export const useEvents = () => {}; export const onEvent = () => () => {}',
  '/lib/useFileSync.ts': `export const useFileSync = () => { const net = globalThis.netTransfers; net.calls.push('/file-sync'); return { data: net.data['/file-sync'] } }`,
  '/lib/prefs.tsx': `
    export const usePrefs = () => ({ lang: globalThis.netTransfers.lang, t: (de, en) => (globalThis.netTransfers.lang === 'de' ? de : en) })
    export const useT = () => usePrefs().t`,
  '/lib/session.tsx': `export const useSession = () => ({ isAdmin: globalThis.netTransfers.admin, user: { id: 1, name: 'test' } })`,
})
registerHooks({ resolve: (name, context, next) => (name.endsWith('.css') ? { url: 'data:text/javascript,export default ""', shortCircuit: true } : next(name, context)) })

const { createElement: h } = await import('react')
const { renderToStaticMarkup } = await import('react-dom/server')
const grid = await import('../src/lib/widgets.ts')
const { readLayout, writeLayout } = await import('../src/pages/WidgetLayout.tsx')
const { speedMeter, uploadBytes, uploadPace, syncPace, jobPace, paceText } = await import('../src/lib/transfers.ts')
const { transferStatus } = await import('../src/lib/activity.ts')
const { Transfers } = await import('../src/lib/windowActive.ts')
const { TransfersBody } = await import('../src/components/HomeCards.tsx')
const { ActivityCenter } = await import('../src/components/ActivityCenter.tsx')

const plain = (s) => s.replace(/[\u00a0\u202f]/g, ' ')
const show = (snapshot, component, props) =>
  plain(renderToStaticMarkup(h(Transfers, { value: { read: () => snapshot, publish() {}, subscribe: () => () => {} } }, h(component, props))))
const MB = 1e6
beforeEach(() => Object.assign(net, { calls: [], data: {}, admin: true, lang: 'de' }))

/* ---------------------------------------------------------------- Raster */

const card = (id, column, span, more) => ({ id, column, span, ...more })
const at = (items) => Object.fromEntries(items.map((w) => [w.id, [w.column, w.row]]))
const tall = { a: 180, b: 180, c: 80, d: 0 } // 20, 20, 10 und 0 Zeilen
function apart(items, heights = tall) {
  const boxes = items.filter((w) => heights[w.id] !== 0).map((w) => ({ ...w, end: w.row + (w.height ?? grid.rowsOf(heights[w.id])) }))
  for (const [i, a] of boxes.entries()) {
    assert.ok(a.column >= 0 && a.column + a.span <= 3 && a.row >= 0, JSON.stringify(a))
    for (const b of boxes.slice(i + 1)) {
      assert.ok(a.column + a.span <= b.column || b.column + b.span <= a.column || a.end <= b.row || b.end <= a.row, `${JSON.stringify(a)} liegt über ${JSON.stringify(b)}`)
    }
  }
}

test('Raster: Lücken bleiben, Überschneidungen weichen nach unten, leere Karten brauchen keinen Platz', () => {
  const items = [card('a', 0, 1, { row: 0 }), card('b', 0, 2, { row: 10 }), card('c', 2, 1, { row: 50 }), card('d', 0, 3, { row: 5 })]
  const out = grid.settle(items, tall)
  assert.deepEqual(at(out), { a: [0, 0], d: [0, 20], b: [0, 20], c: [2, 50] })
  apart(out)
  assert.deepEqual(at(grid.settle(items, tall, 'b')).b, [0, 10], 'die bewegte Karte behält ihren Platz')
  apart(grid.settle(items, tall, 'b'))
})

test('Raster: die gepackte Anordnung wird unverändert übernommen', () => {
  const items = [card('a', 0, 3), card('b', 0, 1), card('c', 1, 2)]
  assert.deepEqual(at(grid.freeze(items, tall)), { a: [0, 0], b: [0, 20], c: [1, 20] })
  assert.deepEqual(items[0], card('a', 0, 3), 'Eingaben bleiben unberührt')
})

test('Raster: eigene Höhe zählt, Grenzen gelten', () => {
  assert.deepEqual(at(grid.settle([card('a', 0, 1, { row: 0, height: 40 }), card('b', 0, 1, { row: 20 })], tall)).b, [0, 40])
  assert.deepEqual([grid.fitRows(1), grid.fitRows(33.4), grid.fitRows(999)], [grid.MIN_ROWS, 33, grid.MAX_ROWS])
  assert.equal(grid.rowsOf(grid.pixels(37)), 37)
})

test('Raster: Ziehen rastet an Nachbarn ein und landet nie mitten in einer Karte', () => {
  const items = [card('a', 0, 1, { row: 0 }), card('b', 0, 1, { row: 20 }), card('c', 2, 1, { row: 0 })]
  assert.deepEqual(at(grid.drop(items, card('c', 0, 1), 206, tall)), { a: [0, 0], c: [0, 20], b: [0, 30] })
  for (let top = -50; top < 900; top += 7) for (const column of [0, 1, 2]) apart(grid.drop(items, card('c', column, 1), top, tall))
})

test('Raster: Pfeiltasten tauschen, schieben und enden am Rand', () => {
  const items = [card('a', 0, 1), card('b', 0, 1), card('c', 2, 1)]
  assert.deepEqual(at(grid.nudge(items, 'b', 'ArrowUp', tall)), { b: [0, 0], a: [0, 20], c: [2, 0] })
  assert.deepEqual(at(grid.nudge(items, 'a', 'ArrowDown', tall)), { b: [0, 0], a: [0, 20], c: [2, 0] })
  assert.deepEqual(at(grid.nudge(items, 'c', 'ArrowDown', tall)).c, [2, grid.NUDGE])
  assert.deepEqual(at(grid.nudge(items, 'c', 'ArrowLeft', tall)).c, [1, 0])
  for (const [id, key] of [['a', 'ArrowUp'], ['a', 'ArrowLeft'], ['c', 'ArrowRight']]) assert.equal(grid.nudge(items, id, key, tall), undefined, key)
  let state = grid.freeze(items, tall)
  for (const [i, key] of ['ArrowDown', 'ArrowRight', 'ArrowDown', 'ArrowUp', 'ArrowRight', 'ArrowUp', 'ArrowLeft', 'ArrowDown'].entries()) {
    state = grid.nudge(state, 'abc'[i % 3], key, tall) ?? state
    apart(state)
  }
})

test('Layout: Zeile und Höhe überstehen das Speichern, alte Anordnungen bleiben gleich', () => {
  const free = readLayout([]).map((w) => (w.id === 'apps' ? { ...w, column: 2, row: 24, height: 40 } : w))
  const saved = writeLayout(free)
  assert.deepEqual(saved.find((w) => w.id === 'apps'), { id: 'apps', position: 'left', column: 2, row: 24, height: 40 })
  assert.deepEqual(readLayout(saved), free)

  const old = [{ id: 'apps', position: 'right' }, { id: 'system', position: 'full' }, { id: 'vms', position: 'hidden' }]
  const read = readLayout(old)
  assert.equal(read[0].id, 'system')
  assert.ok(read.every((w) => !('row' in w) && !('height' in w)))
  assert.doesNotMatch(JSON.stringify(writeLayout(read)), /row|height/, 'ohne freie Anordnung gehen keine neuen Felder mit')
  assert.deepEqual(writeLayout(readLayout([])), [], 'Zurücksetzen speichert die leere Standardanordnung')
  assert.deepEqual(readLayout([{ id: 'vms', position: 'hidden', row: 9, height: 20 }]).find((w) => w.id === 'vms'), { id: 'vms', span: 0, column: 0 })
})

/* ---------------------------------------------------------------- Tempo */

test('Tempo: erst nach genug Zeit, als Durchschnitt des Fensters', () => {
  const meter = speedMeter()
  assert.equal(meter.rate(0), undefined)
  meter.add(0, 0)
  meter.add(5 * MB, 1000)
  assert.equal(meter.rate(1000), undefined)
  meter.add(10 * MB, 2000)
  assert.equal(meter.rate(2000), 5 * MB)
  for (let s = 3; s <= 20; s++) meter.add((10 + (s - 2) * 20) * MB, s * 1000)
  assert.equal(meter.rate(20_000), 20 * MB, 'alte Werte fallen aus dem Fenster')
})

test('Tempo: Stillstand senkt und löscht es, Rückschritt und Neustart beginnen von vorn', () => {
  const meter = speedMeter()
  meter.add(0, 0)
  meter.add(20 * MB, 2000)
  assert.equal(meter.rate(4000), 5 * MB)
  assert.equal(meter.rate(60_000), undefined)
  meter.add(5 * MB, 61_000)
  assert.equal(meter.rate(63_000), undefined)
  meter.add(9 * MB, 63_000)
  assert.equal(meter.rate(63_000), 2 * MB)
  meter.reset()
  assert.equal(meter.rate(64_000), undefined)
})

test('Uploads: Rest zählt nur laufende und wartende Dateien', () => {
  const file = (state, loaded, size) => ({ state, loaded, file: { size } })
  const items = [file('done', 0, 10 * MB), file('run', 30 * MB, 100 * MB), file('wait', 0, 30 * MB), file('paused', 5 * MB, 50 * MB), file('error', 0, 10 * MB), file('canceled', 9, 99 * MB)]
  const snapshot = '1,5,22,1,1,' + uploadBytes(items, 10 * MB)
  assert.deepEqual(uploadPace(snapshot), { received: 45 * MB, total: 200 * MB, bytesPerSecond: 10 * MB, etaSeconds: 10 })
  assert.deepEqual(uploadPace('1,5,22,1,1,' + uploadBytes(items)), { received: 45 * MB, total: 200 * MB })
  assert.equal(uploadPace('1,5,22,1,1'), undefined, 'der Stand ohne Bytes bleibt lesbar')
  assert.equal(uploadPace(''), undefined)
})

const sync = (more) => ({ phase: 'copying', started: '2026-12-28T10:00:00Z', done: 2, total: 5, transferred: 40 * MB, bytes: 100 * MB, ...more })
test('Abgleich: Werte des Servers vor eigenen, ohne Messung keine Behauptung', () => {
  assert.deepEqual(syncPace(sync({ speed: 20 * MB, eta: 4 }), 5 * MB), { received: 40 * MB, total: 100 * MB, bytesPerSecond: 20 * MB, etaSeconds: 4 })
  assert.deepEqual(syncPace(sync(), 5 * MB), { received: 40 * MB, total: 100 * MB, bytesPerSecond: 5 * MB, etaSeconds: 12 })
  assert.deepEqual(syncPace(sync()), { received: 40 * MB, total: 100 * MB })
  assert.deepEqual(syncPace(sync({ phase: 'paused', speed: 20 * MB, eta: 4 })), { received: 40 * MB, total: 100 * MB })
  for (const off of [{ phase: 'scanning' }, { phase: 'idle' }, { bytes: 0 }]) assert.equal(syncPace(sync(off)), undefined)
  assert.equal(syncPace(sync({ transferred: 0 }), 0.001).etaSeconds, undefined, 'unsinnig lange Restzeit entfällt')
})

test('Aufträge: Bytes und Tempo beim Download, sonst nur beobachtete Restzeit', () => {
  const job = (more) => ({ state: 'running', progress: 0.5, result: undefined, ...more })
  const load = { download: { received: 50 * MB, total: 100 * MB, bytesPerSecond: 10 * MB, etaSeconds: 5 } }
  assert.match(plain(jobPace(job({ result: load }), undefined, 'de')), /50.*100 MB · 10 MB\/s · noch etwa/)
  assert.match(jobPace(job(), 0.005, 'de'), /^noch etwa /)
  assert.match(jobPace(job(), 0.005, 'en'), /^about .* left$/)
  for (const [j, rate] of [[job(), undefined], [job({ progress: 1 }), 0.1], [job({ state: 'queued' }), 0.1]]) assert.equal(jobPace(j, rate, 'de'), '')
  assert.equal(paceText(undefined, 'de'), '')
})

/* ---------------------------------------------------------------- Anzeige */

const JOBS = '/jobs?limit=20&includeActive=true'
const running = { id: 'x', kind: 'app.move', state: 'running', progress: 0.42, message: 'App verschieben', createdAt: '2026-12-28T10:00:00Z', result: { download: { received: 42 * MB, total: 100 * MB, bytesPerSecond: 8 * MB, etaSeconds: 7 } } }
const upload = `${transferStatus([{ state: 'run', loaded: 60 * MB, file: { size: 120 * MB } }])},${uploadBytes([{ state: 'run', loaded: 60 * MB, file: { size: 120 * MB } }], 6 * MB)}`

test('Übersicht: Upload, Auftrag und Abgleich mit Tempo, deutsch und englisch', () => {
  net.data = { [JOBS]: { jobs: [running] }, '/file-sync': { status: sync({ speed: 20 * MB, eta: 3 }) } }
  for (const [lang, left] of [['de', /noch etwa/g], ['en', /about .*? left/g]]) {
    net.lang = lang
    for (const html of [show(upload, TransfersBody, { active: true }), show(upload, ActivityCenter, { className: '' })]) {
      for (const speed of ['6', '8', '20']) assert.match(html, new RegExp(`\\b${speed} MB/s`))
      assert.equal(html.match(left).length, 3)
      assert.doesNotMatch(html, /NaN|undefined|Infinity/)
    }
  }
})

const copyJob = (copy, extra) => ({ id: 'c', kind: 'files.copy', state: 'running', progress: 0.42, message: 'Dateien werden kopiert', createdAt: '2026-12-28T10:00:00Z', result: copy && { copy: { phase: 'copying', dest: '/mnt/a', path: '/mnt/b/Film.mkv', total: 3, done: 1, copied: 1, failedCount: 0, bytes: 42 * MB, totalBytes: 100 * MB, ...copy } }, ...extra })
const both = (job) => {
  net.data = { [JOBS]: { jobs: [job] } }
  return [show('', TransfersBody, { active: true }), show('', ActivityCenter, { className: '' })]
}

test('Kopieren: Übersicht und Aktivitäten zeigen Umfang, Eintrag und dass der Browser zu darf', () => {
  for (const [lang, ...texts] of [['de', 'Dateien kopieren', '„Film.mkv“', '1 von 3 Elementen', 'Browser kann geschlossen werden'], ['en', 'Copy files', '“Film.mkv”', '1 of 3 items', 'You can close the browser']]) {
    net.lang = lang
    for (const html of both(copyJob({}))) {
      for (const text of [...texts, '42 MB', '100 MB', '/files']) assert.ok(html.includes(text), `${lang}: ${text}`)
      assert.match(html, /<progress[^>]* value="42"/)
      assert.doesNotMatch(html, /NaN|undefined|files\.copy/)
    }
  }
})

test('Kopieren: Vorbereitung ohne Prozent, eine offene Entscheidung fällt auf', () => {
  for (const html of both(copyJob({ phase: 'scanning', path: '', bytes: 0, totalBytes: 0 }, { progress: 0 }))) {
    assert.ok(html.includes('Wird vorbereitet'))
    assert.doesNotMatch(html, /<progress[^>]* value=|0 %/)
  }
  for (const html of both(copyJob({ phase: 'waiting' }))) assert.ok(html.includes('Entscheidung nötig: „Film.mkv“ gibt es schon'))
})

test('Kopieren: Abbrechen lässt sich nur der eigene Auftrag, auch wartend, und nur einmal', () => {
  for (const [lang, button, stopping] of [['de', 'Kopieren abbrechen', 'Wird abgebrochen'], ['en', 'Cancel copying', 'Cancelling']]) {
    net.lang = lang
    for (const own of [copyJob({}), copyJob({ phase: 'waiting' }), copyJob({ phase: 'scanning' }, { state: 'queued' })]) assert.ok(both(own)[1].includes(button), own.result.copy.phase)
    for (const other of [copyJob(undefined), copyJob({ phase: 'finished' }, { state: 'done', finishedAt: '2026-12-28T10:05:00Z' })]) assert.ok(!both(other)[1].includes(button))
    for (const [i, html] of both(copyJob({ phase: 'stopping' })).entries()) {
      assert.ok(html.includes(stopping))
      assert.ok(!html.includes(button), 'kein zweiter Abbruch')
      assert.doesNotMatch(html, /<progress[^>]* value=|42 MB|NaN|undefined/, `${i}: kein geschätzter Fortschritt`)
    }
  }
})

test('Kopieren: Das Ende nennt Abbruch und Fehler, auch ohne Ergebnisdaten', () => {
  const ended = (copy, extra) => both(copyJob(copy, { finishedAt: '2026-12-28T10:05:00Z', ...extra }))[1]
  assert.match(ended({ phase: 'finished' }, { state: 'done' }), /Abgeschlossen/)
  const stopped = copyJob({ phase: 'finished' }, { state: 'done', finishedAt: '2026-12-28T10:05:00Z' })
  const html = both({ ...stopped, result: { ...stopped.result, cancelled: true } })[1]
  assert.match(html, /Abgebrochen/)
  assert.doesNotMatch(html, /Abgeschlossen/)
  assert.match(ended({ phase: 'finished', failedCount: 2 }, { state: 'failed' }), /2 fehlgeschlagen/)
  const broken = ended(undefined, { state: 'failed', error: 'Dienst beendet.' })
  assert.match(broken, /Unvollständig, bitte Ziel prüfen/)
  assert.doesNotMatch(broken, /NaN|undefined/)
})

test('Übersicht: Nicht-Admins sehen eigene Uploads, sonst wird nichts abgefragt', () => {
  net.admin = false
  net.data = { [JOBS]: { jobs: [running] }, '/file-sync': { status: sync({ speed: 20 * MB }) } }
  const html = show(upload, TransfersBody, { active: true })
  assert.match(html, /\b6 MB\/s/)
  assert.doesNotMatch(html, /App verschieben|Dateiabgleich/)
  assert.deepEqual(net.calls, [])
})
