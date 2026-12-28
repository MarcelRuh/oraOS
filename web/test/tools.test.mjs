import test, { beforeEach } from 'node:test'
import assert from 'node:assert/strict'
import { createElement as h } from 'react'
import { renderToStaticMarkup } from 'react-dom/server'
import { registerComponents } from './components.mjs'

const net = (globalThis.netTools = { calls: [], lang: 'de' })
registerComponents({
  '/api/client.ts': `
    const net = globalThis.netTools
    const ask = (verb) => async (path) => { net.calls.push([verb, path]) }
    export class ApiError extends Error {}
    export const api = { get: ask('GET'), post: ask('POST'), raw: ask('RAW') }
    export const errorText = (e) => e.message
    export const enc = encodeURIComponent
    export const sessionEnd = () => new AbortController().signal`,
  '/lib/prefs.tsx': `
    export const usePrefs = () => ({ lang: globalThis.netTools.lang, t: (de, en) => (globalThis.netTools.lang === 'de' ? de : en) })
    export const useT = () => usePrefs().t`,
})
const lib = await import('../src/pages/files/toolData.ts')
const { ToolsDialog } = await import('../src/pages/files/Tools.tsx')
const { PreviewTable, RenamePanel } = await import('../src/pages/files/RenameMany.tsx')

const show = (component, props) => renderToStaticMarkup(h(component, props)).replace(/[\u00a0\u202f]/g, ' ')
const file = (name, more) => ({ name, kind: 'file', link: false, size: 1, modifiedAt: '2026-01-01T00:00:00Z', protected: false, ...more })
const none = () => {}
beforeEach(() => Object.assign(net, { calls: [], lang: 'de' }))

test('Kacheln füllen die Fläche genau, ohne Überlappung und im Verhältnis der Werte', () => {
  const values = [600, 300, 150, 80, 80, 20, 5, 1]
  const total = values.reduce((a, b) => a + b, 0)
  for (const ratio of [0.5, 1, 2]) {
    const boxes = lib.tiles(values, ratio)
    assert.equal(boxes.length, values.length)
    boxes.forEach((b, i) => {
      assert.ok(Math.abs((b.w * b.h) / 100 - (values[i] / total) * 100) < 1e-6)
      assert.ok(b.x >= -1e-9 && b.y >= -1e-9 && b.x + b.w <= 100 + 1e-6 && b.y + b.h <= 100 + 1e-6)
      for (const o of boxes.slice(0, i)) {
        const apart = b.x + b.w <= o.x + 1e-6 || o.x + o.w <= b.x + 1e-6 || b.y + b.h <= o.y + 1e-6 || o.y + o.h <= b.y + 1e-6
        assert.ok(apart, 'Kacheln überlappen')
      }
    })
  }
  // Ohne Werte gibt es kein Bild statt falscher Kacheln.
  for (const bad of [[], [0], [5, 0], [NaN], [-1]]) assert.deepEqual(lib.tiles(bad), [])
})

test('Pfade ab dem Ordner, unbekannte Zeiten und leere Regeln', () => {
  assert.equal(lib.within('/srv/a/b/c.txt', '/srv/a'), 'b/c.txt')
  assert.equal(lib.within('/srv/ab/c.txt', '/srv/a'), '/srv/ab/c.txt')
  assert.equal(lib.within('/x', '/'), 'x')
  assert.equal(lib.knownTime('0001-01-01T00:00:00Z'), false)
  assert.equal(lib.knownTime('2026-01-01T00:00:00Z'), true)
  assert.equal(lib.ruleActive(lib.EMPTY_RULE), false)
  // Ersetzen ohne Suchbegriff und die Zusatzschalter allein ändern keinen Namen.
  assert.equal(lib.ruleActive({ ...lib.EMPTY_RULE, replace: 'x', ignoreCase: true, extension: true }), false)
  for (const change of [{ find: 'a' }, { name: 'a' }, { prefix: 'a' }, { suffix: 'a' }, { case: 'lower' }, { number: true }]) assert.ok(lib.ruleActive({ ...lib.EMPTY_RULE, ...change }))
})

test('Werkzeuge: alle Bereiche da, aber keine Suche ohne Knopfdruck', () => {
  const props = { path: '/srv/a', entries: [file('eins.txt'), file('ordner', { kind: 'dir' })], canWrite: true, onRenamed: none, onClose: none }
  const html = show(ToolsDialog, props)
  for (const label of ['Größen', 'Große Dateien', 'Duplikate', 'Vergleichen', 'Umbenennen']) assert.match(html, new RegExp(`role="tab"[^>]*>(?:(?!</button>).)*${label}`))
  assert.equal(html.match(/<section hidden=""/g).length, 4)
  assert.match(html, /oraOS löscht nichts davon/)
  // Zum Vergleichen werden nur Dateien vorgeschlagen, keine Ordner.
  assert.match(html, /<option value="\/srv\/a\/eins\.txt"/)
  assert.doesNotMatch(html, /<option value="\/srv\/a\/ordner"/)
  assert.deepEqual(net.calls, [])
  net.lang = 'en'
  assert.match(show(ToolsDialog, props), /Tools for this folder[\s\S]*Find duplicates/)
})

test('Umbenennen: Geschütztes gesperrt, ohne Schreibrecht kein Formular', () => {
  const props = { folder: '/srv/a', entries: [file('frei.txt'), file('fest', { protected: true })], canWrite: true, onBusy: none, onDone: none }
  const html = show(RenamePanel, props)
  assert.match(html, /Alle auswählen \(0 von 1\)/)
  assert.equal(html.match(/<input type="checkbox"[^>]*disabled=""/g).length, 1)
  assert.match(html, /geschützt/)
  assert.match(html.match(/<button[^>]*type="submit"[^>]*>/)[0], /disabled=""/)
  assert.doesNotMatch(show(RenamePanel, { ...props, canWrite: false }), /<form/)
})

test('Vorschau: jedes Problem sperrt das Umbenennen und nennt den Grund', () => {
  const item = (from, to, status) => ({ path: '/srv/a/' + from, from, to, folder: false, status })
  const apply = (html) => html.match(/<button[^>]*>(?:(?!<\/button>).)*umbenennen/)[0]
  const good = show(PreviewTable, { data: { items: [item('a', 'b', 'ok'), item('c', 'c', 'same')], changes: 1, problems: 0, token: 't' }, busy: false, onApply: none })
  assert.match(good, /1 Name ändert sich/)
  assert.doesNotMatch(apply(good), /disabled=""/)
  const bad = show(PreviewTable, { data: { items: [item('a', 'b', 'ok'), item('d', 'b', 'conflict'), item('e', '', 'invalid')], changes: 1, problems: 2, token: 't' }, busy: false, onApply: none })
  assert.match(bad, /2 Probleme/)
  assert.match(bad, /Name schon vergeben[\s\S]*Name nicht erlaubt/)
  assert.match(apply(bad), /disabled=""/)
  assert.match(apply(show(PreviewTable, { data: { items: [item('c', 'c', 'same')], changes: 0, problems: 0, token: 't' }, busy: false, onApply: none })), /disabled=""/)
})
