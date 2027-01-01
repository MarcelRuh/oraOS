// Stromverbrauch auf dem Schreibtisch: Messwert, Umfang der Messung und Verhalten ohne Sensor.
import assert from 'node:assert/strict'
import { registerHooks } from 'node:module'
import { test } from 'node:test'
import { createElement } from 'react'
import { renderToStaticMarkup } from 'react-dom/server'
import { registerComponents } from './components.mjs'

globalThis.localStorage = { getItem: () => null, setItem: () => {}, removeItem: () => {} }
globalThis.location = { pathname: '/', search: '' }
const view = (globalThis.homePower = { lang: 'de' })
registerComponents({
  '/lib/prefs.tsx': `
    export const usePrefs = () => ({ lang: globalThis.homePower.lang, t: (de, en) => (globalThis.homePower.lang === 'de' ? de : en) })
    export const useT = () => usePrefs().t`,
})
registerHooks({ resolve: (name, context, next) => (name.endsWith('.css') ? { url: 'data:text/javascript,export default ""', shortCircuit: true } : next(name, context)) })
const { Metrics } = await import('../src/pages/Dashboard.tsx')

const stats = { cpuPercent: 7, load: [0.4], memTotalBytes: 16e9, memUsedBytes: 4e9, uptimeSeconds: 7200, temps: [{ label: 'cpu', celsius: 48.4 }], net: [] }
// Jede Kennzahl als [Name, Wert, Zusatz]
const show = (extra, lang = 'de') => {
  view.lang = lang
  const s = extra && { ...stats, ...extra }
  const html = renderToStaticMarkup(createElement(Metrics, { live: { s, hist: [], error: '', health: { level: 'ok' } } }))
  return html.split('<dt').slice(1).map((tile) => ('<dt' + tile).split(/<\/d[td]>/).slice(0, -1).map((x) => x.replace(/<[^>]+>/g, '').replace(/[\u00a0\u202f]/g, ' ').trim()))
}
const watts = (w, scope = 'system', lang) => show({ power: { watts: w, scope } }, lang).at(-1)

test('Der Stromverbrauch steht direkt rechts neben der Temperatur', () => {
  const tiles = show({ power: { watts: 42.4, scope: 'system' } })
  assert.deepEqual(tiles.map((x) => x[0]), ['Prozessor', 'Arbeitsspeicher', 'Netzwerk', 'Temperatur', 'Stromverbrauch'])
  assert.deepEqual(tiles.slice(3), [['Temperatur', '48 °C', 'läuft seit 2 Std. 0 Min.'], ['Stromverbrauch', '42 W', 'Gesamtes System']])
})

test('Der Umfang der Messung steht immer dabei, auf Deutsch und Englisch', () => {
  assert.deepEqual(['system', 'platform', 'cpu'].map((x) => watts(20, x)[2]), ['Gesamtes System', 'Plattform', 'Nur CPU'])
  assert.deepEqual(['system', 'platform', 'cpu'].map((x) => watts(20, x, 'en')), [
    ['Power use', '20 W', 'Whole system'],
    ['Power use', '20 W', 'Platform'],
    ['Power use', '20 W', 'CPU only'],
  ])
})

test('Die Zahl folgt der Sprache, unter 10 W mit einer Nachkommastelle', () => {
  assert.deepEqual([6.27, 12.6, 1234].map((w) => watts(w)[1]), ['6,3 W', '13 W', '1.234 W'])
  assert.deepEqual([6.27, 12.6, 1234].map((w) => watts(w, 'cpu', 'en')[1]), ['6.3 W', '13 W', '1,234 W'])
})

test('Ohne Messwert erscheint ein Platzhalter, nie 0 W', () => {
  for (const extra of [{}, { power: undefined }, { power: { watts: 0, scope: 'cpu' } }, { power: { watts: 0.01, scope: 'cpu' } }, { power: { watts: -3, scope: 'cpu' } }, { power: { watts: null, scope: 'cpu' } }])
    assert.deepEqual(show(extra).at(-1), ['Stromverbrauch', '–', 'Kein Messwert'], JSON.stringify(extra))
  assert.deepEqual(show({}, 'en').at(-1), ['Power use', '–', 'No reading'])
  // Vor der ersten Messung wird noch nichts behauptet.
  assert.deepEqual(show().at(-1), ['Stromverbrauch', '–', ''])
})

test('Ohne Temperatursensor bleibt die Laufzeit neben dem Stromverbrauch', () => {
  const tiles = show({ temps: [], power: { watts: 8, scope: 'platform' } })
  assert.deepEqual(tiles.slice(3), [['Läuft seit', '2 Std. 0 Min.'], ['Stromverbrauch', '8 W', 'Plattform']])
  assert.equal(show({ temps: [] }).length, 5)
})
