// Zwischenablage von „Dateien“: was sich kopieren lässt, welche Taste was tut und
// wie mehrere Einträge nacheinander kopiert werden. Bedient wird sie in files-motion.test.mjs.
import assert from 'node:assert/strict'
import { registerHooks } from 'node:module'
import { test } from 'node:test'

registerHooks({ resolve: (name, context, next) => next(name === './fileRoots' ? './fileRoots.ts' : name, context) })
const { canCopy, clipKey, pasteAll } = await import('../src/lib/fileClipboard.ts')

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

const run = async (paths, dest, copy, ended = () => false) => {
  const steps = []
  return { steps, result: await pasteAll(paths, dest, copy, { step: (done) => steps.push(done), ended }) }
}

test('Kopiert wird nacheinander, Fehler halten den Rest nicht auf', async () => {
  let open = 0
  const asked = []
  const { steps, result } = await run(['/a/eins.txt', '/a/zwei.txt', '/a/drei'], '/b', async (path, dest) => {
    assert.equal(++open, 1, 'nie zwei zugleich')
    await new Promise((done) => setTimeout(done))
    open--
    asked.push([path, dest])
    if (path.endsWith('zwei.txt')) throw Object.assign(new Error('voll'), { status: 409 })
    return path === '/a/drei' ? '/b/drei (2)' : '/b/eins.txt'
  })
  assert.deepEqual(asked, [['/a/eins.txt', '/b'], ['/a/zwei.txt', '/b'], ['/a/drei', '/b']])
  assert.deepEqual(steps, [0, 1, 2])
  assert.deepEqual(result.made, ['/b/eins.txt', '/b/drei (2)'])
  assert.deepEqual(result.renamed, ['drei (2)'])
  assert.deepEqual(result.failed.map(({ path, error }) => [path, error.message]), [['/a/zwei.txt', 'voll']])
  assert.deepEqual(result.left, [])
})

test('Ein Ordner kommt nicht in sich selbst, ein ähnlicher Name schon', async () => {
  const asked = []
  const { result } = await run(['/a/Fotos', '/a/Fotos 2', '/a/Fotos/Urlaub'], '/a/Fotos/Urlaub', async (path) => (asked.push(path), path))
  assert.deepEqual(asked, ['/a/Fotos 2'])
  assert.deepEqual(result.failed, [{ path: '/a/Fotos' }, { path: '/a/Fotos/Urlaub' }])
})

test('Ohne Verbindung oder Anmeldung wird der Rest nicht mehr versucht', async () => {
  for (const status of [0, 401]) {
    const { steps, result } = await run(['/a/1', '/a/2', '/a/3'], '/b', async () => {
      throw Object.assign(new Error('weg'), { status })
    })
    assert.deepEqual(steps, [0])
    assert.deepEqual(result.left, ['/a/2', '/a/3'])
  }
  let over = false
  const { result } = await run(['/a/1', '/a/2'], '/b', async (path) => ((over = true), path), () => over)
  assert.deepEqual([result.made, result.left], [['/a/1'], ['/a/2']])
})
