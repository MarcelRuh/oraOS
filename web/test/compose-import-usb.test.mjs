// „App übernehmen“ direkt von einem externen Laufwerk: echter Dialog und echte Ordnerauswahl gegen
// einen kleinen Server im Speicher. Bausteine aus ui.tsx und HTML-Elemente melden nur ihre Angaben.
import assert from 'node:assert/strict'
import { existsSync, globSync, readFileSync } from 'node:fs'
import { registerHooks } from 'node:module'
import { afterEach, beforeEach, mock, test } from 'node:test'
import * as React from 'react'
import ts from 'typescript'

const stubs = {
  '/lib/prefs.tsx': 'export const usePrefs = () => ({ lang: store.lang, t: (de, en) => (store.lang === "en" ? en : de) }); export const useT = () => usePrefs().t',
  '/components/JobProgress.tsx': 'export const JobProgress = part("JobProgress")',
}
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
    const stub = Object.keys(stubs).find((end) => url.endsWith(end))
    return { format: 'module', source: stub ? stubs[stub] : url.endsWith('/components/ui.tsx') ? parts(file) : ts.transpileModule(file, { compilerOptions }).outputText, shortCircuit: true }
  },
})

const { act, Children, createContext, createElement, Fragment, isValidElement, useContext, useId, useLayoutEffect } = React
const Area = createContext('') // Titel des Dialogs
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
      const inner = [props.children, props.footer].map((c, i) => createElement(Fragment, { key: i }, Children.toArray(c).filter(isValidElement)))
      return name === 'Modal' ? createElement(Area, { value: props.title }, inner) : inner
    })
  return known.get(name)
}
const text = (node) => (isValidElement(node) ? text(node.props.children) : Array.isArray(node) ? node.map(text).join('') : typeof node === 'string' ? node : '')

const USB = { path: '/mnt/oraos/temp-backup-21a3501d38c7', name: 'temp-backup', kind: 'usb', totalBytes: 2e12, availableBytes: 5e11 }
const STICK = { path: '/mnt/oraos/stick-0815aaaa4711', name: 'stick', kind: 'usb', totalBytes: 64e9, availableBytes: 1e9 }
const TANK = { path: '/tank', name: 'tank', kind: 'pool', totalBytes: 4e12, availableBytes: 3e12 }
const APP = USB.path + '/Umzug/Nextcloud'
const tree = { '/tank': ['Fotos'], '/tank/Fotos': [], [USB.path]: ['Umzug'], [USB.path + '/Umzug']: ['Nextcloud'], [APP]: ['data'], [STICK.path]: [] }
const preview = { composeFile: 'compose.yaml', hasEnv: false, revision: 'r7', services: ['web'], mounts: [] }

let server // usb: eingehängte Laufwerke, fail: { Anfrage: Meldung }
const store = { lang: 'de' }
const calls = []
const sent = []
const fail = (status, message) => Response.json({ error: { code: 'test', message } }, { status })
function handle(call, body) {
  if (server.fail[call]) return fail(503, server.fail[call])
  if (call === 'GET /files/roots') return Response.json({ roots: [TANK], favorites: [] })
  if (call === 'GET /files/roots?usb=only') return Response.json({ roots: server.usb, favorites: [] })
  if (call.startsWith('GET /files?path=')) {
    const path = decodeURIComponent(call.slice('GET /files?path='.length))
    const root = [TANK, ...server.usb].find((r) => path === r.path || path.startsWith(r.path + '/'))
    if (!root || !tree[path]) return fail(404, 'Ordner nicht gefunden')
    return Response.json({ path, root, truncated: false, entries: tree[path].map((name) => ({ name, kind: 'dir', size: 0, link: false, protected: false })) })
  }
  sent.push([call, body])
  if (call === 'POST /app-backups/import/preview') return Response.json(preview)
  if (call === 'POST /app-backups/import') return Response.json({ jobId: 'j1' }, { status: 202 })
  return fail(404, 'nicht simuliert: ' + call)
}

