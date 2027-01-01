import assert from 'node:assert/strict'
import { test } from 'node:test'
import { registerComponents } from './components.mjs'
import { click, document } from './dom.mjs'

process.env.TZ = 'Europe/Berlin'
registerComponents({
  '/lib/prefs.tsx': 'export const usePrefs = () => ({ lang: "de", t: (de) => de }); export const useT = () => usePrefs().t',
  '/lib/events.ts': 'export const useEvents = () => {}; export const onEvent = () => () => {}',
})

const { createElement: h } = await import('react')
const { renderToStaticMarkup } = await import('react-dom/server')
const { act } = await import('react')
const { createRoot } = await import('react-dom/client')
const { PackageUpdates } = await import('../src/components/PackageUpdates.tsx')
const { PackageProgress } = await import('../src/components/PackageProgress.tsx')
const { findChange, packageProgress, reportedAt } = await import('../src/lib/packageProgress.ts')

const de = (text) => text
const en = (_, text) => text
const now = new Date('2026-12-31T12:00:00Z')
const packages = [
  { name: 'openssl', current: '3.5.4-1~deb13u1', version: '3.5.4-1~deb13u2', zfs: false },
  { name: 'libc6', current: '2.41-12', version: '2.41-13', zfs: false },
  { name: 'zfs-dkms', current: '', version: '2.4.0-1', zfs: true },
]
const status = (progress, extra) => ({
  state: 'installing',
  packages,
  rebootRequired: false,
  progress: progress && { stage: 'install', startedAt: '2026-12-31T09:10:00Z', updatedAt: '2026-12-31T09:15:32Z', ...progress },
  ...extra,
})
const view = (data, { offline = false, t = de } = {}) => packageProgress(data, offline, t, now)
const html = (data, { offline = false, t = de } = {}) => renderToStaticMarkup(h(PackageProgress, { data, t, offline }))
const plain = (markup) => markup.replace(/<[^>]*>/g, ' ').replace(/\s+/g, ' ').trim()

test('ohne Daten oder außerhalb eines Laufs erscheint nichts', () => {
  assert.equal(html(status(undefined)), '')
  for (const state of ['idle', 'ready', 'disabled']) assert.equal(html(status({}, { state })), '', state)
  assert.equal(html(status({ stage: 'spaeter' })), '', 'unbekannter Schritt')
})

test('jeder Schritt hat eigene Texte, live und danach, in beiden Sprachen', () => {
  const stages = ['refresh', 'resolve', 'download', 'install', 'verify', 'modules']
  const titles = stages.flatMap((stage) => [de, en].flatMap((t) => [
    view(status({ stage }), { t }).title,
    view(status({ stage }), { t, offline: true }).title,
  ]))
  assert.ok(titles.every(Boolean))
  assert.equal(new Set(titles).size, stages.length * 4)
})

test('die Suche zeigt ihren Schritt ebenfalls', () => {
  assert.match(plain(html(status({ stage: 'refresh' }, { state: 'checking', packages: [] }))), /^Paketlisten werden geladen/)
})

test('live: Schritt, Prozent, Paket, Versionen und Stand', () => {
  const markup = html(status({ percent: 42.9, package: 'openssl', action: 'unpack' }))
  const text = plain(markup)
  assert.match(text, /^Pakete werden entpackt und eingerichtet 42 %/)
  assert.match(text, /Entpacken: openssl/)
  assert.match(text, /von 3\.5\.4-1~deb13u1 → auf 3\.5\.4-1~deb13u2/)
  assert.match(text, /Letzter Stand: \S+/)
  assert.match(markup, /<progress[^>]*value="42"/)
  assert.match(markup, /<progress[^>]*aria-label="Pakete werden entpackt und eingerichtet"/)
  assert.match(markup, /datetime="2026-12-31T09:15:32Z"/i)
  assert.doesNotMatch(text, /Letzter bekannter Schritt|vor dem Fehler/)
})

test('englische Anzeige', () => {
  const text = plain(html(status({ percent: 42, package: 'openssl', action: 'configure' }), { t: en }))
  assert.match(text, /^Unpacking and setting up packages 42%/)
  assert.match(text, /Setting up: openssl/)
  assert.match(text, /Last report:/)
})

