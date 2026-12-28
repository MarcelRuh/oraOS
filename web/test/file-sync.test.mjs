// Prüft die Dateisynchronisation mit echtem React gegen einen kleinen Server im
// Speicher. Bausteine aus ui.tsx und HTML-Elemente melden nur ihre Angaben.
import assert from 'node:assert/strict'
import { existsSync, readFileSync } from 'node:fs'
import { registerHooks } from 'node:module'
import { afterEach, beforeEach, mock, test } from 'node:test'
import * as React from 'react'
import ts from 'typescript'

const prefs = 'export const usePrefs = () => ({ t: (de) => de, lang: "de" }); export const useT = () => usePrefs().t'
const compilerOptions = { target: ts.ScriptTarget.ESNext, module: ts.ModuleKind.ESNext, jsx: ts.JsxEmit.React }
const parts = (source) =>
  [...source.matchAll(/^export (?:function|const) (\w+)/gm)].map(([, name]) => `export const ${name} = ${/^[A-Z]/.test(name) ? `part('${name}')` : "() => ''"}`).join('\n')

registerHooks({
  resolve(name, context, next) {
    if (!name.startsWith('.') || !/\.tsx?$/.test(context.parentURL ?? '')) return next(name, context)
    if (name.endsWith('.svg')) return { url: 'data:text/javascript,export default ""', shortCircuit: true }
    return next(name + (existsSync(new URL(name + '.ts', context.parentURL)) ? '.ts' : '.tsx'), context)
  },
  load(url, context, next) {
    if (!url.endsWith('.tsx')) return next(url, context)
    const file = readFileSync(new URL(url), 'utf8')
    const source = url.endsWith('/lib/prefs.tsx') ? prefs : url.endsWith('/components/ui.tsx') ? parts(file) : ts.transpileModule(file, { compilerOptions }).outputText
    return { format: 'module', source, shortCircuit: true }
  },
})

const { act, Children, createContext, createElement, Fragment, isValidElement, useContext, useId, useLayoutEffect } = React
const Area = createContext('') // Titel der Karte oder des Dialogs
const live = new Map() // Angaben aller sichtbaren Bausteine
const known = new Map()
function part(name) {
  if (!known.has(name))
    known.set(name, (props) => {
      const [id, area] = [useId(), useContext(Area)]
      useLayoutEffect(() => {
        live.set(id, { name, area, props })
        return () => live.delete(id)
      })
      const inner = [props.actions, props.children, props.footer].map((c, i) => createElement(Fragment, { key: i }, Children.toArray(c).filter(isValidElement)))
      return name === 'Card' || name === 'Modal' ? createElement(Area, { value: props.title }, inner) : inner
    })
  return known.get(name)
}

const text = (node) => (isValidElement(node) ? text(node.props.children) : Array.isArray(node) ? node.map(text).join('') : typeof node === 'string' ? node : '')
const all = (name, area = '') => [...live.values()].filter((e) => e.name === name && e.area.includes(area)).map((e) => e.props)
const find = (name, area, label = '') => {
  const found = all(name, area).filter((p) => `${p.label ?? ''}${p.title ?? ''}${text(p.children)}`.includes(label))
  assert.equal(found.length, 1, `${name} „${label}“ in „${area}“: ${found.length}-mal gefunden`)
  return found[0]
}
const use = (fn) => act(async () => void fn())
const click = (area, label) => {
  const b = find('Button', area, label)
  assert.ok(!b.disabled && !b.busy, `„${label}“ ist gesperrt`)
  return use(b.onClick)
}

const DISK = '@backup:usb1'
const DISK2 = '@backup:usb2'
const base = { revision: 'r1', source: '/tank/daten', targets: ['/tank/kopie'], mode: 'copy', spread: false, daily: false, time: '03:00', onConnect: false }
const still = { phase: 'idle', done: 0, total: 0, bytes: 0, transferred: 0, copies: 0, deletes: 0, conflicts: 0, items: [], truncated: false }
const preview = { ...still, phase: 'ready', token: 'tok', total: 3, bytes: 2048, copies: 2, items: [{ action: 'copy', path: 'a.txt', from: 'source', to: '/tank/kopie' }] }
const copying = { ...still, phase: 'copying', started: '2026-12-27T10:00:00Z', done: 1, total: 4, bytes: 1000, transferred: 250, copies: 4, current: 'fotos/a.jpg' }
const mirror = { ...base, mode: 'mirror' }
const erase = { ...preview, copies: 0, bytes: 0, deletes: 3, items: [{ action: 'delete', path: 'alt', from: 'source', to: '/tank/kopie' }], truncated: true }

