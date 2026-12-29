// Prüft Sichern und Rückspielen mit echtem React gegen einen kleinen Server im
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

const KEY = 'age1test'
let server // protection, held (angehaltene Anfragen), hold(call), fail(call)
const calls = []
const fail = (status, message, code = 'test') => Response.json({ error: { code, message } }, { status })

function handle(call, body) {
  if (server.fail?.(call)) return fail(503, 'Server nicht erreichbar')
  if (server.plan) {
    if (call === 'GET /apps') return Response.json({ apps: [] })
    const response = () => Response.json(server.tab === 'folders' ? { plan: server.plan, status: {} } : server.plan)
    if (call === 'GET ' + server.path) return response()
    if (call === 'PUT ' + server.path) {
      server.sent = body
      if (body.revision && body.revision !== server.plan.revision) return fail(409, 'Stand geändert', 'backup_plan_changed')
      server.plan = { ...server.plan, ...body, revision: 'new' }
      return response()
    }
  }
  if (call === 'GET /backup-protection') return Response.json(server.protection)
  if (call === 'PUT /backup-protection') {
    const { keySaved, expected, ...next } = body
    if (expected && Object.entries(expected).some(([k, v]) => server.protection[k] !== v)) return fail(409, 'Stand geändert', 'backup_settings_changed')
    if (next.encrypt && !(server.protection.encrypt && server.protection.key === next.key) && !keySaved) return fail(400, 'Schlüsseldatei nicht gesichert')
    server.protection = { ...server.protection, ...next }
    return Response.json(server.protection)
  }
  if (call === 'POST /backup-protection/key/import') return Response.json({ added: [KEY] })
  if (call === 'POST /app-backups/run') return Response.json({})
  if (call === 'POST /system/backup') return new Response('test')
  if (call === 'POST /system/restore') return fail(400, 'Das Passwort passt nicht')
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
  location: { protocol: 'https:', host: 'oraos.test', pathname: '/backup', search: '' },
  history: { replaceState: (_, __, to) => Object.assign(location, { pathname: to.split('?')[0], search: to.replace(/^[^?]*/, '') }) },
  scrollTo() {},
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
    if (server.hold?.(call)) server.held.push(run)
    else run()
  }),
})

const { createRoot } = await import('react-dom/client')
const { BackupPage } = await import('../src/pages/Backup.tsx')
document.createElement = () => element() // erst jetzt, sonst sucht react-dom beim Laden ein ganzes DOM
const release = () => use(() => {
  server.hold = undefined
  server.held.splice(0).forEach((run) => run())
})

let root
async function open(tab) {
  location.search = tab ? '?tab=' + tab : ''
  root = createRoot(element())
  await act(async () => root.render(createElement(BackupPage)))
}

beforeEach(() => {
  mock.timers.enable({ apis: ['setTimeout', 'setInterval'] })
  calls.length = 0
  server = { held: [], protection: { encrypt: false, key: KEY, checkDays: 0, checkTime: '03:00', checkRestore: false, keys: [{ recipient: KEY, active: true }] } }
})
afterEach(async () => {
  await act(async () => root.unmount())
  mock.timers.reset()
  assert.equal(live.size, 0)
})

// Bereich, gewählte Unterseite und die Auswahl darunter
const menu = () => {
  const { tabs, value } = find('Tabs')
  const open = tabs.find((x) => x.id === value)?.label
  const options = choice(open)?.children.map((o) => o.props) ?? []
  return { areas: tabs.map((x) => x.label), area: open, pages: options.map((o) => text(o.children)), page: options.filter((o) => o.value === choice(open).value).map((o) => text(o.children)).join() }
}
// Die Auswahl der Unterseite trägt sichtbar den Namen ihres Bereichs.
const choice = (name) => {
  const ids = all('label').filter((l) => text(l.children) === name).map((l) => l.htmlFor)
  const found = all('Select').filter((s) => s.id && ids.includes(s.id))
  assert.ok(found.length < 2, `${found.length} Auswahlen heißen „${name}“`)
  return found[0]
}
const area = (label) => use(() => { const { tabs, onChange } = find('Tabs'); onChange(tabs.find((x) => x.label === label).id) })
const page = (label) => use(() => {
  const { children, onChange } = choice(menu().area)
  onChange({ target: { value: children.find((o) => text(o.props.children) === label).props.value } })
})
const AREAS = {
  Sichern: { apps: 'App-Daten', vms: 'VMs', folders: 'Ordner', settings: 'Einstellungen' },
  Synchronisation: { sync: 'Dateien', devices: 'Geräte' },
  Schutz: { protection: '' },
  Wiederherstellen: { recovery: 'Notfallhilfe', atlas: 'Datenwege', move: 'Serverumzug' },
}

