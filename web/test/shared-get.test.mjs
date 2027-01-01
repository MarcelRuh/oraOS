import test from 'node:test'
import assert from 'node:assert/strict'
import { api, setSession } from '../src/api/client.ts'

function observe(t) {
  const calls = []
  t.mock.method(globalThis, 'fetch', (url, opts) => new Promise((resolve, reject) => {
    calls.push({ url, complete: () => resolve(Response.json({ jobs: [1] })), signal: opts.signal })
    opts.signal?.addEventListener('abort', () => reject(opts.signal.reason))
  }))
  return calls
}

test('Gleiche gleichzeitige Abrufe teilen den Transport, spätere laden frisch', async (t) => {
  const calls = observe(t)
  const path = '/jobs?limit=20&includeActive=true'
  const first = api.get(path)
  const second = api.get(path)
  assert.equal(calls.length, 1)
  calls[0].complete()
  const a = await first
  a.jobs.push(2)
  assert.deepEqual((await second).jobs, [1])
  const third = api.get(path)
  assert.equal(calls.length, 2)
  calls[1].complete()
  await third
})

test('Paketstatus für Updates und Aktivitäten gemeinsam abrufen', async (t) => {
  const calls = observe(t)
  const pending = [api.get('/system/packages'), api.get('/system/packages')]
  assert.equal(calls.length, 1)
  calls[0].complete()
  await Promise.all(pending)
})

test('Abbruch betrifft nur den eigenen Abruf, der letzte beendet die Verbindung', async (t) => {
  const calls = observe(t)
  const a = new AbortController()
  const b = new AbortController()
  const x = api.get('/pools', a.signal)
  const y = api.get('/pools', b.signal)
  a.abort()
  assert.equal(calls[0].signal.aborted, false)
  await assert.rejects(x, { name: 'AbortError' })
  b.abort()
  assert.equal(calls[0].signal.aborted, true)
  await assert.rejects(y, { name: 'AbortError' })
})

test('Keine Wiederverwendung über Sitzungswechsel, bei verschiedenen URLs oder nach Änderungen', async (t) => {
  const calls = observe(t)
  const old = api.get('/pools')
  setSession({ csrfToken: 'test', user: { id: 'new' } })
  const a = api.get('/pools')
  const b = api.post('/pools')
  const c = api.get('/pools')
  const d = api.get('/pools?more')
  await Promise.resolve()
  await Promise.resolve()
  assert.equal(calls.length, 5)
  for (const call of calls) call.complete()
  await assert.rejects(old, { name: 'AbortError' })
  await Promise.all([a,b,c,d])
  setSession(null)
})

test('Bricht die Antwort mittendrin ab, meldet der Abruf die fehlende Verbindung', async (t) => {
  t.mock.method(globalThis, 'fetch', async () => new Response(new ReadableStream({
    start(stream) {
      stream.enqueue(new TextEncoder().encode('{"jobs":['))
      stream.error(new TypeError('network error'))
    },
  })))
  // Gemeinsamer und einzelner Abruf
  for (const path of ['/pools', '/einzeln']) await assert.rejects(api.get(path), { code: 'network', status: 0, message: /nicht erreichbar/ }, path)
})
