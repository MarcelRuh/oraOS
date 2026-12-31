// Speicherwahl für VMs: Systemplatte oder Einzelfestplatte, freier Platz, fehlende Platte und Nutzlast an die API.
import test, { beforeEach } from 'node:test'
import assert from 'node:assert/strict'
import { createElement as h } from 'react'
import { renderToStaticMarkup } from 'react-dom/server'
import { registerComponents } from './components.mjs'

const net = (globalThis.vmStorage = { lang: 'de', posts: [], data: {}, modals: [] })
globalThis.location = { pathname: '/vms', search: '' }
globalThis.localStorage = { getItem: () => null, setItem: () => {}, removeItem: () => {} }
registerComponents({
  '/api/client.ts': `
    export class ApiError extends Error {}
    const ask = async () => ({})
    export const api = { get: ask, put: ask, del: ask, post: async (path, body) => { globalThis.vmStorage.posts.push([path, body]); return { id: 'neu', name: body.name } } }
    export const errorText = (e) => e.message
    export const upload = ask
    export const enc = encodeURIComponent
    export const sessionEnd = () => new AbortController().signal`,
  '/lib/useApi.ts': `
    export const useApi = (path) => ({ data: path ? globalThis.vmStorage.data[path] : undefined, error: '', loading: false, reload: async () => {}, set: () => {} })
    export function useInterval() {}`,
  '/lib/events.ts': `export function useEvents() {}; export const onEvent = () => () => {}`,
  '/lib/prefs.tsx': `
    export const usePrefs = () => ({ lang: globalThis.vmStorage.lang, t: (de, en) => (globalThis.vmStorage.lang === 'de' ? de : en) })
    export const useT = () => usePrefs().t`,
  '/lib/session.tsx': `export const useSession = () => ({ isAdmin: true, user: { name: 'test' } })`,
  '/vms/VmConsole.tsx': `export const VmConsole = () => null`,
  // Echte Bausteine, nur der Dialog merkt sich seinen Inhalt: So lässt sich ohne Browser absenden.
  '/components/ui.tsx': `
    import { createElement } from 'react'
    export * from '${new URL('../src/components/ui.tsx?real.tsx', import.meta.url)}'
    export function Modal(props) {
      if (props.open) globalThis.vmStorage.modals.push(props)
      return props.open ? createElement('section', null, props.children, props.footer) : null
    }`,
})
const x = await import('../src/pages/vms/types.ts')
const { StorageField } = await import('../src/pages/vms/fields.tsx')
const { CreateVm } = await import('../src/pages/vms/CreateVm.tsx')
const { CloneVm } = await import('../src/pages/vms/CloneVm.tsx')
const { EditVm } = await import('../src/pages/vms/EditVm.tsx')
const { ArchiveDialog } = await import('../src/pages/vms/Backups.tsx')
const { VmsPage } = await import('../src/pages/Vms.tsx')

const de = (text) => text
const en = (_, text) => text
const GIB = 1024 ** 3
const ID = 'single:1b2c'
const OTHER = 'single:9f9f'
const disk = (more = {}) => ({ id: ID, name: 'Medien', freeBytes: 500 * GIB, ...more })
const vm = (more = {}) => ({ id: 'a1', name: 'Büro', state: 'stopped', template: 'custom', cpus: 2, memoryMiB: 2048, diskGiB: 20, iso: '', ...more })
// Kleine Systemplatte: Dort passt keine Vorlage, auf die Einzelfestplatte jede.
const list = (more = {}) => ({ available: true, kvm: true, items: [vm()], maxCpus: 8, maxMemoryMiB: 16384, freeBytes: 5 * GIB, lanInterfaces: [], singleDisk: disk(), ...more })
const legacy = (more = {}) => {
  const { singleDisk: _, ...old } = list(more)
  return old
}
const form = (l, more = {}) => ({ ...x.initialForm(l), name: 'Neu', iso: '/DATA/test.iso', ...more })
const show = (component, props) => renderToStaticMarkup(h(component, props)).replace(/[\u00a0\u202f]/g, ' ')
const noop = () => {}

// Sucht im gerenderten Dialog das erste Element, auf das die Bedingung passt.
function find(node, match) {
  if (Array.isArray(node)) {
    for (const child of node) {
      const hit = find(child, match)
      if (hit) return hit
    }
    return undefined
  }
  if (!node?.props) return undefined
  return match(node) ? node : find(node.props.children, match)
}
const settle = () => new Promise((resolve) => setImmediate(resolve))

beforeEach(() => Object.assign(net, { lang: 'de', posts: [], data: {}, modals: [] }))

test('Anlegen nennt den Speicher, Bearbeiten nicht', () => {
  const l = list()
  assert.equal(x.toDraft(form(l)).storage, 'system')
  assert.equal(x.toDraft(form(l, { storage: ID })).storage, ID)
  assert.ok(!('storage' in x.toEdit(x.settingsOf(vm({ storage: ID })))))
})

