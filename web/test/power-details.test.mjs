// Stromverbrauch im Detail: Kachel öffnet den Dialog, Sensoren mit und ohne Wert, Verlauf mit Lücken,
// heutiger Verbrauch und Kostenschätzung. Server und Sitzung sind nachgebaut, Dialog und Live-Werte echt.
import assert from 'node:assert/strict'
import { registerHooks } from 'node:module'
import { afterEach, beforeEach, test } from 'node:test'
import { registerComponents } from './components.mjs'
import { click, document, input } from './dom.mjs'

const store = (globalThis.powerTest = {})
const saved = new Map()
globalThis.localStorage = { getItem: (k) => saved.get(k) ?? null, setItem: (k, v) => saved.set(k, String(v)), removeItem: (k) => saved.delete(k) }
globalThis.IS_REACT_ACT_ENVIRONMENT = true
globalThis.fetch = async () => Response.json(store.stats)
registerComponents({
  '/lib/useApi.ts': `
    const store = globalThis.powerTest
    export const useApi = (path) => { store.paths.add(path); return { data: store.answers[path], error: store.errors[path] ?? '', loading: false, reload: async () => {} } }
    export const useInterval = () => {}`,
  '/lib/prefs.tsx': 'export const usePrefs = () => ({ lang: globalThis.powerTest.lang, t: (de, en) => (globalThis.powerTest.lang === "en" ? en : de) }); export const useT = () => usePrefs().t',
  '/lib/session.tsx': 'export const useSession = () => ({ user: { id: 1, name: "Test" }, isAdmin: globalThis.powerTest.admin })',
})
registerHooks({ resolve: (name, context, next) => (name.endsWith('.css') ? { url: 'data:text/javascript,export default ""', shortCircuit: true } : next(name, context)) })

const { act, createElement: h } = await import('react')
const { createRoot } = await import('react-dom/client')
const { Metrics } = await import('../src/pages/Dashboard.tsx')
const { PowerCurve, PowerDetails, monthlyCost, niceTop, parsePrice, powerScope, splitGaps } = await import('../src/pages/PowerDetails.tsx')
const { sample } = await import('../src/lib/liveStats.ts')

const base = { cpuPercent: 7, load: [0.4], memTotalBytes: 16e9, memUsedBytes: 4e9, uptimeSeconds: 7200, temps: [], net: [] }
const from = 1_800_000_000
const history = (more) => ({
  scope: 'cpu', from, until: from + 86400, interval: 300,
  points: [{ at: from, watts: 20 }, { at: from + 300, watts: 30 }, { at: from + 3000, watts: 41.6 }],
  today: { seconds: 5400, averageWatts: 42, peakWatts: 88.4, kWh: 0.063 },
  ...more,
})
const live = (s, more) => ({ s: s && { ...base, ...s }, hist: s ? [sample({ ...base, ...s })] : [], error: '', offline: false, health: { level: 'ok' }, ...more })
const plain = (el) => el.textContent.replace(/[\u00a0\u202f\u2009]/g, ' ')

let root, box
const show = async (element) => {
  if (!root) {
    box = document.body.appendChild(document.createElement('div'))
    root = createRoot(box)
  }
  await act(async () => root.render(element))
  return plain(box)
}
const details = (l) => show(h(PowerDetails, { live: l }))
const tab = (label) => act(async () => click(box.querySelectorAll('[role="tab"]').find((x) => x.textContent === label)))

beforeEach(() => {
  saved.clear()
  Object.assign(store, { lang: 'de', admin: true, paths: new Set(), answers: {}, errors: {}, stats: base })
})
afterEach(async () => {
  await act(async () => root?.unmount())
  root = undefined
  document.body.textContent = ''
})

