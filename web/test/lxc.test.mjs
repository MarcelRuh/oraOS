// Regeln der LXC-Oberfläche: Eingaben, Nutzlast an die API und Zustände.
import assert from 'node:assert/strict'
import { test } from 'node:test'
import { createElement as h } from 'react'
import { renderToStaticMarkup } from 'react-dom/server'
import { registerComponents } from './components.mjs'

registerComponents({
  '/api/client.ts': `export class ApiError extends Error {}; export const api = {}; export const errorText = (e) => e.message; export const enc = encodeURIComponent`,
  '/lib/prefs.tsx': `export const usePrefs = () => ({ lang: 'de', t: (de) => de }); export const useT = () => usePrefs().t`,
})
const x = await import('../src/pages/lxc/types.ts')
const { LxcForm } = await import('../src/pages/lxc/LxcForm.tsx')
const { LxcPanel } = await import('../src/pages/lxc/LxcPanel.tsx')
const t = (de) => de

const ct = (more = {}) => ({
  name: 'web', template: 'debian', running: false, state: 'Stopped', cpu: 0, ram: 0, cores: 2, memory: 1024, disk: 20, pool: 'tank',
  network: 'nat', ip: '10.77.70.20', address: '', auto: true, daily: false, snapshots: [], ...more,
})
const lan = (more = {}) => ({ network: 'lan:enp3s0', host: '192.168.178.254', prefix: 24, gateway: '192.168.178.1', ...more })
const list = (more = {}) => ({
  available: true, busy: false, pools: ['local', 'tank'], bridges: ['br0'], lans: [lan()], templates: [{ id: 'debian', label: 'Debian 13' }, { id: 'custom-basis', label: 'basis' }],
  containers: [ct()], backups: [], ...more,
})

test('Leere Go-Listen (null) werden zu leeren Listen', () => {
  const got = x.normalize({ available: false, busy: false, pools: null, bridges: null, lans: null, templates: null, containers: null, backups: null })
  for (const key of ['pools', 'bridges', 'lans', 'templates', 'containers', 'backups']) assert.deepEqual(got[key], [], key)
  const { lans: _, ...old } = list() // Dienst ohne dieses Feld
  assert.deepEqual(x.normalize(old).lans, [])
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
  // Zuerst fest eingetragen, dann nur gerade in Benutzung, dann die eigene Adresse
  assert.match(x.ipError('10.77.70.20', [ct()], t), /anderer Container: web/)
  assert.match(x.ipError('10.77.70.30', [ct({ ip: '', address: '10.77.70.30', running: true })], t), /anderer Container: web/)
  assert.equal(x.ipError('10.77.70.20', [ct({ address: '10.77.70.20' })], t, 'web'), '')
  assert.equal(x.ipError('', [ct({ ip: '', address: '' })], t), '') // leer heißt automatisch und ist nie vergeben
})

test('Das Formular gleicht Adressen über alle Netze ab', () => {
  const guests = [ct({ name: 'auto', ip: '', address: '10.77.70.31' }), ct({ name: 'bridge', network: 'br0', ip: '', address: '10.77.70.32' }), ct({ name: 'home', network: 'lan:enp3s0', ip: '192.168.178.250' })]
  const all = list({ containers: guests })
  const nat = { ...x.newForm(all), name: 'neu', ip: '10.77.70.31' }
  assert.match(x.formErrors(nat, all, t).ip, /auto/)
  assert.match(x.formErrors({ ...nat, ip: '10.77.70.32' }, all, t).ip, /bridge/)
  assert.equal(x.formErrors({ ...nat, ip: '10.77.70.33' }, all, t).ip, undefined)
  assert.match(x.formErrors({ ...nat, network: 'lan:enp3s0', ip: '192.168.178.250' }, all, t).ip, /home/)
  assert.equal(x.formErrors({ ...x.editForm(guests[0]), ip: '10.77.70.31' }, all, t, guests[0]).ip, undefined)
  assert.match(x.formErrors({ ...x.editForm(guests[0]), ip: '10.77.70.32' }, all, t, guests[0]).ip, /bridge/)
})