let server // plan, status, held (angehaltene Anfragen), hold(call), fail(call)
const calls = []
const sent = []
const fail = (status, message, code = 'test') => Response.json({ error: { code, message } }, { status })
const view = () => Response.json({ plan: server.plan, status: server.status, queue: server.queue, review: server.review })

function handle(call, body) {
  const error = server.fail?.(call)
  if (error) return error
  if (call === 'GET /apps') return Response.json({ apps: [{id:'sync1', catalogId:'syncthing', state:'running', webUrl:'http://box:8384'}] })
  if (call === 'GET /apps/catalog') return Response.json({ apps: [{ id:'immich', supported:true, memoryMB:4096, name:'Immich' }] })
  if (call === 'GET /backup-targets') return Response.json({ items: server.drives })
  if (call === 'GET /files/roots') return Response.json({ roots: [], favorites: [] })
  if (call === 'GET /file-sync') return view()
  if (body?.revision !== server.plan.revision) return fail(409, 'Plan geändert', 'sync_stale')
  if (call === 'PUT /file-sync') {
    server.plan = { ...body, revision: body.revision + '+' }
    server.status = still
    return view()
  }
  const action = call.replace('POST /file-sync/', '')
  if (action === 'run' && body.token !== server.status.token) return fail(409, 'Vorschau veraltet', 'sync_stale')
  // Wie der echte Server: Die Vorschau läuft erst nach der Antwort an.
  if (action === 'pause') server.status = { ...server.status, phase: 'paused' }
  if (action === 'resume') server.status = { ...server.status, phase: 'copying' }
  if (action === 'cancel') server.status = { ...server.status, phase: 'cancelled' }
  return view()
}

const element = () => Object.assign(new EventTarget(), { nodeType: 1, nodeName: 'DIV', tagName: 'DIV', ownerDocument: document, click() {}, remove() {}, appendChild() {} })
const document = Object.assign(new EventTarget(), { visibilityState: 'visible', activeElement: null, nodeType: 9, getElementById: () => null })
document.body = element()
const events = new EventTarget()
Object.assign(globalThis, {
  window: globalThis,
  document,
  part,
  React: { ...React, createElement: (type, ...rest) => createElement(typeof type === 'string' ? part(type) : type, ...rest) },
  addEventListener: events.addEventListener.bind(events),
  removeEventListener: events.removeEventListener.bind(events),
  dispatchEvent: events.dispatchEvent.bind(events),
  location: { protocol: 'https:', host: 'oraos.test', pathname: '/backup', search: '?tab=sync' },
  HTMLIFrameElement: class {},
  IS_REACT_ACT_ENVIRONMENT: true,
  fetch: (url, { method = 'GET', body, signal } = {}) => new Promise((resolve, reject) => {
    if (url.endsWith('/auth/csrf')) return resolve(Response.json({ csrfToken: 'x' }))
    const call = `${method} ${url.replace('/api/v1', '')}`
    signal?.addEventListener('abort', () => reject(signal.reason))
    const run = () => {
      const r = handle(call, typeof body === 'string' ? JSON.parse(body) : body)
      if (r) resolve(r)
    }
    calls.push(call)
    if (body) sent.push([call, JSON.parse(body)])
    if (server.hold?.(call)) server.held.push(run)
    else run()
  }),
})

const { createRoot } = await import('react-dom/client')
const { FileSync } = await import('../src/pages/FileSync.tsx')
const { FileSyncNotice } = await import('../src/pages/FileSyncProgress.tsx')
const { BackupPage } = await import('../src/pages/Backup.tsx')
const lib = await import('../src/lib/fileSync.ts')
document.createElement = () => element() // erst jetzt, sonst sucht react-dom beim Laden ein ganzes DOM

