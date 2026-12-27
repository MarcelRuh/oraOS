import test, { beforeEach } from 'node:test'
import assert from 'node:assert/strict'
import { createElement as h } from 'react'
import { renderToStaticMarkup } from 'react-dom/server'
import { registerComponents } from './components.mjs'

// Nur die Verbindung zum Server ist ersetzt: Jeder Test legt fest, was er antwortet.
const net = (globalThis.net75 = { calls: [], reply: () => undefined, end: new AbortController() })
registerComponents({
  '/api/client.ts': `
    const net = globalThis.net75
    const ask = (verb) => async (path, body) => { net.calls.push([verb, path, body]); return net.reply(verb, path, body) }
    export class ApiError extends Error { constructor(status, code, message) { super(message); this.status = status; this.code = code } }
    export const api = { get: async (path) => { net.calls.push(['GET', path]); return net.reply('GET', path) }, post: ask('POST'), put: ask('PUT'), del: ask('DELETE') }
    export const errorText = (e) => e.message
    export const enc = encodeURIComponent
    export const sessionEnd = () => net.end.signal`,
})
const { ApiError } = await import('../src/api/client.ts')
const { HOME_DEFAULT, PREVIEW_COUNTS, cleanPrefs, mergePrefs, toggleFavorite } = await import('../src/lib/homePrefs.ts')
const { overLimit, steadyOrder, usageOrder } = await import('../src/lib/appUsageView.ts')
const { canCancel, failedInstall, retryUntil, wasCancelled } = await import('../src/lib/jobActions.ts')
const { BULK_PARALLEL, bulkCounts, canBulk, clearBulk, runLimited, startBulk, stopBulk, useBulkRun } = await import('../src/lib/bulkApps.ts')
const { piProblems, piRows, piTips } = await import('../src/lib/piHealth.ts')

const de = (text) => text
const en = (_, text) => text
const plain = (s) => s.replace(/[\u00a0\u202f]/g, ' ')
const tick = () => new Promise((resolve) => setTimeout(resolve, 2))

beforeEach(() => {
  net.calls.length = 0
  net.reply = () => undefined
})

/* ---------------------------------------------------------------- Vorlieben */

test('Vorlieben: Unbekanntes und Kaputtes fällt auf die Vorgabe zurück', () => {
  assert.deepEqual([...PREVIEW_COUNTS], [3, 5, 10, 0])
  for (const raw of [undefined, null, 'x', 7, [], {}]) assert.deepEqual(cleanPrefs(raw), HOME_DEFAULT, JSON.stringify(raw))
  assert.deepEqual(cleanPrefs({ count: 4, hideStopped: 1, favorites: 'a', stats: 'ja', sort: 'disk:asc' }), HOME_DEFAULT)
  assert.deepEqual(cleanPrefs({ count: 0, hideStopped: true, favorites: ['b', 'a', 'b', '', 3, null], stats: true, sort: 'cpuPercent:desc', configured: true }), {
    count: 0,
    hideStopped: true,
    favorites: ['b', 'a'],
    stats: true,
    sort: 'cpuPercent:desc',
  })
})

test('Vorlieben: Erstnutzung übernimmt lokale Wünsche, eine unberührte Vorgabe nicht', () => {
  const local = { ...HOME_DEFAULT, stats: true, sort: 'memoryBytes:desc' }
  assert.deepEqual(mergePrefs({ ...HOME_DEFAULT, configured: false }, local, []), { prefs: local, send: true })
  assert.deepEqual(mergePrefs({ ...HOME_DEFAULT, configured: false }, HOME_DEFAULT, []), { prefs: HOME_DEFAULT, send: false })
  assert.equal(mergePrefs({ ...HOME_DEFAULT, configured: false }, HOME_DEFAULT, ['count']).send, true, 'bewusst Gewähltes zählt auch als Vorgabe')
})

test('Vorlieben: Der Server gilt, nur hier Geändertes geht vor', () => {
  const server = { ...HOME_DEFAULT, count: 10, favorites: ['a'] }
  const local = { ...HOME_DEFAULT, count: 5, stats: true }
  assert.deepEqual(mergePrefs(server, local, []), { prefs: server, send: false })
  assert.deepEqual(mergePrefs(server, local, ['stats']), { prefs: { ...server, stats: true }, send: true })
  assert.equal(mergePrefs(server, { ...local, count: 10 }, ['count']).send, false, 'schon angekommen')
})

