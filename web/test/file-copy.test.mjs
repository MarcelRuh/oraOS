// Kopieraufträge von „Dateien“: starten, wiederfinden, antworten, Ergebnis übernehmen.
// Kopiert wird nur auf dem Server. Bedient wird das in files-motion.test.mjs.
import assert from 'node:assert/strict'
import { registerHooks } from 'node:module'
import { beforeEach, test } from 'node:test'

registerHooks({ resolve: (name, context, next) => next(/^\.\.?\/.*(?<!\.ts)$/.test(name) ? name + '.ts' : name, context) })
const stored = new Map()
globalThis.localStorage = { getItem: (key) => stored.get(key) ?? null, setItem: (key, value) => stored.set(key, value) }
const { ApiError } = await import('../src/api/client.ts')
const { copyPercent, copyText, copyWatch } = await import('../src/lib/fileCopy.ts')

const de = (text) => text
const en = (_, text) => text
const status = (extra) => ({ phase: 'copying', dest: '/mnt/a', path: '/mnt/b/x', total: 2, done: 0, copied: 0, failedCount: 0, bytes: 0, totalBytes: 10, ...extra })
const outcome = (extra) => ({ dest: '/mnt/a', made: [], renamed: [], replaced: [], skipped: [], stopped: [], left: [], failed: [], ...extra })
const job = (copy, extra) => ({ id: 'j1', kind: 'files.copy', state: 'running', progress: 0.5, message: '', createdAt: new Date().toISOString(), result: copy ? { copy } : {}, ...extra })
const over = (copy, extra) => job(copy, { state: 'done', progress: 1, finishedAt: new Date().toISOString(), ...extra })
const ask = (id) => status({ phase: 'waiting', question: { id, path: '/mnt/b/x', dest: '/mnt/a', changed: false, more: 1, conflict: { kind: 'file', replaceToken: 't' } } })
const failure = (code, name = 'x') => new ApiError(code, name, `Fehler ${code}`)

let sent // jede Schreibanfrage
let jobs // Liste des Servers
let detail // Antwort auf GET /jobs/j1, auch als Fehler
let write // Antwort auf Schreibanfragen, auch als Fehler
let state
const give = (value) => {
  if (value instanceof Error) throw value
  return structuredClone(value)
}
const net = {
  get: async (path) => (path.startsWith('/jobs?') ? { jobs: give(jobs) } : give(detail)),
  post: async (path, body) => {
    sent.push([path, body])
    return give(write)
  },
}
const settle = () => new Promise(setImmediate)
const open = async () => {
  const watch = copyWatch(net, (next) => (state = next))
  watch.open()
  await settle()
  return watch
}
beforeEach(() => {
  stored.clear()
  sent = []
  jobs = []
  detail = write = undefined
  state = { stale: false }
})

test('Die ganze Auswahl geht mit einer Anfrage hinaus, auch bei schnellem Doppeldruck', async () => {
  const watch = await open()
  write = { jobId: 'j1', job: job(status({ phase: 'scanning' }), { state: 'queued' }) }
  await Promise.all([watch.start('/mnt/a', ['/mnt/b/x', '/mnt/b/y']), watch.start('/mnt/a', ['/mnt/b/x'])])
  assert.deepEqual(sent, [['/files/copy-jobs', { paths: ['/mnt/b/x', '/mnt/b/y'], destination: '/mnt/a' }]])
  assert.equal(state.live.job.id, 'j1')
  await watch.start('/mnt/a', [])
  assert.equal(sent.length, 1)
})

test('Wiederholt werden nur gescheiterte und nicht mehr versuchte Einträge', async () => {
  jobs = [job(status())]
  const watch = await open()
  detail = over(status({ phase: 'finished', outcome: outcome({ dest: '/mnt/b/dir/in', made: ['/mnt/b/dir/in/x'], stopped: ['/mnt/b/s'], left: ['/mnt/b/l'], failed: [{ path: '/mnt/b/f', error: 'voll' }, { path: '/mnt/b/dir', error: 'in sich selbst' }] }) }), { state: 'failed', error: 'Zeit abgelaufen.' })
  await watch.check()
  assert.deepEqual(state.end.retry, ['/mnt/b/f', '/mnt/b/l'])
  assert.equal(state.end.error, 'Zeit abgelaufen.')
  assert.equal(state.end.fresh, true, 'das Ziel wird aufgefrischt')
  assert.equal(state.live, undefined)
})

test('Fehlt das Ergebnis nach einem Dienstabbruch, bleibt es offen', async () => {
  for (const next of [over(status({ phase: 'finished' }), { state: 'failed', error: 'Dienst beendet.' }), over(undefined, { state: 'failed', error: 'Dienst beendet.' }), failure(404)]) {
    jobs = [job(status())]
    const watch = await open()
    detail = next
    await watch.check()
    assert.equal(state.live, undefined)
    assert.deepEqual([state.end.id, state.end.dest, state.end.result, state.end.retry], ['j1', '/mnt/a', undefined, []])
    watch.close()
  }
})

test('Ohne Verbindung bleibt der letzte Stand stehen und wird danach fortgesetzt', async () => {
  jobs = [job(status())]
  const watch = await open()
  detail = failure(0)
  await watch.check()
  assert.equal(state.stale, true)
  assert.equal(state.live.job.id, 'j1')
  detail = job(status({ done: 1 }))
  await watch.check()
  assert.deepEqual([state.stale, state.live.status.done], [false, 1])
})