test('Die Kachel ist ein beschrifteter Knopf und öffnet die Details', async () => {
  store.stats = { ...base, power: { watts: 42, scope: 'cpu' }, powerSensors: [{ kind: 'cpu', name: 'RAPL', watts: 42 }] }
  store.answers['/system/power/history?days=1&scope=cpu'] = history()
  await show(h(Metrics, { live: live(store.stats) }))
  const button = box.querySelector('[aria-haspopup="dialog"]')
  assert.equal(button.tagName, 'BUTTON')
  assert.equal(button.getAttribute('aria-label'), 'Stromverbrauch, Details anzeigen')
  assert.equal(box.querySelectorAll('[aria-haspopup="dialog"]').length, 1)
  assert.equal(box.querySelector('dialog').open, false)
  assert.equal(store.paths.size, 0, 'geschlossen wird kein Verlauf geladen')

  button.focus()
  await act(async () => click(button))
  const dialog = box.querySelector('dialog')
  assert.equal(dialog.open, true)
  assert.match(plain(dialog), /Stromverbrauch.*Nur CPU.*42 W.*Verlauf/s)
  assert.deepEqual([...store.paths], ['/system/power/history?days=1&scope=cpu'])
  await act(async () => click(dialog.querySelector('button')))
  assert.equal(box.querySelector('dialog').open, false)
  assert.equal(document.activeElement, button, 'der Fokus kehrt zur Kachel zurück')
})

test('Sensoren stehen einzeln da: Teilwerte gekennzeichnet, ohne Wert benannt, nie summiert', async () => {
  const text = await details(live({
    power: { watts: 42, scope: 'cpu' },
    powerSensors: [{ kind: 'cpu', name: 'RAPL', watts: 42 }, { kind: 'gpu', name: 'amdgpu', watts: 51 }, { kind: 'ram', name: 'RAPL' }, { kind: 'psu', name: 'corsairpsu', watts: 130 }],
  }))
  const items = box.querySelectorAll('li').map(plain)
  assert.match(items[0], /^Nur CPU \(RAPL\)Teilwert.*42 W$/)
  assert.match(items[1], /^Grafikeinheit \(amdgpu\)Teilwert.*ganze Prozessor mit \(SoC\).*überschneiden\.51 W$/)
  assert.match(items[2], /^Arbeitsspeicher \(RAPL\)Teilwert.*Kein Messwert$/)
  assert.match(items[3], /^Netzteil \(corsairpsu\)Vom Netzteil gemeldet.*130 W$/)
  assert.match(text, /nicht zusammenzählen/)
  assert.match(text, /Nicht erkannt: Gesamtes System, Plattform, Mainboard\./)
  assert.doesNotMatch(text, /\b(93|181|223) W/)
})

test('Gesamtmessung ohne Kennzeichen, ohne jeden Sensor „nicht erkannt“, auf Deutsch und Englisch', async () => {
  assert.doesNotMatch(await details(live({ power: { watts: 60, scope: 'system' }, powerSensors: [{ kind: 'system', name: 'IPMI / DCMI', watts: 60 }] })), /Teilwert/)
  store.admin = false
  const none = await details(live({}))
  assert.match(none, /Aktuell–/)
  assert.match(none, /keinen Stromsensor erkannt/)
  assert.match(none, /Nicht erkannt: Gesamtes System, Plattform, Nur CPU, Arbeitsspeicher, Grafikeinheit, Mainboard, Netzteil\./)
  assert.doesNotMatch(none, /0 W/)
  store.lang = 'en'
  assert.match(await details(live({})), /has not detected a power sensor.*Not detected: Whole system, Platform, CPU only/s)
  assert.match(await details(live({ power: { watts: 7.25, scope: 'platform' } })), /PlatformPartial value7\.3 W/)
})

test('Vor der ersten Messung, bei Fehler und offline steht, was los ist', async () => {
  store.admin = false
  assert.match(await details(live()), /Warte auf den ersten Messwert/)
  assert.match(await details(live(undefined, { error: 'Keine Antwort' })), /Keine Antwort/)
  assert.match(await details(live({ power: { watts: 42, scope: 'cpu' } }, { offline: true })), /Verbindung unterbrochen.*letzten bekannten Stand.*42 W/s)
})

test('Ohne Admin-Rechte gibt es weder Verlauf noch Anfrage', async () => {
  store.admin = false
  const text = await details(live({ power: { watts: 42, scope: 'cpu' } }))
  assert.doesNotMatch(text, /Verlauf|Strompreis/)
  assert.equal(store.paths.size, 0)
})