test('Favoriten: anheften und lösen, Reihenfolge der übrigen bleibt', () => {
  assert.deepEqual(toggleFavorite(['a', 'b'], 'c'), ['a', 'b', 'c'])
  assert.deepEqual(toggleFavorite(['a', 'b', 'c'], 'b'), ['a', 'c'])
})

/* ---------------------------------------------------------------- Verbrauch */

const use = (id, cpuPercent, memoryBytes, state = 'running') => ({ id, name: id.toUpperCase(), state, cpuPercent, memoryBytes })

test('Verbrauch: Favoriten zuerst, beide Gruppen sortiert, Gestoppte ausblendbar', () => {
  const items = [use('a', 1, 9), use('b', 5, 1), use('c', 3, 5), use('d', undefined, undefined, 'stopped')]
  const order = (o) => usageOrder(items, { sort: { key: 'cpuPercent', desc: true }, favorites: [], hideStopped: false, ...o }, 'de')
  assert.deepEqual(order({}), ['b', 'c', 'a', 'd'])
  assert.deepEqual(order({ favorites: ['a', 'c', 'weg'] }), ['c', 'a', 'b', 'd'])
  assert.deepEqual(order({ favorites: ['d'], hideStopped: true }), ['b', 'c', 'a'], 'auch angeheftete Gestoppte')
  assert.deepEqual(order({ sort: { key: 'name', desc: false }, favorites: ['d'] }), ['d', 'a', 'b', 'c'])
})

test('Verbrauch: Während der Bedienung springt keine Zeile', () => {
  const items = [use('a', 1, 1), use('b', 9, 1), use('neu', 5, 1)]
  assert.deepEqual(steadyOrder(['a', 'weg', 'b'], ['b', 'neu', 'a'], items), ['a', 'b', 'neu'])
  assert.deepEqual(steadyOrder([], ['b', 'a'], items), ['b', 'a'])
})

test('Verbrauch: Warnwerte gelten ab der Grenze, 0 heißt aus', () => {
  const MiB = 1024 * 1024
  assert.deepEqual(overLimit(use('a', 80, 512 * MiB), { cpu: 80, ramMiB: 512 }), { cpu: true, ram: true })
  assert.deepEqual(overLimit(use('a', 79.9, 512 * MiB - 1), { cpu: 80, ramMiB: 512 }), { cpu: false, ram: false })
  assert.deepEqual(overLimit(use('a', 300, 9e12), { cpu: 0, ramMiB: 0 }), { cpu: false, ram: false })
  assert.deepEqual(overLimit(use('a', undefined, undefined), { cpu: 1, ramMiB: 1 }), { cpu: false, ram: false })
  assert.deepEqual(overLimit(use('a', 99, 9), undefined), { cpu: false, ram: false })
})

/* ---------------------------------------------------------------- Aufträge */

test('Abbrechen nur bei laufender Installation vor dem Containerstart', () => {
  const job = { kind: 'app.install', state: 'running', progress: 0.4 }
  assert.ok(canCancel(job))
  assert.ok(canCancel({ ...job, progress: undefined }))
  assert.ok(canCancel({ ...job, progress: 0.8499 }))
  for (const change of [{ progress: 0.85 }, { progress: 1 }, { state: 'done' }, { state: 'failed' }, { kind: 'app.update' }]) assert.ok(!canCancel({ ...job, ...change }), JSON.stringify(change))
})

test('Wiederholen nur mit Frist vom Server, ein Abbruch ist kein Fehler', () => {
  const failed = { kind: 'app.install', state: 'failed', result: { retryUntil: 1_800_000_000 } }
  assert.equal(retryUntil(failed), 1_800_000_000)
  assert.ok(failedInstall(failed))
  for (const result of [undefined, null, 'x', {}, { retryUntil: 0 }, { retryUntil: '9' }, { retryUntil: NaN }, { retryUntil: 9, cancelled: true }]) assert.equal(retryUntil({ ...failed, result }), 0, JSON.stringify(result))
  assert.equal(retryUntil({ ...failed, state: 'running' }), 0)
  assert.equal(retryUntil({ ...failed, kind: 'app.update' }), 0)
  assert.ok(wasCancelled({ ...failed, result: { cancelled: true } }))
  assert.ok(!failedInstall({ ...failed, result: { cancelled: true } }))
  assert.ok(!wasCancelled({ ...failed, state: 'done', result: { cancelled: true } }))
})

