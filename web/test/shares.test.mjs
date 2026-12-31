// Prüft Netzlaufwerke mit echtem React gegen einen kleinen Server im Speicher:
// Ordnerauswahl, Wechsel zwischen Ordner und Dataset, Anlegen und Bearbeiten.
import assert from 'node:assert/strict'
import { existsSync, readFileSync } from 'node:fs'
import { registerHooks } from 'node:module'
import { afterEach, beforeEach, test } from 'node:test'
import * as React from 'react'
import ts from 'typescript'

const stubs = {
  '/lib/prefs.tsx': `
    export const usePrefs = () => ({ lang: globalThis.shareLang, t: (de, en) => (globalThis.shareLang === 'de' ? de : en) })
    export const useT = () => usePrefs().t`,
  '/lib/session.tsx': `export const useSession = () => ({ isAdmin: true, user: { name: 'test' } })`,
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
    const stub = Object.keys(stubs).find((path) => url.endsWith(path))
    const source = stub ? stubs[stub] : url.endsWith('/components/ui.tsx') ? parts(file) : ts.transpileModule(file, { compilerOptions }).outputText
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
const find = (name, area, label) => {
  const found = all(name, area).filter((p) => `${p.label ?? ''}${text(p.children)}` === label)
  assert.equal(found.length, 1, `${name} „${label}“ in „${area}“: ${found.length}-mal gefunden`)
  return found[0]
}
const use = (fn) => act(async () => void fn())
const click = (area, label) => {
  const b = find('Button', area, label)
  assert.ok(!b.disabled && !b.busy, `„${label}“ ist gesperrt`)
  return use(b.onClick)
}

const NEW = 'Netzlaufwerk anlegen'
const PICK = 'Ordner wählen'
const RAID = '/raid/daten'
const SINGLE = '/srv/oraos-disk/Files'
const TANK = '/mnt/tank'
const place = (kind, path, name) => ({ kind, path, name, totalBytes: 0, availableBytes: 0 })
const usb = place('usb', '/mnt/oraos/stick', 'stick')
const legacy = place('legacy', '/var/lib/oraos/apps', 'App-Daten')
const system = place('system', '/DATA', 'Systemplatte')
const raid = place('raid', RAID, 'raid5')
const single = place('single', SINGLE, 'SSD')
const tank = place('pool', TANK, 'tank')
const dir = (name, over) => ({ name, kind: 'dir', link: false, size: 0, modifiedAt: '', protected: false, ...over })
const tree = {
  [RAID]: [dir('Medien'), dir('Abkürzung', { link: true }), dir('.versteckt'), dir('notiz.txt', { kind: 'file' })],
  [`${RAID}/Medien`]: [dir('Müllers Filme & Serien')],
  [`${RAID}/Medien/Müllers Filme & Serien`]: [],
  [SINGLE]: [dir('Musik')],
  [`${SINGLE}/Musik`]: [],
  [TANK]: [dir('fotos', { protected: true })],
  [`${TANK}/fotos`]: [dir('2026')],
  [`${TANK}/fotos/2026`]: [],
}
const dataset = (name, kind) => ({ name, kind, pool: 'tank', mountpoint: '/mnt/' + name, usedBytes: 0, availableBytes: 0, quotaBytes: 0 })
const zfs = [dataset('tank', 'pool'), dataset('tank/fotos', 'folder'), dataset('tank/musik', 'folder'), dataset('tank/app', 'app')]
const access = [{ kind: 'user', id: 7, level: 'read' }, { kind: 'group', id: 3, level: 'write' }]
const rights = { comment: 'Für alle', guest: true, timeMachine: true, timeMachineQuotaBytes: 5e9, access }
const saved = { id: 4, name: 'Fotos', url: 'smb://oraos.local/Fotos', createdAt: '', ...rights }
const onDataset = { ...saved, dataset: 'tank/fotos', path: '/mnt/tank/fotos' }
const onFolder = { ...saved, dataset: '', folderPath: `${RAID}/Medien`, path: `${RAID}/Medien` }

let server
const sent = []
const fail = (message) => Response.json({ error: { code: 'test', message } }, { status: 500 })
function handle(call, body) {
  if (call === 'GET /shares') return Response.json({ shares: server.shares })
  if (call === 'GET /datasets') return server.zfsError ? fail(server.zfsError) : Response.json({ datasets: server.datasets })
  if (call === 'GET /users') return Response.json({ users: [{ id: 7, name: 'anna' }] })
  if (call === 'GET /groups') return Response.json({ groups: [{ id: 3, name: 'familie', members: [] }] })
  if (call === 'GET /files/roots') return Response.json({ roots: server.roots, favorites: server.favorites })
  if (call === 'POST /files/folder') {
    const path = `${body.path}/${body.name}`
    server.tree = { ...server.tree, [path]: [] }
    return Response.json({ path })
  }
  if (call.startsWith('GET /files?path=')) {
    const path = decodeURIComponent(call.slice('GET /files?path='.length))
    return server.tree[path] ? Response.json({ path, root: raid, entries: server.tree[path], truncated: false }) : fail('Nicht erreichbar')
  }
  return server.saveError ? fail(server.saveError) : Response.json({})
}

const element = () => Object.assign(new EventTarget(), { nodeType: 1, nodeName: 'DIV', tagName: 'DIV', ownerDocument: document, click() {}, remove() {}, appendChild() {} })
const document = Object.assign(new EventTarget(), { visibilityState: 'visible', activeElement: null, nodeType: 9, getElementById: () => null })
document.body = element()
const events = new EventTarget()
Object.assign(globalThis, {
  window: globalThis,
  document,
  part,
  shareLang: 'de',
  React: { ...React, createElement: (type, ...rest) => createElement(typeof type === 'string' ? part(type) : type, ...rest) },
  addEventListener: events.addEventListener.bind(events),
  removeEventListener: events.removeEventListener.bind(events),
  dispatchEvent: events.dispatchEvent.bind(events),
  location: { protocol: 'https:', host: 'oraos.test', pathname: '/shares', search: '' },
  HTMLIFrameElement: class {},
  IS_REACT_ACT_ENVIRONMENT: true,
  fetch: async (url, { method = 'GET', body } = {}) => {
    if (url.endsWith('/auth/csrf')) return Response.json({ csrfToken: 'x' })
    const call = `${method} ${url.replace('/api/v1', '')}`
    const data = body && JSON.parse(body)
    if (body) sent.push([call, data])
    return handle(call, data)
  },
})

const { createRoot } = await import('react-dom/client')
const { SharesPage } = await import('../src/pages/Shares.tsx')
const { FolderPicker } = await import('../src/components/FolderPicker.tsx')
const lib = await import('../src/lib/shareFolders.ts')
document.createElement = () => element() // erst jetzt, sonst sucht react-dom beim Laden ein ganzes DOM

let root
async function show(node = createElement(SharesPage)) {
  root = createRoot(element())
  await act(async () => root.render(node))
  await use(() => {})
}
const open = async (share) => {
  server.shares = share ? [share] : []
  await show()
  await click(share ? share.name : '', share ? 'Bearbeiten' : NEW)
}
const dialog = () => all('Modal').at(-1)?.title
// Zeilen der Ordnerauswahl: Beschriftung → Angaben
const rows = () => all('button', PICK).filter((p) => p.className.includes('min-h-11')).map((p) => ({ label: text(p.children[1].props.children[0]), open: p.onClick }))
const labels = () => rows().map((r) => r.label)
const enter = async (...names) => {
  for (const name of names) {
    const row = rows().find((r) => r.label === name)
    assert.ok(row, `„${name}“ fehlt in ${labels().join(', ')}`)
    await use(row.open)
  }
}
const chooseButton = () => find('Button', PICK, 'Diesen Ordner wählen')
const mode = (value) => use(() => all('input').find((p) => p.value === value).onChange())
const modes = () => all('input').filter((p) => p.type === 'radio').map((p) => [p.value, p.checked])
const field = (label) => all('TextField').find((p) => p.label === label)
const shown = () => all('span').map((p) => text(p.children))
const select = () => all('Select').find((p) => p.id?.endsWith('-ds'))
const save = (area) => click(area, 'Speichern')
const saveLocked = () => all('Button').find((p) => text(p.children) === 'Speichern').disabled

beforeEach(() => {
  sent.length = 0
  globalThis.shareLang = 'de'
  server = { shares: [], datasets: zfs, roots: [system, raid, single, tank, legacy], favorites: [], tree }
})
afterEach(async () => {
  if (root) await act(async () => root.unmount())
  root = undefined
  assert.equal(live.size, 0)
})

test('nur Ordner auf RAID, Einzellaufwerk und Pool, nie der ganze Speicher', () => {
  const roots = [system, raid, single, tank, legacy, usb]
  assert.deepEqual(lib.shareRoots(roots), [raid, single, tank])
  for (const ok of [`${RAID}/Medien`, `${RAID}/a/b/c d/ü`, `${SINGLE}/Musik`, `${TANK}/fotos/2026`]) assert.equal(lib.canShare(ok, roots), true, ok)
  for (const no of ['', '/', RAID, RAID + '/', SINGLE, TANK, '/raid', '/raid/daten2/x', '/DATA/Media', usb.path + '/x', legacy.path + '/x']) assert.equal(lib.canShare(no, roots), false, no)
  // Der tiefste Hauptordner entscheidet.
  assert.equal(lib.canShare(`${RAID}/usb/x`, [raid, place('usb', `${RAID}/usb`, 'stick')]), false)
})

test('Ziel lesen und senden: folderPath gilt vorrangig, Wechsel löst ihn ausdrücklich ab', () => {
  assert.deepEqual(lib.targetOf(null), { mode: 'folder', folder: '', dataset: '' })
  assert.deepEqual(lib.targetOf(onDataset), { mode: 'dataset', folder: '', dataset: 'tank/fotos' })
  assert.deepEqual(lib.targetOf({ ...onDataset, folderPath: '' }).mode, 'dataset')
  assert.deepEqual(lib.targetOf({ ...onFolder, path: '', dataset: 'tank/fotos' }), { mode: 'folder', folder: `${RAID}/Medien`, dataset: '' })
  const whole = { mode: 'dataset', folder: '', dataset: 'tank/musik' }
  assert.deepEqual(lib.targetInput(whole, null), { dataset: 'tank/musik' })
  assert.deepEqual(lib.targetInput(whole, onDataset), { dataset: 'tank/musik' })
  assert.deepEqual(lib.targetInput(whole, onFolder), { dataset: 'tank/musik', folderPath: '' })
  assert.deepEqual(lib.targetInput({ ...whole, mode: 'folder', folder: '/raid/x' }, onDataset), { dataset: '', folderPath: '/raid/x' })
})

test('Namensvorschlag ist immer gültig', () => {
  const names = { '/r/Filme': 'Filme', '/r/Müllers Größe': 'Muellers Groesse', ['/r/' + 'Müller'.normalize('NFD')]: 'Mueller', '/r/Café & Bar/': 'Cafe - Bar', '/r/_intern': 'intern', '/r/写真': '', 'tank/fotos': 'fotos' }
  for (const [path, name] of Object.entries(names)) assert.equal(lib.suggestName(path), name)
  const long = lib.suggestName('/r/' + 'a'.repeat(47) + ' b')
  assert.match(long, /^[A-Za-z0-9][A-Za-z0-9 _-]{0,47}$/)
})

test('ohne ZFS: tiefen RAID-Ordner mit Leerzeichen und Umlauten freigeben', async () => {
  Object.assign(server, { datasets: [], roots: [system, raid, legacy] })
  await open()
  assert.deepEqual(modes(), []) // ohne Datasets keine Auswahl der Art
  assert.equal(saveLocked(), true)
  await click(NEW, PICK)
  assert.deepEqual(labels(), ['raid5'])
  await enter('raid5')
  assert.equal(chooseButton().disabled, true) // nicht der ganze Speicher
  assert.deepEqual(labels(), ['Medien']) // keine Links, Dateien, versteckten Ordner
  await enter('Medien', 'Müllers Filme & Serien')
  await click(PICK, 'Diesen Ordner wählen')
  const path = `${RAID}/Medien/Müllers Filme & Serien`
  assert.equal(dialog(), NEW)
  assert.ok(shown().includes(path))
  assert.equal(field('Name im Netzwerk').value, 'Muellers Filme - Serien')
  await save(NEW)
  assert.deepEqual(sent, [['POST /shares', { name: 'Muellers Filme - Serien', dataset: '', folderPath: path, comment: '', guest: false, timeMachine: false, timeMachineQuotaBytes: 0, access: [{ kind: 'everyone', level: 'write' }] }]])
  assert.equal(dialog(), undefined)
})

test('Einzellaufwerk und Unterordner eines Datasets; Vorschlag folgt nur bis zur eigenen Eingabe', async () => {
  await open()
  await click(NEW, PICK)
  assert.deepEqual(labels(), ['raid5', 'SSD', 'tank'])
  await enter('SSD', 'Musik')
  await click(PICK, 'Diesen Ordner wählen')
  assert.equal(field('Name im Netzwerk').value, 'Musik')
  await click(NEW, 'Ändern')
  await use(() => find('IconButton', PICK, 'Eine Ebene höher').onClick())
  await use(() => find('IconButton', PICK, 'Eine Ebene höher').onClick())
  await enter('tank', 'fotos', '2026')
  await click(PICK, 'Diesen Ordner wählen')
  assert.equal(field('Name im Netzwerk').value, '2026')
  await use(() => field('Name im Netzwerk').onChange({ target: { value: 'Urlaub' } }))
  await click(NEW, 'Ändern')
  await use(() => find('IconButton', PICK, 'Eine Ebene höher').onClick())
  await click(PICK, 'Diesen Ordner wählen')
  assert.equal(field('Name im Netzwerk').value, 'Urlaub')
  await save(NEW)
  assert.equal(sent[0][1].folderPath, `${TANK}/fotos`)
  assert.equal(sent[0][1].dataset, '')
})

test('neuer Ordner auf dem Speicher lässt sich gleich freigeben', async () => {
  await open()
  await click(NEW, PICK)
  await enter('raid5')
  await click(PICK, 'Neuer Ordner')
  await use(() => all('Input', PICK)[0].onChange({ target: { value: 'Für Oma' } }))
  await use(() => all('form', PICK)[0].onSubmit({ preventDefault() {} }))
  await click(PICK, 'Diesen Ordner wählen')
  await save(NEW)
  assert.deepEqual(sent[0], ['POST /files/folder', { path: RAID, name: 'Für Oma' }])
  assert.equal(sent[1][1].folderPath, `${RAID}/Für Oma`)
})

test('ganzes Dataset anlegen: nur eigene Ordner, ohne Vorauswahl und ohne folderPath', async () => {
  await open()
  assert.deepEqual(modes(), [['folder', true], ['dataset', false]])
  await mode('dataset')
  assert.equal(select().value, '')
  assert.equal(saveLocked(), true)
  assert.deepEqual(all('option').map((p) => p.value).filter((v) => String(v).startsWith('tank')), ['tank/fotos', 'tank/musik'])
  await use(() => select().onChange({ target: { value: 'tank/musik' } }))
  await save(NEW)
  assert.equal(sent[0][1].name, 'musik')
  assert.equal(sent[0][1].dataset, 'tank/musik')
  assert.equal('folderPath' in sent[0][1], false)
})

test('bisherige Dataset-Freigabe bleibt beim Bearbeiten unverändert', async () => {
  await open(onDataset)
  assert.deepEqual(modes(), [['folder', false], ['dataset', true]])
  assert.equal(select().value, 'tank/fotos')
  await save('Fotos')
  assert.deepEqual(sent, [['PUT /shares/4', { name: 'Fotos', dataset: 'tank/fotos', ...rights }]])
})

test('fehlendes Dataset: kein stiller Wechsel, Speichern gesperrt', async () => {
  server.datasets = zfs.filter((d) => d.name !== 'tank/fotos')
  await open(onDataset)
  assert.equal(select().value, 'tank/fotos')
  assert.equal(all('option').find((p) => p.value === 'tank/fotos').disabled, true)
  assert.equal(saveLocked(), true)
})

test('Wechsel Dataset → Ordner behält Name und Rechte', async () => {
  await open(onDataset)
  await mode('folder')
  assert.equal(saveLocked(), true) // erst einen Ordner wählen
  await click('Fotos', PICK)
  await enter('raid5', 'Medien')
  await click(PICK, 'Diesen Ordner wählen')
  await save('Fotos')
  assert.deepEqual(sent, [['PUT /shares/4', { name: 'Fotos', dataset: '', folderPath: `${RAID}/Medien`, ...rights }]])
})

test('Wechsel Ordner → Dataset sendet folderPath leer', async () => {
  await open(onFolder)
  assert.ok(all('span', 'Fotos').some((p) => text(p.children) === onFolder.folderPath)) // Pfad auf der Karte
  await mode('dataset')
  assert.equal(saveLocked(), true)
  await use(() => select().onChange({ target: { value: 'tank/musik' } }))
  await save('Fotos')
  assert.deepEqual(sent, [['PUT /shares/4', { name: 'Fotos', dataset: 'tank/musik', folderPath: '', ...rights }]])
})

test('nicht erreichbarer Ordner bleibt als Ziel erhalten', async () => {
  Object.assign(server, { roots: [system], datasets: [] })
  await open({ ...onFolder, path: '' })
  assert.deepEqual(all('Badge', 'Fotos').map((p) => text(p.children)), ['Ohne Anmeldung', 'Time Machine', 'Nicht erreichbar'])
  assert.equal(all('Alert').length, 1)
  await click('Fotos', 'Ändern')
  assert.equal(chooseButton().disabled, true)
  await click(PICK, 'Abbrechen')
  await save('Fotos')
  assert.deepEqual(sent, [['PUT /shares/4', { name: 'Fotos', dataset: '', folderPath: `${RAID}/Medien`, ...rights }]])
})

test('Fehler der Dataset-Liste sperrt Ordner nicht; Serverfehler bleibt im Dialog', async () => {
  Object.assign(server, { zfsError: 'ZFS klemmt', saveError: 'Geschützter Ordner' })
  await open(onFolder)
  assert.equal(all('Alert').filter((p) => p.title === 'ZFS-Datasets konnten nicht geladen werden').length, 1)
  await save('Fotos')
  assert.equal(all('ErrorText').at(-1).error, 'Geschützter Ordner')
  assert.equal(dialog(), '„Fotos“ bearbeiten')
})

test('Ordnerauswahl: Favoriten nur auf erlaubten Speichern, Apps und Sync unverändert', async () => {
  server.favorites = [{ key: 'media', name: 'Media', path: '/DATA/Media' }, { name: 'Medien', path: `${RAID}/Medien` }]
  const picker = (purpose) => createElement(FolderPicker, { purpose, onPick() {}, onClose() {} })
  await show(picker('share'))
  assert.deepEqual(labels(), ['Medien', 'raid5', 'SSD', 'tank'])
  for (const purpose of [undefined, 'sync']) {
    await act(async () => root.unmount())
    await show(picker(purpose))
    assert.deepEqual(labels(), ['Medien', 'Medien', 'Systemplatte', 'raid5', 'SSD', 'tank'])
    await enter('raid5')
    assert.equal(chooseButton().disabled, false)
    assert.deepEqual(labels(), ['Medien', 'Abkürzung'])
  }
})

test('ohne passenden Speicher hilft ein Hinweis, auch auf Englisch', async () => {
  Object.assign(server, { roots: [system, legacy], datasets: [] })
  globalThis.shareLang = 'en'
  await show(createElement(FolderPicker, { purpose: 'share', onPick() {}, onClose() {} }))
  assert.ok(all('p').some((p) => text(p.children).startsWith('No RAID, drive or pool available.')))
  assert.ok(all('p').some((p) => text(p.children) === 'Open the folder you want to share.'))
})
