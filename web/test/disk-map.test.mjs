import assert from 'node:assert/strict'
import test from 'node:test'
import { registerComponents } from './components.mjs'

registerComponents({
  '/lib/prefs.tsx': 'export const usePrefs = () => ({ lang: globalThis.testLang ?? "de", t: (de, en) => (globalThis.testLang === "en" ? en : de) }); export const useT = () => usePrefs().t',
  '/lib/useApi.ts': 'export const useApi = () => ({ data: globalThis.testEnergy, error: "", loading: false, reload: async () => {}, set() {} })',
  '/api/client.ts': `
    export class ApiError extends Error {}
    export const api = {}; export const enc = encodeURIComponent
    export const errorText = (e) => e.message
    export const sessionEnd = () => new AbortController().signal`,
})
const { createElement: h } = await import('react')
const { renderToStaticMarkup } = await import('react-dom/server')
const { cardState, driveId, driveNotes, forecastLine, forecastText, planDays, planRule, planTime, racks, roughTime, tileState } = await import('../src/lib/diskMap.ts')
const { DiskMap } = await import('../src/pages/DiskMap.tsx')

const de = (text) => text
const en = (_, text) => text
const disk = (n, more = {}) => ({ byId: `/dev/disk/by-id/ata-D${n}`, devPath: `/dev/sd${n}`, serial: `SERIAL${n}`, model: `Modell ${n}`, sizeBytes: 4e12, rotational: true, transport: 'sata', removable: false, role: 'in_use', hasData: true, ...more })
const leaf = (n, state = 'ONLINE') => ({ name: `ata-D${n}`, type: 'disk', guid: n, path: `/dev/disk/by-id/ata-D${n}-part1`, state, readErrors: 0, writeErrors: 0, checksumErrors: 0 })
const group = (name, type, children) => ({ ...leaf(name), path: undefined, name, type, children })
const pool = { name: 'tank', health: 'ONLINE', vdevs: [group('mirror-0', 'mirror', [leaf('a'), leaf('b')]), group('mirror-1', 'mirror', [leaf('c'), leaf('d', 'UNAVAIL')])], spares: [leaf('e')] }
const disks = [disk('a'), disk('b'), disk('c'), disk('e'), disk('f', { role: 'available', hasData: false, transport: 'usb' })]
const status = (n, more) => ({ byId: `/dev/disk/by-id/ata-D${n}`, standby: false, ...more })
const forecast = { name: 'tank', totalBytes: 100, freeBytes: 40, samples: 9, spanDays: 20, state: 'growing', days: 90, reliable: true, points: [{ at: 0, usedBytes: 50 }, { at: 50, usedBytes: 55 }, { at: 100, usedBytes: 60 }] }
const data = {
  disks: [
    status('a', { temperatureC: 38, health: 'ok', look: { name: 'Filme', color: 'teal', icon: 'media' } }),
    status('b', { temperatureC: 31, health: 'ok', standby: true }),
    status('c', { health: 'failing', badSectors: 1200 }),
    status('f', { usb: { mbps: 480, slow: true, usb3: true, hub: true } }),
  ],
  pools: [forecast],
}

test('Übersicht: Laufwerke stehen in ihrem Verbund, auch fehlende und Reserven', () => {
  const [tank, free] = racks(disks, [pool], data, de)
  assert.deepEqual(tank.bays.map((b) => [b.label, b.tiles.map((x) => x.name)]), [
    ['Spiegel 1', ['Filme', 'Modell b']],
    ['Spiegel 2', ['Modell c', 'ata-Dd-part1']],
    ['Reserve', ['Modell e']],
  ])
  assert.equal(tank.forecast, forecast)
  assert.deepEqual([free.kind, free.bays.length, free.bays[0].label], ['free', 1, ''])
  const z = { ...pool, vdevs: [group('raidz2-0', 'raidz', [leaf('a'), leaf('b')])], spares: [] }
  assert.equal(racks(disks, [z], undefined, en)[0].bays[0].label, 'RAID-Z2')
  const single = (type) => racks(disks, [{ ...pool, vdevs: [group(type + '-0', type, [leaf('a')])], spares: [] }], undefined, de)[0].bays[0].label
  assert.deepEqual(['draid', 'replacing', 'disk'].map(single), ['dRAID', 'Austausch läuft', 'Ohne Ausfallschutz'])
  assert.equal(driveId('/dev/disk/by-id/ata-Da'), 'ata-Da')
})