/* ---------------------------------------------------------------- Mehrfachauswahl */

/** Stand des Durchlaufs, wie ihn die Oberfläche sieht. */
function bulk() {
  let seen
  renderToStaticMarkup(h(() => ((seen = useBulkRun()), null)))
  return seen
}
const steps = () => Object.fromEntries(bulk().items.map((i) => [i.id, i.step]))
const apps = (...ids) => ids.map((id) => ({ id, name: id.toUpperCase() }))
const FAST = { poll: 1, wait: 1 }

test('Mehrfachauswahl: dieselben Bedingungen wie bei der einzelnen App', () => {
  const app = (state, more) => ({ id: 'a', name: 'A', state, ...more })
  assert.ok(canBulk(app('stopped'), 'start') && !canBulk(app('stopped'), 'stop'))
  for (const state of ['running', 'partial']) assert.ok(canBulk(app(state), 'stop') && !canBulk(app(state), 'start'), state)
  assert.ok(!canBulk(app('running'), 'update') && canBulk(app('running', { updateAvailable: true }), 'update'))
  for (const a of [app('running', { busy: true, updateAvailable: true }), app('installing'), app('removing'), app('updating')]) for (const action of ['start', 'stop', 'update']) assert.ok(!canBulk(a, action), `${a.state} ${action}`)
})

test('Mehrfachauswahl: höchstens zwei zugleich, ein Fehler hält die übrigen nicht auf', async () => {
  let open = 0
  let most = 0
  const got = {}
  await runLimited(
    ['a', 'b', 'c', 'd', 'e'],
    BULK_PARALLEL,
    async (id) => {
      most = Math.max(most, ++open)
      await tick()
      open--
      if (id === 'b') throw new Error('kaputt')
      return { step: 'done' }
    },
    (id, r) => (got[id] = r),
    () => false,
  )
  assert.equal(most, 2)
  assert.deepEqual(got.b, { step: 'failed', error: 'kaputt' })
  for (const id of ['a', 'c', 'd', 'e']) assert.deepEqual(got[id], { step: 'done' }, id)
})

test('Mehrfachauswahl: Teilergebnisse je App', async () => {
  net.reply = (verb, path) => {
    if (verb === 'POST') {
      const id = path.split('/')[2]
      if (id === 'verboten') throw new ApiError(409, 'conflict', 'App ist beschäftigt.')
      return { jobId: 'j-' + id }
    }
    if (path === '/jobs/j-weg') throw new ApiError(404, 'not_found', 'weg')
    return path === '/jobs/j-aus' ? { state: 'failed', error: 'Port belegt' } : { state: 'done' }
  }
  await startBulk('start', apps('gut', 'verboten', 'aus', 'weg'), FAST)
  const run = bulk()
  assert.equal(run.active, false)
  assert.deepEqual(steps(), { gut: 'done', verboten: 'failed', aus: 'failed', weg: 'unknown' })
  assert.deepEqual(run.items.map((i) => i.error), [undefined, 'App ist beschäftigt.', 'Port belegt', undefined])
  assert.deepEqual(bulkCounts(run.items), { total: 4, done: 1, failed: 2, unknown: 1, skipped: 0, finished: 4 })
  assert.deepEqual(net.calls[0], ['POST', '/apps/gut/actions', { action: 'start' }])
  clearBulk()
  assert.equal(bulk(), undefined)
})

test('Mehrfachauswahl: Die Bremse des Servers wird abgewartet, nicht als Fehler gezeigt', async () => {
  let refused = 0
  net.reply = (verb) => {
    if (verb === 'POST' && refused < 3) {
      refused++
      throw new ApiError(429, 'rate_limited', 'Zu viele Anfragen')
    }
    return verb === 'POST' ? { jobId: 'j' } : { state: 'done' }
  }
  await startBulk('update', apps('a', 'b'), FAST)
  assert.equal(refused, 3)
  assert.deepEqual(steps(), { a: 'done', b: 'done' })
  clearBulk()
})

