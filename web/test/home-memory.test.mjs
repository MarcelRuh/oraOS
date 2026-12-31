// Arbeitsspeicher auf dem Schreibtisch: Leiste, verfügbarer Speicher und der ZFS-Cache als Teil des Belegten.
import assert from 'node:assert/strict'
import { registerHooks } from 'node:module'
import { test } from 'node:test'
import { createElement } from 'react'
import { renderToStaticMarkup } from 'react-dom/server'
import { registerComponents } from './components.mjs'

globalThis.localStorage = { getItem: () => null, setItem: () => {}, removeItem: () => {} }
globalThis.location = { pathname: '/', search: '' }
const view = (globalThis.homeMemory = { lang: 'de' })
registerComponents({
  '/lib/prefs.tsx': `
    export const usePrefs = () => ({ lang: globalThis.homeMemory.lang, t: (de, en) => (globalThis.homeMemory.lang === 'de' ? de : en) })
    export const useT = () => usePrefs().t`,
})
registerHooks({ resolve: (name, context, next) => (name.endsWith('.css') ? { url: 'data:text/javascript,export default ""', shortCircuit: true } : next(name, context)) })
const { MemoryTrend } = await import('../src/pages/Dashboard.tsx')

const GB = 1e9
const show = (used, zfs = {}, lang = 'de') => {
  view.lang = lang
  const s = used === undefined ? undefined : { cpuPercent: 1, memTotalBytes: 20 * GB, memUsedBytes: used * GB, temps: [], net: [], ...zfs }
  const html = renderToStaticMarkup(createElement(MemoryTrend, { s })).replace(/[\u00a0\u202f]/g, ' ')
  const rows = [...html.matchAll(/<dt[^>]*>(.*?)<\/dt><dd[^>]*>(.*?)<\/dd>/g)].map((m) => `${m[1]}: ${m[2]}`)
  return { html, rows, text: html.replace(/<[^>]+>/g, ' ').replace(/\s+/g, ' '), bars: [...html.matchAll(/translateX\((-?[\d.]+)%\)/g)].map((m) => Number(m[1])) }
}

test('Alte Daten: Der Cache liegt im belegten Teil und wird erklärt, Grenze und Anteil fehlen', () => {
  const { html, text, rows, bars } = show(12, { zfsArcBytes: 5 * GB })
  assert.deepEqual(bars, [-40, -65], 'belegt 60 %, der Cache davon das letzte Stück')
  assert.match(html, /role="meter"[^>]*aria-valuenow="60"[^>]*aria-valuetext="12 GB von 20 GB belegt, davon 5 GB ZFS-Cache"/)
  assert.match(text, /8 GB verfügbar/)
  assert.match(html, /<details[^>]*><summary/)
  assert.match(text, /davon 5 GB ZFS-Cache .*meist einen Teil davon ab, aber nicht immer sofort/)
  assert.deepEqual(rows, ['Apps und System: 7 GB'])
  assert.doesNotMatch(text, /Höchstgröße|Anteil|keine Daten/)
  // Weder zusammengezählt noch als frei versprochen
  assert.doesNotMatch(text, /13 GB|17 GB/)
})

test('Mit Grenze und Anteil aus dem Cache, auch bei 0, 100 und im Leerlauf', () => {
  const zfs = { zfsArcBytes: 5 * GB, zfsArcMaxBytes: 6 * GB }
  const at = (zfsArcHitPercent, lang) => show(12, { ...zfs, zfsArcHitPercent }, lang)
  assert.deepEqual(at(97.4).rows, ['Apps und System: 7 GB', 'Höchstgröße des Caches: 6 GB', 'Zuletzt aus dem Cache gelesen: 97 %'])
  assert.deepEqual(at(97.4, 'en').rows, ['Apps and system: 7 GB', 'Cache size limit: 6 GB', 'Recent reads from cache: 97%'])
  assert.equal(at(0).rows[2], 'Zuletzt aus dem Cache gelesen: 0 %')
  assert.equal(at(100).rows[2], 'Zuletzt aus dem Cache gelesen: 100 %')
  // Im Leerlauf bleibt die Zeile stehen, ohne eine Null zu behaupten.
  assert.equal(at().rows[2], 'Zuletzt aus dem Cache gelesen: keine Daten')
  assert.equal(at(undefined, 'en').rows[2], 'Recent reads from cache: no data')
  // Ein niedriger Anteil ändert nur die Zahl: keine Warnung, keine andere Farbe.
  assert.equal(at(3).html.replace('>3 %<', '>97 %<'), at(97).html)
  // Kommt nur der Anteil, fehlt nur die Grenze.
  assert.deepEqual(show(12, { zfsArcBytes: 5 * GB, zfsArcHitPercent: 50 }).rows, ['Apps und System: 7 GB', 'Zuletzt aus dem Cache gelesen: 50 %'])
})

test('Ein kleiner und ein zu großer Cache werden ruhig erklärt', () => {
  const small = show(12, { zfsArcBytes: 0.1 * GB, zfsArcMaxBytes: 6 * GB })
  assert.match(small.text, /davon 100 MB ZFS-Cache .*Der Cache ist noch klein/)
  const over = show(12, { zfsArcBytes: 8 * GB, zfsArcMaxBytes: 6 * GB })
  assert.match(over.text, /gerade größer als vorgesehen.*meist vorübergehend/)
  assert.match(show(12, { zfsArcBytes: 8 * GB, zfsArcMaxBytes: 6 * GB }, 'en').text, /currently above its limit/)
  for (const { html } of [small, over]) assert.doesNotMatch(html, /role="alert"|amber|red-/)
  assert.doesNotMatch(show(12, { zfsArcBytes: 5 * GB, zfsArcMaxBytes: 6 * GB }).text, /noch klein|größer als vorgesehen/)
})

test('Schwankungen unter 0,1 % ändern die Leiste nicht', () => {
  const zfs = { zfsArcBytes: 5 * GB }
  assert.deepEqual(show(12.004, zfs).bars, show(12, zfs).bars)
  assert.notDeepEqual(show(12.05, zfs).bars, show(12, zfs).bars)
})

test('Englisch, ohne ZFS und vor der ersten Messung', () => {
  const en = show(12, { zfsArcBytes: 5 * GB }, 'en')
  assert.match(en.text, /8 GB available/)
  assert.match(en.html, /aria-valuetext="12 GB of 20 GB used, including 5 GB of ZFS cache"/)

  // Grenze und Anteil allein sind kein Grund, etwas über ZFS zu zeigen.
  for (const zfs of [{}, { zfsArcMaxBytes: 6 * GB, zfsArcHitPercent: 90 }]) {
    const plain = show(4, zfs)
    assert.deepEqual(plain.bars, [-80])
    assert.match(plain.text, /16 GB verfügbar/)
    assert.doesNotMatch(plain.html, /ZFS|details|ora-hatch/)
  }

  const empty = show()
  assert.deepEqual(empty.bars, [])
  assert.doesNotMatch(empty.html, /role="meter"/)
  assert.match(empty.html, /ora-mem[^>]*aria-hidden="true"/)
})
