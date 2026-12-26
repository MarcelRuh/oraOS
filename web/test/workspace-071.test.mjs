// Startseite, Laufwerke und Miniaturen: die Regeln hinter den drei Arbeitsflächen, ohne Browser.
import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import { registerHooks } from 'node:module'
import { test } from 'node:test'
import { registerComponents } from './components.mjs'

registerComponents({
  '/lib/prefs.tsx': 'export const usePrefs = () => ({ t: (de) => de, lang: "de", theme: "light", setTheme() {} }); export const useT = () => usePrefs().t',
  '/lib/session.tsx': 'export const useSession = () => ({ isAdmin: true })',
  '/lib/useApi.ts': 'export const useApi = () => ({}); export const useInterval = () => {}',
})
registerHooks({
  resolve: (name, context, next) => (name.endsWith('.css') ? { url: 'data:text/javascript,', shortCircuit: true } : next(name, context)),
})

const { columnCount, insertAt, nearest, pack, readLayout, step, writeLayout } = await import('../src/pages/WidgetLayout.tsx')
const { diskOf, driveGroups, driveState, mostUrgent, shownDrives } = await import('../src/components/DriveMap.tsx')
const { canPreview, canThumb, imageSize } = await import('../src/pages/Files.tsx')
const source = (path) => readFileSync(new URL(path, import.meta.url), 'utf8')

const card = (id, span, column) => ({ id, span, column })
const same = (ids, h = 100) => Object.fromEntries(ids.map((id) => [id, h]))

test('Raster: Karten rücken nach oben, und auf schmalen Seiten steht alles untereinander', () => {
  const items = [card('system', 3, 0), card('apps', 1, 0), card('storage', 1, 1), card('shares', 2, 1)]
  const at = (cols) => pack(items, same(items.map((i) => i.id)), cols).map((p) => [p.x, p.w, p.y])
  assert.deepEqual([columnCount(1200), columnCount(896), columnCount(895), columnCount(640), columnCount(639)], [3, 3, 2, 2, 1])
  assert.deepEqual(at(3), [[0, 3, 0], [0, 1, 120], [1, 1, 120], [1, 2, 240]])
  assert.deepEqual(at(2), [[0, 2, 0], [0, 1, 120], [1, 1, 120], [1, 1, 240]])
  assert.deepEqual(at(1), [[0, 1, 0], [0, 1, 120], [0, 1, 240], [0, 1, 360]])
  // Eine Karte ohne Inhalt lässt keine Lücke.
  assert.equal(pack(items, { ...same(['apps', 'storage', 'shares']), system: 0 }, 3)[1].y, 0)
})

test('Raster: In keiner Anordnung überlappen sich Karten', () => {
  const ids = ['system', 'apps', 'storage', 'network', 'launchpad', 'shares', 'vms', 'lxc']
  for (let seed = 1; seed <= 400; seed++) {
    let n = seed
    const roll = (max) => (n = (n * 48271) % 2147483647) % max
    const items = ids.map((id) => {
      const span = 1 + roll(3)
      return card(id, span, roll(4 - span))
    })
    const heights = Object.fromEntries(ids.map((id) => [id, 40 + roll(400)]))
    for (const cols of [1, 2, 3]) {
      const places = pack(items, heights, cols)
      for (const a of places) {
        assert.ok(a.x >= 0 && a.x + a.w <= cols)
        for (const b of places) {
          if (a === b) continue
          assert.ok(a.x + a.w <= b.x || b.x + b.w <= a.x || a.y + a.h <= b.y || b.y + b.h <= a.y, `${a.id}/${b.id}, Start ${seed}, ${cols} Spalten`)
        }
      }
    }
  }
})