test('Platz und Vorlagen richten sich nach dem gewählten Speicher', () => {
  const l = list()
  assert.match(x.blocked('debian13', l, 'system', de, 'de'), /auf der Systemplatte/)
  assert.equal(x.blocked('debian13', l, ID, de, 'de'), '')
  assert.equal(x.suggestion('debian13', l, 'system').diskGiB, 4)
  assert.equal(x.suggestion('debian13', l, ID).diskGiB, 20)

  assert.ok(x.validate(form(l, { diskGiB: '20' }), l, 0, de, 'de').diskGiB)
  assert.deepEqual(x.validate(form(l, { diskGiB: '20', storage: ID }), l, 0, de, 'de'), {})
  // Umgekehrt hilft eine freie Systemplatte nicht, wenn die Einzelfestplatte voll ist.
  const full = list({ freeBytes: 900 * GIB, singleDisk: disk({ freeBytes: 21 * GIB }) })
  assert.match(x.validate(form(full, { diskGiB: '20', storage: ID }), full, 0, de, 'de').diskGiB, /Zu wenig Platz/)
  assert.match(x.blocked('windows11', full, ID, de, 'de'), /auf „Medien“/)
  // Genau 2 GiB Reserve reichen, die Kopie der ISO zählt mit.
  const exact = list({ singleDisk: disk({ freeBytes: 22 * GIB }) })
  assert.deepEqual(x.validate(form(exact, { diskGiB: '20', storage: ID }), exact, 0, de, 'de'), {})
  assert.ok(x.validate(form(exact, { diskGiB: '20', storage: ID }), exact, 1, de, 'de').diskGiB)
})

test('Der Wechsel des Speichers passt nur den Vorschlag an, nicht die eigene Größe', () => {
  const l = list()
  const start = form(l)
  const moved = x.withStorage(start, ID, l)
  assert.equal(moved.storage, ID)
  assert.equal(moved.diskGiB, '32')
  assert.equal(x.withStorage(moved, 'system', l).diskGiB, start.diskGiB)
  assert.equal(x.withStorage({ ...start, diskGiB: '77' }, ID, l).diskGiB, '77')
})

test('Vergrößern prüft den Platz auf der Platte der VM', () => {
  const l = list()
  const grow = (own, all) => x.validateEdit({ ...x.settingsOf(own), diskGiB: '40' }, own, all, de, 'de').diskGiB
  assert.match(grow(vm(), l), /Zu wenig Platz/)
  assert.equal(grow(vm({ storage: ID }), l), undefined)
  // Ohne die Platte zählt nicht der Platz der Systemplatte. Andere Änderungen bleiben möglich.
  const gone = legacy({ freeBytes: 900 * GIB })
  assert.match(grow(vm({ storage: ID }), gone), /nicht verfügbar/)
  assert.deepEqual(x.validateEdit(x.settingsOf(vm({ storage: ID })), vm({ storage: ID }), gone, de, 'de'), {})
})

test('Eine fehlende oder andere Platte wird nie zur Systemplatte', () => {
  for (const l of [legacy(), list({ singleDisk: disk({ id: OTHER, name: 'Andere' }) })]) {
    assert.equal(x.freeOn(l, ID), undefined)
    assert.equal(x.storageLabel(l, ID, de), 'Einzelfestplatte (nicht verfügbar)')
    assert.equal(x.storageLabel(l, ID, en), 'Single drive (not available)')
    assert.match(x.vmOffline(vm({ storage: ID }), l, de), /nicht verfügbar/)
    assert.match(x.blocked('debian13', l, ID, de, 'de'), /nicht verfügbar/)
    const chosen = form(l, { storage: ID })
    const errors = x.validate(chosen, l, 0, de, 'de')
    assert.match(errors.storage, /nicht verfügbar/)
    assert.equal(x.firstError(errors), 'storage')
    assert.equal(x.toDraft(chosen).storage, ID)
  }
})

test('Ohne Angabe liegt eine VM auf der Systemplatte', () => {
  const l = legacy({ freeBytes: 100 * GIB })
  for (const storage of [undefined, '', 'system']) {
    assert.equal(x.storageOf(storage), 'system')
    assert.equal(x.vmOffline(vm({ storage }), l, de), '')
  }
  assert.equal(x.freeOn(l, 'system'), 100 * GIB)
  assert.equal(x.storageLabel(l, 'system', en), 'System disk')
  assert.deepEqual(x.validate(form(l), l, 0, de, 'de'), {})
  assert.equal(show(StorageField, { id: 's', value: 'system', list: l, disabled: false, onChange: noop }), '')
})