test('Bleibt der Start ohne Antwort, wird erst nachgesehen', async () => {
  const watch = await open()
  write = failure(0)
  jobs = [job(status())]
  await watch.start('/mnt/a', ['/mnt/b/x'])
  assert.equal(state.live.job.id, 'j1')
  assert.equal(state.end, undefined, 'der Auftrag läuft, also kein Fehler')
  watch.close()

  jobs = []
  const other = await open()
  jobs = failure(0)
  await other.start('/mnt/a', ['/mnt/b/x'])
  assert.deepEqual([state.live, state.end.unsure, state.end.retry], [undefined, true, ['/mnt/b/x']])
  jobs = [job(status())]
  other.event('ws.reconnected')
  await settle()
  assert.equal(state.live.job.id, 'j1')
  assert.equal(state.end, undefined, 'er lief doch')
  assert.equal(sent.length, 2, 'nichts wurde von selbst wiederholt')
})

test('Ein abgelehnter Start nennt den Grund und behält die Auswahl', async () => {
  const watch = await open()
  write = failure(400)
  await watch.start('/mnt/a', ['/mnt/b/x'])
  assert.deepEqual([state.live, state.end.id, state.end.unsure, state.end.error, state.end.retry], [undefined, undefined, false, 'Fehler 400', ['/mnt/b/x']])
})

test('Fremde Aufträge ohne Kopierstand werden nicht übernommen', async () => {
  jobs = [job(undefined), job(status(), { id: 'j2', kind: 'app.move' })]
  const watch = await open()
  assert.equal(state.live, undefined)
  watch.event('job', { id: 'j1', kind: 'files.copy', state: 'running' })
  await settle()
  assert.equal(state.live, undefined)
})

test('Ein Auftrag aus einem anderen Fenster erscheint durch das Ereignis', async () => {
  const watch = await open()
  jobs = [job(ask('q1'))]
  watch.event('job', { id: 'j1', kind: 'files.copy', state: 'running' })
  await settle()
  assert.equal(state.live.status.question.id, 'q1')
  detail = over(status({ phase: 'finished', outcome: outcome({ made: ['/mnt/a/x'] }) }))
  watch.event('job', { id: 'j1', kind: 'files.copy', state: 'done' })
  await settle()
  assert.deepEqual(state.end.result.made, ['/mnt/a/x'])
})

test('Eine beantwortete Frage kommt nicht zurück, die nächste schon', async () => {
  jobs = [job(ask('q1'))]
  const watch = await open()
  detail = jobs[0]
  await Promise.all([watch.reply({ choice: 'keep', all: true }), watch.reply({ choice: 'replace' })])
  assert.deepEqual(sent, [['/files/copy-jobs/j1/answer', { id: 'q1', choice: 'keep', all: true }]])
  assert.equal(state.live.status.question, undefined)
  detail = job(ask('q2'))
  await watch.check()
  assert.equal(state.live.status.question.id, 'q2')
})

test('Schließen sendet nichts, und eine späte Antwort ändert nichts mehr', async () => {
  jobs = [job(ask('q1'))]
  const watch = await open()
  detail = over(status({ phase: 'finished', outcome: outcome({ made: ['/mnt/a/x'] }) }))
  const before = state
  const late = watch.check()
  watch.close()
  await late
  assert.equal(state, before)
  assert.deepEqual(sent, [])
})

test('Das letzte Ergebnis erscheint einmal, alte gar nicht, gemerkt wird nur die Kennung', async () => {
  const done = over(status({ phase: 'finished' }))
  jobs = [done]
  detail = over(status({ phase: 'finished', outcome: outcome({ made: ['/mnt/a/x'] }) }))
  const watch = await open()
  assert.deepEqual([state.end.id, state.end.fresh], ['j1', false])
  watch.dismiss()
  assert.deepEqual([...stored.values()], ['j1'])
  state = undefined
  await open()
  assert.equal(state, undefined)
  stored.clear()
  jobs = [{ ...done, finishedAt: new Date(Date.now() - 25 * 3600_000).toISOString() }]
  await open()
  assert.equal(state, undefined)
})

test('Prozent gibt es erst, wenn der Umfang feststeht', () => {
  assert.equal(copyPercent(job(status({ phase: 'scanning' }))), undefined)
  assert.equal(copyPercent(job(status(), { progress: 0.999 })), 99)
  assert.equal(copyPercent(job(status({ phase: 'waiting' }))), 50)
  assert.equal(copyPercent(job(undefined, { progress: 0 })), undefined)
  assert.equal(copyPercent(over(status())), undefined)
})

test('Der Auftrag beschreibt sich in beiden Sprachen', () => {
  assert.equal(copyText(job(status(), { kind: 'app.move' }), '', de), undefined)
  assert.deepEqual(copyText(job(status({ failedCount: 1 })), '5 B', de), { label: 'Dateien kopieren', detail: '„x“ · 0 von 2 Elementen · 1 fehlgeschlagen · 5 B · Browser kann geschlossen werden', waiting: false })
  assert.deepEqual(copyText(job(ask('q1')), '', en), { label: 'Copy files', detail: 'Decision needed: “x” already exists · 0 of 2 items', waiting: true })
  assert.equal(copyText(job(status({ phase: 'scanning' })), '', en).detail, 'Preparing · You can close the browser')
  assert.equal(copyText(job(undefined), '', de).detail, 'Wird kopiert', 'ohne eigenen Stand keine Einzelheiten')
  assert.equal(copyText(over(undefined, { state: 'failed' }), '', de).detail, 'Unvollständig, bitte Ziel prüfen')
  assert.equal(copyText(over(status({ phase: 'finished' })), '', de).detail, '')
})
