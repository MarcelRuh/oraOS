// Debian und ZFS: Nur eine frische, fehlerfreie Suche gilt als Ergebnis, und
// installiert wird ausschließlich der angezeigte Plan.
import assert from 'node:assert/strict'
import { registerHooks } from 'node:module'
import { beforeEach, test } from 'node:test'
import { registerComponents } from './components.mjs'

process.env.TZ = 'Europe/Berlin'
registerComponents({
  '/lib/useApi.ts': 'export const useApi = (path) => { store.asked.push(path); return { data: store.api[path], error: store.errors[path] ?? "", loading: false, reload: async () => {}, set() {} } }; export const useInterval = () => {}',
  '/lib/prefs.tsx': 'export const usePrefs = () => ({ lang: store.lang, t: (de, en) => (store.lang === "en" ? en : de) }); export const useT = () => usePrefs().t',
  '/lib/session.tsx': 'export const useSession = () => ({ isAdmin: true, user: { id: 1, name: "test" } })',
  '/lib/events.ts': 'export const useEvents = () => {}; export const onEvent = () => () => {}',
  '/lib/webApp.ts': 'export const useWebApp = () => "manual"; export const installWebApp = async () => {}',
  '/lib/uiVersion.ts': 'export const checkUi = () => false; export const reloadUi = () => false; export const useUiStale = () => false; export const useUiWatch = () => false',
})
registerHooks({ resolve: (name, context, next) => (/\.(css|webp)$/.test(name) ? { url: 'data:text/javascript,export default ""', shortCircuit: true } : next(name, context)) })

const store = {}
Object.assign(globalThis, { store, location: { pathname: '/system', search: '?tab=update', protocol: 'https:' } })
const { createElement: h } = await import('react')
const { renderToStaticMarkup } = await import('react-dom/server')
const { PackageUpdates } = await import('../src/components/PackageUpdates.tsx')
const { ActivityCenter } = await import('../src/components/ActivityCenter.tsx')
const { PackageBanner } = await import('../src/pages/Dashboard.tsx')
const { installable, packageCounts, packageNotice } = await import('../src/lib/packageUpdates.ts')

const PATH = '/system/packages'
const checkedAt = '2026-12-31T09:15:00Z'
const list = [
  { name: 'linux-image-6.12.60+deb13-amd64', current: '', version: '6.12.60-1', zfs: false },
  { name: 'openssl', current: '3.5.4-1~deb13u1', version: '3.5.4-1~deb13u2', zfs: false },
  { name: 'zfs-dkms', current: '2.3.2-2', version: '2.3.2-3', zfs: true },
]
const status = (extra) => ({ state: 'idle', packages: [], rebootRequired: false, ...extra })
const ready = (extra) => status({ state: 'ready', packages: list, checkedAt, plan: 'a'.repeat(64), ...extra })
const errors = ['check', 'install', 'changed', 'blocked', 'interrupted', 'module', 'busy']

beforeEach(() => { Object.assign(store, { lang: 'de', api: {}, errors: {}, asked: [] }) })

const render = (component, data, props) => {
  store.api = { [PATH]: data }
  return renderToStaticMarkup(h(component, props))
}
const plain = (html) => html.replace(/<svg.*?<\/svg>/gs, '').replace(/<[^>]*>/g, ' ').replace(/\s+/g, ' ')
const card = (data) => render(PackageUpdates, data, { focus: false })
const current = /keine Updates|no updates|Pakete sind installiert|packages are installed|bg-emerald/
const install = /Prüfen und installieren|Review and install/
const restart = /Neu starten …|Restart …/

test('Debian und ZFS stehen getrennt mit alten und neuen Versionen', () => {
  const html = card(ready())
  const text = plain(html)
  assert.match(text, /Debian 2 Pakete ZFS 1 Paket Letzte erfolgreiche Suche 31\.12\.2026, 10:15/)
  assert.match(html, /<details/)
  assert.match(text, /ZFS \(1\) zfs-dkms von 2\.3\.2-2 → auf 2\.3\.2-3 Debian \(2\) linux-image-6\.12\.60\+deb13-amd64 neu: 6\.12\.60-1 openssl/)
  assert.match(text, install)
  store.lang = 'en'
  assert.match(plain(card(ready())), /Debian 2 packages ZFS 1 package Last successful check .* Check for package updates Review and install/)
})

test('Ohne gelungene Suche steht nirgends „keine Updates“ und nichts ist installierbar', () => {
  for (const lang of ['de', 'en']) {
    store.lang = lang
    for (const data of [status(), status({ state: 'checking' }), status({ state: 'ready' }), ...errors.map((error) => status({ state: 'failed', error })), status({ state: 'failed' }), ready({ error: 'changed' })]) {
      const text = card(data)
      assert.doesNotMatch(text, current, JSON.stringify(data))
      assert.doesNotMatch(text, install, JSON.stringify(data))
    }
  }
  store.lang = 'de'
  assert.match(plain(card(status())), /Letzte erfolgreiche Suche noch nie/)
  // Der Dienst verwirft den Zeitpunkt bei Suche und Fehler. Das heißt nicht „noch nie“.
  assert.doesNotMatch(card(status({ state: 'checking' })), /noch nie/)
  assert.doesNotMatch(card(status({ state: 'failed', error: 'check' })), /noch nie/)
})

test('Eine gelungene leere Suche und zurückgehaltene Pakete werden ehrlich benannt', () => {
  const empty = card(ready({ packages: [], plan: undefined }))
  assert.match(empty, /Bei der letzten Suche gab es keine Updates zum Installieren/)
  assert.doesNotMatch(empty, install)
  assert.match(card(ready({ packages: [], plan: undefined, held: 2 })), /2 Pakete werden zurückgehalten und bleiben unverändert/)
})