test('Vier Bereiche zeigen nur ihre eigenen Unterseiten, die erste ist gleich offen', async () => {
  await open()
  assert.deepEqual(menu().areas, Object.keys(AREAS))
  assert.deepEqual([menu().area, menu().page], ['Sichern', 'App-Daten'])
  for (const [name, pages] of Object.entries(AREAS)) {
    await area(name)
    const names = Object.values(pages).filter(Boolean)
    assert.deepEqual(menu(), { areas: Object.keys(AREAS), area: name, pages: names, page: names[0] ?? '' })
    // Ein Bereich mit nur einer Seite braucht keine Auswahl, und eine zweite Knopfreihe gibt es nirgends.
    assert.equal(Boolean(choice(name)), names.length > 0)
    assert.equal(all('button').filter((b) => b['aria-pressed'] !== undefined).length, 0)
    for (const next of names) {
      await page(next)
      assert.deepEqual([menu().area, menu().page], [name, next])
    }
  }
})

for (const [name, pages] of Object.entries(AREAS))
  for (const [id, label] of Object.entries(pages))
    test(`?tab=${id} öffnet ${name}${label && ' › ' + label}`, async () => {
      await open(id)
      assert.deepEqual([menu().area, menu().page], [name, label])
    })

test('Eine andere Wahl löst den Direktlink ab, der offene Bereich behält seine Seite', async () => {
  await open('vms')
  await area('Sichern')
  assert.deepEqual([location.search, menu().page], ['?tab=vms', 'VMs'])
  await page('Ordner')
  assert.deepEqual([location.search, menu().page], ['', 'Ordner'])
  await area('Sichern')
  assert.equal(menu().page, 'Ordner')
  await use(() => { location.search = '?tab=atlas'; dispatchEvent(new Event('oraos:navigate')) })
  assert.deepEqual([menu().area, menu().page], ['Wiederherstellen', 'Datenwege'])
})

test('Ein unbekannter Direktlink öffnet die App-Daten', async () => {
  await open('gibtsnicht')
  assert.deepEqual([menu().area, menu().page], ['Sichern', 'App-Daten'])
})

const CRYPT = 'Verschlüsselung'
const CHECK = 'Regelmäßige Prüfung'
const IMPORT = 'Schlüsseldatei einlesen'
const pickDays = (n) => use(() => find('Select', CHECK).onChange({ target: { value: String(n) } }))
async function encryptOn() {
  await use(() => find('Toggle', CRYPT).onChange(true))
  await use(() => find('input', CRYPT).onChange({ target: { checked: true } }))
  await click(CRYPT, 'Speichern')
}

test('Prüfplan speichern schaltet eine gerade eingeschaltete Verschlüsselung nicht ab', async () => {
  await open('protection')
  server.hold = (call) => call === 'PUT /backup-protection'
  await encryptOn()
  await pickDays(7)
  await click(CHECK, 'Speichern')
  await release()
  assert.deepEqual([server.protection.encrypt, server.protection.checkDays], [true, 7])
  assert.deepEqual([find('Toggle', CRYPT).checked, find('Select', CHECK).value], [true, 7])
})

test('Ein veralteter Tab setzt den neu gewählten Schlüssel nicht zurück', async () => {
  await open('protection')
  const other = 'age1other'
  server.protection = { ...server.protection, encrypt: true, key: other, keys: [{ recipient: KEY, active: false }, { recipient: other, active: true }] }
  await encryptOn()
  assert.equal(server.protection.key, other)
  assert.equal(find('Select', CRYPT).value, other)
  assert.ok(find('ErrorText', CRYPT).error)
  await use(() => find('Select', CRYPT).onChange({ target: { value: KEY } }))
  assert.equal(find('input', CRYPT).checked, false)
})