test('Übersicht: Dringendes geht vor, Unauffälliges bleibt ruhig', () => {
  const [tank, free] = racks(disks, [pool], data, de)
  const [a, , c, d] = tank.bays.flatMap((b) => b.tiles)
  assert.deepEqual([driveNotes(a, de, 'de'), tileState(a, de, 'de').tone], [[], 'ok'])
  assert.deepEqual(driveNotes(c, de, 'de').map((n) => n.tone), ['crit', 'warn'])
  assert.match(driveNotes(c, en, 'en')[1].text, /1,200 bad sectors/)
  assert.deepEqual([tileState(c, en, 'en').short, tileState(d, de, 'de').short], ['Failing', 'Fehlt'])
  const usb = free.bays[0].tiles[0]
  assert.match(driveNotes(usb, de, 'de')[0].text, /480 Mbit\/s.*ohne Hub/)
  assert.equal(tileState(usb, en, 'en').short, 'Slow USB')
  // Die Karte darunter sagt dasselbe wie die Übersicht, auch ohne Messwerte oder wenn die Platte fehlt.
  assert.match(cardState(c, de, 'de').text, /droht auszufallen/)
  assert.deepEqual([c, usb, a].map((x) => cardState(x, en, 'en').short), ['Failing', 'Slow USB', tileState(a, en, 'en').short])
  assert.match(cardState({ drive: c.drive }, en, 'en').text, /working normally/)
  assert.equal(cardState(d, de, 'de').tone, 'crit')
  const worn = (wearPercent) => tileState({ drive: a.drive, status: status('a', { health: 'ok', wearPercent }) }, de, 'de').tone
  assert.deepEqual([worn(79), worn(80), worn(99), worn(130)], ['ok', 'warn', 'crit', 'crit'])
})

test('Prognose: grobe Angaben, ehrliche Hinweise und eine Linie nach der Zeit', () => {
  assert.deepEqual([1, 9, 30, 90, 730, 4000].map((n) => roughTime(n, de)), ['etwa einem Tag', 'etwa 9 Tagen', 'etwa 4 Wochen', 'etwa 3 Monaten', 'etwa 2 Jahren', 'mehr als 5 Jahren'])
  assert.deepEqual(forecastText(forecast, de), { tone: 'ok', text: 'Voraussichtlich voll in etwa 3 Monaten.', hint: undefined })
  assert.match(forecastText({ ...forecast, reliable: false, spanDays: 3, days: 10 }, en).hint, /3 days/)
  assert.equal(forecastText({ ...forecast, days: 10 }, en).tone, 'crit')
  assert.match(forecastText({ ...forecast, state: 'collecting', days: undefined }, de).text, /genug Messwerte/)
  assert.match(forecastText({ ...forecast, state: 'stable', days: undefined }, de).text, /wächst zurzeit nicht/)
  assert.equal(forecastText({ ...forecast, state: 'full', days: 0 }, de).tone, 'crit')
  assert.equal(forecastLine(forecast), '0,12 50,10.8 100,9.6')
  assert.equal(forecastLine({ totalBytes: 100, points: forecast.points.slice(0, 1) }), '')
  assert.equal(forecastLine({ totalBytes: 0, points: forecast.points }), '')
})

test('Ruhezeiten: Tage, Zeitraum und Regel in Worten', () => {
  assert.deepEqual([[0, 1, 2, 3, 4, 5, 6], [5, 1, 2, 3, 4], [0, 6], [0, 3]].map((d) => planDays(d, de)), ['Täglich', 'Montag bis Freitag', 'Am Wochenende', 'Mi, So'])
  assert.deepEqual([['23:00', '07:00'], ['08:00', '16:00'], ['06:00', '06:00']].map(([from, to]) => planTime({ from, to }, en)), ['23:00–07:00 the next day', '08:00–16:00', 'from 06:00, 24 hours'])
  assert.deepEqual([planRule(0, de), planRule(20, en)], ['Wach lassen', 'Standby after 20 minutes'])
})

test('Übersicht: Kacheln zeigen Name, Zustand und Temperatur, auch ohne Messwerte', () => {
  const show = (props) => renderToStaticMarkup(h(DiskMap, { disks, pools: [pool], data, onHealth() {}, onSaved() {}, ...props })).replace(/[\u00a0\u202f]/g, ' ')
  const html = show()
  assert.match(html, /Filme.*In Ordnung.*38 °C/s)
  assert.match(html, /Modell b.*Ruht/s)
  assert.match(html, /Voraussichtlich voll in etwa 3 Monaten\./)
  assert.equal(html.match(/aria-expanded="false"/g).length, 6)
  const bare = show({ data: undefined, error: 'x' })
  assert.match(bare, /gerade nicht abrufbar/)
  assert.match(bare, /Spiegel 1/)
  assert.equal(show({ disks: [], pools: [] }), '')
})
