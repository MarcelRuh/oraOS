import test from 'node:test'
import assert from 'node:assert/strict'
import { registerComponents } from './components.mjs'

registerComponents({ '/api/client.ts': 'export const api = {}; export const errorText = String' })
const { installStep, withJobs } = await import('../src/lib/appInstalls.ts')
const { nextSort, sortApps } = await import('../src/lib/appSort.ts')

const job = (id, appId, state, progress, kind = 'app.install') => ({ id, kind, state, progress, message: '', ...(appId && { result: { appId } }) })

test('Installationen: nur laufende Aufträge dieser Art, je App getrennt', () => {
  const list = withJobs([], [
    job('a', 'jellyfin', 'running', 0.426), job('b', 'immich', 'queued', 0), job('c', 'gitea', 'done', 1),
    job('d', 'nextcloud', 'failed', 0.3), job('e', 'paperless', 'running', 0.5, 'app.update'), job('f', '', 'running', 0.5),
  ])
  assert.deepEqual(list, [{ id: 'a', app: 'jellyfin', waiting: false, percent: 42 }, { id: 'b', app: 'immich', waiting: true }])
  assert.deepEqual(installStep(['jellyfin'], list), { waiting: false, percent: 42 })
  assert.deepEqual(installStep(['immich'], list), { waiting: true })
  assert.equal(installStep([], list), undefined)
})

test('Installationen: Ereignisse rücken vor und räumen bei Ende und Fehler auf', () => {
  let list = withJobs([], [job('a', 'jellyfin', 'running', 0.2), job('b', 'immich', 'running', 0.6)])
  assert.equal(withJobs(list, [job('a', 'jellyfin', 'running', 0.2049)]), list, 'gleiche Anzeige zeichnet nicht neu')
  list = withJobs(list, [job('a', '', 'running', 0.35)])
  assert.deepEqual(installStep(['jellyfin'], list), { waiting: false, percent: 35 })
  list = withJobs(list, [job('b', 'immich', 'failed', 0.6)])
  assert.deepEqual(list.map((x) => x.app), ['jellyfin'])
  list = withJobs(list, [job('a', 'jellyfin', 'done', 1)])
  assert.deepEqual(list, [])
  assert.equal(withJobs(list, [job('z', 'x', 'done', 1)]), list)
})

test('Installationen: ohne brauchbaren Wert bleibt der Stand offen', () => {
  for (const value of [undefined, null, NaN, -1, Infinity, '0.5']) {
    const list = withJobs([], [job('a', 'jellyfin', 'running', value)])
    assert.deepEqual(installStep(['jellyfin'], list), { waiting: false }, String(value))
  }
  assert.equal(installStep(['jellyfin'], withJobs([], [job('a', 'jellyfin', 'running', 1.2)])).percent, 100)
  assert.deepEqual(installStep(['jellyfin'], []), { waiting: false }, 'installierende App ohne Auftrag')
})

test('Installationen: ein Ordner zeigt den gemeinsamen Stand', () => {
  const list = withJobs([], [job('a', 'a', 'running', 0.8), job('b', 'b', 'queued', 0), job('c', 'c', 'running')])
  assert.deepEqual(installStep(['a', 'b'], list), { waiting: false, percent: 40 })
  assert.deepEqual(installStep(['a', 'c'], list), { waiting: false })
  assert.deepEqual(installStep(['b'], list), { waiting: true })
})

const apps = [
  { id: 'a', name: 'Zeta 10', state: 'running', cpuPercent: 9.5, memoryBytes: 1000 },
  { id: 'b', name: 'zeta 2', state: 'running', cpuPercent: 101, memoryBytes: 0 },
  { id: 'c', name: 'Ähre', state: 'stopped' },
  { id: 'd', name: 'Beta', state: 'running', cpuPercent: 10 },
  { id: 'e', name: 'Alpha', state: 'running', cpuPercent: 10, memoryBytes: 200 },
]
const order = (key, desc) => sortApps(apps, { key, desc }, 'de').map((a) => a.id).join('')

test('App-Verbrauch: CPU und RAM numerisch, fehlende Werte immer zuletzt', () => {
  assert.equal(order('cpuPercent', true), 'bedac')
  assert.equal(order('cpuPercent', false), 'aedbc')
  assert.equal(order('memoryBytes', true), 'aebcd')
  assert.equal(order('memoryBytes', false), 'beacd')
  assert.equal(order('name', false), 'edbac')
  assert.equal(order('name', true), 'abdec')
  assert.equal(apps.map((a) => a.id).join(''), 'abcde', 'Eingabe bleibt unverändert')
  assert.equal(sortApps([{ ...apps[0], cpuPercent: NaN }, apps[4]], { key: 'cpuPercent', desc: true }, 'de')[0].id, 'e')
})

test('App-Verbrauch: Spaltenwechsel beginnt sinnvoll, erneuter Klick dreht', () => {
  const ram = nextSort({ key: 'name', desc: false }, 'memoryBytes')
  assert.deepEqual(ram, { key: 'memoryBytes', desc: true })
  assert.deepEqual(nextSort(ram, 'memoryBytes'), { key: 'memoryBytes', desc: false })
  assert.deepEqual(nextSort(ram, 'cpuPercent'), { key: 'cpuPercent', desc: true })
  assert.deepEqual(nextSort(ram, 'name'), { key: 'name', desc: false })
})