test('Die Auswahl zeigt Namen und freien Platz und behält eine fehlende Platte', () => {
  const field = (l, value) => show(StorageField, { id: 's', value, list: l, disabled: false, onChange: noop })
  assert.match(field(list(), ID), /<option value="system">Systemplatte · [^<]+ frei<\/option><option value="single:1b2c" selected="">Einzelfestplatte „Medien“ · [^<]+ frei<\/option>/)
  net.lang = 'en'
  assert.match(field(list(), 'system'), /<label[^>]*for="s"[^>]*>Storage.*System disk · [^<]+ free<.*Single drive “Medien” · [^<]+ free</)
  net.lang = 'de'
  const gone = field(legacy(), ID)
  assert.match(gone, /<option value="single:1b2c" selected="">Einzelfestplatte \(nicht verfügbar\)<\/option>/)
  assert.match(gone, /aria-invalid="true"/)
  assert.match(gone, /id="s-error"/)
})

test('Neue VM: Der Speicher steht vor den Vorlagen und fehlt ohne Einzelfestplatte', () => {
  const dialog = (l) => show(CreateVm, { open: true, list: l, creating: false, error: '', noLink: false, clearError: noop, onSubmit: noop, onClose: noop })
  const html = dialog(list())
  assert.ok(html.indexOf('id="vm-storage"') > 0 && html.indexOf('id="vm-storage"') < html.indexOf('Debian 13'))
  assert.doesNotMatch(dialog(legacy()), /id="vm-storage"/)
})

test('Klonen schickt den Speicher der Quelle ausdrücklich mit', async () => {
  for (const [storage, sent] of [[ID, ID], [undefined, 'system']]) {
    const own = vm({ storage })
    show(CloneVm, { vm: own, list: list({ items: [own] }), onCloned: noop, onClose: noop })
    find(net.modals.at(-1).children, (e) => e.type === 'form').props.onSubmit({ preventDefault: noop })
    await settle()
    assert.deepEqual(net.posts.at(-1), ['/vms/a1/clone', { name: 'Büro Kopie', storage: sent }])
  }
})

test('Ohne die Platte der Quelle wird nicht geklont', async () => {
  const own = vm({ storage: ID })
  const html = show(CloneVm, { vm: own, list: legacy({ items: [own] }), onCloned: noop, onClose: noop })
  assert.match(html, /Einzelfestplatte dieser VM ist nicht verfügbar/)
  const modal = net.modals.at(-1)
  assert.equal(find(modal.footer, (e) => e.props.type === 'submit').props.disabled, true)
  find(modal.children, (e) => e.type === 'form').props.onSubmit({ preventDefault: noop })
  await settle()
  assert.deepEqual(net.posts, [])
})

test('Wiederherstellen nennt den Speicher und bietet beide Platten an', async () => {
  const backup = { file: 'buero.tar.zst', name: 'Büro', createdAt: '2026-12-30T10:00:00Z', size: GIB, diskGiB: 20 }
  const html = show(ArchiveDialog, { action: { backup, folder: '/DATA/Sicherung', do: 'restore' }, items: [], storages: list(), onClose: noop, done: noop })
  assert.match(html, /id="vm-restore-storage".*Systemplatte · .*Einzelfestplatte „Medien“ · /)
  find(net.modals.at(-1).footer, (e) => e.props.icon === 'undo').props.onClick()
  await settle()
  assert.deepEqual(net.posts, [['/vm-backups/restore', { folder: '/DATA/Sicherung', file: 'buero.tar.zst', name: 'Büro', storage: 'system' }]])
})

test('Die Übersicht zeigt den Speicher je VM und eine fehlende Platte', () => {
  net.data['/vms'] = list({ items: [vm(), vm({ id: 'b2', name: 'Medienserver', storage: ID })] })
  const html = show(VmsPage, {})
  assert.match(html, /Büro.*Speicher<.*Systemplatte<.*Medienserver.*Speicher<.*Einzelfestplatte „Medien“</)
  assert.match(html, /Frei auf „Medien“/)

  net.data['/vms'] = legacy({ items: [vm({ storage: ID, state: 'unknown' })] })
  const gone = show(VmsPage, {})
  assert.match(gone, /Einzelfestplatte \(nicht verfügbar\)/)
  assert.match(gone, /Schließe sie wieder an, um die VM zu nutzen/)
  assert.doesNotMatch(gone, /Frei auf „/)
})

test('Bearbeiten nennt die Platte der VM und lässt sie unverändert', () => {
  const own = vm({ storage: ID })
  const dialog = (l) => show(EditVm, { vm: own, list: l, onSaved: noop, onClose: noop })
  const html = dialog(list({ items: [own] }))
  assert.match(html, /Vorlage, Speicher und ISO bleiben unverändert/)
  assert.doesNotMatch(html, /<select[^>]*storage/)
  assert.match(dialog(legacy({ items: [own] })), /Speicher nicht verfügbar/)
})
