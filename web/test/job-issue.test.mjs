// Gescheiterte App-Aufträge: Der Dialog nennt Grund und Abhilfe, das Aktivitätszentrum später auch.
import assert from 'node:assert/strict'
import { registerHooks } from 'node:module'
import { beforeEach, test } from 'node:test'
import { registerComponents } from './components.mjs'

registerComponents({
  '/lib/useApi.ts': 'export const useApi = (path) => ({ data: path.startsWith("/jobs") ? { jobs: store.jobs } : undefined, error: "", loading: false, reload: async () => {} }); export const useInterval = () => {}',
  '/lib/prefs.tsx': 'export const usePrefs = () => ({ lang: store.lang, t: (de, en) => (store.lang === "en" ? en : de) }); export const useT = () => usePrefs().t',
  '/lib/session.tsx': 'export const useSession = () => ({ user: { id: 1, name: "test" } })',
})
registerHooks({ resolve: (name, context, next) => (name.endsWith('.css') ? { url: 'data:text/javascript,export default ""', shortCircuit: true } : next(name, context)) })

const store = {}
Object.assign(globalThis, { store, location: { pathname: '/apps', search: '' } })
const { createElement: h } = await import('react')
const { renderToStaticMarkup } = await import('react-dom/server')
const { JobFailure, JobSuccess } = await import('../src/components/JobProgress.tsx')
const { ActivityCenter } = await import('../src/components/ActivityCenter.tsx')
const { jobIssue, recentJobs } = await import('../src/lib/activity.ts')
beforeEach(() => Object.assign(store, { lang: 'de', jobs: [] }))

const issue = { code: 'port_busy', title: 'Port 7878 ist belegt', titleEn: 'Port 7878 is in use', detail: 'Beim Starten: Ein anderes Programm nutzt den Port.', detailEn: 'While starting: another program uses the port.', hint: 'Wähle einen anderen Port.', hintEn: 'Choose another port.', container: 'radarr', exitCode: 125 }
const job = (id, more) => ({ id, kind: 'app.install', state: 'failed', progress: 0.5, message: `Auftrag ${id}`, createdAt: '2026-12-26T21:40:00Z', ...more })
const broken = (id, appId = 'radarr', more) => job(id, { error: 'Port 7878 ist belegt.', result: { appId, issue }, ...more })
const old = job('alt', { error: 'Die Installation hat nicht geklappt.' })
const count = (html, text) => html.split(text).length - 1
const failure = (j) => renderToStaticMarkup(h(JobFailure, { job: j }))
const center = () => renderToStaticMarkup(h(ActivityCenter, { className: '' }))

test('Befund: nur aus gescheiterten Aufträgen und nur, wenn er lesbar ist', () => {
  assert.deepEqual(jobIssue(broken('a')), issue)
  assert.equal(jobIssue(broken('a', 'radarr', { state: 'done' })), undefined)
  for (const result of [undefined, null, 'x', [], {}, { issue: null }, { issue: 'x' }, { issue: { code: 'x' } }, { issue: { ...issue, title: {} } }, { issue: { ...issue, detail: '' } }, { issue: { ...issue, code: 'ok' } }]) {
    assert.equal(jobIssue(job('a', { result })), undefined, JSON.stringify(result))
  }
})

test('Befund: fehlendes Englisch fällt auf Deutsch zurück, Unlesbares und Fremdes entfällt', () => {
  const { code, title, detail } = issue
  assert.deepEqual(jobIssue(job('a', { result: { issue: { code, title, detail, hint: 7, container: {}, exitCode: '1', raw: 'geheim' } } })), { code, title, titleEn: title, detail, detailEn: detail, hint: '', hintEn: '' })
})

test('Dialog: Titel, Grund und Abhilfe in einer Fehlermeldung, nichts doppelt', () => {
  const html = failure(broken('a'))
  assert.match(html, /role="alert".*Port 7878 ist belegt.*Beim Starten: Ein anderes Programm.*Das hilft.*Wähle einen anderen Port\..*radarr.*125/s)
  assert.equal(count(html, 'role="alert"'), 1)
  assert.equal(count(html, 'Port 7878 ist belegt'), 1)
  assert.doesNotMatch(html, /Auftrag a|protokoll/i)
  store.lang = 'en'
  const english = failure(broken('a'))
  assert.match(english, /Port 7878 is in use.*While starting.*What to do.*Choose another port\./s)
  assert.doesNotMatch(english, /belegt|Das hilft/)
})