test('Die Bestätigung für die Schlüsseldatei gilt nur für den angezeigten Schlüssel', async () => {
  await open('protection')
  await use(() => find('Toggle', CRYPT).onChange(true))
  await use(() => find('input', CRYPT).onChange({ target: { checked: true } }))
  const other = 'age1other'
  server.protection = { ...server.protection, key: other, keys: [{ recipient: KEY, active: false }, { recipient: other, active: true }] }
  await pickDays(7)
  await click(CHECK, 'Speichern')
  assert.equal(find('Select', CRYPT).value, other)
  assert.equal(find('input', CRYPT).checked, false)
  assert.equal(find('Button', CRYPT, 'Speichern').disabled, true)
})

test('Ein Wechsel zwischen Lesen und Schreiben schützt die neu aktivierte Verschlüsselung', async () => {
  await open('protection')
  await pickDays(7)
  server.hold = (call) => call === 'PUT /backup-protection'
  await click(CHECK, 'Speichern')
  server.protection.encrypt = true
  await release()
  assert.deepEqual([server.protection.encrypt, server.protection.checkDays], [true, 0])
  assert.equal(find('Select', CHECK).value, 7)
  await click(CHECK, 'Speichern')
  assert.deepEqual([server.protection.encrypt, server.protection.checkDays], [true, 7])
})

test('Ein wartender Prüfplan wird nach einem Sitzungswechsel nicht geschrieben', async () => {
  const { setSession } = await import('../src/api/client.ts')
  await open('protection')
  server.hold = (call) => call === 'PUT /backup-protection'
  await encryptOn()
  await pickDays(7)
  await click(CHECK, 'Speichern')
  await use(() => setSession(null))
  await release()
  assert.equal(server.protection.checkDays, 0)
})

test('Eine Änderung aus einem anderen Tab bleibt beim Speichern erhalten', async () => {
  await open('protection')
  server.protection = { ...server.protection, encrypt: true }
  await pickDays(7)
  await click(CHECK, 'Speichern')
  assert.deepEqual([server.protection.encrypt, server.protection.checkDays], [true, 7])
  assert.equal(find('Toggle', CRYPT).checked, true)
})

test('Schlägt ein Speichern fehl, klappt das nächste trotzdem', async () => {
  await open('protection')
  server.fail = (call) => call === 'PUT /backup-protection'
  await pickDays(7)
  await click(CHECK, 'Speichern')
  assert.equal(find('ErrorText', CHECK).error, 'Server nicht erreichbar')
  assert.equal(find('Select', CHECK).value, 7)
  server.fail = undefined
  await click(CHECK, 'Speichern')
  assert.equal(server.protection.checkDays, 7)
  assert.equal(find('ErrorText', CHECK).error, '')
})

test('Gespeichertes steht auch da, wenn das Nachladen scheitert', async () => {
  await open('protection')
  server.fail = (call) => call === 'GET /backup-protection' && calls.includes('PUT /backup-protection')
  await encryptOn()
  find('Alert', CRYPT, 'Neue Sicherungen werden ab jetzt verschlüsselt.')
  assert.equal(server.protection.encrypt, true)
  assert.equal(find('Toggle', CRYPT).checked, true)
})

const file = (content, size = 10) => ({ size, text: () => content })
const pick = (f) => use(() => find('Input', IMPORT).onChange({ target: { files: [f] } }))
async function openImport() {
  await open('protection')
  await click(CRYPT, IMPORT)
}

test('Scheitert das Nachladen nach dem Einlesen, steht der Fehler da', async () => {
  await openImport()
  await pick(file(Promise.resolve('Schlüssel')))
  await use(() => find('TextField', IMPORT).onChange({ target: { value: 'geheim' } }))
  server.fail = (call) => call === 'GET /backup-protection'
  await use(() => find('form', IMPORT).onSubmit({ preventDefault() {} }))
  find('Alert', '', 'Server nicht erreichbar')
})

test('Es zählt die zuletzt gewählte Schlüsseldatei', async () => {
  await openImport()
  const slow = Promise.withResolvers()
  await pick(file(slow.promise))
  await pick(file(Promise.resolve('zweite')))
  await act(async () => slow.resolve('erste'))
  assert.equal(find('TextArea', IMPORT).value, 'zweite')
})

test('Nach einer unbrauchbaren Datei bleibt keine frühere zum Einlesen übrig', async () => {
  await openImport()
  await pick(file(Promise.resolve('erste')))
  await pick(file(Promise.resolve('zu groß'), 1e6))
  assert.equal(find('TextArea', IMPORT).value, '')
  await pick(file(Promise.resolve('erste')))
  await pick(file(Promise.reject(new Error('weg'))))
  assert.equal(find('TextArea', IMPORT).value, '')
})