test('nur der Schritt wird vorgelesen, nicht jedes Paket oder Prozent', () => {
  const markup = html(status({ percent: 10, package: 'openssl' }))
  assert.equal(markup.match(/aria-live=/g).length, 1)
  assert.match(markup, /<p[^>]*aria-live="polite"[^>]*>Pakete werden entpackt und eingerichtet<\/p>/)
  assert.doesNotMatch(markup, /role="(status|alert)"/)
})

test('Prozent bleibt im Rahmen und rundet nie auf 100 auf', () => {
  for (const [input, expected] of [[-5, 0], [0, 0], [99.9, 99], [100, 100], [140, 100]]) {
    assert.equal(view(status({ percent: input })).percent, expected, String(input))
  }
  for (const input of [undefined, null, NaN, Infinity]) {
    assert.equal(view(status({ percent: input })).percent, undefined, String(input))
  }
  assert.doesNotMatch(html(status({})), /<progress|%/)
  assert.match(html(status({ percent: 0 })), /<progress[^>]*value="0"/)
})

test('offline ist nichts mehr live', () => {
  const markup = html(status({ stage: 'download', percent: 42, package: 'openssl' }), { offline: true })
  const text = plain(markup)
  assert.match(text, /^Letzter bekannter Schritt: Pakete herunterladen 42 %/)
  assert.match(text, /Paket: openssl/)
  assert.doesNotMatch(text, /werden/)
  assert.doesNotMatch(markup, /<progress|aria-live/)
})

test('nach einem Fehler steht der letzte Schritt da, auch ohne Verbindung', () => {
  for (const offline of [false, true]) {
    const markup = html(status({ percent: 60, package: 'openssl', action: 'configure' }, { state: 'failed', error: 'install' }), { offline })
    assert.match(plain(markup), /^Letzter Schritt vor dem Fehler: Pakete entpacken und einrichten 60 %/)
    assert.match(plain(markup), /Einrichten: openssl/)
    assert.doesNotMatch(markup, /<progress|aria-live/)
  }
})

test('Pakete werden auch mit Architektur gefunden, der genaue Name geht vor', () => {
  const both = [{ name: 'libc6', version: '1' }, { name: 'libc6:i386', version: '2' }]
  assert.equal(findChange(packages, 'libc6:amd64')?.version, '2.41-13')
  assert.equal(findChange(both, 'libc6:i386')?.version, '2')
  assert.equal(findChange(packages, 'libc6-dev'), undefined)
  assert.equal(findChange([{ name: 'libc6:i386' }], 'libc6:amd64'), undefined)
  assert.equal(findChange([{ name: 'libc6:i386' }, { name: 'libc6:amd64' }], 'libc6'), undefined)
})

test('neue und unbekannte Pakete', () => {
  assert.match(plain(html(status({ package: 'zfs-dkms', action: 'prepare' }))), /Vorbereiten: zfs-dkms neu: 2\.4\.0-1/)
  const unknown = plain(html(status({ package: 'man-db', action: 'installed' })))
  assert.match(unknown, /Fertig: man-db/)
  assert.doesNotMatch(unknown, /→|neu:/)
})

test('der Kernel steht nur bei der Modulprüfung', () => {
  const kernel = '6.12.57+deb13-amd64'
  assert.match(plain(html(status({ stage: 'modules', kernel }))), /ZFS-Kernelmodule werden geprüft Kernel: 6\.12\.57\+deb13-amd64/)
  assert.doesNotMatch(plain(html(status({ stage: 'verify', kernel }))), /Kernel/)
})

test('heute steht nur die Uhrzeit da, sonst auch das Datum', () => {
  assert.equal(reportedAt('2026-12-31T09:15:32Z', 'de', now), '10:15:32')
  assert.equal(reportedAt('2026-12-31T09:15:32Z', 'en', now), '10:15:32')
  assert.match(reportedAt('2026-12-30T09:15:32Z', 'de', now), /30\.12\.2026.*10:15/)
  assert.equal(reportedAt('kaputt', 'de', now), undefined)
  assert.doesNotMatch(plain(html(status({ updatedAt: 'kaputt' }))), /Letzter Stand/)
})