let root
async function open(status = still, plan = base, node = createElement(FileSync)) {
  server.plan = plan
  server.status = status
  root = createRoot(element())
  await act(async () => root.render(node))
}
const later = (ms) => act(async () => mock.timers.tick(ms))
const count = (call) => calls.filter((c) => c === call).length
const button = (label, area) => all('Button', area).filter((p) => text(p.children) === label)
const press = (label, area) => {
  const [b, ...more] = button(label, area)
  assert.ok(b && !more.length, `„${label}“ in „${area ?? ''}“: ${more.length + (b ? 1 : 0)}-mal gefunden`)
  assert.ok(!b.disabled && !b.busy, `„${label}“ ist gesperrt`)
  return use(b.onClick)
}
const pickMode = (mode) => use(() => all('input').find((p) => p.value === mode).onChange())
const toggle = (label, on) => use(() => find('Toggle', '', label).onChange(on))
const modal = () => all('Modal').find((p) => p.open)
const alerts = () => all('Alert').map((p) => `${p.title ?? ''} ${text(p.children)}`).join('|')
const words = () => [...live.values()].filter((e) => /^[a-z]/.test(e.name)).map((e) => text(e.props.children)).join('|')
const DE = (de) => de

beforeEach(() => {
  mock.timers.enable({ apis: ['setTimeout', 'setInterval', 'Date'], now: Date.parse('2026-12-27T10:00:00Z') })
  calls.length = 0
  sent.length = 0
  server = { held: [], plan: base, status: still, drives: [{ id: DISK, kind: 'disk', name: '/mnt/usb1' }, { id: DISK2, kind: 'disk', name: '/mnt/usb2' }, { id: '@backup:nas', kind: 'nas', name: 'NAS' }] }
})
afterEach(async () => {
  if (root) await act(async () => root.unmount())
  root = undefined
  mock.timers.reset()
  assert.equal(live.size, 0)
})

test('normalize schaltet ab, was der Server ablehnt', () => {
  const plan = { ...base, targets: [DISK, DISK2], spread: true, onConnect: true }
  assert.deepEqual(lib.normalize(plan), plan)
  assert.equal(lib.normalize({ ...plan, mode: 'mirror' }).spread, false)
  assert.equal(lib.normalize({ ...plan, targets: [DISK] }).spread, false)
  assert.equal(lib.normalize({ ...plan, targets: ['/a', '/b'] }).onConnect, false)
  assert.equal(lib.normalize({ ...base, time: '' }).time, '03:00')
  assert.equal(lib.normalize({ ...base, time: '', daily: true }).time, '') // erst melden, nicht raten
})

test('Probewiederherstellung, Plattenkatalog und Erinnerung nur mit ihren Voraussetzungen', () => {
  const plan = { ...base, targets: [DISK, DISK2], catalog: true, warnDays: 7, drill: true, portable: true, remind: true }
  const on = (patch) => { const p = lib.normalize({ ...plan, ...patch }); return [!!p.drill, !!p.portable, !!p.remind] }
  assert.deepEqual(on({}), [true, true, true])
  assert.deepEqual(on({ catalog: false }), [false, false, true])
  assert.deepEqual(on({ mode: 'mirror' }), [true, false, true])
  assert.deepEqual(on({ targets: [DISK, '/tank/kopie'] }).slice(0, 2), [true, false]) // Namen im Klartext nur auf Wechselplatten
  assert.equal(on({ warnDays: 0 })[2], false)
  for (const key of ['drill', 'portable', 'remind']) assert.equal(lib.samePlan(plan, { ...plan, [key]: false }), false, key)
  assert.equal(lib.samePlan(base, { ...base, drill: false, portable: false, remind: false }), true)
  assert.equal(lib.planProblem(plan, DE), undefined)
  for (const patch of [{ catalog: false }, { mode: 'mirror' }, { warnDays: 0 }]) assert.ok(lib.planProblem({ ...plan, ...patch }, DE), JSON.stringify(patch))
})

test('planProblem nennt fehlende und überlappende Angaben', () => {
  const field = (patch) => lib.planProblem({ ...base, ...patch }, DE)?.field
  assert.equal(field({}), undefined)
  assert.equal(field({ source: '' }), 'source')
  assert.equal(field({ targets: [] }), 'targets')
  assert.equal(field({ targets: ['/tank/daten/kopie'] }), 'targets')
  assert.equal(field({ targets: ['/tank'] }), 'targets')
  assert.equal(field({ targets: ['/tank/daten2'] }), undefined) // nur gleicher Anfang
  assert.equal(field({ targets: ['/b', '/b/c'] }), 'targets')
  assert.equal(field({ mode: 'both', targets: ['/b', '/c'] }), 'targets')
  assert.equal(field({ targets: Array.from({ length: 9 }, (_, i) => `/z${i}`) }), 'targets')
  assert.equal(field({ daily: true, time: '24:00' }), 'time')
})

