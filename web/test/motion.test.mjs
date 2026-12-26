import assert from 'node:assert/strict'
import { test } from 'node:test'
import { getEventListeners } from 'node:events'
import { playMotion } from '../src/lib/motion.ts'
import { registerComponents } from './components.mjs'

function stage(t) {
  const preference = new EventTarget()
  const win = { matchMedia: () => preference }
  const doc = { defaultView: win, hidden: false }
  const animation = new EventTarget()
  animation.cancel = t.mock.fn(() => animation.dispatchEvent(new Event('cancel')))
  const el = { ownerDocument: doc, animate: t.mock.fn(() => animation) }
  const start = () => playMotion(el, 'ora-open', [{ opacity: 0 }, { opacity: 1 }], 300)
  return { preference, doc, animation, el, start }
}

test('Bewegung bleibt optional, auch bei älteren Browsern und ausgeblendeter Seite', t => {
  const { preference, doc, el, start } = stage(t)
  preference.matches = true
  start()
  preference.matches = false
  doc.hidden = true
  start()
  assert.equal(el.animate.mock.callCount(), 0)
  doc.hidden = false
  delete el.animate
  assert.doesNotThrow(start)
})

test('Der Schreibtisch zeigt Messwerte auch ohne Web Animations API', async () => {
  registerComponents()
  const { play } = await import('../src/components/Pulse.tsx')
  assert.equal(play({}, [], 480, 'linear'), undefined)
})

test('Weniger Bewegung während eines Übergangs stoppt ihn sofort', t => {
  const { preference, animation, start } = stage(t)
  start()
  preference.matches = true
  preference.dispatchEvent(new Event('change'))
  assert.equal(animation.cancel.mock.callCount(), 1)
  assert.equal(getEventListeners(preference, 'change').length, 0)
})

test('Wechsel und reguläres Ende hinterlassen keine Listener', t => {
  const { preference, animation, start } = stage(t)
  const stop = start()
  assert.equal(getEventListeners(preference, 'change').length, 1)
  stop()
  assert.equal(getEventListeners(preference, 'change').length, 0)
  start()
  animation.dispatchEvent(new Event('finish'))
  assert.equal(getEventListeners(preference, 'change').length, 0)
})