// Ab hier läuft die ganze Karte mit echter Abfrage. Nur Server und Uhr sind nachgebaut.
async function openCard(t, first) {
  const settle = async () => { for (let i = 0; i < 6; i++) await new Promise((done) => setImmediate(done)) }
  const run = (fn) => act(async () => { await fn(); await settle() })
  const server = { answer: first, asked: 0 }
  const before = { fetch: globalThis.fetch, act: globalThis.IS_REACT_ACT_ENVIRONMENT }
  globalThis.IS_REACT_ACT_ENVIRONMENT = true
  globalThis.fetch = async (url) => {
    server.asked++
    if (server.answer === 'weg') throw new TypeError('fetch failed')
    assert.equal(url, '/api/v1/system/packages')
    if (server.answer === 502) return new Response('Bad Gateway', { status: 502 })
    return Response.json(server.answer)
  }
  t.mock.timers.enable({ apis: ['setTimeout'] })
  const host = document.body.appendChild(document.createElement('div'))
  const root = createRoot(host)
  t.after(async () => {
    await run(() => root.unmount())
    document.body.removeChild(host)
    globalThis.fetch = before.fetch
    globalThis.IS_REACT_ACT_ENVIRONMENT = before.act
  })
  await run(() => root.render(h(PackageUpdates, { focus: false })))
  return {
    server,
    text: () => host.textContent.replace(/\s+/g, ' '),
    bar: () => host.querySelector('progress')?.getAttribute('value'),
    button: (name) => host.querySelectorAll('button').find((b) => b.textContent === name),
    run,
    next: (answer) => run(() => { server.answer = answer; t.mock.timers.tick(2000) }),
  }
}
const lost = /Verbindung unterbrochen/
const unknown = /Der Stand von Debian und ZFS konnte nicht geladen werden/

test('ein Netzabbruch ist kein Fehler: abfragen, weiterlaufen, fertig werden', async (t) => {
  const card = await openCard(t, status({ stage: 'download', percent: 42 }))
  assert.match(card.text(), /Paketupdate läuft.*Pakete werden heruntergeladen/)
  assert.equal(card.bar(), '42')

  // Das Paketupdate kann den Dienst selbst neu starten.
  for (const answer of ['weg', 502]) {
    await card.next(answer)
    assert.match(card.text(), lost)
    assert.match(card.text(), /Letzter bekannter Schritt: Pakete herunterladen/)
    assert.doesNotMatch(card.text(), /Paketupdate läuft|vor dem Fehler|nicht abgeschlossen|sind installiert/)
    assert.doesNotMatch(card.text(), unknown)
    assert.equal(card.bar(), undefined)
  }
  await card.next(status({ stage: 'install', percent: 7, package: 'openssl', action: 'unpack' }))
  assert.match(card.text(), /Paketupdate läuft.*Entpacken: openssl/)
  assert.doesNotMatch(card.text(), lost)
  assert.equal(card.bar(), '7')

  await card.next({ state: 'done', packages: [], rebootRequired: false })
  assert.match(card.text(), /Die Pakete sind installiert/)
  assert.doesNotMatch(card.text(), /Letzter Stand|Paketupdate läuft/)
  const { asked } = card.server
  assert.equal(asked, 5)
  await card.next('weg')
  assert.equal(card.server.asked, asked, 'nach dem Ende wird nicht weiter abgefragt')
})

test('ein gemeldeter Fehler bleibt samt Warnung stehen, wenn danach das Netz fehlt', async (t) => {
  const card = await openCard(t, status({ stage: 'install', percent: 42 }))
  await card.next('weg')
  const failed = status({ stage: 'install', percent: 43, package: 'openssl', action: 'configure' }, { state: 'failed', error: 'install', packages: [] })
  await card.next(failed)
  const report = /Letzter Schritt vor dem Fehler: Pakete entpacken und einrichten.*Einrichten: openssl.*Installation der Pakete wurde nicht abgeschlossen.*noch nicht neu/
  assert.match(card.text(), report)
  assert.doesNotMatch(card.text(), lost)
  assert.doesNotMatch(card.text(), unknown)

  // Eine neue Suche scheitert am Netz, nicht am Paketlauf.
  await card.run(() => { card.server.answer = 'weg'; click(card.button('Nach Paketupdates suchen')) })
  assert.match(card.text(), unknown)
  assert.match(card.text(), report)
  assert.equal(card.button('Nach Paketupdates suchen'), undefined)

  await card.run(() => { card.server.answer = failed; click(card.button('Erneut versuchen')) })
  assert.match(card.text(), report)
  assert.doesNotMatch(card.text(), unknown)
  assert.ok(card.button('Nach Paketupdates suchen'))
})
