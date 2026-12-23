// Regeln der LXC-Oberfläche: Eingaben, Nutzlast an die API und Zustände.
import assert from 'node:assert/strict'
import { registerHooks } from 'node:module'
import { test } from 'node:test'

registerHooks({ resolve: (name, context, next) => next(name.startsWith('.') && context.parentURL?.endsWith('.ts') ? `${name}.ts` : name, context) })
const x = await import('../src/pages/lxc/types.ts')
const t = (de) => de

const ct = (more = {}) => ({
  name: 'web', template: 'debian', running: false, state: 'Stopped', cpu: 0, ram: 0, cores: 2, memory: 1024, disk: 20, pool: 'tank',
  network: 'nat', ip: '10.77.70.20', address: '', auto: true, daily: false, snapshots: [], ...more,
})
const list = (more = {}) => ({
  available: true, busy: false, pools: ['local', 'tank'], bridges: ['br0'], templates: [{ id: 'debian', label: 'Debian 13' }, { id: 'custom-basis', label: 'basis' }],
  containers: [ct()], backups: [], ...more,
})

test('Leere Go-Listen (null) werden zu leeren Listen', () => {
  const got = x.normalize({ available: false, busy: false, pools: null, bridges: null, templates: null, containers: null, backups: null })
  for (const key of ['pools', 'bridges', 'templates', 'containers', 'backups']) assert.deepEqual(got[key], [], key)
  assert.deepEqual(x.normalize(list({ containers: [ct({ snapshots: null })] })).containers[0].snapshots, [])
})

test('Containernamen folgen der Regel des Dienstes', () => {
  for (const good of ['ab', 'web-1', 'a'.repeat(40)]) assert.equal(x.nameError(good, [], t), '', good)
  for (const bad of ['', 'a', '1web', 'Web', 'web-', '-web', 'we b', 'wéb', 'a'.repeat(41), '../etc']) assert.notEqual(x.nameError(bad, [], t), '', bad)
  assert.notEqual(x.nameError('web', ['web'], t), '')
})

test('Feste Adressen liegen im privaten Netz und sind frei', () => {
  for (const good of ['', '10.77.70.2', '10.77.70.254']) assert.equal(x.ipError(good, [], t), '', good)
  for (const bad of ['10.77.70.1', '10.77.70.255', '10.77.71.5', '10.77.70.02', '10.77.70', 'abc']) assert.notEqual(x.ipError(bad, [], t), '', bad)
  assert.notEqual(x.ipError('10.77.70.20', ['10.77.70.20'], t), '')
})

test('Ein neuer Container prüft Grenzen und schickt nur, was gilt', () => {
  const form = { ...x.newForm(list()), name: 'neu' }
  assert.deepEqual(x.formErrors(form, list(), t), {})
  assert.ok(x.formErrors({ ...form, cores: '65' }, list(), t).cores)
  assert.ok(x.formErrors({ ...form, memory: '127' }, list(), t).memory)
  assert.ok(x.formErrors({ ...form, memory: '512.5' }, list(), t).memory)
  assert.ok(x.formErrors({ ...form, pool: 'tank', disk: '1' }, list(), t).disk)
  assert.equal(x.formErrors({ ...form, pool: 'local', disk: '1' }, list(), t).disk, undefined)

  const local = x.formBody({ ...form, pool: 'local', disk: '50' }, false)
  assert.equal(local.disk, 0)
  assert.equal(local.action, 'create')
  assert.equal(x.formBody({ ...form, network: 'br0', ip: '10.77.70.9' }, false).ip, '')
})

test('Bearbeiten behält Vorlage und Speicherort und verkleinert nie', () => {
  const form = x.editForm(ct())
  assert.deepEqual(x.formErrors(form, list(), t, ct()), {})
  assert.ok(x.formErrors({ ...form, disk: '19' }, list(), t, ct()).disk)
  const body = x.formBody({ ...form, disk: '30' }, true)
  assert.equal(body.action, 'edit')
  assert.equal(body.disk, 30)
  assert.ok(!('template' in body) && !('pool' in body))
})

test('Freie Namen bleiben gültig und eindeutig', () => {
  assert.equal(x.freeName('web', []), 'web')
  const taken = ['web']
  for (let i = 0; i < 12; i++) {
    const name = x.freeName('web', taken)
    assert.equal(x.nameError(name, taken, t), '', name)
    taken.push(name)
  }
  const long = 'a'.repeat(40)
  assert.equal(x.nameError(x.freeName(long, [long]), [long], t), '')
})

test('Zustände und Zuordnung von Fehlern', () => {
  assert.equal(x.stateView(ct({ running: true, state: 'Running' }), t).tone, 'ok')
  assert.equal(x.stateView(ct(), t).moving, false)
  assert.equal(x.ownerOf({ action: 'start', name: 'web' }), 'web')
  for (const action of ['create', 'restore', 'delete-template', 'delete-backup']) assert.equal(x.ownerOf({ action, name: 'web' }), null, action)
})

test('Die eigene Container-Bridge zählt nicht zum Netzwerkverkehr des Geräts', async () => {
  const { nics } = await import('../src/lib/liveStats.ts')
  const names = nics({ net: ['eno1', 'br0', 'oraosbr0', 'veth12ab', 'docker0'].map(name => ({ name })) }).map(n => n.name)
  assert.deepEqual(names, ['eno1', 'br0'])
})
