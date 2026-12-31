// Apps aus Docker-Compose-Ordnern übernehmen: Namensvorschlag, erkanntes Format, Prüfergebnis und
// die Pflicht, Quelle und gestoppte App zu bestätigen. Bedienung im Browser: build/compose-import-ui.
import assert from 'node:assert/strict'
import { beforeEach, test } from 'node:test'
import { registerComponents } from './components.mjs'

registerComponents({
  '/lib/prefs.tsx': 'export const usePrefs = () => ({ lang: store.lang, t: (de, en) => (store.lang === "en" ? en : de) }); export const useT = () => usePrefs().t',
  '/components/FolderPicker.tsx': 'export const FOLDER_TONE = ""; export const FolderPicker = () => null',
  '/components/JobProgress.tsx': 'export const JobProgress = () => null',
})
const store = { lang: 'de' }
Object.assign(globalThis, { store })
const { createElement: h } = await import('react')
const { renderToStaticMarkup } = await import('react-dom/server')
const { nameProblem, suggestName, byService } = await import('../src/pages/apps/composeImport.ts')
const { ComposeImport, ImportReview, PackageHelp } = await import('../src/pages/apps/ComposeImport.tsx')

beforeEach(() => Object.assign(store, { lang: 'de' }))
const plain = (html) => html.replace(/<[^>]*>/g, ' ').replaceAll('&amp;', '&').replace(/\s+/g, ' ').trim()

const preview = {
  composeFile: 'docker-compose.yml', hasEnv: true, revision: 'r1', services: ['web', 'db', 'cache'],
  mounts: [
    { service: 'web', source: 'data/config', target: '/config' },
    { service: 'db', source: 'volumes/pgdata', target: '/var/lib/postgresql/data' },
    { service: 'web', source: 'binds/DATA/Media', target: '/media' },
  ],
}

test('Der Ordnername wird zum freien App-Namen', () => {
  assert.equal(suggestName('/DATA/Import/Nextcloud', []), 'nextcloud')
  assert.equal(suggestName('/DATA/Import/Mein Foto_Album/', []), 'mein-foto-album')
  assert.equal(suggestName('/DATA/jellyfin', ['jellyfin']), 'jellyfin-2')
  assert.equal(suggestName('/DATA/jellyfin', ['jellyfin', 'jellyfin-2']), 'jellyfin-3')
  // Auch mit angehängter Zahl bleibt der Name in der erlaubten Länge.
  const long = 'a'.repeat(31)
  assert.equal(suggestName('/DATA/' + long, [long]), 'a'.repeat(29) + '-2')
  // Aus „123“ oder „/“ wird kein gültiger Name: Dann bleibt das Feld leer.
  assert.equal(suggestName('/DATA/123', []), '')
  assert.equal(suggestName('/', []), '')
})

test('Name wie bei eigenen Apps, belegte Namen werden vor dem Prüfen erkannt', () => {
  for (const good of ['ab', 'nextcloud', 'app-2', 'a' + 'b'.repeat(30)]) assert.equal(nameProblem(good, ['jellyfin']), '')
  for (const bad of ['', 'a', '1app', '-app', 'App', 'a_b', 'a b', 'a' + 'b'.repeat(31)]) assert.equal(nameProblem(bad, []), 'invalid', bad)
  assert.equal(nameProblem('jellyfin', ['jellyfin']), 'taken')
})

test('Ordner stehen beim Dienst, der sie nutzt; Dienste ohne Ordner fehlen nicht', () => {
  assert.deepEqual(byService(preview).map((x) => [x.service, x.mounts.map((m) => m.target)]), [['web', ['/config', '/media']], ['db', ['/var/lib/postgresql/data']], ['cache', []]])
  // Ein Ordner zu einem nicht gemeldeten Dienst darf nicht verschwinden.
  assert.deepEqual(byService({ ...preview, services: ['web'] }).map((x) => x.service), ['web', 'db'])
})

test('Einstieg: ein Knopf, der Dialog ist erst nach dem Klick da', () => {
  const html = renderToStaticMarkup(h(ComposeImport, { taken: [], onDone() {} }))
  assert.match(plain(html), /Compose.*App übernehmen/)
  assert.doesNotMatch(html, /Zima|Casa/, 'gilt für jeden Server')
  assert.equal(html.match(/<button/g).length, 1)
  assert.doesNotMatch(html, /<dialog/)
  store.lang = 'en'
  assert.match(plain(renderToStaticMarkup(h(ComposeImport, { taken: [], onDone() {} }))), /Compose.*Import app/)
})

