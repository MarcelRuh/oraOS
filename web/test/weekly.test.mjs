// Komfortfunktionen: Etiketten, Prognose der Sicherungsplatten, Sicherungsübersicht und Schutzquote.
import assert from 'node:assert/strict'
import { createHash } from 'node:crypto'
import test, { beforeEach } from 'node:test'
import { createElement as h } from 'react'
import { renderToStaticMarkup } from 'react-dom/server'
import { registerComponents } from './components.mjs'

const net = (globalThis.netWeekly = { data: {}, error: '', admin: true, lang: 'de', asked: [], every: [] })
globalThis.location = { pathname: '/', search: '' }
registerComponents({
  '/api/client.ts': `
    export class ApiError extends Error {}
    export const api = {}; export const enc = encodeURIComponent
    export const errorText = (e) => e.message
    export const sessionEnd = () => new AbortController().signal`,
  '/lib/useApi.ts': `
    const net = globalThis.netWeekly
    export const useApi = (path) => { net.asked.push(path); return { data: net.data[path], error: path && !(path in net.data) ? net.error : '', loading: false, reload: async () => { net.asked.push(path) }, set() {} } }
    export const useInterval = (_, ms) => { net.every.push(ms) }`,
  '/lib/events.ts': 'export function useEvents(types, fn) { if (types.includes("file-sync.changed")) globalThis.netWeekly.syncChanged = fn }; export const onEvent = () => () => {}',
  '/lib/useFileSync.ts': 'export const useFileSync = () => ({ data: undefined })',
  '/lib/prefs.tsx': `
    export const usePrefs = () => ({ lang: globalThis.netWeekly.lang, t: (de, en) => (globalThis.netWeekly.lang === 'de' ? de : en) })
    export const useT = () => usePrefs().t`,
  '/lib/session.tsx': 'export const useSession = () => ({ isAdmin: globalThis.netWeekly.admin, user: { name: "test" } })',
})
const { diskCode, diskLabels, qrCode, qrPath } = await import('../src/lib/diskLabels.ts')
const { racks } = await import('../src/lib/diskMap.ts')
const { BackupForecasts } = await import('../src/pages/DiskMap.tsx')
const { BackupOverview } = await import('../src/pages/Reports.tsx')
const { BackupBody } = await import('../src/components/HomeCards.tsx')

