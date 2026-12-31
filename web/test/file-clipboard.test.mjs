// Zwischenablage von „Dateien“: was sich kopieren lässt und welche Taste was tut.
// Bedient wird sie in files-motion.test.mjs, Kopieraufträge prüft file-copy.test.mjs.
import assert from 'node:assert/strict'
import { test } from 'node:test'

const { canCopy, clipKey } = await import('../src/lib/fileClipboard.ts')

const entry = (kind, extra) => ({ kind, link: false, protected: false, ...extra })
const press = (key, extra) => clipKey({ key, ctrlKey: false, metaKey: false, altKey: false, shiftKey: false, defaultPrevented: false, target: null, ...extra })
const inside = (hit) => ({ closest: (selector) => (selector.includes(hit) ? {} : null) })

test('Kopierbar ist, was der Server annimmt', () => {
  assert.equal(canCopy(entry('file')), true)
  assert.equal(canCopy(entry('dir')), true)
  assert.equal(canCopy(entry('file', { protected: true })), true)
  assert.equal(canCopy(entry('dir', { protected: true })), false)
  assert.equal(canCopy(entry('file', { link: true })), false)
  assert.equal(canCopy(entry('dir', { link: true })), false)
  assert.equal(canCopy(entry('other')), false)
})

test('Strg und Cmd wirken gleich, andere Kombinationen bleiben beim Browser', () => {
  for (const mod of [{ ctrlKey: true }, { metaKey: true }]) {
    assert.deepEqual(['a', 'c', 'v', 'C', 'x', 'k'].map((key) => press(key, mod)), ['all', 'copy', 'paste', 'copy', undefined, undefined])
    assert.equal(press('c', { ...mod, shiftKey: true }), undefined)
    assert.equal(press('v', { ...mod, altKey: true }), undefined)
    assert.equal(press('v', { ...mod, defaultPrevented: true }), undefined)
  }
  assert.equal(press('Escape'), 'clear')
  assert.equal(press('Escape', { defaultPrevented: true }), undefined)
  assert.equal(press('c'), undefined)
})

test('Texteingaben behalten ihre Tasten, ein Kästchen nicht', () => {
  for (const field of ['textarea', 'select', '[contenteditable', 'input:not([type="checkbox"])']) {
    assert.equal(press('a', { ctrlKey: true, target: inside(field) }), undefined, field)
    assert.equal(press('Escape', { target: inside(field) }), undefined, field)
  }
  assert.equal(press('a', { ctrlKey: true, target: { closest: () => null } }), 'all')
})