test('Anordnung: Speichern und Laden ergeben dasselbe', () => {
  const standard = readLayout([])
  assert.deepEqual(writeLayout(standard), []) // Standard belegt nichts
  const old = [{ id: 'apps', position: 'right' }, { id: 'system', position: 'full' }, { id: 'vms', position: 'hidden' }]
  const read = readLayout(old)
  assert.equal(read[0].id, 'system') // früher standen volle Breiten immer oben
  assert.equal(read.length, 8) // fehlende Karten kommen an ihrem Standardplatz dazu
  assert.deepEqual([read.find((i) => i.id === 'apps').column, read.find((i) => i.id === 'vms').span], [1, 0])
  assert.ok(writeLayout(read).every((w) => !('column' in w))) // auch ein älterer Server versteht das

  const free = insertAt(standard, ['apps', 'system'], card('apps', 1, 2), 0)
  const saved = writeLayout(free)
  assert.ok(saved.filter((w) => w.position !== 'hidden').every((w) => w.column >= 0 && w.column <= 2))
  assert.ok(saved.filter((w) => w.position === 'hidden').every((w) => !('column' in w)))
  assert.deepEqual(readLayout(saved), free.map((i) => (i.span ? i : { ...i, column: 0 })))
  // Eine unmögliche Spalte ragt nicht über den Rand.
  assert.equal(readLayout([{ id: 'apps', position: 'right', column: 2 }]).find((i) => i.id === 'apps').column, 1)
})

test('Verschieben: Ziehen und Pfeiltasten führen zum selben Ziel, am Rand ist Schluss', () => {
  const items = [card('apps', 1, 0), card('storage', 1, 1), card('network', 1, 0), card('vms', 0, 0)]
  const shown = ['apps', 'storage', 'network']
  const heights = same(shown)
  const order = (list) => list.map((i) => i.id + i.column).join(' ')
  // 1240 breit: drei Spalten zu 400, also beginnt die dritte bei 840.
  assert.equal(order(nearest(items, shown, 'apps', { left: 830, top: 8 }, heights, 1240)), 'apps2 storage1 network0 vms0')
  assert.equal(order(nearest(items, shown, 'apps', { left: 4, top: 4 }, heights, 1240)), order(items)) // kleines Zittern ändert nichts
  const right = step(items, shown, 'apps', 'ArrowRight', heights, 3)
  assert.equal(order(right), 'apps1 storage1 network0 vms0')
  assert.equal(order(step(right, shown, 'apps', 'ArrowRight', heights, 3)), 'apps2 storage1 network0 vms0')
  assert.equal(step(items, shown, 'apps', 'ArrowLeft', heights, 3), undefined)
  assert.equal(step(items, shown, 'apps', 'ArrowUp', heights, 3), undefined)
  // Nach unten überspringt die Karte Stellen, an denen sich nichts bewegen würde.
  assert.equal(order(step(items, shown, 'apps', 'ArrowDown', heights, 3).filter((i) => i.span)), 'storage1 network0 apps0')
  // Einspaltig gibt es kein Seitwärts, die gewählte Spalte bleibt aber erhalten.
  assert.equal(step(items, shown, 'storage', 'ArrowRight', heights, 1), undefined)
  assert.equal(order(step(items, shown, 'storage', 'ArrowUp', heights, 1)), 'storage1 apps0 network0 vms0')
})

const disk = (name, more = {}) => ({ byId: '/dev/disk/by-id/ata-' + name, devPath: '/dev/' + name, serial: 'SERIE-' + name, model: 'Modell', role: 'in_use', pool: '', reasons: [], ...more })
const leaf = (name, state = 'ONLINE', more = {}) => ({ name, guid: name, path: `/dev/disk/by-id/ata-${name}-part1`, state, readErrors: 0, writeErrors: 0, checksumErrors: 0, ...more })
const pool = (vdevs, more = {}) => ({ name: 'daten', vdevs: [{ name: 'mirror-0', state: 'ONLINE', children: vdevs }], ...more })
const de = (text) => text