test('Die Anfrage folgt Zeitraum und Live-Bereich, ohne Live-Wert fehlt scope', async () => {
  store.answers['/system/power/history?days=1&scope=platform'] = history({ scope: 'platform' })
  store.answers['/system/power/history?days=7&scope=platform'] = history({ scope: 'platform', points: [] })
  const on = live({ power: { watts: 42, scope: 'platform' } })
  await details(on)
  assert.deepEqual([...store.paths], ['/system/power/history?days=1&scope=platform'])
  await tab('7 Tage')
  assert.match(plain(box), /für diesen Zeitraum gibt es noch keine Messungen/i)
  await tab('30 Tage')
  assert.deepEqual([...store.paths].slice(1), ['/system/power/history?days=7&scope=platform', '/system/power/history?days=30&scope=platform'])
  // Der neue Zeitraum lädt noch, „Heute“ bleibt stehen.
  assert.match(plain(box), /Wird geladen.*Heute.*42 W/s)

  await tab('24 Stunden')
  store.paths.clear()
  // Fällt die Messung kurz aus, bleibt der bekannte Verlauf sichtbar, auch wenn die Kurve noch alte Messwerte kennt.
  assert.match(await details({ ...live({}), hist: on.hist }), /Jeder Wert ist der Durchschnitt aus 5 Minuten/)
  assert.deepEqual([...store.paths], ['/system/power/history?days=1'])
  // Ein anderer Bereich darf dagegen nie mit alten Werten erscheinen.
  const other = await details(live({ power: { watts: 9, scope: 'cpu' } }))
  assert.match(other, /Wird geladen/)
  assert.doesNotMatch(other, /Heute/)
})

test('Ein Fehler beim Verlauf lässt die Live-Werte stehen, offline wird er nicht doppelt gemeldet', async () => {
  store.errors['/system/power/history?days=1&scope=cpu'] = 'Datenbank gesperrt'
  const l = live({ power: { watts: 42, scope: 'cpu' } })
  assert.match(await details(l), /42 W.*lässt sich gerade nicht laden.*Datenbank gesperrt/s)
  const offline = await details({ ...l, offline: true })
  assert.doesNotMatch(offline, /Datenbank gesperrt/)
  assert.match(offline, /sobald die Verbindung wieder steht/)
})

test('Der Verlauf nennt Zeiträume statt Zeitpunkte und ist per Regler wählbar', async () => {
  store.answers['/system/power/history?days=1&scope=cpu'] = history()
  const text = await details(live({ power: { watts: 42, scope: 'cpu' } }))
  assert.match(text, /In den Lücken wurde nichts gemessen/)
  const slider = box.querySelector('[type="range"]')
  assert.equal(slider.getAttribute('aria-label'), 'Messpunkt auswählen')
  // Der letzte Abschnitt beginnt um at und dauert 5 Minuten.
  const time = (at) => new Date(at * 1000).toLocaleTimeString('de-DE', { timeStyle: 'short' })
  const value = () => box.querySelector('[type="range"]').getAttribute('aria-valuetext').replace(/[\u00a0\u202f\u2009]/g, ' ')
  assert.ok(value().includes(time(from + 3000)) && value().includes(time(from + 3300)) && value().endsWith(': 42 W'), value())
  await act(async () => input(slider, '0'))
  assert.ok(value().includes(time(from)) && value().includes(time(from + 300)) && value().endsWith(': 20 W'), value())
  const fills = box.querySelectorAll('path').filter((p) => p.getAttribute('fill-opacity') === '.12')
  assert.equal(fills.length, 2, 'zwei getrennte Flächen')
})

test('Lücken nach Abschnitten, auch mit gekürztem erstem Abschnitt', () => {
  const at = (...list) => list.map((x) => ({ at: x }))
  const lengths = (points) => splitGaps(points, 300).map((run) => run.length)
  assert.deepEqual(lengths(at(600, 900, 1200)), [3])
  assert.deepEqual(lengths(at(600, 1200, 1500)), [1, 2])
  assert.deepEqual(lengths(at(899, 900)), [2])
  // 899 gehört zu 600–900, danach fehlt 900–1200: eine Lücke, obwohl nur 301 s dazwischen liegen.
  assert.deepEqual(lengths(at(899, 1200)), [1, 1])
  assert.deepEqual(splitGaps([], 300), [])
  assert.deepEqual([0, 1, 9.2, 14, 42, 61, 99, 130, 950].map(niceTop), [1, 1, 10, 15, 50, 80, 100, 150, 1000])
})

