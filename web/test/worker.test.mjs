import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import { test } from 'node:test'
import { runInNewContext } from 'node:vm'

const source = readFileSync(new URL('../public/sw.js', import.meta.url), 'utf8')
const origin = 'https://oraos.test'

function worker(fetch, language = 'de') {
  let onFetch
  const self = {
    location: { origin },
    navigator: { language },
    addEventListener(type, handler) {
      if (type === 'fetch') onFetch = handler
    },
  }
  runInNewContext(source, { self, URL, Response, fetch })
  return (path, overrides = {}) => {
    let result
    const request = {
      url: new URL(path, origin).href,
      mode: 'navigate', method: 'GET', destination: 'document', ...overrides,
    }
    onFetch({ request, respondWith(promise) { result = promise } })
    return result
  }
}

test('Der Worker lässt API, Downloads, Bestätigungen und fremde Anfragen in Ruhe', () => {
  const request = worker(() => assert.fail('Unerwarteter Zugriff'))
  for (const path of ['/api/v1/files/download?path=privat', '/network-confirm', '/assets/app.js', 'https://example.org/']) {
    assert.equal(request(path), undefined)
  }
  assert.equal(request('/', { method: 'POST' }), undefined)
  assert.equal(request('/', { mode: 'cors' }), undefined)
  assert.equal(request('/', { destination: 'iframe' }), undefined)
})

test('Auch HTTP-Fehler des Servers werden unverändert durchgereicht', async () => {
  const response = new Response('Wartung', { status: 503 })
  const request = worker(async () => response)
  assert.equal(await request('/'), response)
})

test('Nur bei Netzausfall erscheint eine neutrale Seite ohne Pfad oder gespeicherte Inhalte', async () => {
  for (const [language, retry] of [['de-DE', 'Erneut versuchen'], ['en-US', 'Try again']]) {
    const request = worker(async () => { throw new Error('offline') }, language)
    const response = await request('/files?path=privat')
    assert.equal(response.status, 503)
    assert.equal(response.headers.get('Cache-Control'), 'no-store')
    const body = await response.text()
    assert.ok(body.includes(retry))
    assert.ok(!body.includes('privat'))
  }
})