const de = (text) => text
const en = (_, text) => text
const show = (component, props) => renderToStaticMarkup(h(component, props)).replace(/[\u00a0\u202f]/g, ' ')
const clean = (html) => assert.doesNotMatch(html, /NaN|undefined|null|Infinity|\[object|Invalid/)

beforeEach(() => Object.assign(net, { data: {}, error: '', admin: true, lang: 'de', asked: [], every: [] }))

/* ---------------------------------------------------------------- Etiketten */

test('QR-Code: Bild für Bild gleich mit einer unabhängigen Umsetzung', () => {
  // Prüfsummen aus npm qrcode 1.5.4 (Byte-Modus, Fehlerkorrektur M).
  for (const [text, size, sum] of [
    ['oraOS\nGrüne Platte 1\nABC-DEF', 29, '68f8f1a9edc2ba0221aeb2a7f8a09619ac4d4cf7da57a7d69aef01515fe1b8e8'],
    ['oraOS\n' + 'ä'.repeat(100), 57, '805669484ac95eae40b8b9066414213ef8bcdba96a1371273440c0c96f313fac'],
  ]) {
    const grid = qrCode(text)
    assert.equal(grid.length, size)
    assert.equal(createHash('sha256').update(grid.flat().map(Number).join('')).digest('hex'), sum)
  }
  assert.throws(() => qrCode('x'.repeat(214)), RangeError)
  assert.equal(qrPath([[true, true, false], [false, false, true]], 4), 'M4 4h2v1h-2zM6 5h1v1h-1z')
})

test('Etikett: Name, Farbe und Kurzkennung, aber nie Seriennummer oder Adresse', () => {
  const disk = (n, more) => ({ byId: `/dev/disk/by-id/ata-GEHEIM_${n}`, devPath: `/dev/sd${n}`, serial: `GEHEIM_${n}`, model: 'Modell', sizeBytes: 4e12, rotational: true, transport: 'sata', removable: false, role: 'available', hasData: false, ...more })
  const disks = [disk('a'), disk('b', { rotational: false }), disk('c', { byId: '' })]
  const look = { name: ' Fotos außer Haus ', color: 'teal', icon: 'media' }
  const list = racks(disks, [], { disks: [{ byId: disks[0].byId, standby: false, look }], pools: [] }, de)
  const labels = diskLabels(list, de, 'de')
  // Ohne feste Kennung gibt es kein Etikett, statt eines falschen.
  assert.equal(labels.length, 2)
  const named = labels.find((l) => l.id === disks[0].byId)
  assert.equal(named.title, 'Fotos außer Haus')
  assert.equal(named.color, 'teal')
  assert.match(named.note, /^Festplatte · /)
  assert.equal(named.text, `oraOS\nFotos außer Haus\n${named.code}`)
  const plain = diskLabels(list, en, 'en').find((l) => l.id === disks[1].byId)
  assert.equal(plain.title, 'SSD')
  for (const { title, note, text } of [named, plain]) assert.doesNotMatch(title + note + text, /GEHEIM|\/dev|ata-/)
  // Auch der längste erlaubte Name passt in den Code.
  assert.ok(qrCode(`oraOS\n${'💾'.repeat(40)}\n${named.code}`).length)
})

test('Kurzkennung: fest, gut lesbar und je Laufwerk verschieden', () => {
  const codes = Array.from({ length: 2000 }, (_, i) => diskCode(`/dev/disk/by-id/ata-Platte_${i}`))
  for (const code of codes) assert.match(code, /^[2-9A-HJ-NP-Z]{3}-[2-9A-HJ-NP-Z]{3}$/)
  assert.equal(new Set(codes).size, codes.length)
  assert.equal(diskCode('/dev/disk/by-id/ata-Platte_7'), codes[7])
})

/* ------------------------------------------------------ Sicherungsplatten voll */

test('Sicherungsplatten: Prognose, und ohne Messung keine Zahlen', () => {
  const forecast = { id: 'x1', name: 'USB grün', online: true, totalBytes: 100e9, freeBytes: 40e9, samples: 9, spanDays: 20, state: 'growing', days: 90, reliable: true, at: 1766900000, points: [{ at: 0, usedBytes: 50e9 }, { at: 100, usedBytes: 60e9 }] }
  const measured = show(BackupForecasts, { list: [forecast] })
  assert.match(measured, /Wann sind die Sicherungsplatten voll\?[\s\S]*USB grün[\s\S]*Verbunden[\s\S]*Zuletzt gemessen/)
  clean(measured)
  net.lang = 'en'
  const never = show(BackupForecasts, { list: [{ id: 'x2', name: 'Safe', online: false, state: 'unknown', totalBytes: 0, freeBytes: 0, samples: 0, spanDays: 0, reliable: false, at: 0, points: [] }] })
  assert.match(never, /Safe[\s\S]*Not connected[\s\S]*Not measured yet/)
  assert.doesNotMatch(never, /\d+ (B|kB|GB|days)|Last measured/)
  assert.equal(show(BackupForecasts, { list: [] }), '')
  assert.equal(show(BackupForecasts, {}), '')
})

/* -------------------------------------------------------- Sicherungsübersicht */

const kind = (name, more) => ({ kind: name, total: 2, current: 2, pending: 0, problems: 0, unplanned: 0, unknown: 0, last: 1766900000, ...more })

test('Sicherungsübersicht: alle Arten, offene Probleme und Unklares nie als gut', () => {
  const good = show(BackupOverview, { data: { kinds: ['app', 'vm', 'lxc', 'folder', 'sync'].map((k) => kind(k)), issues: [], open: 0, last: 0 } })
  assert.match(good, /Apps[\s\S]*VMs[\s\S]*LXC[\s\S]*Ordner[\s\S]*Dateiabgleich[\s\S]*Keine offenen Probleme/)
  assert.match(good, /2 von 2 aktuell/)
  clean(good)

  const bad = show(BackupOverview, { data: { kinds: [kind('app', { current: 0, problems: 1, unplanned: 1 })], issues: [{ code: 'failed', kind: 'app', count: 1 }, { code: 'missing', kind: 'app', count: 1 }, { code: 'space', kind: 'target', count: 2 }], open: 4, last: 0 } })
  assert.match(bad, /Offene Probleme \(4\)[\s\S]*1 fehlgeschlagen[\s\S]*1 ohne Plan[\s\S]*Sicherungsziele[\s\S]*2 fast voll/)
  assert.doesNotMatch(bad, /Keine offenen Probleme/)

  net.lang = 'en'
  for (const kinds of [[], [kind('sync', { unavailable: true, total: 0, current: 0 })], [kind('vm', { current: 1, unknown: 1 })]]) {
    const unclear = show(BackupOverview, { data: { kinds, issues: [], open: 0, last: 0 } })
    assert.match(unclear, /cannot be checked completely/)
    assert.doesNotMatch(unclear, /No open problems|2 of 2|Nothing here/)
    clean(unclear)
  }
  // Ältere oder unvollständige Antworten dürfen die Seite nicht abstürzen lassen.
  clean(show(BackupOverview, { data: {} }))
})

/* ---------------------------------------------------------------- Schutzquote */

const quota = (more) => ({ state: 'ready', plan: 'Familie', otherPlans: 0, files: 200, protected: 200, short: 0, unprotected: 0, unknown: 0, bytes: 2e9, protectedBytes: 2e9, percent: 100, stamp: 1766900000, stale: false, ...more })
const card = (data) => {
  net.data['/system/protection'] = data
  return show(BackupBody, { active: true })
}

test('Schutzquote: Zahl nur bei vollständiger Zählung', () => {
  const full = card(quota())
  assert.match(full, /Geschützte Dateien[\s\S]*100 %[\s\S]*200 von 200 Dateien[\s\S]*Plan: Familie/)
  assert.match(full, /<progress[^>]*value="100"/)
  clean(full)

  const open = card(quota({ protected: 150, short: 20, unprotected: 10, unknown: 20, percent: 75, otherPlans: 2, stale: true }))
  assert.match(open, /75 %[\s\S]*10 ohne unabhängige Kopie · 20 mit zu wenigen unabhängigen Kopien · 20 unklar[\s\S]*2 weitere Pläne[\s\S]*älter als sieben Tage/)

  for (const [state, text] of [['none', /noch keinen Sicherungsplan/], ['unscanned', /Noch unbekannt/], ['running', /Wird gerade gezählt/], ['partial', /Zu viele Dateien/], ['error', /konnten nicht gezählt werden/], ['ready', /noch keine Dateien/]]) {
    const html = card(quota({ state, percent: undefined, files: 0, protected: 0 }))
    assert.match(html, text)
    assert.doesNotMatch(html, /\d %|<progress/)
    clean(html)
  }
})

test('Home aktualisiert beide Schutzangaben nach einem Abgleich und klappt die Details zunächst ein', () => {
  const full = card(quota())
  assert.match(full, /<details(?![^>]* open)[^>]*><summary[^>]*>[^<]+<\/summary>[\s\S]*200 von 200 Dateien[\s\S]*Plan: Familie[\s\S]*<\/details>/)
  net.asked = []
  net.syncChanged()
  assert.deepEqual(net.asked, ['/system/protection', '/file-sync/catalog'])
  show(BackupBody, { active: false })
  net.asked = []
  net.syncChanged()
  assert.deepEqual(net.asked, [])
})

test('Schutzquote: Fehler ist kein guter Stand, ohne Verwaltungsrecht keine Abfrage', () => {
  net.error = 'kaputt'
  assert.match(show(BackupBody, { active: true }), /Schutzquote ist gerade nicht abrufbar/)
  net.error = ''
  net.asked = []
  net.admin = false
  assert.doesNotMatch(card(quota()), /Geschützte Dateien/)
  assert.ok(!net.asked.includes('/system/protection'))
  net.admin = true
  net.every = []
  card(quota({ state: 'running', percent: undefined }))
  assert.ok(net.every.includes(10_000))
  net.every = []
  net.lang = 'en'
  assert.match(card(quota()), /Protected files[\s\S]*200 of 200 files have enough independent copies/)
  assert.ok(!net.every.includes(10_000))
})

/* --------------------------------------------------------------------- Ampel */

test('Ampel am Schreibtisch: Farbe als Wort, Handlung und Weg zu den Datenwegen', () => {
  const quota = { state: 'ready', otherPlans: 0, files: 10, protected: 10, short: 0, unprotected: 0, unknown: 0, bytes: 10, protectedBytes: 10, percent: 100, stamp: 1 }
  const light = (q, routes, lang = 'de') => {
    Object.assign(net, { lang, data: { '/system/protection': { ...quota, ...q }, ...(routes ? { '/file-sync/catalog': { routes } } : {}) } })
    const html = show(BackupBody, {}); clean(html); return html
  }
  const route = { name: 'Archiv A', plan: 'Fotos', target: '@backup:a', kind: 'disk', online: true, catalog: true, success: 1, verified: 1 }
  assert.match(light({}, [route]), /role="status".*Grün.*Nichts zu tun/)
  assert.match(light({ unprotected: 2 }, [{ ...route, online: false }]), /Rot.*Nächster Schritt:.*Archiv A.*anschließen/)
  assert.match(light({}, [{ ...route, overdue: true }]), /Gelb.*Abgleich jetzt starten/)
  assert.match(light({}, [{ ...route, overdue: true }], 'en'), /Yellow.*Next step:.*Run the sync now.*backup\?tab=atlas/)
  assert.doesNotMatch(light({}), /Grün|Nächster Schritt/) // Datenwege noch nicht geladen
  net.error = 'Netzfehler'
  assert.match(light({}), /Unbekannt/)
  Object.assign(net, { admin: false, asked: [] })
  light({}, [route])
  assert.ok(!net.asked.includes('/file-sync/catalog'))
})