test('Die Live-Kurve überbrückt keine Lücke und mischt keine Messbereiche', async () => {
  const at = (watts, scope = 'cpu') => ({ cpu: 1, rx: 0, tx: 0, ...(watts !== undefined && { power: { watts, scope } }) })
  const lines = async (hist) => {
    await show(h(PowerCurve, { hist }))
    return box.querySelectorAll('path').filter((p) => p.getAttribute('stroke-width') === '2').length
  }
  assert.equal(await lines([at(10), at(12), at(11)]), 1)
  assert.equal(await lines([at(10), at(undefined), at(11)]), 2)
  assert.equal(await lines([at(90, 'system'), at(10), at(11)]), 1)
  assert.equal(await lines([]), 0)
  assert.equal(powerScope([at(90, 'system'), at(10), at(undefined)]), 'cpu')
  // Zähler ohne echte Leistung ergeben keinen Messpunkt.
  assert.equal(sample({ ...base, power: { watts: 0, scope: 'cpu' } }).power, undefined)
})

test('Strompreis: Komma oder Punkt, sonst kein Preis', () => {
  assert.deepEqual(['0,35', '0.35', ' 0,35 € ', '1', '0', '10'].map(parsePrice), [0.35, 0.35, 0.35, 1, 0, 10])
  for (const text of ['', ' ', 'abc', '11', '-1', '0,3,5', '1e1', '0.35.1']) assert.equal(parsePrice(text), undefined, text)
  assert.equal(monthlyCost(42, 0.35).toFixed(3), '10.584')
})

test('Heute und Kosten: Beispielpreis, eigener Preis bleibt, ungültig ohne Ergebnis', async () => {
  store.answers['/system/power/history?days=1&scope=cpu'] = history()
  const l = live({ power: { watts: 50, scope: 'cpu' } })
  let text = await details(l)
  assert.match(text, /Durchschnitt42 WSpitze88 WGemessene Energie0,063 kWhErfasste Zeit1 Std\. 30 Min\./)
  assert.match(text, /nur CPU10,58 €42 W im Schnitt heute × 720 Stunden ÷ 1000 × 0,35 €\/kWh/)
  assert.match(text, /nur ein Teil der Stromkosten/)
  assert.match(text, /0,35 €\/kWh ist nur ein Beispiel/)
  const field = box.querySelector('[inputMode="decimal"]')
  const type = async (value) => {
    await act(async () => input(field, value))
    return plain(box)
  }
  assert.equal(field.value, '0,35')
  assert.equal(saved.size, 0, 'das Beispiel wird nicht gespeichert')

  text = await type('0,50')
  assert.match(text, /15,12 €/)
  assert.match(text, /Gilt nur in diesem Browser/)
  for (const wrong of ['abc', '11', '0,5,1']) {
    text = await type(wrong)
    assert.match(text, /Trag einen gültigen Strompreis ein/)
    assert.match(text, /Preis zwischen 0 und 10 €/)
    assert.doesNotMatch(text, /× 720|\d €42/)
    assert.equal(field.getAttribute('aria-invalid'), 'true')
  }
  assert.deepEqual([...saved.values()], ['0.5'], 'Ungültiges überschreibt den Preis nicht')

  // Beim nächsten Öffnen steht der eigene Preis wieder da, in der Schreibweise der Sprache.
  await act(async () => root.unmount())
  root = undefined
  store.lang = 'en'
  text = await details(l)
  assert.equal(box.querySelector('[inputMode="decimal"]')?.value, '0.5')
  assert.match(text, /€15\.1242 W average today × 720 hours ÷ 1000 × €0\.5\/kWh/)
  await act(async () => input(box.querySelector('[inputMode="decimal"]'), ''))
  assert.equal(saved.size, 0)
  assert.match(plain(box), /Enter a valid electricity price/)
})

test('Ohne Messung heute bleiben die Werte leer, nie 0', async () => {
  store.answers['/system/power/history?days=1&scope=system'] = history({ scope: 'system', today: { seconds: 0 } })
  const text = await details(live({ power: { watts: 50, scope: 'system' } }))
  assert.match(text, /Durchschnitt–Spitze–Gemessene Energie–Erfasste Zeit–/)
  assert.match(text, /sobald heute Messwerte vorliegen/)
  assert.doesNotMatch(text, /nur ein Teil der Stromkosten|0,00 €/)
})
