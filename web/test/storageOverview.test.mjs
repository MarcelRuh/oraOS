import assert from 'node:assert/strict'
import test from 'node:test'
import { poolLayoutLabel, storageTotal } from '../src/lib/storageOverview.ts'

const pool = { health: 'ONLINE', sizeBytes: 1200, freeBytes: 900, usableBytes: 800, usableFreeBytes: 600 }

test('Für Daten zählt der nutzbare Platz, auch bei vollen und eingeschränkten Pools', () => {
  assert.deepEqual(storageTotal([pool, { ...pool, health: 'DEGRADED', usableFreeBytes: 0 }]),
    { size: 1600, free: 600, used: 1000, omitted: 0 })
})

test('Unklare Kapazität und ausgefallene Pools erhöhen den verfügbaren Platz nicht', () => {
  for (const change of [{ health: 'UNAVAIL' }, { health: 'OFFLINE' }, { usableBytes: 0 }, { usableFreeBytes: undefined }, { usableFreeBytes: 801 }]) {
    assert.deepEqual(storageTotal([pool, { ...pool, ...change }]), { size: 800, free: 600, used: 200, omitted: 1 })
  }
  assert.deepEqual(storageTotal([]), { size: 0, free: 0, used: 0, omitted: 0 })
})

test('Aufbau für Einzelplatten, Spiegel, RAID-Z und importierte Verbünde', () => {
  const name = (...vdevs) => poolLayoutLabel(vdevs, (de) => de)
  const disk = { type: 'disk', name: 'sda' }
  const mirror = { type: 'mirror', name: 'mirror-0' }
  const rz = { type: 'raidz', name: 'raidz2-0' }
  assert.equal(name(disk), 'Einzelplatte')
  assert.equal(name(disk, disk), 'Stripe')
  assert.equal(name(mirror), 'RAID 1')
  assert.equal(name(mirror, mirror), 'Spiegelverbund')
  assert.equal(name(rz), 'RAID-Z2')
  assert.equal(name(rz, { type: 'raidz', name: 'raidz2-1' }), '2 × RAID-Z2')
  assert.equal(name(mirror, rz), 'Gemischt')
  assert.equal(name(), 'ZFS')
})