test('Prozent, Namen, Reihenfolge und Vergleich', () => {
  assert.equal(lib.percentDone({ ...copying, transferred: 1000 }), 99) // Ordner und Löschungen fehlen noch
  assert.equal(lib.percentDone({ ...copying, done: 4, transferred: 1000 }), 100)
  assert.equal(lib.percentDone({ ...copying, bytes: 0, transferred: 0 }), 25)
  assert.equal(lib.percentDone(still), undefined)
  const drives = [{ id: DISK, name: '/mnt/usb1' }]
  assert.equal(lib.placeName(DISK, drives, DE), '/mnt/usb1/oraos-sync')
  assert.equal(lib.placeName(DISK2, drives, DE), 'Externe Platte')
  assert.equal(lib.placeName('/tank/x', drives, DE), '/tank/x')
  assert.deepEqual(lib.byRisk(['mkdir', 'copy', 'conflict', 'delete'].map((action) => ({ action }))).map((x) => x.action), ['delete', 'conflict', 'copy', 'mkdir'])
  assert.ok(lib.samePlan(base, { ...base, targets: [...base.targets] }))
  for (const patch of [{ source: '/x' }, { targets: [] }, { mode: 'both' }, { spread: true }, { daily: true }, { time: '04:00' }, { onConnect: true }]) assert.ok(!lib.samePlan(base, { ...base, ...patch }), JSON.stringify(patch))
})

test('Der Reiter öffnet sich über ?tab=sync', async () => {
  await open(still, base, createElement(BackupPage))
  assert.equal(find('Tabs').value ?? find('Tabs').active, 'sync')
  assert.equal(count('GET /file-sync'), 1)
})

test('Neuer Plan: externe Platten und NAS zur Wahl, Speichern mit Vorschau', async () => {
  await open(still, { ...base, source: '', targets: [] })
  assert.equal(all('Card', '').length, 4) // einschließlich Übertragung und Schutz, ohne Stand
  await press('/mnt/usb1/oraos-sync')
  assert.ok(words().includes('NAS'))
  await press('Speichern')
  assert.equal(sent.length, 0)
  assert.match(all('ErrorText').map((p) => p.error).join(), /Quellordner/)
  await press('Quelle wählen')
  const picker = modal()
  assert.match(picker.title, /Quelle/)
  await use(picker.onClose)
  assert.equal(modal(), undefined)
})

test('Speichern und Vorschau nutzt den neuen Stand', async () => {
  await open()
  assert.ok(button('Speichern')[0].disabled)
  await press('/mnt/usb1/oraos-sync')
  assert.ok(button('Vorschau erstellen')[0].disabled, 'Änderungen erst speichern')
  await press('Speichern und Vorschau')
  assert.deepEqual(sent, [['PUT /file-sync', { ...base, targets: ['/tank/kopie', DISK] }], ['POST /file-sync/preview', { revision: 'r1+' }]])
  assert.match(alerts(), /Plan gespeichert/)
  // Der Server hat geantwortet, bevor die Vorschau lief: Die Seite fragt bald nach.
  server.status = preview
  await later(1500)
  await press('Jetzt synchronisieren')
  assert.deepEqual(sent.at(-1), ['POST /file-sync/run', { revision: 'r1+', token: 'tok' }])
})

test('Ohne passende Vorschau kein Start', async () => {
  await open({ ...preview, token: undefined })
  assert.ok(button('Jetzt synchronisieren')[0].disabled)
  await act(async () => root.unmount())
  await open(preview)
  await pickMode('both')
  assert.ok(button('Jetzt synchronisieren')[0].disabled)
  await use(button('Jetzt synchronisieren')[0].onClick)
  assert.equal(sent.length, 0)
  await press('Verwerfen')
  assert.ok(!button('Jetzt synchronisieren')[0].disabled)
  await act(async () => root.unmount())
  await open({ ...preview, total: 0, copies: 0, items: [] })
  assert.equal(button('Jetzt synchronisieren').length, 0)
})