const element = () => Object.assign(new EventTarget(), { nodeType: 1, nodeName: 'DIV', tagName: 'DIV', ownerDocument: document, click() {}, remove() {}, appendChild() {} })
const document = Object.assign(new EventTarget(), { visibilityState: 'visible', activeElement: null, nodeType: 9, getElementById: () => null })
document.body = element()
Object.assign(globalThis, {
  window: globalThis,
  document,
  part,
  store,
  React: { ...React, createElement: (type, ...rest) => createElement(typeof type === 'string' ? part(type) : type, ...rest) },
  addEventListener() {},
  removeEventListener() {},
  dispatchEvent() {},
  location: { protocol: 'https:', host: 'oraos.test', pathname: '/backup', search: '?tab=apps' },
  HTMLIFrameElement: class {},
  IS_REACT_ACT_ENVIRONMENT: true,
  fetch: async (url, { method = 'GET', body } = {}) => {
    if (url.endsWith('/auth/csrf')) return Response.json({ csrfToken: 'x' })
    const call = `${method} ${url.replace('/api/v1', '')}`
    calls.push(call)
    return handle(call, body && JSON.parse(body))
  },
})

const { createRoot } = await import('react-dom/client')
const { ComposeImport } = await import('../src/pages/apps/ComposeImport.tsx')
const { FolderPicker } = await import('../src/components/FolderPicker.tsx')
document.createElement = () => element() // erst jetzt, sonst sucht react-dom beim Laden ein ganzes DOM

let root
const show = async (node) => {
  root = createRoot(element())
  await act(async () => root.render(node))
}
const all = (name) => [...live.values()].filter((e) => e.name === name).map((e) => e.props)
const labels = () => [...all('button'), ...all('Button')].map((p) => text(p.children))
const button = (label) => {
  const found = [...all('button'), ...all('Button')].filter((p) => text(p.children).startsWith(label))
  assert.equal(found.length, 1, `„${label}“ ${found.length}-mal gefunden in: ${labels().join(' | ')}`)
  return found[0]
}
const press = async (label) => {
  const b = button(label)
  assert.ok(!b.disabled && !b.busy, `„${label}“ ist gesperrt`)
  await act(async () => void b.onClick())
}
const words = () => [...live.values()].filter((e) => /^(p|h3|span|dt|dd)$/.test(e.name)).map((e) => text(e.props.children)).join(' | ')
const facts = () => all('KV')[0].items.map(([name, value]) => name + ': ' + text(value))
const errors = () => all('ErrorText').map((p) => p.error).filter(Boolean)
const later = (ms) => act(async () => mock.timers.tick(ms))
const count = (call) => calls.filter((c) => c === call).length
const plug = async (...usb) => {
  server.usb = usb
  await act(async () => document.dispatchEvent(new Event('oraos:drives-changed')))
}
const openPicker = async () => {
  await show(createElement(ComposeImport, { taken: ['jellyfin'], onDone() {} }))
  await press(store.lang === 'en' ? 'Import app' : 'App übernehmen')
  await press(store.lang === 'en' ? 'Choose folder' : 'Ordner wählen')
}

beforeEach(() => {
  mock.timers.enable({ apis: ['setTimeout', 'setInterval', 'Date'], now: Date.parse('2026-12-31T10:00:00Z') })
  calls.length = sent.length = 0
  store.lang = 'de'
  server = { usb: [USB], fail: {} }
})
afterEach(async () => {
  if (root) await act(async () => root.unmount())
  root = undefined
  mock.timers.reset()
  assert.equal(live.size, 0)
})

test('Die App-Übernahme zeigt eingehängte externe Laufwerke mit Namen und Platz neben dem Speicher', async () => {
  server.usb = [USB, STICK]
  await openPicker()
  assert.equal(count('GET /files/roots?usb=only'), 1)
  assert.match(words(), /Externe Laufwerke/)
  assert.match(text(button('temp-backup').children), /frei von/)
  button('stick')
  button('tank')
  assert.doesNotMatch(labels().join(), /21a3501d38c7/)
})

