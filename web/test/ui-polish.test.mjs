// Gemeinsamer Feinschliff: Felder melden Hinweis und Fehler selbst, Karten kosten keine
// Unschärfe, und mehr Kontrast oder weniger Transparenz aus dem System kommen an.
import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import { test } from 'node:test'
import { registerComponents } from './components.mjs'

registerComponents({ '/lib/prefs.tsx': 'export const useT = () => (de) => de; export const usePrefs = () => ({ lang: "de", t: (de) => de })' })
const { createElement: h } = await import('react')
const { renderToStaticMarkup } = await import('react-dom/server')
const { Details, Field, IconButton, Input, Select, TextArea, TextField } = await import('../src/components/ui.tsx')
const css = readFileSync(new URL('../src/index.css', import.meta.url), 'utf8')
const html = (...args) => renderToStaticMarkup(h(...args))
const tag = (markup, name) => markup.match(new RegExp(`<${name}\\b[^>]*>`))[0]

// block liest einen Abschnitt samt verschachtelter Klammern.
function block(head) {
  const from = css.indexOf(head)
  assert.ok(from >= 0, `${head} fehlt`)
  let depth = 0
  for (let i = css.indexOf('{', from); i < css.length; i++) {
    if (css[i] === '{') depth++
    if (css[i] === '}' && --depth === 0) return css.slice(from, i + 1)
  }
  assert.fail(`${head} ist nicht geschlossen`)
}

test('Eingabe, Auswahl und Textfeld nennen Hinweis oder Fehler ihres Felds', () => {
  for (const [part, name] of [[Input, 'input'], [Select, 'select'], [TextArea, 'textarea']]) {
    const hint = tag(html(Field, { label: 'Ordner', hint: 'Tipp', htmlFor: 'x' }, h(part, { id: 'x' })), name)
    assert.match(hint, /aria-describedby="x-hint"/, name)
    assert.doesNotMatch(hint, /aria-invalid=/, name)
    const error = tag(html(Field, { label: 'Ordner', hint: 'Tipp', error: 'Fehlt', htmlFor: 'x' }, h(part, { id: 'x' })), name)
    assert.match(error, /aria-describedby="x-error"/, name)
    assert.match(error, /aria-invalid="true"/, name)
  }
})

test('Fremde Felder im selben Block und eigene Angaben bleiben unberührt', () => {
  assert.doesNotMatch(tag(html(Field, { label: 'A', error: 'Fehlt', htmlFor: 'x' }, h(Input, { id: 'y' })), 'input'), / aria-[a-z]+=/)
  assert.doesNotMatch(tag(html(Field, { label: 'A', error: 'Fehlt' }, h(Input, {})), 'input'), / aria-[a-z]+=/)
  assert.doesNotMatch(tag(html(Field, { label: 'A', htmlFor: 'x' }, h(Input, { id: 'x' })), 'input'), / aria-[a-z]+=/)
  assert.match(tag(html(Field, { label: 'A', hint: 'Tipp', htmlFor: 'x' }, h(Input, { id: 'x', 'aria-describedby': 'eigen' })), 'input'), /aria-describedby="eigen"/)
  assert.match(tag(html(TextField, { id: 'z', label: 'A', error: 'Fehlt', 'aria-describedby': 'eigen' }), 'input'), /aria-describedby="eigen z-error"/)
})

test('Aufklappbereiche haben auf Touch-Geräten eine ausreichend hohe Zeile und reagieren sichtbar', () => {
  const summary = tag(html(Details, { summary: 'Mehr' }, 'Text'), 'summary')
  for (const name of ['min-h-11', 'hover:text-stone-900', 'dark:hover:text-white']) assert.ok(summary.includes(name), name)
  assert.ok(tag(html(IconButton, { icon: 'x', label: 'Zu', disabled: true }), 'button').includes('disabled:cursor-not-allowed'))
})

test('Karten sind deckend und rechnen keine Unschärfe', () => {
  const panel = block('@utility ora-panel')
  assert.doesNotMatch(panel, /backdrop-filter/)
  for (const [, color] of panel.matchAll(/background-color: ([^;]+);/g)) assert.doesNotMatch(color, /\//, color)
})

test('Fokus: eine Linie je Farbschema, ohne Schatten der Elemente zu ersetzen', () => {
  const focus = block('  :focus-visible {')
  assert.match(focus, /outline: 2px solid var\(--focus-ring\)/)
  assert.doesNotMatch(focus, /box-shadow/)
  assert.match(css, /--focus-ring: var\(--color-brand-600\)/)
  assert.match(css, /--focus-ring: var\(--color-brand-400\)/)
})

test('Systemwünsche nach mehr Kontrast und weniger Transparenz werden beachtet', () => {
  assert.match(block('@media (prefers-contrast: more)'), /ora-panel/)
  const solid = block('@media (prefers-reduced-transparency: reduce)')
  assert.match(solid, /glass/)
  assert.match(solid, /backdrop-filter: none/)
})
