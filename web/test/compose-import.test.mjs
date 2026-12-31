// Apps aus ZimaOS, CasaOS oder Compose übernehmen: Namensvorschlag, Prüfergebnis und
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
const { ComposeImport, ImportReview } = await import('../src/pages/apps/ComposeImport.tsx')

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
  assert.match(plain(html), /ZimaOS.*CasaOS.*App übernehmen/)
  assert.equal(html.match(/<button/g).length, 1)
  assert.doesNotMatch(html, /<dialog/)
  store.lang = 'en'
  assert.match(plain(renderToStaticMarkup(h(ComposeImport, { taken: [], onDone() {} }))), /ZimaOS.*CasaOS.*Import app/)
})

const review = (patch = {}) => renderToStaticMarkup(h(ImportReview, { name: 'cloud', folder: '/DATA/Import/cloud', preview, trusted: false, stopped: false, busy: false, onTrusted() {}, onStopped() {}, ...patch }))

test('Prüfergebnis zeigt Datei, Variablen, Dienste und jeden Ordner mit Ziel', () => {
  const text = plain(review())
  for (const part of ['cloud', '/DATA/Import/cloud', 'docker-compose.yml', '.env', 'web', 'db', 'cache', 'data/config', '/config', 'volumes/pgdata', '/var/lib/postgresql/data', 'binds/DATA/Media', '/media', 'Ohne eigene Daten']) assert.ok(text.includes(part), `${part} fehlt: ${text}`)
  assert.match(plain(review({ preview: { ...preview, hasEnv: false } })), /Keine \.env/)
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