test('Vom Dienst abgelehnte Adresse steht am Feld, bis sie geändert ist', () => {
  const failure = (body, code = 'ip') => ({ body, owner: x.ownerOf(body), code, text: 'belegt' })
  const form = { ...x.newForm(list()), name: 'neu', network: 'lan:enp3s0', ip: '192.168.178.50' }
  const created = failure(x.formBody(form, false))
  assert.equal(x.ipRejected(form, created), 'belegt')
  assert.equal(x.ipRejected({ ...form, name: 'neu-2', cores: '4' }, created), 'belegt') // andere Felder ändern nichts an der Adresse
  assert.equal(x.ipRejected({ ...form, ip: '192.168.178.51' }, created), '')
  assert.equal(x.ipRejected(x.withNetwork(form, 'nat'), created), '')
  assert.equal(x.ipRejected(form, failure(x.formBody(form, false), 'busy')), '')
  assert.equal(x.ipRejected(form, null), '')
  assert.deepEqual(x.formErrors(form, list(), t), {}) // erneut speichern bleibt möglich

  const home = ct({ name: 'home', network: 'lan:enp3s0', ip: '192.168.178.50' })
  const edit = x.editForm(home)
  for (const action of ['start', 'restart']) assert.equal(x.ipRejected(edit, failure({ action, name: 'home' }), home), 'belegt', action)
  assert.equal(x.ipRejected({ ...edit, ip: '192.168.178.51' }, failure({ action: 'start', name: 'home' }), home), '')
  assert.equal(x.ipRejected(edit, failure(x.formBody(edit, true)), home), 'belegt')
  assert.equal(x.ipRejected(edit, failure({ action: 'start', name: 'web' }), home), '') // Fehler eines anderen Containers
  assert.equal(x.ipRejected(edit, created, home), '')
  assert.equal(x.ipRejected(form, failure({ action: 'start', name: 'home' })), '')
})

test('Feste IP im Heimnetz passt ins Subnetz und ist frei', () => {
  const guests = [ct(), ct({ name: 'mail', network: 'lan:enp3s0', ip: '192.168.178.250' }), ct({ name: 'dhcp', network: 'br0', ip: '', address: '192.168.178.40' })]
  const all = list({ containers: guests })
  const err = (ip, l = lan(), name) => x.lanIpError(ip, l, all, t, name)
  for (const good of ['192.168.178.253', '192.168.178.2']) assert.equal(err(good), '', good)
  assert.match(err(''), /Bitte eine feste Adresse/)
  for (const bad of ['192.168.178.253/24', '192.168.178', '192.168.178.256', '192.168.178.053', '192.168.178.2.1', 'fe80::1', 'abc', '-1.2.3.4', '1e2.1.1.1']) assert.match(err(bad), /nur eine IPv4-Adresse/, bad)
  for (const bad of ['192.168.179.5', '10.77.70.20', '192.168.178.0', '192.168.178.255']) assert.match(err(bad), /192\.168\.178\.1 und 192\.168\.178\.254/, bad)
  assert.match(err('192.168.178.254'), /dieses Gerät/)
  assert.match(err('192.168.178.1'), /Router/)
  assert.equal(err('192.168.178.1', lan({ gateway: undefined })), err('192.168.178.1')) // Router der Liste zählt für jede Karte
  assert.match(err('192.168.178.250'), /anderer Container/)
  assert.match(err('192.168.178.40'), /anderer Container/)
  assert.equal(err('192.168.178.250', lan(), 'mail'), '') // die eigene Adresse bleibt erlaubt
  const wlan = lan({ network: 'lan:wlp2s0', host: '192.168.178.60' })
  assert.match(x.lanIpError('192.168.178.60', lan(), { ...all, lans: [lan(), wlan] }, t), /dieses Gerät/)
})

test('Adressbereich stimmt auch bei anderen Netzgrößen', () => {
  const range = (host, prefix) => Object.values(x.lanRange(lan({ host, prefix }))).join(' ')
  assert.equal(range('192.168.178.254', 24), '192.168.178.1 192.168.178.254')
  assert.equal(range('192.168.10.77', 26), '192.168.10.65 192.168.10.126')
  assert.equal(range('172.16.5.9', 20), '172.16.0.1 172.16.15.254')
  assert.equal(range('10.1.2.3', 8), '10.0.0.1 10.255.255.254')
  assert.equal(range('192.168.1.5', 31), '192.168.1.4 192.168.1.5')
  // In großen Netzen sind .0 und .255 mittendrin normale Adressen.
  assert.equal(x.lanIpError('172.16.3.0', lan({ host: '172.16.5.9', prefix: 20 }), list({ lans: [] }), t), '')
})

test('Heimnetz mit fester IP: Pflichtfeld, Nutzlast und Netzwechsel', () => {
  const form = { ...x.newForm(list()), name: 'neu' }
  assert.equal(form.network, 'nat')
  const home = x.withNetwork({ ...form, ip: '10.77.70.9' }, 'lan:enp3s0')
  assert.equal(home.ip, '')
  assert.ok(x.formErrors(home, list(), t).ip)
  const ready = { ...home, ip: '192.168.178.253' }
  assert.deepEqual(x.formErrors(ready, list(), t), {})
  const { network, ip } = x.formBody(ready, false)
  assert.deepEqual({ network, ip }, { network: 'lan:enp3s0', ip: '192.168.178.253' })
  for (const other of ['nat', 'br0', 'lan:wlp2s0']) assert.equal(x.withNetwork(ready, other).ip, '', other)

  const guest = ct({ network: 'lan:enp3s0', ip: '192.168.178.253' })
  const all = list({ containers: [guest] })
  const edit = x.editForm(guest)
  assert.deepEqual(x.formErrors(edit, all, t, guest), {})
  assert.equal(x.formBody(edit, true).ip, '192.168.178.253')
  const away = x.withNetwork(edit, 'nat', guest)
  assert.equal(away.ip, '')
  assert.deepEqual(x.formErrors(away, all, t, guest), {})
  assert.equal(x.withNetwork(away, 'lan:enp3s0', guest).ip, '192.168.178.253')
  assert.deepEqual(Object.keys(x.formErrors(edit, { ...all, lans: [] }, t, guest)), ['network'])
})