test('Installierbar ist nur ein frischer Plan ohne Fehler', () => {
  assert.equal(installable(ready()), true)
  for (const bad of [{ state: 'done' }, { state: 'installing' }, { state: 'failed' }, { error: 'changed' }, { plan: undefined }, { plan: '' }, { packages: [] }, { checkedAt: undefined }]) {
    assert.equal(installable(ready(bad)), false, JSON.stringify(bad))
  }
})

test('Jeder Fehler hat eine eigene Erklärung in beiden Sprachen', () => {
  for (const lang of ['de', 'en']) {
    store.lang = lang
    const titles = errors.map((error) => /<p class="font-semibold">(.*?)<\/p>/.exec(card(status({ state: 'failed', error })))[1])
    assert.equal(new Set(titles).size, errors.length, titles.join('\n'))
  }
})

test('Vor einem ungeklärten Paketstand bietet oraOS keinen Neustart an', () => {
  for (const error of ['module', 'install', 'interrupted']) {
    const html = card(status({ state: 'failed', error, rebootRequired: true }))
    assert.match(html, /role="alert"/, error)
    assert.doesNotMatch(html, restart, error)
  }
  assert.match(card(status({ state: 'failed', error: 'module' })), /sudo dkms status/)
  assert.match(card(status({ state: 'done', checkedAt, rebootRequired: true })), restart)
  assert.doesNotMatch(card(status({ state: 'installing', packages: list, rebootRequired: true })), restart)
})

test('Entwicklungsmodus und fehlender Status haben keine Paketaktionen', () => {
  assert.doesNotMatch(card(status({ state: 'disabled' })), /<button/)
  store.errors = { [PATH]: 'Keine Verbindung' }
  const html = card(undefined)
  assert.match(html, /role="alert"/)
  assert.doesNotMatch(html, current)
  assert.doesNotMatch(html, /Nach Paketupdates suchen/)
  // Während der Installation kann der Dienst neu starten. Der letzte Stand bleibt sichtbar.
  assert.match(card(status({ state: 'installing', packages: list })), /Pakete werden installiert.*Verbindung unterbrochen/s)
})

test('Die Startseite zeigt genau den dringendsten Hinweis mit direktem Link', () => {
  const t = (de) => de
  const title = (data) => packageNotice(data, t)?.title
  assert.equal(title(ready()), 'Updates für Debian und ZFS verfügbar')
  assert.equal(title(ready({ packages: [list[2]] })), 'Updates für ZFS verfügbar')
  assert.equal(title(ready({ packages: [list[1]], rebootRequired: true })), 'Updates für Debian verfügbar')
  assert.equal(title(status({ state: 'done', checkedAt, rebootRequired: true })), 'Neustart nach Updates nötig')
  assert.match(title(status({ state: 'failed', error: 'module', rebootRequired: true })), /bevor du neu startest/)
  for (const quiet of [status(), status({ state: 'checking' }), status({ state: 'installing', packages: list }), status({ state: 'disabled' }), status({ state: 'failed', error: 'check' }), ready({ packages: [], plan: undefined })]) {
    assert.equal(title(quiet), undefined, JSON.stringify(quiet))
  }
  const html = render(PackageBanner, ready())
  assert.match(html, /href="\/system\?tab=update&amp;section=packages"/)
  assert.match(html, /2 Debian-Pakete · 1 ZFS-Paket/)
  assert.equal(render(PackageBanner, undefined), '')
  assert.equal(packageCounts([list[2]], t), '1 ZFS-Paket')
})

test('Das Aktivitätszentrum zeigt laufende und fehlgeschlagene Paketvorgänge', () => {
  const activity = (data) => plain(render(ActivityCenter, data, { className: '' }))
  assert.match(activity(status({ state: 'installing', packages: list })), /Debian und ZFS.*Installation läuft/)
  assert.match(activity(status({ state: 'failed', error: 'module' })), /Debian und ZFS.*ZFS-Modul prüfen/)
  assert.doesNotMatch(activity(ready()), /Debian und ZFS/)
  assert.doesNotMatch(activity(status({ state: 'disabled' })), /Debian und ZFS/)
})

test('Die Updatekarte zeigt nur den zuletzt gemeldeten Stand und keinen vorzeitigen Erfolg', () => {
  const progress = { stage: 'install', percent: 43, package: 'zfs-dkms', action: 'configure', startedAt: checkedAt, updatedAt: checkedAt }
  const running = ready({ state: 'installing', progress })
  const live = card(running)
  assert.match(live, /<progress[^>]*value="43"/)
  assert.match(plain(live), /Einrichten: zfs-dkms von 2\.3\.2-2 → auf 2\.3\.2-3/)
  assert.doesNotMatch(live, current)
  assert.doesNotMatch(live, install)
  assert.doesNotMatch(card(status({ state: 'done', progress })), /<progress|Einrichten:/)
  const failed = card(status({ state: 'failed', error: 'install', progress }))
  assert.match(plain(failed), /Letzter Schritt vor dem Fehler.*Einrichten: zfs-dkms/)
  assert.doesNotMatch(failed, /<progress/)
  store.errors[PATH] = 'offline'
  const disconnected = card(running)
  assert.match(plain(disconnected), /Verbindung unterbrochen.*Letzter bekannter Schritt/)
  assert.doesNotMatch(disconnected, /<progress|Paketupdate läuft/)
})