test('Andere Ordnerauswahlen fragen keine externen Laufwerke ab und zeigen keine', async () => {
  for (const purpose of [undefined, 'sync']) {
    calls.length = 0
    await show(createElement(FolderPicker, { purpose, onPick() {}, onClose() {} }))
    await plug(USB)
    await later(60_000)
    assert.deepEqual(calls, ['GET /files/roots'], String(purpose))
    assert.doesNotMatch(words() + labels().join(), /Extern|temp-backup/)
    await press('tank')
    button('Neuer Ordner')
    await act(async () => root.unmount())
  }
  root = undefined
  const users = globSync('src/**/*.tsx', { cwd: new URL('..', import.meta.url) }).filter((f) => /<FolderPicker\s[^>]*purpose="import"/.test(readFileSync(new URL('../' + f, import.meta.url), 'utf8')))
  assert.deepEqual(users, ['src/pages/apps/ComposeImport.tsx'])
})

test('Unterordner auf dem Laufwerk: Prüfung und Übernahme bekommen den ganzen Pfad, geschrieben wird dort nichts', async () => {
  await openPicker()
  for (const step of ['temp-backup', 'Umzug', 'Nextcloud']) {
    await press(step)
    assert.doesNotMatch(labels().join(), /Neuer Ordner/)
  }
  // Der Weg nennt das Laufwerk beim Namen, nicht den Einhängepunkt.
  assert.deepEqual(all('ol').flatMap((p) => all('button').filter((b) => /^(Orte|temp-backup|Umzug)$/.test(text(b.children))).map((b) => text(b.children))), ['Orte', 'temp-backup', 'Umzug'])
  await press('Diesen Ordner wählen')
  assert.match(words(), new RegExp(APP))
  assert.match(words(), /externen Laufwerk „temp-backup“/)
  assert.equal(all('Input')[0].value, 'nextcloud')
  await press('Prüfen')
  assert.deepEqual(facts().slice(1, 3), ['Ordner: ' + APP, 'Externes Laufwerk: temp-backup'])
  for (const box of all('input')) await act(async () => box.onChange({ target: { checked: true } }))
  await press('Übernehmen')
  assert.deepEqual(sent, [
    ['POST /app-backups/import/preview', { folder: APP, name: 'nextcloud' }],
    ['POST /app-backups/import', { folder: APP, name: 'nextcloud', revision: 'r7' }],
  ])
  assert.match(words(), /„temp-backup“ angeschlossen, bis/)
  await act(async () => all('JobProgress')[0].onDone(true))
  assert.doesNotMatch(words(), /angeschlossen, bis/)
})

test('Auch der Hauptordner des Laufwerks ist wählbar; der Name kommt vom Laufwerk und wandert mit', async () => {
  await openPicker()
  await press('temp-backup')
  await press('Diesen Ordner wählen')
  assert.match(words(), new RegExp(USB.path))
  assert.equal(all('Input')[0].value, 'temp-backup')
  // Beim Ändern öffnet sich derselbe Ordner. Der Vorschlag folgt, ein eigener Name bleibt.
  await press('Ordner ändern')
  await press('Umzug')
  await press('Diesen Ordner wählen')
  assert.equal(all('Input')[0].value, 'umzug')
  await act(async () => all('Input')[0].onChange({ target: { value: 'cloud' } }))
  await press('Ordner ändern')
  await press('Orte')
  await press('tank')
  await press('Diesen Ordner wählen')
  assert.equal(all('Input')[0].value, 'cloud')
  assert.doesNotMatch(words(), /temp-backup/)
  await press('Prüfen')
  assert.deepEqual(sent, [['POST /app-backups/import/preview', { folder: '/tank', name: 'cloud' }]])
  assert.doesNotMatch(facts().join(), /Externes Laufwerk/)
})

