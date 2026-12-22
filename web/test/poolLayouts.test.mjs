import assert from 'node:assert/strict'
import test from 'node:test'
import { poolCapacity, poolLayouts } from '../src/lib/poolLayouts.ts'

const mirror = (...disks) => ({ kind: 'mirror', diskCount: disks.length, vdevs: [{ kind: 'mirror', disks }] })

test('4 + 4 + 3 TB: Empfehlung und Dreifachspiegel bleiben getrennte Optionen', () => {
  const selected = ['a', 'b', 'c']
  const recommended = { ...mirror('a', 'b'), unused: ['c'], reason: 'Zwei passende Platten' }
  const choices = poolLayouts({ recommended, options: [mirror(...selected)] }, selected)
  assert.deepEqual(choices.map((o) => o.disks), [['a', 'b'], selected])
  assert.equal(choices[0].layout, recommended)
})

test('Spiegelpaare mit einer freien Platte sind auch ohne passende Vollbelegung wählbar', () => {
  const recommended = {
    kind: 'pairs', diskCount: 4, unused: ['c'],
    vdevs: [mirror('a', 'd').vdevs[0], mirror('e', 'b').vdevs[0]],
  }
  const [first] = poolLayouts({ recommended, options: [] }, ['a', 'b', 'c', 'd', 'e'])
  assert.deepEqual(first.disks, ['a', 'd', 'e', 'b'])
})

test('Bei vollständiger Belegung erscheint die Empfehlung nur einmal', () => {
  const choices = poolLayouts({ recommended: mirror('b', 'a'), options: [mirror('a', 'b')] }, ['a', 'b'])
  assert.equal(choices.length, 1)
})

test('Unbekannte, doppelte oder fehlende Platten sperren die Vorschau', () => {
  for (const recommended of [mirror('a', 'x'), mirror('a', 'a'), mirror('b'), { ...mirror('a', 'b'), diskCount: 1 }]) {
    assert.equal(poolLayouts({ recommended, options: [] }, ['a', 'b']), null)
  }
})

const inventory = (...sizes) => sizes.map((sizeBytes, i) => ({ byId: String(i), sizeBytes }))

test('Kapazität je Spiegelpaar, mit Verschnitt und einer unbeteiligten Platte', () => {
  const layout = {
    vdevs: [mirror('0', '1').vdevs[0], mirror('2', '3').vdevs[0]],
    usableBytes: 576, unused: ['4'],
  }
  assert.deepEqual(poolCapacity(layout, inventory(500, 400, 200, 200, 100)), {
    total: 1300, usable: 576, redundancy: 600, unused: 100, reserve: 24,
  })
})

test('Kapazitätsanteile für Einzelplatte, Dreifachspiegel und RAID-Z', () => {
  for (const [kind, sizes, usable, redundancy, unused, reserve] of [
    ['single', [100], 96, 0, 0, 4],
    ['mirror', [400, 400, 300], 288, 600, 200, 12],
    ['raidz1', [400, 400, 300], 570, 300, 200, 30],
    ['raidz2', [400, 400, 300, 300], 570, 600, 200, 30],
  ]) {
    const disks = inventory(...sizes)
    const layout = { vdevs: [{ kind, disks: disks.map(d => d.byId) }], usableBytes: usable }
    assert.deepEqual(poolCapacity(layout, disks), {
      total: sizes.reduce((a, b) => a + b), usable, redundancy, unused, reserve,
    }, kind)
    assert.equal(poolCapacity(layout, disks.slice(1)), null)
  }
})
