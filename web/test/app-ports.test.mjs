// Ports der Apps: beim Installieren und Bearbeiten ist 1 bis 65535 erlaubt,
// nur fest vorgegebene Ports bleiben gesperrt.
import assert from 'node:assert/strict'
import { registerHooks } from 'node:module'
import { beforeEach, test } from 'node:test'
import { registerComponents } from './components.mjs'

registerComponents({
  '/lib/useApi.ts': 'export const useApi = (path) => ({ data: store.data[path], error: "", loading: !store.data[path], reload: async () => {} }); export const useInterval = () => {}',
  '/lib/prefs.tsx': 'export const usePrefs = () => ({ lang: store.lang, t: (de, en) => (store.lang === "en" ? en : de) }); export const useT = () => usePrefs().t',
  '/lib/session.tsx': 'export const useSession = () => ({ isAdmin: true })',
})
registerHooks({
  resolve: (name, context, next) => (name.endsWith('.css') ? { url: 'data:text/javascript,export default ""', shortCircuit: true } : next(name, context)),
  // Das Bearbeiten-Fenster ist nicht exportiert; seine Port-Eingaben gibt der Test vor.
  load(url, context, next) {
    const got = next(url, context)
    if (!url.endsWith('/pages/Apps.tsx')) return got
    const [head, edit] = String(got.source).split('function EditModal(')
    const start = 'const [ports, setPorts] = useState({})'
    assert.ok(edit?.includes(start), 'EditModal mit leerem Port-Zustand')
    return { ...got, source: `${head}function EditModal(${edit.replace(start, 'const [ports, setPorts] = useState(store.typed)')}\nexport { EditModal }` }
  },
})

const store = {}
Object.assign(globalThis, { store, location: { pathname: '/apps', search: '' } })

const { createElement } = await import('react')
const { renderToStaticMarkup } = await import('react-dom/server')
const { EditModal, InstallModal } = await import('../src/pages/Apps.tsx')
const { extrasErrors, portError, portOk } = await import('../src/pages/apps/form.tsx')

const DE = 'Zahl von 1 bis 65535'
const EN = 'Number from 1 to 65535'
const de = (text) => text
const good = ['1', '80', '81', '443', '1023', '1024', '65535']
const bad = ['', ' ', '0', '-1', '65536', '100000', '80.5', '1e3', '0x50', '+80', ' 80', '80a', 'abc', '٨٠']

const port = (name, value, more = {}) => ({ name, title: name, titleEn: name, protocol: 'tcp', fixed: false, web: false, default: value, suggested: value, value, ...more })
const npm = (more = {}) => [port('admin', 81, { web: true, ...more }), port('http', 80, more), port('https', 443, more)]

const install = (ports) => renderToStaticMarkup(createElement(InstallModal, {
  app: { id: 'npm', name: 'Nginx Proxy Manager', category: ['network'], description: '', descriptionEn: '', version: '1', ports, settings: [], variables: [], memoryMB: 256, supported: true, architectures: ['amd64'], installed: false, hostNetwork: false },
  onClose() {}, onDone() {},
}))
function edit(ports, typed = {}, extraPorts = []) {
  store.typed = typed
  store.data['/apps/npm/config'] = { custom: false, compose: '', env: '', ports, settings: [], extraPorts, extraFolders: [], variables: [] }
  return renderToStaticMarkup(createElement(EditModal, { app: { id: 'npm', name: 'Nginx Proxy Manager', catalogId: 'npm', custom: false, version: '1', pool: '', containers: [] }, onClose() {}, onDone() {} }))
}
const inputs = (html) => [...html.matchAll(/<input[^>]*inputMode="numeric"[^>]*>/gi)].map(([tag]) => ({ value: tag.match(/value="([^"]*)"/)?.[1], disabled: /\sdisabled=""/.test(tag) }))
// Die Vorprüfung startet nur mit gültigem Formular („idle“ = noch gesperrt).
const preflight = (html) => html.match(/data-preflight="(\w+)"/)?.[1]
function saveLocked(html) {
  const button = [...html.matchAll(/<button([^>]*)>(.*?)<\/button>/gs)].find(([, , body]) => body.includes('Speichern und neu starten'))
  assert.ok(button, 'Speichern-Knopf')
  return /\sdisabled=""/.test(button[1])
}

beforeEach(() => Object.assign(store, { lang: 'de', typed: {}, data: {} }))

test('Ports: 1 bis 65535, nur ganze Zahlen', () => {
  for (const v of good) {
    assert.equal(portOk(v), true, v)
    assert.equal(portError(v, de), undefined, v)
  }
  for (const v of bad) {
    assert.equal(portOk(v), false, JSON.stringify(v))
    assert.equal(portError(v, de), DE, JSON.stringify(v))
  }
  assert.equal(portError('0', (_, en) => en), EN)
})

test('Zusätzliche Ports: gleiche Grenzen, Konflikt auch unter 1024', () => {
  const row = (host, container = '80', protocol = 'tcp') => ({ ports: [{ id: 'n1', host, container, protocol }], folders: [], vars: [] })
  for (const v of good) assert.deepEqual(extrasErrors(row(v, v), [], de), {}, v)
  for (const v of ['', '0', '65536', '80a']) assert.deepEqual(extrasErrors(row(v, v), [], de), { n1: { host: DE, container: DE } }, v)
  assert.deepEqual(extrasErrors(row('80'), ['80/tcp'], de), { n1: { host: 'Dieser Port ist schon vergeben.' } })
  assert.deepEqual(extrasErrors(row('80', '80', 'udp'), ['80/tcp'], de), {})
})

test('Installieren: 81, 80 und 443 sind frei wählbar', () => {
  const html = install(npm())
  assert.deepEqual(inputs(html), ['81', '80', '443'].map((value) => ({ value, disabled: false })))
  assert.ok(!html.includes(DE))
  assert.equal(preflight(html), 'checking')
  for (const v of [1, 65535]) assert.equal(preflight(install([port('web', v)])), 'checking', String(v))
})

test('Installieren: ungültige Ports sperren die Installation, DE und EN', () => {
  for (const v of [-1, 65536, 80.5]) {
    const html = install([port('web', v)])
    assert.ok(html.includes(DE), String(v))
    assert.equal(preflight(html), 'idle', String(v))
  }
  store.lang = 'en'
  const html = install([port('web', 65536)])
  assert.ok(html.includes(EN) && !html.includes(DE))
})

test('Bearbeiten: Ports unter 1024 lassen sich speichern, ungültige nicht', () => {
  assert.ok(!edit(npm()).includes(DE))
  for (const v of ['1', '80', '1023', '65535']) {
    const html = edit([port('web', 8080)], { web: v })
    assert.deepEqual(inputs(html), [{ value: v, disabled: false }])
    assert.ok(!html.includes(DE), v)
    assert.equal(saveLocked(html), false, v)
  }
  for (const v of ['', '0', '65536', '80a']) {
    const html = edit([port('web', 8080)], { web: v })
    assert.ok(html.includes(DE), v)
    assert.equal(saveLocked(html), true, v)
  }
})

test('Feste Ports bleiben gesperrt', () => {
  for (const html of [install(npm({ fixed: true })), edit(npm({ fixed: true }))]) {
    assert.ok(inputs(html).length === 3 && inputs(html).every((i) => i.disabled))
    assert.equal(html.split('Fest vorgegeben').length - 1, 3)
    assert.ok(!html.includes(DE))
  }
})