test('Während des Sicherns lässt sich das Passwort nicht ändern', async () => {
  await open('settings')
  const fields = () => all('TextField', 'Einstellungen sichern')
  for (const i of [0, 1]) await use(() => fields()[i].onChange({ target: { value: 'geheim123' } }))
  server.hold = (call) => call === 'POST /system/backup'
  await click('Einstellungen sichern', 'Sicherung herunterladen')
  assert.deepEqual(fields().map((f) => !!f.disabled), [true, true])
  await release()
  assert.deepEqual(fields().map((f) => !!f.disabled), [false, false])
  find('Alert', 'Einstellungen sichern', 'Sicherung heruntergeladen.')
})

test('Der Fehler einer Sicherungsdatei gilt nicht für die nächste', async () => {
  const area = 'Sicherung wiederherstellen'
  await open('settings')
  const choose = (name) => use(() => find('Input', area).onChange({ target: { files: [new File(['x'], name)] } }))
  await choose('alt.oraosbak')
  await use(() => find('TextField', area).onChange({ target: { value: 'falsch' } }))
  await click(area, 'Nur prüfen')
  assert.equal(find('ErrorText', area).error, 'Das Passwort passt nicht')
  await choose('neu.oraosbak')
  assert.equal(find('ErrorText', area).error, '')
})

test('Eingefügter Schlüssel hat Vorrang vor einer noch lesenden Datei', async () => {
  await openImport()
  const slow = Promise.withResolvers()
  await pick(file(slow.promise))
  await use(() => find('TextArea', IMPORT).onChange({ target: { value: 'manuell' } }))
  await act(async () => slow.resolve('vorige Datei'))
  assert.equal(find('TextArea', IMPORT).value, 'manuell')
})

for (const [tab, kind] of [['apps', 'app'], ['vms', 'vm'], ['folders', 'folder']]) {
  test(kind + ' – ein alter Plan überschreibt keine neuere Änderung, auch nicht beim erneuten Speichern', async () => {
    server.tab = tab
    server.path = '/' + kind + '-backups/settings'
    server.plan = { revision: 'old', enabled: true, folder: '/alt', time: '02:30', keep: 5, paths: ['/quelle'], vms: [], apps: [], discord: 'off', timezone: 'UTC' }
    await open(tab)
    const field = () => all(kind === 'app' ? 'Input' : 'TextField').find((p) => p.type === 'time')
    const change = (value) => use(() => field().onChange({ target: { value } }))
    const save = () => use(() => kind === 'app' ? find('form', '').onSubmit({ preventDefault() {} }) : all('Button').find((b) => text(b.children) === 'Speichern').onClick())
    await change('03:00')
    server.plan = { ...server.plan, revision: 'other', folder: '/neu', time: '04:00' }
    await save()
    assert.equal(server.plan.folder, '/neu')
    assert.equal(server.sent.revision, 'old')
    await click('', 'Aktuellen Plan laden')
    assert.equal(field().value, '04:00')
    await change('05:00')
    await save()
    assert.deepEqual([server.sent.revision, server.plan.folder, server.plan.time], ['other', '/neu', '05:00'])
  })
}

for (const [tab, path, loaded] of [['protection', '/backup-protection', CRYPT], ['apps', '/apps', 'Jetzt sichern'], ['apps', '/app-backups/settings', 'Jetzt sichern']]) {
  test(path + ' – nach einem Ladefehler lässt sich das Laden wiederholen', async () => {
    if (tab === 'apps') appPlan()
    server.fail = (call) => call === 'GET ' + path
    await open(tab)
    find('Alert', '', 'Server nicht erreichbar')
    await click('', 'Erneut versuchen')
    find('Alert', '', 'Server nicht erreichbar') // scheitert es wieder, bleibt der Knopf
    server.fail = undefined
    await click('', 'Erneut versuchen')
    assert.equal(all('Button').filter((b) => text(b.children) === 'Erneut versuchen').length, 0)
    if (tab === 'apps') find('Button', '', loaded)
    else find('Toggle', loaded)
  })
}