test('Dialog und Verlauf erhalten den genauen Einstellungsfehler und ordnen den Schritt der App zu', () => {
  const error = 'Bitte für den Ordner „movies“ eine Freigabe wählen.'
  const job = broken('x', 'radarr', { message: 'Einstellungen werden geschrieben …', error, result: { appId: 'radarr', issue: {
    code: 'config', title: 'Konfiguration ungültig', detail: 'Ein Ordner ist ungültig.', hint: 'Prüfe die App-Einstellungen.',
  } } })
  store.jobs = [job]
  assert.match(center(), /radarr.*Einstellungen werden geschrieben/is)
  for (const html of [center(), failure(job)]) assert.equal(count(html, error), 1)
})

test('Dialog: alte und andere Aufträge zeigen ihre Meldung wie bisher', () => {
  assert.match(failure(old), /role="alert".*Das hat nicht geklappt.*Die Installation hat nicht geklappt\./s)
  assert.match(failure(job('b', { kind: 'zfs.create', error: '', message: 'Speicher anlegen' })), /Das hat nicht geklappt.*Speicher anlegen/s)
  assert.match(failure(job('c', { error: '', message: '' })), /Das hat nicht geklappt.*Details stehen im Protokoll\./s)
})

test('Aktivitätszentrum: Grund sofort sichtbar, Einzelheiten zum Aufklappen', () => {
  store.jobs = [broken('Radarr')]
  const html = center()
  const [entry] = html.match(/<details class="activity-group">.*?<\/details>/s) ?? ['']
  assert.match(entry, /<summary.*Auftrag Radarr.*Port 7878 ist belegt.*Fehlgeschlagen.*<\/summary>.*Beim Starten.*Das hilft.*Wähle einen anderen Port\..*href="\/apps"/s)
  assert.equal(count(html, 'Port 7878 ist belegt'), 1)
  assert.equal(count(html, 'Auftrag Radarr'), 1)
  store.lang = 'en'
  assert.match(center(), /Port 7878 is in use.*Failed.*While starting.*What to do/s)
})

test('Aktivitätszentrum: Aufträge ohne Befund bleiben einfache Links', () => {
  store.jobs = [old, job('b', { kind: 'zfs.create', state: 'done' })]
  const html = center()
  assert.doesNotMatch(html, /activity-group/)
  assert.match(html, /<a [^>]*href="\/apps".*Auftrag alt.*Fehlgeschlagen.*<a [^>]*href="\/storage".*Auftrag b.*Abgeschlossen/s)
})

test('Zuletzt: die neuesten drei, ältere Fehler nur mit Befund und je App einmal', () => {
  const ok = (id) => job(id, { state: 'done' })
  const ids = (jobs) => recentJobs(jobs).map((j) => j.id)
  assert.deepEqual(ids([job('läuft', { state: 'running' }), job('wartet', { state: 'queued' }), ok('1'), ok('2'), old, ok('3'), job('4'), broken('5'), broken('6'), broken('7', 'sonarr')]), ['1', '2', 'alt', '5', '7'])
  assert.deepEqual(ids([broken('1'), broken('2'), broken('3'), broken('4')]), ['1', '2', '3'])
})

test('Rechteauftrag zeigt Änderungen und ausgelassene Einträge getrennt', () => {
  const done = (result) => renderToStaticMarkup(h(JobSuccess, { job: job('a', { state: 'done', kind: 'app.permissions', result }) }))
  assert.match(done({ permissionsChanged: 2, permissionsSkipped: 1 }), /2 Einträge geändert.*einen Eintrag übersprungen.*Hardlinks/s)
  assert.doesNotMatch(done({ permissionsChanged: 1, permissionsSkipped: 0 }), /übersprungen|Hardlinks/)
  assert.match(done({ permissionsChanged: 0, permissionsUnavailable: 1 }), /Ordner.*Berechtigungen aktualisieren/s)
  assert.match(done(undefined), /Auftrag a/)
  store.lang = 'en'
  assert.match(done({ permissionsChanged: 0, permissionsSkipped: 3 }), /0 entries.*skipped 3 entries/s)
})
