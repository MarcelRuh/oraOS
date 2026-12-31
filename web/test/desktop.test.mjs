import assert from 'node:assert/strict'
import { test } from 'node:test'
import { createElement } from 'react'
import { renderToStaticMarkup } from 'react-dom/server'
import { registerComponents } from './components.mjs'

registerComponents({
  '/lib/prefs.tsx': 'export const usePrefs = () => ({ lang: "de", t: (de) => de }); export const useT = () => usePrefs().t',
})
const media = Object.assign(new EventTarget(), { matches: false })
globalThis.matchMedia = () => media
const { Pulse, glide, play, stopAt } = await import('../src/components/Pulse.tsx')
const { DriveRack } = await import('../src/components/DriveRack.tsx')
const { ramUsage } = await import('../src/lib/format.ts')
const { HISTORY } = await import('../src/lib/liveStats.ts')

const wave = (...values) => renderToStaticMarkup(createElement(Pulse, { hist: values.map((cpu) => ({ cpu })), level: 'ok' }))
const points = (svg) => svg.match(/<polyline points="([^"]+)"/)?.[1].split(' ') ?? []

test('Ohne Messung kein CPU-Puls, beim ersten Wert nur ein einzelner Punkt', () => {
  assert.equal(wave(), '')
  const first = wave(45)
  assert.match(first, /<path /)
  assert.doesNotMatch(first, /<(polyline|polygon) /)
})

test('Der CPU-Verlauf enthält nur gemessene Werte und bleibt im Anzeigefenster', () => {
  assert.equal(points(wave(22, 38, 15)).length, 3)
  const long = Array.from({ length: HISTORY + 4 }, (_, i) => i)
  assert.deepEqual(points(wave(...long)), points(wave(...long.slice(-HISTORY))))
  assert.equal(points(wave(...long)).length, HISTORY)
})

test('Die Kurve gleitet über jeden echten Messpunkt und endet genau beim neuesten Stand', () => {
  const tops = [80, 60, 25] // Maßstab beim neuesten Wert, einen und zwei Schritte davor
  const stops = glide(2, tops[2], (u) => tops[u])
  assert.deepEqual(stops[0], { u: 2, top: 25 })
  assert.deepEqual(stops.at(-1), { u: 0, top: 80 })
  for (const u of [1, 0]) assert.equal(stops.find((s) => s.u === u).top, tops[u])
  assert.ok(stops.every((s, i) => !i || s.u < stops[i - 1].u), 'läuft nie zurück')
})

test('Ein Wert mitten in der Bewegung setzt an der sichtbaren Stelle an', () => {
  const stops = glide(1, 25, () => 50)
  assert.deepEqual(stopAt(stops, 0), { u: 1, top: 25 })
  assert.deepEqual(stopAt(stops, 1), { u: 0, top: 50 })
  const now = stopAt(stops, 0.3)
  assert.ok(Math.abs(now.u - 0.7) < 1e-9 && Math.abs(now.top - 32.5) < 1e-9)
  assert.deepEqual(glide(now.u + 1, now.top, () => 50)[0], { u: now.u + 1, top: now.top })
})

test('Weniger Bewegung gilt sofort, auch für eine laufende Bewegung', () => {
  const runs = []
  const el = { animate: (_, { id }) => runs[runs.push({ id, cancelled: false, cancel() { this.cancelled = true } }) - 1] }
  assert.ok(play(el, [], 100, 'linear'))
  const foreign = { id: 'fremd', cancelled: false, cancel() { this.cancelled = true } }
  globalThis.document = { getAnimations: () => [...runs, foreign] }
  try {
    media.matches = true
    media.dispatchEvent(new Event('change'))
  } finally {
    delete globalThis.document
  }
  assert.equal(runs[0].cancelled, true)
  assert.equal(foreign.cancelled, false)
  assert.equal(play(el, [], 100, 'linear'), undefined)
  assert.equal(runs.length, 1)
  media.matches = false
})

test('Außerhalb des sichtbaren Ausschnitts entfällt die Bewegung', () => {
  const at = (top, bottom) => ({ getBoundingClientRect: () => ({ top, bottom }), animate: () => 'läuft' })
  globalThis.innerHeight = 800
  try {
    assert.equal(play(at(100, 200), [], 100, 'linear'), 'läuft')
    assert.equal(play(at(-50, 10), [], 100, 'linear'), 'läuft', 'angeschnitten')
    assert.equal(play(at(801, 900), [], 100, 'linear'), undefined, 'darunter')
    assert.equal(play(at(-90, -1), [], 100, 'linear'), undefined, 'darüber')
  } finally {
    delete globalThis.innerHeight
  }
})

test('Laufwerksschalter behalten die sichtbare Beschriftung mit Zuordnung und Typ', () => {
  const disks = [{ devPath: '/dev/sdb', sizeBytes: 4e12, role: 'in_use', pool: 'Daten', rotational: true }]
  const rack = renderToStaticMarkup(createElement(DriveRack, { disks }))
  const bay = rack.match(/<button[^>]*aria-haspopup="dialog".*?<\/button>/s)[0]
  assert.doesNotMatch(bay, /aria-label=/)
  assert.match(bay, />sdb<.*>Daten</s)
  assert.match(bay, /aria-description="[^"]*Daten[^"]*HDD/)
})

test('Nur geschätzte RAM-Werte erhalten ein Näherungszeichen', () => {
  const n = 1.5 * 1024 ** 2
  assert.equal(ramUsage(n, 'de'), '1,5 MiB')
  assert.match(ramUsage(n, 'en', true), /^≈\s1\.5 MiB$/u)
  assert.equal(ramUsage(undefined, 'de', true), '–')
  assert.equal(ramUsage(0, 'en', false), '0 B')
})