function appPlan() {
  server.tab = 'apps'
  server.path = '/app-backups/settings'
  server.plan = { revision: 'old', enabled: true, protectUpdates: false, folder: '/alt', time: '02:30', keep: 5, stop: false, apps: [], discord: 'off', hasWebhook: false, timezone: 'UTC' }
}
const timeField = () => all('Input').find((p) => p.type === 'time')
const setTime = (value) => use(() => timeField().onChange({ target: { value } }))
const submitPlan = () => use(() => find('form', '').onSubmit({ preventDefault() {} }))
const planButtons = () => ({ save: !find('Button', '', 'Speichern').disabled, run: !find('Button', '', 'Jetzt sichern').disabled })
// Ein anderes Gerät ändert den Stand; der Server meldet das wie im Betrieb.
async function elsewhere(changes) {
  const { startEvents, stopEvents } = await import('../src/lib/events.ts')
  let sock
  mock.property(globalThis, 'WebSocket', class {
    constructor() { sock = this }
    close() {}
  })
  server.plan = { ...server.plan, ...changes }
  startEvents()
  await use(() => sock.onmessage({ data: '{"type":"backups"}' }))
  stopEvents()
  mock.restoreAll()
}

test('App-Plan – Sofortstart am Speicherort, Update-Schutz und Discord eingeklappt', async () => {
  appPlan()
  await open('apps')
  const extra = find('details', '', 'Update-Schutz und Discord')
  assert.ok(!extra.open)
  assert.equal(find('Button', 'Speicherort', 'Jetzt sichern').disabled, false)
  await click('Speicherort', 'Jetzt sichern')
  find('Alert', 'Speicherort', 'Sicherung läuft')
  assert.equal(calls.filter((c) => c === 'POST /app-backups/run').length, 1)
  await setTime('04:00')
  assert.equal(find('Button', 'Speicherort', 'Jetzt sichern').disabled, true)
})

test('App-Plan – ohne eigene Eingabe folgt das Formular der Änderung eines anderen Geräts', async () => {
  appPlan()
  await open('apps')
  await elsewhere({ revision: 'other', folder: '/neu', time: '04:00', hasWebhook: true })
  assert.equal(timeField().value, '04:00')
  assert.ok(all('Input').some((p) => p.value === '/neu'))
  find('Button', '', 'Webhook entfernen')
  assert.deepEqual(planButtons(), { save: false, run: true })
  await setTime('05:00')
  await submitPlan()
  assert.deepEqual([server.sent.revision, server.plan.folder, server.plan.time], ['other', '/neu', '05:00'])
  assert.deepEqual(planButtons(), { save: false, run: true })
})

test('App-Plan – ein eigener Entwurf übersteht die fremde Änderung und überschreibt sie nicht', async () => {
  appPlan()
  await open('apps')
  await setTime('03:00')
  await elsewhere({ revision: 'other', time: '04:00' })
  assert.equal(timeField().value, '03:00')
  assert.deepEqual(planButtons(), { save: true, run: false })
  await submitPlan()
  assert.deepEqual([server.sent.revision, server.plan.time, timeField().value], ['old', '04:00', '03:00'])
  await click('', 'Aktuellen Plan laden')
  assert.equal(timeField().value, '04:00')
  assert.deepEqual(planButtons(), { save: false, run: true })
})

test('App-Plan – ein zurückgenommener Entwurf gibt den frischen Stand frei', async () => {
  appPlan()
  await open('apps')
  await setTime('03:00')
  await elsewhere({ revision: 'other', time: '04:00' })
  await setTime('02:30')
  assert.equal(timeField().value, '04:00')
  assert.deepEqual(planButtons(), { save: false, run: true })
})

for (const during of ['05:00', '02:30']) {
  test('App-Plan – während des Speicherns auf ' + during + ' Geändertes bleibt stehen', async () => {
    appPlan()
    await open('apps')
    await setTime('03:00')
    server.hold = (call) => call === 'PUT /app-backups/settings'
    await submitPlan()
    await setTime(during)
    await release()
    assert.deepEqual([server.plan.time, timeField().value], ['03:00', during])
    assert.deepEqual(planButtons(), { save: true, run: false })
    await submitPlan()
    assert.deepEqual([server.sent.revision, server.plan.time], ['new', during])
  })
}

test('App-Plan – eine Statusmeldung verwirft weder Entwurf noch Rückmeldung', async () => {
  appPlan()
  await open('apps')
  await click('', 'Jetzt sichern')
  await elsewhere({ running: true })
  find('Alert', '', 'Sicherung läuft')
  await setTime('03:00')
  await elsewhere({ running: false })
  assert.equal(timeField().value, '03:00')
})
