// Netzwerk: mehrere Karten gemeinsam einstellen. Nur Testdaten, kein echtes Netz.
import assert from 'node:assert/strict'
import { beforeEach, test } from 'node:test'
import { registerComponents } from './components.mjs'

registerComponents({
  '/lib/useApi.ts': 'export const useInterval = () => {}; export const useApi = (path) => ({ data: store.api[path], error: "", loading: false, reload: async () => {} })',
  '/lib/prefs.tsx': 'export const usePrefs = () => ({ lang: store.lang, t: (de, en) => (store.lang === "en" ? en : de) }); export const useT = () => usePrefs().t',
  '/lib/events.ts': 'export const useEvents = () => {}',
  '/pages/Domains.tsx': 'export const Domains = () => null',
  '/components/Screen.tsx': 'export const Logo = () => null; export const Wallpaper = () => null',
})
const store = { lang: 'de', api: {} }
Object.assign(globalThis, { store, location: { protocol: 'https:', hostname: '192.168.178.20', port: '', pathname: '/system' } })
const { createElement: h } = await import('react')
const { renderToStaticMarkup } = await import('react-dom/server')
const { startDraft, planNetwork, networkInput, pendingChanges, describeChange } = await import('../src/lib/networkSettings.ts')
const { NetworkTab } = await import('../src/pages/Network.tsx')

const de = (text) => text
const en = (_, text) => text
const nic = (name, more) => ({ name, mac: '02:00:00:00:00:01', up: true, mode: 'dhcp', addresses: [], dns: [], ...more })
const fixed = (name, address, gateway, dns = []) => nic(name, { mode: 'static', address, addresses: [address], gateway, dns })
const router = '192.168.178.1'
const view = (interfaces, more) => ({ supported: true, interfaces, gateway: router, gatewayIface: 'eth0', dns: [router, 'fd00::1'], window: 60, ...more })
const dhcp2 = () => view([nic('eth0', { addresses: ['fd00::20/64', '192.168.178.20/24'] }), nic('eth1', { addresses: ['192.168.178.21/24'] })])
const both = () => view([fixed('eth0', '192.168.178.254/24', router, [router]), fixed('eth1', '192.168.178.253/24')])
const main = (address, more) => ({ mode: 'static', address, gateway: router, dns: router, localOnly: false, ...more })
const local = (address, more) => main(address, { localOnly: true, ...more })
const errorsOf = (draft, v = dhcp2()) => planNetwork(v, { eth0: draft }, de).cards[0].errors

beforeEach(() => { store.lang = 'de'; store.api = {} })

test('Zwei Karten im selben Netz ergeben eine gemeinsame Anfrage', () => {
  const plan = planNetwork(dhcp2(), { eth0: main('192.168.178.254/24'), eth1: local('192.168.178.253/24') }, de)
  assert.equal(plan.ready, true)
  assert.equal(plan.problem, '')
  assert.deepEqual(networkInput(plan.changes), {
    iface: 'eth0', mode: 'static', address: '192.168.178.254/24', gateway: router, dns: [router],
    additional: [{ iface: 'eth1', mode: 'static', address: '192.168.178.253/24', localOnly: true }],
  })
})

test('Nur geänderte Karten werden gesendet, eine einzelne wie bisher ohne additional', () => {
  const plan = planNetwork(both(), { eth0: main('192.168.178.254/24'), eth1: local('192.168.178.252/24') }, de)
  assert.deepEqual(plan.cards.map((c) => c.changed), [false, true])
  assert.deepEqual(networkInput(plan.changes), { iface: 'eth1', mode: 'static', address: '192.168.178.252/24', localOnly: true })
  assert.deepEqual(networkInput(planNetwork(both(), { eth1: { ...local('192.168.178.253/24'), mode: 'dhcp' } }, de).changes), { iface: 'eth1', mode: 'dhcp' })
})