test('Bei Massenänderungen verlangt auch Kopieren eine ausdrückliche Bestätigung', async () => {
  await open({ ...preview, guarded: true, copies: 100 })
  await press('Jetzt synchronisieren')
  assert.equal(sent.length, 0)
  assert.equal(modal().title, 'Viele Änderungen übernehmen?')
  assert.match(words(), /Verschlüsselung/)
  await press('Zurück')
  assert.equal(sent.length, 0)
  await press('Jetzt synchronisieren')
  await press('Geprüft, synchronisieren')
  assert.deepEqual(sent, [['POST /file-sync/run', { revision: 'r1', token: 'tok' }]])
})

test('Spiegeln von Hand fragt nach und nennt die Löschungen', async () => {
  await open(erase, mirror)
  assert.match(alerts(), /3 Einträge am Ziel werden gelöscht .*nur 1 davon/)
  await press('Jetzt spiegeln')
  assert.equal(sent.length, 0)
  assert.equal(modal().title, 'Jetzt spiegeln?')
  assert.match(words(), /3 Einträge gelöscht/)
  await press('Zurück')
  assert.equal(modal(), undefined)
  assert.equal(sent.length, 0)
  await press('Jetzt spiegeln')
  // Während der Rückfrage entsteht eine andere Vorschau: Zugestimmt wurde nur der alten.
  server.status = { ...erase, token: 'neu', deletes: 900 }
  await later(15_000)
  await press('Ja, spiegeln')
  assert.deepEqual(sent, [['POST /file-sync/run', { revision: 'r1', token: 'tok' }]])
  assert.match(all('ErrorText').map((p) => p.error).join(), /Vorschau veraltet/)
})

test('Automatisches Spiegeln speichert erst nach Zustimmung', async () => {
  await open(still, { ...base, targets: [DISK] })
  await pickMode('mirror')
  assert.match(alerts(), /Spiegeln löscht Dateien/)
  await toggle('Beim Anschließen', true)
  await press('Speichern')
  assert.equal(modal().title, 'Automatisch spiegeln?')
  assert.equal(sent.length, 0)
  await press('Zurück')
  assert.equal(sent.length, 0)
  await press('Speichern')
  await press('Ja, speichern')
  assert.deepEqual(sent, [['PUT /file-sync', { ...base, targets: [DISK], mode: 'mirror', onConnect: true }]])
  assert.equal(modal(), undefined)
})

test('Ändert sich der Plan während der Rückfrage, wird nichts gespeichert', async () => {
  await open()
  await pickMode('mirror')
  await toggle('Zeitplan aktiv', true)
  await press('Speichern')
  server.plan = { ...base, revision: 'r2' }
  await later(15_000)
  await press('Ja, speichern')
  assert.equal(sent.length, 0)
  assert.equal(modal(), undefined)
  assert.match(alerts(), /Plan wurde inzwischen geändert/)
})

test('Spiegeln ohne Automatik speichert ohne Rückfrage', async () => {
  await open()
  await pickMode('mirror')
  await press('Speichern')
  assert.equal(modal(), undefined)
  assert.equal(sent.length, 1)
})

test('Verteilen und Anschluss gehen nur mit passenden Zielen', async () => {
  await open()
  assert.ok(find('Toggle', '', 'Auf mehrere Platten').disabled)
  assert.ok(find('Toggle', '', 'Beim Anschließen').disabled)
  await press('/mnt/usb1/oraos-sync')
  await toggle('Auf mehrere Platten', true)
  await toggle('Beim Anschließen', true)
  await use(find('IconButton', '', 'Ziel entfernen: /mnt/usb1').onClick)
  assert.equal(find('Toggle', '', 'Auf mehrere Platten').checked, false)
  assert.equal(find('Toggle', '', 'Beim Anschließen').checked, false)
  assert.ok(button('Speichern')[0].disabled, 'wieder wie gespeichert')
  await pickMode('both')
  assert.ok(button('/mnt/usb1/oraos-sync')[0].disabled, 'nur ein Ziel')
})

test('Uhrzeit: leer wird gemeldet, ohne Tagesplan repariert', async () => {
  await open()
  await toggle('Zeitplan aktiv', true)
  await use(() => find('TextField', '', 'Uhrzeit').onChange({ target: { value: '' } }))
  await press('Speichern')
  assert.equal(sent.length, 0)
  assert.match(find('TextField', '', 'Uhrzeit').error, /Uhrzeit/)
  await toggle('Zeitplan aktiv', false)
  assert.ok(button('Speichern')[0].disabled)
})