const review = (patch = {}) => renderToStaticMarkup(h(ImportReview, { name: 'cloud', folder: '/DATA/Import/cloud', preview, trusted: false, stopped: false, busy: false, onTrusted() {}, onStopped() {}, ...patch }))

test('Prüfergebnis zeigt Datei, Variablen, Dienste und jeden Ordner mit Ziel', () => {
  const text = plain(review())
  for (const part of ['cloud', '/DATA/Import/cloud', 'docker-compose.yml', '.env', 'web', 'db', 'cache', 'data/config', '/config', 'volumes/pgdata', '/var/lib/postgresql/data', 'binds/DATA/Media', '/media', 'Ohne eigene Daten']) assert.ok(text.includes(part), `${part} fehlt: ${text}`)
  assert.match(plain(review({ preview: { ...preview, hasEnv: false } })), /Keine \.env/)
})

// Vom Projekt kommen die Pfade, wie sie im gewählten Ordner liegen.
const project = {
  composeFile: 'compose.yml', hasEnv: false, revision: 'r2', layout: 'project', services: ['web', 'db'],
  mounts: [
    { service: 'web', source: 'config', target: '/config' },
    { service: 'web', source: 'mnt/media', target: '/media' },
    { service: 'db', source: 'volumes/pgdata', target: '/var/lib/postgresql/data' },
  ],
}

test('Das Prüfergebnis nennt das erkannte Format und die Pfade im gewählten Ordner', () => {
  const text = plain(review({ preview: project }))
  assert.match(text, /Erkannt als Projektordner/)
  assert.match(text, /config nach \/config .*mnt\/media nach \/media .*volumes\/pgdata nach \/var\/lib\/postgresql\/data/)
  assert.match(text, /Pfad im gewählten Ordner → Pfad in der App/)
  assert.match(plain(review({ preview: { ...preview, layout: 'package' } })), /Erkannt als Exportpaket/)
  store.lang = 'en'
  assert.match(plain(review({ preview: project })), /Detected as Project folder .*mnt\/media to \/media/)
  assert.match(plain(review({ preview: { ...preview, layout: 'package' } })), /Detected as Export package/)
})

test('Ohne oder mit unbekanntem Format bleibt die Prüfung nutzbar und behauptet nichts', () => {
  for (const layout of [undefined, 'later']) {
    const text = plain(review({ preview: { ...preview, layout } }))
    assert.doesNotMatch(text, /Erkannt als|undefined|later/)
    assert.match(text, /data\/config nach \/config/)
  }
  // Benannte Volumes liegen in beiden Formaten gleich. Dann wäre jede Angabe geraten.
  for (const mounts of [[], preview.mounts.filter((m) => m.source.startsWith('volumes/'))]) assert.doesNotMatch(plain(review({ preview: { ...preview, layout: 'package', mounts } })), /Erkannt als/)
  // Ohne eingebundene Ordner gibt es nichts zuzuordnen.
  assert.doesNotMatch(plain(review({ preview: { ...project, mounts: [] } })), /Pfad im gewählten/)
})

test('Die Hilfe erklärt Projektordner und Exportpaket getrennt, ohne einen Hersteller vorauszusetzen', () => {
  const html = renderToStaticMarkup(h(PackageHelp))
  const [own, packed] = plain(html).split('Exportpaket')
  for (const part of ['Projektordner', 'docker-compose.yml', 'compose.yaml', '.env', './config', 'volumes/<Name>/']) assert.ok(own.replaceAll('&lt;', '<').replaceAll('&gt;', '>').includes(part), `${part} fehlt: ${own}`)
  for (const part of ['data/', 'binds/', 'volumes/', 'export-compose.py']) assert.ok(packed.includes(part), `${part} fehlt: ${packed}`)
  assert.doesNotMatch(html, /Zima|Casa/)
  store.lang = 'en'
  assert.match(plain(renderToStaticMarkup(h(PackageHelp))), /Project folder.*Export package/)
})

test('Beide Bestätigungen sind echte, beschriftete Kästchen und anfangs leer', () => {
  const html = review()
  const boxes = [...html.matchAll(/<label[^>]*>(.*?)<\/label>/gs)].filter(([, inner]) => inner.includes('type="checkbox"'))
  assert.equal(boxes.length, 2)
  assert.match(plain(boxes[0][1]), /vertraue/)
  assert.match(plain(boxes[1][1]), /gestoppt/)
  assert.doesNotMatch(html, /checked=""/)
  assert.equal(review({ trusted: true, stopped: true }).match(/checked=""/g).length, 2)
  assert.equal(review({ busy: true }).match(/disabled=""/g).length, 2)
  store.lang = 'en'
  assert.match(plain(review()), /trust.*stopped/s)
})