test('Ohne Eingabe gilt nichts als geändert, auch nicht bei fehlendem DNS in der Einstellung', () => {
  for (const v of [dhcp2(), both(), view([fixed('eth0', '192.168.178.254/24', router)])]) {
    const drafts = Object.fromEntries(v.interfaces.map((i) => [i.name, startDraft(v, {}, i)]))
    for (const d of [{}, drafts]) {
      const plan = planNetwork(v, d, de)
      assert.deepEqual([plan.changes, plan.problem, plan.ready], [[], '', false])
    }
  }
})

test('Vorbelegung: Hauptkarte mit Gateway und DNS, zusätzliche Karte nur lokal', () => {
  const v = dhcp2()
  assert.deepEqual(startDraft(v, {}, v.interfaces[0]), { mode: 'dhcp', address: '192.168.178.20/24', gateway: router, dns: router, localOnly: false })
  assert.equal(startDraft(v, {}, v.interfaces[1]).localOnly, true)
  // Einzige Karte und unbekannte Standardroute bleiben beim bisherigen Verhalten.
  assert.equal(startDraft(view([v.interfaces[1]]), {}, v.interfaces[1]).localOnly, false)
  assert.equal(startDraft({ ...v, gatewayIface: undefined }, {}, v.interfaces[1]).localOnly, false)
  // Standardroute über eine Bridge, die hier nicht als Karte erscheint.
  assert.equal(startDraft({ ...v, gatewayIface: 'br0' }, {}, v.interfaces[0]).localOnly, true)
})

test('Eingelesene feste Karten behalten ihre Rolle, ein fremdes Gateway wird nicht vorgeschlagen', () => {
  const v = view([fixed('eth0', '192.168.178.254/24', router, ['9.9.9.9']), fixed('eth1', '10.0.0.5/24')])
  const [a, b] = v.interfaces.map((i) => startDraft(v, {}, i))
  assert.deepEqual([a.localOnly, a.dns], [false, '9.9.9.9'])
  assert.deepEqual([b.localOnly, b.gateway], [true, ''])
})

test('Ist die Hauptkarte im Entwurf schon verlegt, wird die alte nur lokal vorbelegt', () => {
  const v = dhcp2()
  assert.equal(startDraft(v, { eth1: main('192.168.178.253/24') }, v.interfaces[0]).localOnly, true)
  // Bleibt die andere nur lokal, behält eth0 seine Rolle.
  assert.equal(startDraft(v, { eth1: local('192.168.178.253/24') }, v.interfaces[0]).localOnly, false)
})

test('Gleiche IPv4 auf zwei Karten ist gesperrt, Präfix egal', () => {
  const plan = planNetwork(dhcp2(), { eth0: main('192.168.178.254/24'), eth1: local('192.168.178.254/25') }, de)
  assert.equal(plan.ready, false)
  assert.match(plan.problem, /eth0.*eth1.*192\.168\.178\.254/)
  // Auch gegen die aktuelle Adresse einer Karte, die auf DHCP bleibt …
  assert.match(planNetwork(dhcp2(), { eth1: local('192.168.178.20/24') }, en).problem, /same address/)
  // … aber nicht gegen eine, die gerade frei wird.
  const v = both()
  assert.equal(planNetwork(v, { eth0: { ...main('192.168.178.254/24'), mode: 'dhcp' }, eth1: local('192.168.178.254/24') }, de).ready, true)
})

test('Adressen und Hauptkarte lassen sich in einem Schritt tauschen', () => {
  const addresses = planNetwork(both(), { eth0: main('192.168.178.253/24'), eth1: local('192.168.178.254/24') }, de)
  assert.deepEqual([addresses.ready, addresses.changes.length], [true, 2])
  const roles = planNetwork(both(), { eth0: local('192.168.178.254/24'), eth1: main('192.168.178.253/24') }, de)
  assert.deepEqual([roles.ready, roles.changes.map((c) => !!c.localOnly)], [true, [true, false]])
})