test('Von anderswo geänderter Plan wird nicht überschrieben', async () => {
  await open()
  await pickMode('mirror')
  server.plan = { ...base, revision: 'r2', source: '/tank/neu' }
  await press('Speichern')
  assert.equal(server.plan.source, '/tank/neu')
  assert.match(alerts(), /Plan wurde inzwischen geändert/)
  assert.ok(button('Speichern')[0].disabled)
  await press('Aktuellen Plan laden')
  assert.ok(words().includes('/tank/neu'))
  assert.ok(!alerts().includes('inzwischen geändert'))
})

test('Fehler beim Speichern behält den Entwurf', async () => {
  await open()
  await pickMode('both')
  server.fail = (call) => call.startsWith('PUT') && fail(503, 'Platte nicht angeschlossen')
  await press('Speichern')
  assert.match(all('ErrorText').map((p) => p.error).join(), /Platte nicht angeschlossen/)
  assert.equal(all('input').find((p) => p.value === 'both').checked, true)
  server.fail = undefined
  await press('Speichern')
  assert.equal(server.plan.mode, 'both')
})

test('Laufend: Pause, Fortsetzen, Abbrechen; Plan gesperrt', async () => {
  await open(copying)
  assert.ok(button('Quelle ändern')[0].disabled)
  assert.equal(button('Neue Vorschau').length, 0)
  assert.match(words(), /1 von 4 Schritten/)
  await press('Pause')
  await press('Fortsetzen')
  await press('Abbrechen')
  assert.deepEqual(sent, ['pause', 'resume', 'cancel'].map((x) => ['POST /file-sync/' + x, { revision: 'r1' }]))
  assert.match(words(), /Erledigt: 1 von 4 Schritten/)
  assert.match(words(), /bleibt erhalten/)
  assert.ok(!words().includes('4 Dateien'), 'geplante Mengen nicht als erledigt zeigen')
  await press('Neue Vorschau')
})

test('Vergleichen lässt sich pausieren und zeigt keine leeren Schritte', async () => {
  await open({ ...still, phase: 'scanning', current: 'fotos' })
  assert.equal(button('Pause').length, 1)
  await press('Pause')
  assert.ok(!words().includes('0 von 0'))
  assert.equal(button('Fortsetzen').length, 1)
})

test('Abfragen: schnell im Lauf, ruhig danach, nie doppelt', async () => {
  await open(copying)
  const start = count('GET /file-sync')
  await later(1500)
  assert.equal(count('GET /file-sync'), start + 1)
  server.hold = (call) => call === 'GET /file-sync'
  await later(1500)
  await later(1500)
  assert.equal(count('GET /file-sync'), start + 2, 'die langsame Antwort wird abgewartet')
  server.status = { ...copying, phase: 'done', done: 4, transferred: 1000 }
  await use(() => {
    server.hold = undefined
    server.held.splice(0).forEach((run) => run())
  })
  const quiet = count('GET /file-sync')
  await later(14_000)
  assert.equal(count('GET /file-sync'), quiet)
  await later(1000)
  assert.equal(count('GET /file-sync'), quiet + 1)
})

test('Ausfall im Lauf: letzter Stand bleibt mit Hinweis stehen', async () => {
  await open(copying)
  server.fail = () => fail(503, 'weg')
  await later(1500)
  assert.match(words(), /1 von 4 Schritten/)
  assert.match(words(), /gerade nicht abrufbar/)
  server.fail = undefined
  await later(1500)
  assert.ok(!words().includes('gerade nicht abrufbar'))
})

test('Startseite: nur bei Lauf oder Fehler, mit Steuerung', async () => {
  const notice = createElement(FileSyncNotice, { active: true })
  for (const phase of ['idle', 'ready', 'done', 'cancelled']) {
    await open({ ...still, phase }, base, notice)
    assert.equal(live.size, 0, phase)
    await act(async () => root.unmount())
  }
  await open(still, base, notice)
  server.status = copying // per Zeitplan gestartet
  await later(30_000)
  assert.match(words(), /1 von 4 Schritten/)
  await press('Pause')
  assert.deepEqual(sent, [['POST /file-sync/pause', { revision: 'r1' }]])
  server.status = { ...copying, phase: 'error', message: 'Platte voll' }
  await later(1500)
  assert.match(alerts(), /fehlgeschlagen/)
  assert.ok(words().includes('Platte voll'))
  assert.ok([...live.values()].some((e) => e.name === 'a' && e.props.href === '/backup?tab=sync'))
})

