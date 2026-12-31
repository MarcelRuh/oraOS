// „Bild ändern“: Datei oder URL, Vorschau, erst „Übernehmen“ speichert. Gezeichnet wird
// nichts: Der Dialog legt seine Elemente offen, Netz, Bild und Canvas sind nachgebaut.
import assert from 'node:assert/strict'
import { afterEach, beforeEach, test } from 'node:test'
import { registerComponents } from './components.mjs'

registerComponents({
  '/lib/prefs.tsx': 'export const useT = () => (de, en) => (globalThis.lang === "en" ? en : de)',
  '/components/ui.tsx': `
    export const Modal = (props) => { globalThis.dialog = props; return null }
    export const Button = 'Button', ErrorText = 'ErrorText', Field = 'Field', Input = 'Input', Spinner = 'Spinner'`,
})

const FETCH = 'POST /home/icons/fetch'
const png = (text) => 'data:image/png;base64,' + btoa(text)
const small = (source) => 'data:image/webp;base64,' + btoa('klein ' + source.slice(-16))
const requests = [] // offene Anfragen
const sources = [] // alles, was der Browser als Bild laden sollte
let held // angehaltene Bilder, sonst laden sie sofort
let closed

const document = Object.assign(new EventTarget(), { nodeType: 9, activeElement: null })
Object.assign(globalThis, {
  window: globalThis,
  document,
  location: { protocol: 'https:', host: 'oraos.test' },
  HTMLIFrameElement: class {},
  IS_REACT_ACT_ENVIRONMENT: true,
  Image: class {
    naturalWidth = 512
    naturalHeight = 256
    set src(source) {
      if (source === png('riesig')) this.naturalHeight = 100000
      this.source = source
      sources.push(source)
      const done = () => (source === png('kaputt') ? this.onerror() : this.onload())
      if (held) held.push(done)
      else queueMicrotask(done)
    }
  },
  FileReader: class {
    async readAsDataURL(file) {
      this.result = `data:${file.type};base64,${btoa(await file.text())}`
      this.onload()
    }
  },
  fetch: (url, { method = 'GET', headers = {}, body, signal } = {}) => new Promise((resolve, reject) => {
    signal?.addEventListener('abort', () => reject(signal.reason))
    requests.push({ call: `${method} ${url.replace('/api/v1', '')}`, token: headers['X-CSRF-Token'], body: body && JSON.parse(body), signal, resolve })
  }),
})

const { act, createElement } = await import('react')
const { createRoot } = await import('react-dom/client')
// Erst jetzt, sonst hält react-dom die Umgebung beim Import für einen echten Browser.
document.createElement = () => {
  let source
  return { getContext: () => ({ drawImage: (img) => { source = img.source } }), toDataURL: (type) => small(source).replace('image/webp', type) }
}
const { setSession } = await import('../src/api/client.ts')
const { TileImageModal } = await import('../src/components/TileImage.tsx')

const settle = () => new Promise((done) => setImmediate(done))
const all = (node) => (Array.isArray(node) ? node.flatMap(all) : node?.props ? [node, ...all(node.props.children)] : [])
const nodes = () => [...all(globalThis.dialog.children), ...all(globalThis.dialog.footer)]
const one = (type) => nodes().find((n) => n.type === type)?.props
const button = (label) => nodes().find((n) => n.type === 'Button' && [n.props.children].flat().includes(label))?.props
const run = (fn) => act(async () => { await fn(); await settle() })
const type = (value) => run(() => one('Input').onChange({ target: { value } }))
const click = (label, detail = 1) => run(() => button(label).onClick({ detail }))
const enter = () => run(() => one('form').onSubmit({ preventDefault() {} }))
const choose = (file) => run(() => one('input').onChange({ target: { files: [file], value: 'x' } }))
const file = (text, mime = 'image/png') => new File([text], 'bild', { type: mime })
const preview = () => one('img')?.src
const error = () => one('ErrorText').error
async function answer(call, json, status = 200) {
  const r = requests.shift()
  assert.equal(r?.call, call)
  await run(() => r.resolve(json instanceof Response ? json : Response.json(json, { status })))
  return r
}

let root
async function open(icons = {}) {
  root = createRoot(Object.assign(new EventTarget(), { nodeType: 1, nodeName: 'DIV', tagName: 'DIV', ownerDocument: document }))
  await run(() => root.render(createElement(TileImageModal, { target: { key: 'app:x', name: 'Xeno' }, onClose: () => closed++ })))
  await answer('GET /home/icons', { icons })
}

