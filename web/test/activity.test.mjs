import test from 'node:test'
import assert from 'node:assert/strict'
import { grouped, seenKey, targetFor, transferStatus, uploadChannel } from '../src/lib/activity.ts'

test('Lesestatus und Warteschlange bleiben beim jeweiligen Konto', () => {
  assert.notEqual(seenKey(1, 'user'), seenKey(2, 'user'))
  assert.notEqual(seenKey(1, 'user'), seenKey(1, 'User'))
  const a = uploadChannel(), b = uploadChannel()
  const snapshots = []
  const leave = a.subscribe(() => snapshots.push(a.read()))
  a.publish('active')
  a.publish('active')
  leave()
  a.publish('')
  assert.deepEqual(snapshots, ['active'])
  assert.equal(b.read(), '')
})

test('Fortschritt zählt echte Bytes, Fehler und Pausen, keine abgebrochenen Dateien', () => {
  const part = (state, size, loaded = 0) => ({ state, file: { size }, loaded })
  assert.equal(transferStatus([part('canceled', 55)]), '')
  assert.equal(transferStatus([part('done', 10), part('uploading', 90, 20), part('canceled', 4)]), '1,2,30,0,0')
  assert.equal(transferStatus([part('paused', 0), part('error', 0)]), '0,2,0,1,1')
})

test('Meldungen nur nach Quelle, Stufe und Titel bündeln, Links bleiben intern', () => {
  const a = { id: 8, title: 'SMART', level: 'warning', source: 'disk' }
  const b = { ...a, id: 7, level: 'critical' }
  const c = { ...a, id: 6, source: 'backup' }
  const d = { ...a, id: 5 }
  assert.deepEqual(grouped([a,b,c,d]), [[a,d],[b],[c]])
  assert.equal(targetFor('app.backup'), '/backup')
  assert.equal(targetFor('https://example.invalid'), '/notifications')
  assert.equal(targetFor('pool.create'), '/storage')
})

test('Bekannte Warnungen führen zur passenden Einstellung, fremde Texte bleiben Daten', () => {
  assert.equal(targetFor('backup', 'Dateisynchronisation'), '/backup?tab=sync')
  assert.equal(targetFor('system', 'Raspberry Pi'), '/system?tab=diagnostics')
  assert.equal(targetFor('system', 'Unterbrechungsfreie Stromversorgung'), '/system?tab=energy')
  assert.equal(targetFor('system', 'Systemdienst ausgefallen'), '/system?tab=diagnostics')
  assert.equal(targetFor('system', 'https://example.invalid'), '/system')
  assert.equal(targetFor('unbekannt', 'Dateisynchronisation'), '/notifications')
})