test('Zwei feste Gateways sind gesperrt und nennen beide Karten', () => {
  const plan = planNetwork(both(), { eth1: main('192.168.178.253/24') }, de)
  assert.equal(plan.ready, false)
  assert.match(plan.problem, /eth0, eth1/)
})

test('Ein Gateway darf keine eigene Adresse des Geräts sein', () => {
  assert.equal(planNetwork(dhcp2(), { eth0: main('192.168.178.254/24', { gateway: '192.168.178.254' }) }, de).ready, false)
  const plan = planNetwork(dhcp2(), { eth0: main('192.168.178.254/24', { gateway: '192.168.178.253' }), eth1: local('192.168.178.253/24') }, de)
  assert.equal(plan.ready, false)
  assert.match(plan.problem, /192\.168\.178\.253/)
})

test('Ungültige Eingaben werden je Karte gemeldet', () => {
  for (const bad of ['', '192.168.178.20', '192.168.178.300/24', '192.168.178.20/31', '192.168.178.20/7', '192.168.178.0/24', '192.168.178.255/24', '127.0.0.1/8', '169.254.1.1/16', '224.0.0.1/8'])
    assert.ok(errorsOf(local(bad)).address, bad)
  for (const good of ['192.168.178.21/30', '10.0.0.255/8']) assert.equal(errorsOf(local(good)).address, undefined, good)
  for (const bad of ['', 'router', '10.0.0.1', '192.168.178.0', '192.168.178.255']) assert.ok(errorsOf(main('192.168.178.20/24', { gateway: bad })).gateway, bad)
  for (const bad of ['1.1.1.1 2.2.2.2 3.3.3.3 4.4.4.4', 'dns.example', 'fe80::1%eth0']) assert.ok(errorsOf(main('192.168.178.20/24', { dns: bad })).dns, bad)
  assert.deepEqual(errorsOf(main('192.168.178.20/24', { dns: '9.9.9.9; fd00::1' })), {})
  // Nur lokal oder DHCP: versteckte Felder stören nicht.
  assert.deepEqual(errorsOf(local('192.168.178.20/24', { gateway: 'x', dns: 'x' })), {})
  assert.deepEqual(errorsOf({ ...main('x'), mode: 'dhcp' }), {})
})

test('Von Hand gepflegte Karten sind nicht änderbar, ihre Adressen aber belegt', () => {
  const v = view([nic('eth0', { mode: 'other', addresses: ['192.168.178.30/24'] }), nic('eth1')])
  const plan = planNetwork(v, { eth0: local('192.168.178.31/24'), eth1: local('192.168.178.30/24') }, de)
  assert.deepEqual([plan.cards.map((c) => c.iface.name), plan.changes.length, plan.ready], [['eth1'], 1, false])
})

test('Ohne Gateway auf allen Karten warnt der Plan, sperrt aber nicht', () => {
  const plan = planNetwork(both(), { eth0: local('192.168.178.254/24') }, de)
  assert.deepEqual([plan.offline, plan.ready], [true, true])
  assert.equal(planNetwork(dhcp2(), { eth1: local('192.168.178.253/24') }, de).offline, false)
})

test('Einstellungen werden je Karte kurz beschrieben', () => {
  assert.equal(describeChange({ iface: 'eth0', mode: 'static', address: '192.168.178.254/24', gateway: router, dns: [router] }, de), `192.168.178.254/24 · Gateway ${router} · DNS ${router}`)
  assert.equal(describeChange({ iface: 'eth1', mode: 'static', address: '192.168.178.253/24', localOnly: true }, en), '192.168.178.253/24 · Local network only')
  assert.equal(describeChange({ iface: 'eth1', mode: 'dhcp' }, de), 'Automatisch (DHCP)')
})

test('Laufende Umstellung: alle Karten, bei älterem Dienst die eine', () => {
  const old = { iface: 'eth0', mode: 'static', address: '192.168.178.254/24', state: 'waiting', deadline: 1 }
  assert.deepEqual(pendingChanges(old), [{ iface: 'eth0', mode: 'static', address: '192.168.178.254/24' }])
  const changes = [{ iface: 'eth0', mode: 'dhcp' }, { iface: 'eth1', mode: 'static', address: '192.168.178.253/24', localOnly: true }]
  assert.equal(pendingChanges({ ...old, changes }), changes)
})

