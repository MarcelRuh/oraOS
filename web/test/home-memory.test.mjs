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
const show = (used, zfsArcBytes, lang = 'de') => {
  view.lang = lang
  const s = used === undefined ? undefined : { cpuPercent: 1, memTotalBytes: 16 * GB, memUsedBytes: used * GB, zfsArcBytes, temps: [], net: [] }
  const html = renderToStaticMarkup(createElement(MemoryTrend, { s })).replace(/[\u00a0\u202f]/g, ' ')
  return { html, text: html.replace(/<[^>]+>/g, ' ').replace(/\s+/g, ' '), bars: [...html.matchAll(/translateX\((-?[\d.]+)%\)/g)].map((m) => Number(m[1])) }
}

test('Mit ZFS liegt der Cache im belegten Teil und wird erklärt', () => {
  const { html, text, bars } = show(12, 4 * GB)
  assert.deepEqual(bars, [-25, -50], 'belegt 75 %, davon der Cache das letzte Drittel')
  assert.match(html, /role="meter"[^>]*aria-valuenow="75"[^>]*aria-valuetext="12 GB von 16 GB belegt, davon 4 GB ZFS-Cache"/)
  assert.match(text, /4 GB verfügbar/)
  assert.match(html, /<details[^>]*><summary/)
  assert.match(text, /davon 4 GB ZFS-Cache .*meist einen Teil davon ab, aber nicht immer sofort/)
  // Weder zusammengezählt noch als frei versprochen
  assert.doesNotMatch(text, /8 GB|16 GB/)
})

test('Englisch, ohne ZFS und vor der ersten Messung', () => {
  const en = show(12, 4 * GB, 'en')
  assert.match(en.text, /4 GB available/)
  assert.match(en.html, /aria-valuetext="12 GB of 16 GB used, including 4 GB of ZFS cache"/)

  const plain = show(4)
  assert.deepEqual(plain.bars, [-75])
  assert.match(plain.text, /12 GB verfügbar/)
  assert.doesNotMatch(plain.html, /ZFS|details|ora-hatch/)

  const empty = show()
  assert.deepEqual(empty.bars, [])
  assert.doesNotMatch(empty.html, /role="meter"/)
  assert.match(empty.html, /ora-mem[^>]*aria-hidden="true"/)
})
