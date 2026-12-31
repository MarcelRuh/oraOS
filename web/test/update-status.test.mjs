// Updates: Eine fehlgeschlagene Suche oder ein fehlgeschlagener Download ist keine defekte Installation.
// Reparaturbefehle nur, wenn der Dienst ein abgebrochenes, reparierbares Update meldet.
import assert from 'node:assert/strict'
import { registerHooks } from 'node:module'
import { beforeEach, test } from 'node:test'
import { registerComponents } from './components.mjs'

process.env.TZ = 'Europe/Berlin'
registerComponents({
  '/lib/useApi.ts': 'export const useApi = (path) => ({ data: store.api[path], error: "", loading: false, reload: async () => {}, set() {} }); export const useInterval = () => {}',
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
const { SystemPage } = await import('../src/pages/System.tsx')
const { Diagnostics } = await import('../src/pages/Diagnostics.tsx')
const { SecurityOverview } = await import('../src/pages/SecurityOverview.tsx')
const { ActivityCenter } = await import('../src/components/ActivityCenter.tsx')

const oldText = 'Die Suche nach Updates hat nicht geklappt. Bitte prüfe die Internetverbindung und versuche es später noch einmal.'
const reasons = ['rate_limit', 'timeout', 'dns', 'tls', 'network', 'server', 'invalid']
const base = { current: '0.80.0', latest: '0.80.0', available: false, checkedAt: '2026-12-29T09:15:00Z' }

beforeEach(() => { store.lang = 'de'; store.api = {} })

const plain = (html) => html.replace(/<svg.*?<\/svg>/gs, '').replace(/<[^>]*>/g, ' ').replaceAll('&quot;', '"').replace(/\s+/g, ' ')
function show(component, update, props) {
  store.api = {
    '/system/update': { ...base, ...update },
    '/system/packages': { state: 'ready', packages: [], checkedAt: base.checkedAt, rebootRequired: false },
    '/system/update/schedule': { mode: 'notify', day: 0, time: '04:00', timezone: 'Europe/Berlin', nextRun: 0, last: null },
    '/system/info': { version: '0.80.0', services: [{ name: 'orad', title: 'oraOS', active: true }] },
    '/pools': { pools: [] },
    '/system/stats': { temps: [], cpuPercent: 1, memUsedBytes: 1, memTotalBytes: 2 },
  }
  return renderToStaticMarkup(h(component, props))
}
const system = (update) => show(SystemPage, update)
const loaded = (data) => ({ data, error: '', loading: false, reload: async () => {} })
const views = {
  diagnostics: (update) => plain(show(Diagnostics, update)),
  security: (update) => plain(show(SecurityOverview, update, { passkeys: loaded({ passkeys: [] }), sessions: loaded({ sessions: [] }) })),
  activity: (update) => show(ActivityCenter, update, { className: '' }),
}
const noRepair = (html, why) => assert.doesNotMatch(html, /--repair|systemctl stop|Installation reparieren|Repair installation|<details/, why)

test('Suchfehler nennt Grund und erneute Suche, nie eine defekte Installation', () => {
  for (const lang of ['de', 'en']) {
    store.lang = lang
    const seen = new Set()
    for (const checkError of reasons) {
      const html = system({ state: 'failed', failurePhase: 'check', checkError, message: oldText })
      const text = plain(html)
      assert.match(text, lang === 'de' ? /Die Suche nach Updates hat nicht geklappt\./ : /Could not check for updates\./, checkError)
      assert.doesNotMatch(text, /Das Update hat nicht geklappt|The update failed|auf dem neuesten Stand|is up to date/, checkError)
      assert.doesNotMatch(html, /role="alert"/, checkError)
      assert.match(html, lang === 'de' ? />Erneut suchen</ : />Check again</, checkError)
      if (checkError === 'rate_limit') {
        assert.match(text, /GitHub/)
        assert.doesNotMatch(text, /deinem Internetanschluss|your internet connection/)
      }
      noRepair(html, checkError)
      seen.add(html.match(/data-reason="[^"]*"[^>]*>([^<]+)</)[1])
    }
    assert.equal(seen.size, reasons.length, 'jeder Grund ist eigens erklärt')
    if (lang === 'en') assert.doesNotMatch([...seen].join(), /[äöüß]/)
  }
})

test('Wartefrist zeigt die Zeit und rundet auf, unbrauchbare Zeiten fehlen', () => {
  const failed = { state: 'failed', failurePhase: 'check', checkError: 'rate_limit' }
  assert.match(plain(system({ ...failed, retryAt: '2026-12-30T20:40:01Z' })), /Erneute Suche ab 30\.12\.2026, 21:41 möglich\./)
  store.lang = 'en'
  assert.match(plain(system({ ...failed, retryAt: '2026-12-30T20:40:00Z' })), /You can check again from 30 Dec 2026, 21:40\./)
  store.lang = 'de'
  for (const retryAt of [undefined, '', 'kaputt', '0001-01-01T00:00:00Z']) {
    const text = plain(system({ ...failed, retryAt }))
    assert.doesNotMatch(text, /Erneute Suche ab|Invalid/, String(retryAt))
    assert.match(text, /später noch einmal/, String(retryAt))
  }
})

test('Erneut suchen bleibt nur während der Wartezeit gesperrt', () => {
  const failed = { state: 'failed', failurePhase: 'check', checkError: 'rate_limit' }
  const button = (retryAt) => system({ ...failed, retryAt }).match(/<button([^>]*)>(?:(?!<button)[\s\S])*?Erneut suchen<\/button>/)?.[1]
  assert.match(button(new Date(Date.now() + 90_000).toISOString()), /\sdisabled=/)
  for (const at of [new Date(Date.now() - 1_000).toISOString(), undefined, 'kaputt']) {
    assert.doesNotMatch(button(at), /\sdisabled=/)
  }
})

test('Voriger Stand gilt nach einem Suchfehler nur als zuletzt bekannt', () => {
  const known = { state: 'failed', failurePhase: 'check', checkError: 'timeout', latest: '0.81.0', available: true, notes: '• Neu' }
  const text = plain(system(known))
  for (const part of [/Zuletzt bekannte Version 0\.81\.0/, /Letzte erfolgreiche Suche 29\.12\.2026, 10:15/, /Zuletzt bekannt: Version 0\.81\.0 ist verfügbar/, /Jetzt installieren/]) assert.match(text, part)
  store.lang = 'en'
  for (const part of [/Last known version 0\.81\.0/, /Last successful check 29 Dec 2026/, /Last known: version 0\.81\.0 is available/]) assert.match(plain(system(known)), part)
  store.lang = 'de'
  // Stille Suche im Hintergrund: Der Zustand bleibt, der Grund kommt dazu.
  for (const state of ['idle', 'done']) {
    const quiet = plain(system({ state, checkError: 'dns' }))
    assert.match(quiet, /Die Suche nach Updates hat nicht geklappt\./, state)
    assert.match(quiet, /Zuletzt bekannte Version/, state)
    assert.doesNotMatch(quiet, /auf dem neuesten Stand/, state)
  }
  const good = plain(system({ state: 'idle' }))
  assert.match(good, /Neueste Version 0\.80\.0 Zuletzt gesucht/)
  assert.match(good, /oraOS ist auf dem neuesten Stand\./)
  assert.match(good, /Nach Updates suchen/)
})

test('Fehlendes Paket ist kein Fehler und nicht der neueste Stand', () => {
  const missing = { state: 'idle', latest: '0.81.0', available: false, checkError: 'unavailable', message: 'Für Version 0.81.0 fehlt ein eindeutiges Paket.' }
  const html = system(missing), text = plain(html)
  assert.match(text, /Version 0\.81\.0 ist für dieses Gerät noch nicht bereit/)
  assert.match(text, /Neueste Version 0\.81\.0/)
  assert.doesNotMatch(text, /auf dem neuesten Stand|hat nicht geklappt|Jetzt installieren/)
  noRepair(html)
  store.lang = 'en'
  assert.match(plain(system(missing)), /Version 0\.81\.0 is not ready for this device yet/)
  store.lang = 'de'
  assert.match(views.diagnostics(missing), /alles in Ordnung/)
})

test('Downloadfehler: nichts installiert, keine Reparatur', () => {
  const failed = { state: 'failed', failurePhase: 'download', latest: '0.81.0', available: true, repairAvailable: true, message: 'Das Update konnte nicht geladen werden.' }
  const html = system(failed), text = plain(html)
  assert.match(text, /Das Update konnte nicht vorbereitet werden\. Das Update konnte nicht geladen werden\. oraOS läuft unverändert mit Version 0\.80\.0 weiter\./)
  assert.match(text, /Version 0\.81\.0 ist verfügbar/)
  assert.match(text, /Jetzt installieren/)
  assert.doesNotMatch(text, /Suche nach Updates hat nicht geklappt|Zuletzt bekannt|journalctl/)
  noRepair(html)
  store.lang = 'en'
  assert.match(plain(system(failed)), /The update could not be prepared\..*oraOS keeps running version 0\.80\.0\./)
})

test('Reparaturbefehle nur bei abgebrochener Installation mit bestätigter Reparatur', () => {
  const failed = { state: 'failed', message: 'Das Update wurde nicht abgeschlossen.' }
  const html = system({ ...failed, failurePhase: 'install', repairAvailable: true })
  assert.match(html, /<details/)
  assert.match(html, /oraos-update --repair/)
  assert.match(html, /role="alert"/)
  assert.match(plain(html), /Die Installation wurde nicht abgeschlossen\..*journalctl -u oraos-update\.service/)
  // Eine spätere Suche ohne Erfolg verdeckt die abgebrochene Installation nicht.
  const both = system({ ...failed, failurePhase: 'install', repairAvailable: true, checkError: 'network' })
  assert.match(both, /--repair/)
  assert.match(plain(both), /Die Suche nach Updates hat nicht geklappt\./)
  for (const extra of [{}, { failurePhase: 'install' }, { failurePhase: 'install', repairAvailable: false }, { failurePhase: 'install', repairAvailable: 'true' }, { repairAvailable: true }, { failurePhase: 'check', repairAvailable: true }]) {
    noRepair(system({ ...failed, ...extra }), JSON.stringify(extra))
  }
  for (const state of ['idle', 'done', 'checking', 'downloading', 'installing']) noRepair(system({ state, failurePhase: 'install', repairAvailable: true }), state)
})

test('Älterer Dienst ohne neue Angaben: Suchtext bleibt ein Suchfehler, anderes bleibt neutral', () => {
  const search = system({ state: 'failed', message: oldText })
  assert.match(plain(search), /Die Suche nach Updates hat nicht geklappt\./)
  assert.equal(plain(search).split('Die Suche nach Updates hat nicht geklappt').length, 2, 'Meldung nicht doppelt')
  assert.doesNotMatch(plain(search), /Das Update hat nicht geklappt/)
  noRepair(search)
  const other = system({ state: 'failed', message: 'Das Update konnte nicht geladen werden.' })
  assert.match(plain(other), /Das Update hat nicht geklappt\. Das Update konnte nicht geladen werden\./)
  noRepair(other)
  assert.match(plain(system({ state: 'failed' })), /Details stehen im Protokoll\./)
  assert.match(plain(system({ state: 'failed', failurePhase: 'check', checkError: 'neu' })), /Die Suche nach Updates hat nicht geklappt\./)
})

test('Während einer neuen Suche verschwindet der alte Fehler', () => {
  const html = system({ state: 'checking', failurePhase: 'check', checkError: 'timeout' })
  assert.match(plain(html), /Suche nach Updates …/)
  assert.doesNotMatch(plain(html), /hat nicht geklappt|Zuletzt bekannte/)
})

test('Diagnose, Sicherheit und Aktivitäten unterscheiden Suche, Vorbereitung und Installation', () => {
  const failures = {
    search: [{ state: 'failed', failurePhase: 'check', checkError: 'rate_limit' }, /Die Suche nach Updates hat nicht geklappt/, /Updatesuche prüfen/, /Suche fehlgeschlagen/],
    old: [{ state: 'failed', message: oldText }, /Die Suche nach Updates hat nicht geklappt/, /Updatesuche prüfen/, /Suche fehlgeschlagen/],
    download: [{ state: 'failed', failurePhase: 'download' }, /Update fehlgeschlagen/, /Updatefehler prüfen/, /Vorbereitung fehlgeschlagen/],
    install: [{ state: 'failed', failurePhase: 'install' }, /Update fehlgeschlagen/, /Updatefehler prüfen/, /Installation fehlgeschlagen/],
    unknown: [{ state: 'failed' }, /Update fehlgeschlagen/, /Updatefehler prüfen/, /Update fehlgeschlagen/],
  }
  for (const [name, [update, diagnostics, security, activity]] of Object.entries(failures)) {
    assert.match(views.diagnostics(update), diagnostics, name)
    assert.match(views.diagnostics(update), /Auffälligkeiten · 1/, name)
    assert.match(views.security(update), security, name)
    assert.match(plain(views.activity(update)), activity, name)
    const search = name === 'search' || name === 'old'
    if (search) assert.doesNotMatch(views.diagnostics(update) + views.security(update) + plain(views.activity(update)), /Update fehlgeschlagen|Updatefehler/, name)
    // Warnfarbe bei der Suche, Rot nur bei einem gescheiterten Update.
    assert.equal(/text-red-700/.test(views.activity(update)), !search, name)
  }
  // Eine bekannte neue Version ist wichtiger als die misslungene Suche.
  assert.match(views.security({ state: 'failed', failurePhase: 'check', checkError: 'dns', latest: '0.81.0', available: true }), /Update ansehen/)
  assert.match(views.security({ state: 'idle' }), /Nach Updates suchen/)
  assert.match(views.diagnostics({ state: 'idle' }), /alles in Ordnung/)
})
