import test from 'node:test'
import assert from 'node:assert/strict'
import { registerComponents } from './components.mjs'

registerComponents({ '/api/client.ts': 'export const api = {}; export const errorText = String; export const sessionEnd = () => new AbortController().signal' })
const { downloadText, jobDownload, remaining } = await import('../src/lib/download.ts')
const { pushTrend, TREND_LENGTH, trendPoints } = await import('../src/lib/usageTrend.ts')
const { parseSort, sortValue } = await import('../src/lib/homePrefs.ts')
const { CARE_DEFAULT, careAdvice, careBody, careStatus, sameCare, scheduleText, thresholdText, validTime } = await import('../src/lib/appCare.ts')
const { preflightBlocks, preflightState } = await import('../src/lib/preflight.ts')

const de = (text) => text
const en = (_, text) => text
const MB = 1024 * 1024

test('Download: nur gemeldete, brauchbare Bytes zählen', () => {
  assert.equal(jobDownload(undefined), undefined)
  assert.equal(jobDownload({ appId: 'a' }), undefined)
  for (const download of [null, 'x', { received: 1 }, { received: -1, total: 5 }, { received: NaN, total: 5 }, { received: 0, total: 0 }]) assert.equal(jobDownload({ download }), undefined, JSON.stringify(download))
  assert.deepEqual(jobDownload({ download: { received: 5, total: 10, bytesPerSecond: 0, etaSeconds: -3 } }), { received: 5, total: 10 })
  assert.deepEqual(jobDownload({ download: { received: 5, total: 10, bytesPerSecond: 2, etaSeconds: 3 } }), { received: 5, total: 10, bytesPerSecond: 2, etaSeconds: 3 })
})

test('Download: Prozent und Restzeit nur bei bekannter Gesamtmenge', () => {
  const run = downloadText({ received: 50 * MB, total: 200 * MB, bytesPerSecond: 5 * MB, etaSeconds: 31 }, 'de')
  assert.equal(run.percent, 25)
  assert.match(run.amount, / von /)
  assert.match(run.pace, /noch etwa 35 Sek\./)
  const open = downloadText({ received: 50 * MB, total: 0, bytesPerSecond: 5 * MB, etaSeconds: 31 }, 'en')
  assert.equal(open.percent, undefined)
  assert.doesNotMatch(open.amount + open.pace, / of |left/)
  const more = downloadText({ received: 11, total: 10 }, 'de')
  assert.equal(more.percent, undefined, 'mehr geladen als angekündigt ergibt kein Prozent')
  assert.deepEqual(downloadText({ received: 10, total: 10, bytesPerSecond: 4, etaSeconds: 0 }, 'de').pace, '')
  assert.equal(remaining(1, 'de'), '5 Sek.')
  assert.equal(remaining(59, 'en'), '60 s')
})

test('Kurven: feste Länge, gestoppte und entfernte Apps fallen weg', () => {
  const use = (id, cpuPercent, memoryBytes, state = 'running') => ({ id, name: id, state, cpuPercent, memoryBytes })
  let t = new Map()
  for (let i = 0; i < TREND_LENGTH + 5; i++) t = pushTrend(t, [use('a', i, i), use('b', undefined, 7)])
  assert.equal(t.get('a').cpu.length, TREND_LENGTH)
  assert.equal(t.get('a').cpu.at(-1), TREND_LENGTH + 4)
  assert.deepEqual(t.get('b').cpu, [], 'fehlende Messung wird nicht zu 0')
  t = pushTrend(t, [use('a', 1, 1, 'stopped')])
  assert.equal(t.size, 0)
  assert.equal(trendPoints([5], 10), '')
  assert.equal(trendPoints([0, 10], 10), '96.6,22.0 100.0,2.0')
  assert.equal(trendPoints([0, 1], 10).split(' ')[1], '100.0,20.0', 'Leerlauf füllt die Kurve nicht aus')
})

test('Sortierung: gespeicherter Wert hin und zurück, Unbekanntes nach Name', () => {
  for (const key of ['name', 'cpuPercent', 'memoryBytes']) for (const desc of [true, false]) assert.deepEqual(parseSort(sortValue({ key, desc })), { key, desc })
  for (const v of [null, '', 'cpuPercent', 'x:desc', 'name:up']) assert.deepEqual(parseSort(v), { key: 'name', desc: false }, String(v))
})