beforeEach(() => {
  setSession({ user: { id: 1, name: 'a', role: 'admin', lang: 'de' }, csrfToken: 'token' })
  globalThis.lang = 'de'
  sources.length = 0
  held = undefined
  closed = 0
})
afterEach(async () => {
  await run(() => root.unmount())
  // Nie eine Netzadresse als Bild, nie eine unerwartete Anfrage.
  assert.deepEqual(sources.filter((s) => !s.startsWith('data:image/')), [])
  assert.deepEqual(requests.splice(0).map((r) => r.call), [])
})

test('URL laden zeigt die Vorschau, erst „Übernehmen“ speichert das verkleinerte Bild', async () => {
  await open()
  for (const start of [() => click('Laden'), enter]) {
    assert.equal(button('Laden').disabled, true)
    await type(' https://bilder.example:443/logo.png?a=1#teil ')
    assert.deepEqual(requests, [])
    await start()
    assert.ok(one('Spinner'))
    assert.equal(button('Übernehmen').disabled, true)
    await enter() // gehaltene Taste lädt nicht doppelt
    const sent = await answer(FETCH, { image: png('netz') })
    assert.deepEqual([sent.body, sent.token], [{ url: 'https://bilder.example/logo.png?a=1' }, 'token'])
    assert.equal(preview(), small(png('netz')))
    assert.deepEqual(requests, [])
    await click('Übernehmen')
    const saved = await answer('PUT /home/icons', { icons: {} })
    assert.deepEqual(saved.body, { key: 'app:x', image: small(png('netz')) })
    assert.deepEqual([one('Input').value, preview()], ['', undefined])
  }
  assert.equal(closed, 2)
})