test('Mehrfachauswahl: Anhalten beendet Laufendes, Wartendes beginnt nicht', async () => {
  let finish = false
  net.reply = (verb, path) => (verb === 'POST' ? { jobId: path.split('/')[2] } : { state: finish ? 'done' : 'running' })
  const all = startBulk('stop', apps('a', 'b', 'c', 'd'), FAST)
  await tick()
  assert.deepEqual(steps(), { a: 'running', b: 'running', c: 'waiting', d: 'waiting' })
  clearBulk()
  assert.ok(bulk(), 'ein laufender Durchlauf lässt sich nicht ausblenden')
  await startBulk('start', apps('x'), FAST)
  assert.equal(bulk().action, 'stop', 'kein zweiter Durchlauf daneben')
  stopBulk()
  assert.equal(bulk().stopping, true)
  finish = true
  await all
  assert.deepEqual(steps(), { a: 'done', b: 'done', c: 'skipped', d: 'skipped' })
  assert.equal(net.calls.filter(([verb]) => verb === 'POST').length, 2)
  clearBulk()
})

test('Mehrfachauswahl: Nach der Abmeldung bleibt nichts stehen und nichts beginnt mehr', async () => {
  net.reply = (verb) => (verb === 'POST' ? { jobId: 'j' } : { state: 'running' })
  const all = startBulk('stop', apps('a', 'b', 'c'), FAST)
  await tick()
  net.end.abort()
  net.end = new AbortController()
  await all
  assert.equal(bulk(), undefined)
  assert.equal(net.calls.filter(([verb]) => verb === 'POST').length, 2)
})

/* ---------------------------------------------------------------- Raspberry Pi */

test('Pi: Tipps in beiden Sprachen, Unbekanntes entfällt, SD-Karte allein stört nicht', () => {
  const pi = { pi: true, advice: ['power', 'heat', 'memory', 'swap', 'sd', 'sdBusy', 'neu', 'toString'] }
  for (const t of [de, en]) {
    const tips = piTips(pi, t)
    assert.deepEqual(tips.map((x) => x.id), ['power', 'heat', 'memory', 'swap', 'sd', 'sdBusy'])
    for (const x of tips) assert.ok(x.title && x.text.length > 40, x.id)
  }
  assert.notEqual(piTips(pi, de)[0].text, piTips(pi, en)[0].text)
  assert.deepEqual(piProblems({ pi: true, advice: ['sd'] }, de), [])
  for (const none of [undefined, { pi: false, advice: ['power'] }, { pi: true }]) assert.deepEqual(piTips(none, de), [])
})

test('Pi: Fehlende Sensoren heißen „nicht verfügbar“ und nie „in Ordnung“', () => {
  const empty = piRows({ pi: true }, de, 'de')
  assert.deepEqual(empty.map((r) => r.id), ['power', 'speed', 'temperature', 'memory', 'swap', 'sd'])
  for (const r of empty) assert.deepEqual([r.text, r.known, r.bad], ['nicht verfügbar', false, false], r.id)

  const row = (p, t = de, lang = 'de') => Object.fromEntries(piRows({ pi: true, ...p }, t, lang).map((r) => [r.id, { ...r, text: plain(r.text) }]))
  const good = row({ undervoltage: false, throttled: false, hot: false, temperatureC: 48.26, lowMemory: false, availableMiB: 2048, totalMiB: 4096, swapTotalMiB: 0, sdCard: false })
  assert.equal(good.power.text, 'In Ordnung')
  assert.equal(good.temperature.text, '48,3 °C')
  assert.match(good.memory.text, /^2,1 GB von 4,3 GB frei$/)
  assert.equal(good.swap.text, 'Nicht eingerichtet')
  assert.equal(good.sd.text, 'Keine')
  assert.ok(Object.values(good).every((r) => r.known && !r.bad))

  const bad = row({ undervoltage: true, throttled: true, hot: true, temperatureC: 84, lowMemory: true, highSwap: true, sdCard: true, sdWriteBps: 3_000_000, advice: ['sdBusy'] }, en, 'en')
  assert.ok(Object.values(bad).every((r) => r.known && r.bad))
  assert.deepEqual([bad.power.text, bad.speed.text, bad.memory.text, bad.swap.text], ['Undervoltage', 'Slowed down', 'Low', 'High'])
  assert.match(bad.sd.text, /^Writing .+\/s$/)
  assert.equal(row({ sdCard: true }).sd.bad, false)
})