test('Zeitplan: Uhrzeit, Tage und nur die Felder des Speicherns', () => {
  for (const v of ['', '00:00', '09:05', '23:59']) assert.ok(validTime(v), v)
  for (const v of ['24:00', '9:05', '12:60', '12:30:00', 'x']) assert.ok(!validTime(v), v)
  const state = { time: '03:30', days: [7, 1, 1, 9, 0], cpu: 80, ramMiB: 512, rollback: true, status: 'healthy', checkedAt: 5, pi: true, ramTotalMiB: 4096 }
  assert.deepEqual(careBody(state), { time: '03:30', days: [1, 7], cpu: 80, ramMiB: 512, rollback: true, autoRestart: false }, 'ohne Angabe bleibt der Neustart aus')
  assert.equal(careBody({ ...state, autoRestart: true }).autoRestart, true)
  assert.ok(!sameCare({ ...CARE_DEFAULT, autoRestart: true }, CARE_DEFAULT))
  assert.deepEqual(careBody({ ...CARE_DEFAULT, days: [7, 6, 5, 4, 3, 2, 1] }).days, [], 'alle Tage heißen täglich')
  assert.ok(sameCare({ ...CARE_DEFAULT, days: [1, 2, 3, 4, 5, 6, 7] }, CARE_DEFAULT))
  assert.ok(!sameCare({ ...CARE_DEFAULT, cpu: 1 }, CARE_DEFAULT))
  assert.equal(scheduleText(state, de), 'Mo, So um 03:30 Uhr')
  assert.equal(scheduleText(CARE_DEFAULT, en), 'daily during the check')
  assert.equal(thresholdText(state, de), 'CPU ab 80 % · RAM ab 512 MiB')
  assert.equal(thresholdText(CARE_DEFAULT, de), '')
  assert.equal(thresholdText(undefined, de), '')
})

test('Erreichbarkeit: bekannte Zustände, alles andere bleibt still', () => {
  assert.equal(careStatus('healthy', de).tone, 'ok')
  for (const s of ['unreachable', 'unhealthy']) assert.equal(careStatus(s, en).tone, 'crit')
  assert.equal(careStatus('restarting', de).tone, 'warn')
  assert.equal(careStatus('starting', de).tone, 'info')
  for (const s of ['unknown', undefined, 'neu']) assert.equal(careStatus(s, de), undefined)
})

test('Empfehlungen: nur kleine Geräte, nach Verbrauch und Grenzen', () => {
  const care = { ...CARE_DEFAULT, ramTotalMiB: 4096, pi: true }
  const ids = (x) => careAdvice(x).map((a) => a.id)
  assert.deepEqual(ids({ care: undefined, usage: { memoryBytes: 3000 * MB } }), [])
  assert.deepEqual(ids({ care: { ...CARE_DEFAULT, ramTotalMiB: 32768 }, usage: { memoryBytes: 30000 * MB } }), [])
  assert.deepEqual(ids({ care }), ['pi'])
  const free = careAdvice({ care, usage: { memoryBytes: 400 * MB } })
  assert.deepEqual(free.map((a) => a.id), ['limit', 'pi'])
  assert.equal(free[0].memoryMiB, 640)
  assert.deepEqual(ids({ care, usage: { memoryBytes: 400 * MB }, containers: 3 }), ['pi'], 'je Container gilt der Gesamtverbrauch nicht als Vorschlag')
  assert.ok(ids({ care, usage: { memoryBytes: 2500 * MB }, limits: { cpuLimit: 0, memoryMiB: 2560 } }).includes('heavy'))
  assert.equal(careAdvice({ care, usage: { memoryBytes: 500 * MB }, limits: { cpuLimit: 0, memoryMiB: 512 } }).find((a) => a.id === 'tight').memoryMiB, 768)
  assert.ok(ids({ care, limits: { cpuLimit: 0, memoryMiB: 1500 }, containers: 3 }).includes('wide'))
  assert.ok(ids({ care, usage: { cpuPercent: 180 } }).includes('cpu'))
  assert.ok(!ids({ care, usage: { cpuPercent: 180 }, limits: { cpuLimit: 50, memoryMiB: 0 } }).includes('cpu'))
  for (const a of careAdvice({ care, usage: { cpuPercent: 200, memoryBytes: 2500 * MB } })) assert.ok(a.de && a.en && a.de !== a.en)
})

test('Vorprüfung: altes Ergebnis zählt nicht, nur ein klares Nein hält auf', () => {
  const state = (key, done) => preflightState(key, done)
  assert.equal(state(null, undefined).state, 'idle')
  assert.equal(state('1', undefined).state, 'checking')
  assert.equal(state('2', { key: '1', result: { warnings: [] } }).state, 'checking')
  assert.deepEqual(state('1', { key: '1', result: { freeBytes: 5, warnings: [] } }), { state: 'ok', freeBytes: 5, warnings: [] })
  const warn = state('1', { key: '1', result: { warnings: [{ de: 'wenig Platz', en: 'low space' }] } })
  assert.equal(warn.state, 'warn')
  for (const status of [400, 403, 409, 422]) assert.equal(state('1', { key: '1', error: 'nein', status }).state, 'error', String(status))
  for (const status of [undefined, 401, 404, 405, 408, 429, 500, 503]) assert.equal(state('1', { key: '1', error: '', status }).state, 'skipped', String(status))
  assert.deepEqual([undefined, { key: '1', error: '', status: 409 }].map((d) => preflightBlocks(state('1', d))), [true, true])
  assert.ok(!preflightBlocks(warn))
  assert.ok(!preflightBlocks(state('1', { key: '1', error: '' })))
})