test('Startseite im Hintergrund fragt nicht', async () => {
  await open(copying, base, createElement(FileSyncNotice, { active: false }))
  const start = count('GET /file-sync')
  await later(60_000)
  assert.equal(count('GET /file-sync'), start)
})

test('Planoptionen und Kalender werden auch ohne Pfadänderung gespeichert', async () => {
  for (const patch of [{ name: 'Film' }, { frequency: 'weekly' }, { day: 2 }, { exclude: ['*.tmp'] }, { limitMiB: 10 }, { quick: true }, { resume: true }, { trashDays: 60 }])
    assert.equal(lib.samePlan(base, { ...base, ...patch }), false, JSON.stringify(patch))
  await open()
  await toggle('Nach Neustart', true)
  await toggle('Schnellabgleich', true)
  await press('Speichern')
  assert.equal(server.plan.quick, true)
  assert.equal(server.plan.resume, true)
  await pickMode('mirror')
  await press('Speichern')
  assert.ok(!server.plan.quick && !server.plan.resume)
})

test('Geräte verwenden die vorhandene App oder bieten ihre Einrichtung an', async () => {
  const { DeviceSync } = await import('../src/pages/DeviceSync.tsx')
  await open(still, base, createElement(DeviceSync))
  await press('Windows-PC')
  assert.match(words(), /8384/)
  await press('Weitere oraOS-Box')
  assert.match(words(), /Geräte-ID/)
  await press('Smartphone-Fotos')
  assert.equal(button('Immich einrichten').length,1)
  assert.ok(!words().includes('8384'))
  assert.ok(calls.every(c => c.startsWith('GET ')))
})

test('Schutzwarnungen erscheinen einmal im Status und lassen die Vorschau bedienbar', async () => {
  await open({ ...preview, sameDevice:true, guarded:true, reused:4 })
  assert.equal((alerts().match(/Gemeinsamer Speicher erkannt/g)||[]).length,1)
  assert.equal(button('Neue Vorschau').length,1)
})

test('Rotation nur bei passenden Zielen, Änderungen haben einen eigenen Entwurf', () => {
  const pair = { ...base, targets: [DISK, DISK2], rotate: true, onConnect: true, warnDays: 5 }
  assert.deepEqual(lib.normalize(pair), pair)
  for (const patch of [{ mode: 'mirror' }, { spread: true }, { targets: [DISK] }, { onConnect: false }]) assert.equal(lib.normalize({ ...pair, ...patch }).rotate, false)
  assert.equal(lib.normalize({ ...pair, targets: ['/data'] }).warnDays, 0)
  for (const patch of [{ rotate: false }, { warnDays: 6 }]) assert.ok(!lib.samePlan(pair, { ...pair, ...patch }))
})
test('Gehaltenen Plan bewusst freigeben, Teilkopie ausweisen', async () => {
  await open({ ...still, continued: 1048576, phase: 'done' }, { ...base, held: true })
  assert.ok(!button('Speichern')[0].disabled)
  assert.match(words(), /Aus Teilkopie übernommen/)
  await press('Speichern')
  assert.equal(sent[0][0], 'PUT /file-sync')
})

test('Freigabe der Warteschlange bleibt an die geprüfte Vorschau gebunden', async () => {
  await open(preview)
  await press('Zur Warteschlange')
  assert.equal(count('POST /file-sync/enqueue'), 0)
  await press('Geprüft, einreihen')
  assert.deepEqual(sent.at(-1), ['POST /file-sync/enqueue', { revision: base.revision, token: preview.token }])
  assert.equal(count('POST /file-sync/run'), 0)
})