const render = (v) => {
  store.api = { '/system/network': v, '/system/info': { hostname: 'test-ora' } }
  return renderToStaticMarkup(h(NetworkTab)).replaceAll('&quot;', '"')
}

test('Kartenauswahl zeigt jede änderbare Karte mit Einstellung, eine einzelne Karte keine Auswahl', () => {
  const html = render(both())
  assert.equal(html.match(/type="radio"/g).length, 2)
  assert.match(html, /<legend[^>]*>Netzwerkkarte</)
  assert.match(html, /192\.168\.178\.253\/24 · Nur lokales Netz/)
  assert.ok(!html.includes('Geändert'))
  const single = render(view([nic('eth0')]))
  assert.ok(!single.includes('type="radio"') && !single.includes('role="switch"'))
  store.lang = 'en'
  assert.match(render(both()), /Local network only/)
})

test('Bestätigung nennt alle Karten, ohne eigenen Code aber keinen Link', () => {
  const changes = [{ iface: 'eth0', mode: 'static', address: '192.168.178.254/24', gateway: router, dns: [router] }, { iface: 'eth1', mode: 'static', address: '192.168.178.253/24', localOnly: true }]
  const pending = { iface: 'eth0', mode: 'static', address: '192.168.178.254/24', changes, state: 'applying', deadline: 0 }
  const html = render({ ...dhcp2(), pending })
  assert.match(html, /eth0, eth1 werden umgestellt/)
  assert.match(html, /192\.168\.178\.254\/24 · Gateway/)
  assert.match(html, /192\.168\.178\.253\/24 · Nur lokales Netz/)
  assert.ok(!html.includes('network-confirm') && !html.includes('Hier bestätigen'))
  assert.match(render({ ...dhcp2(), pending: { ...pending, changes: undefined } }), /eth0 wird umgestellt/)
})

test('Die Adresse des Routers und Zusatzadressen unveränderter Karten sind belegt', () => {
  const router = planNetwork(dhcp2(), { eth1: local('192.168.178.1/24') }, de)
  assert.equal(router.ready, false)
  assert.match(router.problem, /192\.168\.178\.1\b.*Router/)
  // Zusätzlich vergebene Adresse einer festen Karte, die nicht in der Datei steht
  const v = view([nic('eth0', { mode: 'static', address: '192.168.178.254/24', gateway: '192.168.178.1', dns: ['192.168.178.1'], addresses: ['192.168.178.254/24', '192.168.178.60/24'] }), nic('eth1')])
  assert.match(planNetwork(v, { eth1: local('192.168.178.60/24') }, de).problem, /eth0.*eth1.*192\.168\.178\.60/)
})

test('Alte Widersprüche zwischen unveränderten Karten sperren andere Änderungen nicht', () => {
  const old = (name, ip) => nic(name, { mode: 'static', address: `${ip}/24`, gateway: '192.168.178.1', dns: ['192.168.178.1'], addresses: [`${ip}/24`] })
  const v = view([old('eth0', '192.168.178.10'), old('eth1', '192.168.178.11'), nic('eth2')])
  const plan = planNetwork(v, { eth2: local('192.168.178.12/24') }, de)
  assert.deepEqual([plan.problem, plan.ready], ['', true])
  // Bekommt die geänderte Karte selbst ein Gateway, gilt die Sperre.
  assert.equal(planNetwork(v, { eth2: main('192.168.178.12/24') }, de).ready, false)
})

test('Doppelt eingetragene DNS-Server zählen einmal', () => {
  assert.deepEqual(errorsOf(main('192.168.178.20/24', { dns: '1.1.1.1, 1.1.1.1, 9.9.9.9, 8.8.8.8' })), {})
})