test('Netzwerke heißen überall gleich', () => {
  assert.equal(x.networkLabel('nat', t), 'Privates Netz')
  assert.equal(x.networkLabel('br0', t), 'Heimnetz über br0')
  assert.equal(x.networkLabel('lan:enp3s0', t), 'Heimnetz · feste IP (enp3s0)')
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

const SSD = 'single:1b2c'
const withDisk = (more = {}) => list({ pools: ['local', SSD, 'tank'], singleDisk: { id: SSD, name: 'Medien', freeBytes: 500 * 1024 ** 3 }, ...more })
const lxc = (l) => ({ list: l, error: '', loading: false, busy: false, op: null, failure: null, notice: '', progress: '', reload: async () => {}, dismiss: () => {}, run: async () => null })
const show = (component, props) => renderToStaticMarkup(h(component, props)).replace(/[\u00a0\u202f]/g, ' ')
const formOf = (l, c) => show(LxcForm, { ct: c, list: l, lxc: lxc(l), open: true, onClose: () => {}, onDone: () => {} })
const panel = (l) => show(LxcPanel, { lxc: lxc(l), onTerminal: () => {} })

test('Die Einzelfestplatte gilt wie die Systemplatte ohne Größengrenze', () => {
  const all = withDisk()
  const form = { ...x.newForm(all), name: 'neu', pool: SSD, disk: '1' }
  assert.deepEqual(x.formErrors(form, all, t), {})
  const body = x.formBody(form, false)
  assert.equal(body.pool, SSD)
  assert.equal(body.disk, 0)
  const edit = x.formBody(x.editForm(ct({ pool: SSD, disk: 0 })), true)
  assert.equal(edit.disk, 0)
  assert.ok(!('pool' in edit))
})

test('Eine fehlende Einzelfestplatte bleibt gewählt und wird gemeldet', () => {
  for (const gone of [list(), withDisk({ pools: ['local', 'single:9f9f'], singleDisk: { id: 'single:9f9f', name: 'Andere', freeBytes: 1 } })]) {
    const form = { ...x.newForm(gone), name: 'neu', pool: SSD }
    assert.match(x.formErrors(form, gone, t).pool, /nicht verfügbar/)
    assert.equal(x.formBody(form, false).pool, SSD)
    assert.equal(x.poolLabel(SSD, gone, t), 'Einzelfestplatte (nicht verfügbar)')
    assert.equal(x.poolMissing(SSD, gone), true)
    assert.equal(x.poolMissing('local', gone), false)
    // Bearbeiten ändert den Speicherort nicht und hängt deshalb nicht an ihm.
    assert.deepEqual(x.formErrors(x.editForm(ct({ pool: SSD, disk: 0 })), gone, t, ct({ pool: SSD, disk: 0 })), {})
  }
})

test('Speicherorte heißen in Formular und Übersicht verständlich', () => {
  const en = (_, text) => text
  const all = withDisk({ containers: [ct({ pool: SSD, disk: 0 })] })
  assert.equal(x.poolLabel('local', all, t), 'Systemplatte')
  assert.equal(x.poolLabel('tank', all, t), 'tank')
  assert.equal(x.poolLabel(SSD, all, en), 'Single drive “Medien”')
  assert.match(formOf(all), /<option value="local" selected="">Systemplatte<\/option><option value="single:1b2c">Einzelfestplatte „Medien“<\/option><option value="tank">tank<\/option>/)

  // Ist sie der erste Speicherort, stehen freier Platz und keine Größe da.
  const first = formOf(withDisk({ pools: [SSD, 'tank'] }))
  assert.match(first, /\d GB frei\. Hier gibt es keine Größengrenze/)
  assert.doesNotMatch(first, /Speicherplatz \(GiB\)/)
  assert.doesNotMatch(formOf(all, all.containers[0]), /Speicherplatz \(GiB\)|Speicherort/)
  assert.match(formOf(list(), ct()), /Speicherplatz \(GiB\)/)

  assert.match(panel(all), /Einzelfestplatte „Medien“/)
  assert.doesNotMatch(panel(all), /nicht verfügbar|single:/)
  const gone = panel(list({ containers: all.containers }))
  assert.match(gone, /Einzelfestplatte \(nicht verfügbar\)/)
  assert.doesNotMatch(gone, /single:/)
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