test('Unzulässige Adressen erreichen weder Server noch Netz und werden auf Deutsch und Englisch erklärt', async () => {
  await open()
  for (const [url, de, en] of [
    ['bilder.example/logo.png', /mit https:\/\/ beginnt/, /starting with https:\/\//],
    ['http://bilder.example/logo.png', /mit https:\/\/ beginnt/, /starting with https:\/\//],
    [png('x'), /mit https:\/\/ beginnt/, /starting with https:\/\//],
    ['javascript:alert(1)', /mit https:\/\/ beginnt/, /starting with https:\/\//],
    ['https://ich:geheim@bilder.example/', /Zugangsdaten/, /credentials/],
    ['https://ich@bilder.example/', /Zugangsdaten/, /credentials/],
    ['https://bilder.example:8443/', /Port/, /port/],
    ['https://bilder.example/' + 'a'.repeat(2048), /zu lang/, /too long/],
  ]) {
    for (const [lang, text, load] of [['de', de, 'Laden'], ['en', en, 'Load']]) {
      globalThis.lang = lang
      await type(url)
      assert.equal(error(), '')
      await click(load)
      assert.match(error(), text)
      assert.ok(button(load))
    }
  }
  assert.deepEqual([requests, sources], [[], []])
})

test('Nur eingebettete Rasterbilder bis 5 MiB aus der Antwort werden gezeichnet', async () => {
  await open()
  await type('https://bilder.example/logo.png')
  const raw = (size) => 'data:image/png;base64,' + Buffer.alloc(size).toString('base64')
  for (const reply of [
    {}, null, { image: 7 }, { image: '' }, new Response('<html>'),
    { image: 'https://bilder.example/logo.png' },
    { image: 'data:image/svg+xml;base64,PHN2Zy8+' },
    { image: 'data:text/html;base64,PGI+' },
    { image: 'data:image/png,abc' },
    { image: 'data:image/png;base64,' },
    { image: png('x') + '") url(https://bilder.example' },
    { image: raw((5 << 20) + 1) },
  ]) {
    await click('Laden')
    await answer(FETCH, reply)
    assert.match(error(), /kein gültiges Bild/)
    assert.equal(preview(), undefined)
  }
  assert.deepEqual(sources, [])
  await click('Laden')
  await answer(FETCH, { image: raw(5 << 20) })
  assert.deepEqual([error(), sources.length, !!preview()], ['', 1, true])
})

test('Fehler von Server und Browser stehen im Dialog, danach klappt ein neuer Versuch', async () => {
  await open()
  await type('https://bilder.example/logo.png')
  await click('Laden')
  await answer(FETCH, { error: { code: 'icon_fetch', message: 'Das Bild ist nicht erreichbar.' } }, 502)
  assert.equal(error(), 'Das Bild ist nicht erreichbar.')
  await click('Laden')
  assert.equal(error(), '')
  await answer(FETCH, { image: png('kaputt') })
  assert.match(error(), /kein Bild, das der Browser lesen kann/)
  await click('Laden')
  await answer(FETCH, { image: png('gut') })
  assert.deepEqual([error(), preview()], ['', small(png('gut'))])
})

test('Bildmaße sind auch bei kleinen Downloads begrenzt, Abruffehler lokalisiert', async () => {
  globalThis.lang = 'en'
  await open()
  await type('https://bilder.example/logo.png')
  await click('Load')
  await answer(FETCH, { image: png('riesig') })
  assert.match(error(), /dimensions/)
  assert.equal(preview(), undefined)
  await click('Load')
  await answer(FETCH, { error: { code: 'bad_request', message: 'Bild konnte nicht geladen werden.' } }, 400)
  assert.match(error(), /public HTTPS/)
})

test('Mit der Sitzung endet ein noch laufender Bildabruf', async () => {
  await open()
  await type('https://bilder.example/logo.png')
  await enter()
  const old = requests.shift()
  await run(() => setSession(null))
  assert.equal(old.signal.aborted, true)
  assert.deepEqual([preview(), error(), one('Spinner')], [undefined, '', undefined])
})

const changes = {
  'neue Eingabe': () => type('https://bilder.example/neu.png'),
  Stoppen: () => click('Stoppen'),
  'lokale Datei': () => choose(file('lokal')),
  Schließen: () => run(() => globalThis.dialog.onClose()),
}
for (const [name, change] of Object.entries(changes)) {
  test(`${name} bricht das Laden ab, ein spätes Ergebnis bleibt ohne Wirkung`, async () => {
    const expected = name === 'lokale Datei' ? small(png('lokal')) : undefined
    await open()
    // Während der Anfrage
    await type('https://bilder.example/alt.png')
    await click('Laden')
    const old = requests.shift()
    await change()
    assert.equal(old.signal.aborted, true)
    await run(() => old.resolve(Response.json({ image: png('alt') })))
    assert.deepEqual([preview(), error(), one('Spinner')], [expected, '', undefined])
    // Während der Aufbereitung
    held = []
    await type('https://bilder.example/alt.png')
    await click('Laden')
    await answer(FETCH, { image: png('alt') })
    const [late] = held
    held = undefined
    await change()
    await run(late)
    assert.deepEqual([preview(), error(), one('Spinner')], [expected, '', undefined])
    assert.equal(closed, name === 'Schließen' ? 2 : 0)
  })
}

test('Eine geänderte Eingabe verwirft auch die fertige Vorschau', async () => {
  await open()
  await type('https://bilder.example/alt.png')
  await click('Laden')
  await answer(FETCH, { image: png('alt') })
  await type('https://bilder.example/neu.png')
  assert.deepEqual([preview(), button('Übernehmen').disabled], [undefined, true])
})

test('Ein Doppelklick auf „Laden“ stoppt nicht, und mit der Seite endet die Anfrage', async () => {
  await open()
  await type('https://bilder.example/logo.png')
  await click('Laden', 1)
  await click('Stoppen', 2)
  const { signal } = requests.shift()
  assert.equal(signal.aborted, false)
  await run(() => root.render(null))
  assert.equal(signal.aborted, true)
})

test('Lokale Datei und Standardbild funktionieren wie bisher', async () => {
  await open({ 'app:x': png('eigenes') })
  assert.equal(preview(), png('eigenes'))
  await choose(file('text', 'text/plain'))
  assert.match(error(), /Bitte eine Bilddatei wählen/)
  await choose(file('lokal', 'image/svg+xml'))
  assert.equal(error(), '')
  const image = preview()
  assert.match(image, /^data:image\/webp;base64,/)
  await click('Übernehmen')
  assert.equal((await answer('PUT /home/icons', { icons: { 'app:x': image } })).body.image, image)
  // Zurücksetzen gewinnt gegen ein laufendes Laden.
  await type('https://bilder.example/logo.png')
  await click('Laden')
  const old = requests.shift()
  await click('Standardbild')
  assert.equal(old.signal.aborted, true)
  assert.deepEqual((await answer('PUT /home/icons', { icons: {} })).body, { key: 'app:x', image: '' })
  assert.deepEqual([preview(), closed], [undefined, 2])
})