test('Ohne Laufwerk steht da, was zu tun ist. Später verbundene erscheinen von selbst oder auf Knopfdruck', async () => {
  server.usb = []
  await openPicker()
  assert.match(words(), /Kein externes Laufwerk verbunden.*Externe Speicher/)
  await plug(USB)
  button('temp-backup')
  assert.doesNotMatch(words(), /Kein externes Laufwerk/)
  server.usb = [USB, STICK]
  await later(15_000)
  button('stick')
  server.usb = [STICK]
  await press('Aktualisieren')
  assert.doesNotMatch(labels().join(), /temp-backup/)
  // Der Speicher des Servers wird dabei nicht jedes Mal neu abgefragt.
  assert.equal(count('GET /files/roots'), 1)
})

test('Wird das offene Laufwerk getrennt, ist nichts mehr wählbar. Kommt es zurück, geht es dort weiter', async () => {
  await openPicker()
  await press('temp-backup')
  await press('Umzug')
  await plug()
  assert.match(words(), /„temp-backup“ ist nicht mehr verbunden/)
  assert.equal(button('Diesen Ordner wählen').disabled, true)
  assert.equal(all('Loading').length, 0)
  const before = count('GET /files?path=' + encodeURIComponent(USB.path + '/Umzug'))
  await plug(USB)
  assert.doesNotMatch(words(), /nicht mehr verbunden/)
  assert.equal(count('GET /files?path=' + encodeURIComponent(USB.path + '/Umzug')), before + 1)
  button('Nextcloud')
  assert.equal(button('Diesen Ordner wählen').disabled, false)
  // Ohne Ereignis fällt es spätestens beim nächsten Klick auf, nicht erst nach 15 Sekunden.
  server.usb = []
  await press('Nextcloud')
  assert.match(words(), /„temp-backup“ ist nicht mehr verbunden/)
  assert.deepEqual(errors(), [])
  await press('Orte')
  button('tank')
})

test('Eine Störung trifft nur ihren Teil und verschwindet beim Aktualisieren', async () => {
  server.fail = { 'GET /files/roots?usb=only': 'Laufwerke nicht lesbar' }
  await openPicker()
  button('tank')
  assert.deepEqual(errors(), ['Laufwerke nicht lesbar'])
  assert.doesNotMatch(words(), /Kein externes Laufwerk/)
  server.fail = {}
  await press('Aktualisieren')
  button('temp-backup')
  assert.deepEqual(errors(), [])
  await act(async () => root.unmount())

  server.fail = { 'GET /files/roots': 'Speicher nicht lesbar' }
  await openPicker()
  button('temp-backup')
  assert.deepEqual(errors(), ['Speicher nicht lesbar'])
  server.fail = {}
  await press('Aktualisieren')
  button('tank')
  assert.deepEqual(errors(), [])

  // Ein Lesefehler bei verbundenem Laufwerk bleibt sichtbar und heilt von selbst.
  server.fail = { ['GET /files?path=' + encodeURIComponent(USB.path)]: 'Lesefehler' }
  await press('temp-backup')
  assert.deepEqual(errors(), ['Lesefehler'])
  assert.equal(button('Diesen Ordner wählen').disabled, true)
  server.fail = {}
  await later(15_000)
  assert.deepEqual(errors(), [])
  assert.equal(button('Diesen Ordner wählen').disabled, false)
})

test('Auf Englisch steht alles auf Englisch', async () => {
  store.lang = 'en'
  server.usb = []
  await openPicker()
  assert.match(words(), /External drives.*No external drive connected.*External storage/)
  await plug(USB)
  assert.match(text(button('temp-backup').children), /free of/)
  await press('temp-backup')
  await plug()
  assert.match(words(), /“temp-backup” is no longer connected/)
  await plug(USB)
  await press('Choose this folder')
  assert.match(words(), /external drive “temp-backup”/)
  assert.doesNotMatch(words() + labels().join(), /[äöüß„]|Laufwerk|Ordner/)
})
