// Prüft den automatischen Sparmodus: wann ein Gerät als klein gilt, dass eine
// eigene Wahl vorgeht und dass Warnungen trotzdem sofort erscheinen.
import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import { registerHooks } from 'node:module'
import { test } from 'node:test'

// Vite löst Importe ohne Endung auf, Node nicht. „?seite=“ steht für einen neuen
// Seitenaufruf: Beide Module beginnen von vorn, der Browser-Speicher bleibt.
registerHooks({
  resolve: (name, context, next) => {
    if (!name.startsWith('.') || !/\.ts(\?|$)/.test(context.parentURL ?? '')) return next(name, context)
    const page = context.parentURL.match(/\?seite=\d+$/)?.[0]
    return next(`${name}.ts${name.endsWith('/liveStats') && page ? page : ''}`, context)
  },
})

const saved = new Map()
const storage = {
  getItem: (k) => saved.get(k) ?? null,
  setItem: (k, v) => saved.set(k, String(v)),
  removeItem: (k) => saved.delete(k),
}
Object.assign(globalThis, {
  window: globalThis,
  document: Object.assign(new EventTarget(), { visibilityState: 'visible', activeElement: null, nodeType: 9 }),
  location: { protocol: 'https:', host: 'oraos.test' },
  HTMLIFrameElement: class {},
  IS_REACT_ACT_ENVIRONMENT: true,
})
const useStorage = (value) => Object.defineProperty(globalThis, 'localStorage', { value, configurable: true })

const { act, createElement } = await import('react')
const { createRoot } = await import('react-dom/client')

const GiB = 1024 ** 3
const host = (cpuCores, gib) => ({ cpuCores, memTotalBytes: gib * GiB })
const small = host(4, 3.7)
const big = host(8, 31)

let pages = 0
async function load(choice, store = storage) {
  saved.clear()
  if (choice) saved.set('oraos.energy', choice)
  return reload(store)
}
async function reload(store = storage) {
  useStorage(store)
  const page = `?seite=${++pages}`
  return { ...(await import(`../src/lib/liveStats.ts${page}`)), ...(await import(`../src/lib/eco.ts${page}`)) }
}

test('Klein ist ein Gerät nach Kernen oder Speicher, fehlende Angaben zählen nicht', async () => {
  const { isSmallHost } = await load()
  const cases = [
    [2, 16, true], [1, 1, true], [4, 1.8, true], [4, 3.7, true], [4, 4, true],
    [4, 7.6, false], [3, 5, false], [8, 31, false],
    [0, 0, false], [0, 16, false], [8, 0, false], [0, 2, true], [2, 0, true],
  ]
  for (const [cores, gib, want] of cases) assert.equal(isSmallHost(host(cores, gib)), want, `${cores} Kerne, ${gib} GiB`)
})

test('Kleines Gerät ohne eigene Wahl läuft sparsam, gemerkt wird das nicht', async () => {
  let page = await load()
  page.autoEco(small)
  assert.equal(page.getEnergy(), 'eco')
  assert.equal(page.isAutoEco(), true)
  assert.equal(saved.size, 0)
  // Nach dem Umzug auf ein größeres Gerät endet der Sparmodus von selbst.
  page = await reload()
  page.autoEco(big)
  assert.equal(page.getEnergy(), 'balanced')
  assert.equal(page.isAutoEco(), false)
})

test('Eine eigene Wahl bleibt, vorher wie nachher', async () => {
  for (const choice of ['eco', 'balanced', 'live']) {
    const page = await load(choice)
    page.autoEco(small)
    assert.equal(page.getEnergy(), choice)
    assert.equal(page.isAutoEco(), false)
    assert.equal(saved.get('oraos.energy'), choice)
  }
  const page = await load()
  page.autoEco(small)
  page.setEnergy('balanced')
  assert.equal(page.isAutoEco(), false)
  page.autoEco({ ...small })
  assert.equal(page.getEnergy(), 'balanced')
  assert.equal(saved.get('oraos.energy'), 'balanced')
})

test('Gesperrter Browser-Speicher stört nicht', async () => {
  const locked = { getItem() { throw new Error('gesperrt') }, setItem() { throw new Error('gesperrt') }, removeItem() { throw new Error('gesperrt') } }
  const page = await load('', locked)
  page.autoEco(small)
  assert.equal(page.getEnergy(), 'eco')
  const chosen = await load('', locked)
  chosen.setEnergy('live')
  chosen.autoEco(small)
  assert.equal(chosen.getEnergy(), 'live')
})

test('Der Hook wartet auf die Gerätedaten und meldet den Wechsel an die Anzeige', async () => {
  const { useAutoEco, useEnergy } = await load()
  const seen = []
  const Probe = ({ info }) => {
    seen.push(useEnergy())
    useAutoEco(info)
    return null
  }
  const root = createRoot(Object.assign(new EventTarget(), { nodeType: 1, nodeName: 'DIV', tagName: 'DIV', ownerDocument: document }))
  await act(async () => root.render(createElement(Probe, {})))
  assert.deepEqual(seen, ['balanced'])
  await act(async () => root.render(createElement(Probe, { info: small })))
  assert.equal(seen.at(-1), 'eco')
  await act(async () => root.unmount())
})

test('Home fragt die Gerätedaten einmal ab, auch wenn „System“ ausgeblendet ist', () => {
  const src = readFileSync(new URL('../src/pages/Dashboard.tsx', import.meta.url), 'utf8')
  assert.equal(src.split("'/system/info'").length, 2)
  const page = src.slice(src.indexOf('export function DashboardPage'))
  assert.match(page, /useApi<S\['SystemInfo'\]>\('\/system\/info'\)\s+useAutoEco\(info\.data\)/)
})