test('Die Priorität gilt für die Auftrags-ID, Start nur mit bestätigtem ersten Auftrag', async () => {
  server.queue = ['a', 'b'].map(id => ({ id, name: id, revision: 'plan-' + id, bytes: 42, deletes: 0 }))
  await open()
  const higher = button('Höher')
  assert.equal(higher.length, 2)
  assert.ok(higher[0].disabled)
  await use(higher[1].onClick)
  assert.deepEqual(sent.at(-1), ['POST /file-sync/promote', { revision: base.revision, token: 'b' }])
  await press('Warteschlange starten')
  assert.deepEqual(sent.at(-1), ['POST /file-sync/dispatch', { revision: base.revision, token: 'a' }])
})

test('Automatik bleibt sichtbar pausiert, auch wenn die neue Vorschau leer ist', async () => {
  server.review = true
  await open({ ...still, phase: 'ready', token: 'safe' })
  assert.match(alerts(), /Automatik pausiert/)
  assert.equal(button('Stand bestätigen').length, 1)
  assert.equal(button('Zur Warteschlange').length, 0)
})

test('Das automatische Tempo ist voreingestellt und je Plan abschaltbar', async () => {
  await open()
  assert.equal(find('Toggle', '', 'Tempo automatisch anpassen').checked, true)
  await toggle('Tempo automatisch anpassen', false)
  await press('Speichern')
  assert.equal(server.plan.fixedSpeed, true)
})

test('Kopierregeln und reine Nachsicherung ändern die Freigabe und brauchen passende Ziele', () => {
  const full = { ...base, targets: ['/DATA/one', DISK], catalog: true, onConnect: true }
  const plan = { ...full, rules: [{folder:'Fotos', copies:3},{folder:'.', copies:2}], fillOnly:true }
  assert.equal(lib.planProblem(plan, DE), undefined)
  assert.equal(lib.samePlan(plan, structuredClone(plan)), true)
  assert.equal(lib.samePlan(plan, {...plan, rules:[]}), false)
  assert.equal(lib.samePlan(plan, {...plan, fillOnly:false}), false)
  for (const patch of [{catalog:false}, {mode:'mirror'}, {spread:true}, {onConnect:false}, {rotate:true}, {targets:[DISK]},
    {rules:[...plan.rules, plan.rules[0]]}, {rules:[{folder:'../Fotos',copies:3}]}]) {
    assert.equal(lib.planProblem({...plan,...patch},DE)?.field, 'targets')
  }
})

test('Einzelplatten und Energiesparen bleiben an die passende USB-Auswahl gebunden', () => {
  const p={ ...base, targets:[DISK,DISK2], independent:true, onConnect:true }
  assert.deepEqual(lib.normalize(p),p)
  assert.ok(!lib.samePlan(p,{...p,independent:false}))
  for (const patch of [{rotate:true},{onConnect:false},{spread:true},{mode:'mirror'},{targets:[DISK]}]) {
    assert.equal(lib.normalize({...p,...patch}).independent,false)
  }
  const u={...base, targets:[DISK], eject:true,powerSave:true}
  assert.deepEqual(lib.normalize(u),u)
  assert.equal(lib.normalize({...u,eject:false}).powerSave,false)
  assert.ok(!lib.samePlan(u,{...u,powerSave:false}))
})

test('Verdächtige Inhalte erfordern eine eigene Bestätigung bei nur einer Datei', async () => {
  await open({ ...preview, guarded:true, suspicious:1, copies:1 })
  assert.match(alerts(),/Inhaltsänderung/)
  await press('Jetzt synchronisieren')
  assert.equal(modal().title,'Auffällige Änderungen übernehmen?')
  await press('Zurück')
  assert.equal(sent.length,0)
})

for (const [name, patch, summary] of [
  ['ohne externe Platte', {}, undefined],
  ['ohne Zusätze', { targets: [DISK] }, 'Laufwerke und Warnungen'],
  ['Auswerfen und Warnung', { targets: [DISK], onConnect: true, eject: true, powerSave: true, warnDays: 14, remind: true }, 'Laufwerke und Warnungen · Auswerfen, Energiesparen, Warnung nach 14 Tagen, Erinnerung'],
  ['mehrere Platten', { targets: [DISK, DISK2], onConnect: true, independent: true }, 'Laufwerke und Warnungen · einzeln nachsichern'],
]) {
  test(`Laufwerke und Warnungen nennen zugeklappt, was eingeschaltet ist: ${name}`, async () => {
    await open(undefined, { ...base, ...patch })
    assert.equal(all('Details').find((x) => x.summary.startsWith('Laufwerke und Warnungen'))?.summary, summary)
  })
}