test('Laufwerke: Jedes steht genau einmal da und sagt, was los ist', () => {
  const disks = ['sda', 'sdb', 'sdc', 'sdd', 'sde'].map((n) => disk(n))
  Object.assign(disks[3], { role: 'available' })
  Object.assign(disks[4], { role: 'system' })
  const groups = driveGroups(disks, [pool([leaf('sda'), leaf('sdb', 'ONLINE', { checksumErrors: 3 }), leaf('sdc', 'UNAVAIL'), leaf('weg', 'UNAVAIL')], { spares: [leaf('sda')] })])
  assert.deepEqual(groups.map((g) => g.kind), ['pool', 'free', 'system'])
  assert.deepEqual(groups[0].drives.map((d) => d.condition), ['ok', 'errors', 'failed', 'missing'])
  const all = groups.flatMap((g) => g.drives)
  assert.equal(new Set(all.map((d) => d.key)).size, all.length)
  assert.deepEqual(all.map((d) => driveState(d, de).short), ['In Ordnung', '3 Fehler', 'Ausgefallen', 'Fehlt', 'Frei', 'System'])
  assert.equal(mostUrgent(all).condition, 'failed') // nicht das erste auffällige, sondern das dringendste
  assert.equal(mostUrgent(all.slice(0, 2)).condition, 'errors')
  assert.equal(mostUrgent(all.slice(0, 1)), undefined)
})

test('Laufwerke: Ohne sicheren Treffer wird keine Platte behauptet', () => {
  const disks = [disk('sda'), disk('nvme0n1', { byId: '' })]
  assert.equal(diskOf({ path: '/dev/disk/by-id/ata-sda-part1' }, disks), disks[0])
  assert.equal(diskOf({ path: '/dev/nvme0n1p2' }, disks), disks[1])
  assert.equal(diskOf({ path: '/dev/sdaa1' }, disks), undefined)
  assert.equal(diskOf({ path: '' }, disks), undefined)
  // Läuft ein Gerät, das keiner Platte zuzuordnen ist, gilt es nicht als fehlend.
  assert.deepEqual(driveGroups([], [pool([leaf('fremd')])]), [])
})

test('Laufwerke: Auch bei vielen bleibt jedes auffällige sichtbar', () => {
  const all = Array.from({ length: 40 }, (_, i) => ({ key: String(i), condition: i === 37 ? 'failed' : 'ok' }))
  const shown = shownDrives(all, '20')
  assert.equal(shown.size, 12)
  assert.ok(shown.has('37') && shown.has('20')) // auch das aufgeklappte
})

test('Miniaturen: Nur passende Bilder, und die Größe steht vor dem Dekodieren fest', () => {
  const file = (name, more = {}) => ({ name, kind: 'file', size: 1000, ...more })
  assert.ok(canThumb(file('See.PNG')) && canThumb(file('See.jpg')))
  for (const e of [file('See.svg'), file('Brief.pdf'), file('leer.png', { size: 0 }), file('gross.jpg', { size: 9 << 20 }), file('Ordner.png', { kind: 'dir' })]) assert.ok(!canThumb(e), e.name)
  assert.ok(canPreview('See.jpg') && canPreview('Notizen.md') && !canPreview('Archiv.zip'))

  const png = new Uint8Array(33)
  png.set([0x89, 0x50, 0x4e, 0x47, 0x0d, 0x0a, 0x1a, 0x0a, 0, 0, 0, 13, 0x49, 0x48, 0x44, 0x52])
  new DataView(png.buffer).setUint32(16, 30000)
  new DataView(png.buffer).setUint32(20, 20000)
  assert.deepEqual(imageSize(png), [30000, 20000])
  const jpeg = new Uint8Array(40)
  jpeg.set([0xff, 0xd8, 0xff, 0xe0, 0, 4, 0, 0, 0xff, 0xc0, 0, 11, 8, 0, 90, 0, 160, 1, 1, 0x11, 0])
  assert.deepEqual(imageSize(jpeg), [160, 90])
  // Ungültiges oder abgeschnittenes wird gar nicht erst dekodiert.
  for (const bytes of [new Uint8Array(0), new Uint8Array(64), png.slice(0, 18), jpeg.slice(0, 12)]) assert.equal(imageSize(bytes), undefined)
})

test('Reduzierte Bewegung und Aufrufe von außen', () => {
  const files = source('../src/pages/Files.tsx')
  for (const name of ['files-motion', 'dashboard-motion']) assert.match(source(`../src/pages/${name}.css`), /prefers-reduced-motion/)
  // Kein Blob und keine Adresse in einem <img>: Die Sicherheitsregeln der Seite erlauben nur eigene Bilder.
  assert.ok(!/createObjectURL/.test(files))
})
