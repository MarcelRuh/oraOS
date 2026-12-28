// Prüfumfang, Dateirechte, Wiederaufnahme, Ausfall von Quelle und Ziel, Pi-Verlauf, Prüfung nach dem Update und Speichertrend.
import assert from 'node:assert/strict'
import test, { beforeEach } from 'node:test'
import { createElement as h } from 'react'
import { renderToStaticMarkup } from 'react-dom/server'
import { registerComponents } from './components.mjs'

const net = (globalThis.net77 = { lang: 'de', data: {}, paths: [] })
registerComponents({
  '/lib/useApi.ts': 'export const useApi = (path) => { globalThis.net77.paths.push(path); return { data: globalThis.net77.data[path], error: "", loading: false, reload: async () => {}, set() {} } }; export const useInterval = () => {}',
  '/lib/events.ts': 'export function useEvents() {}; export const onEvent = () => () => {}',
  '/lib/prefs.tsx': 'export const usePrefs = () => ({ lang: globalThis.net77.lang, t: (de, en) => (globalThis.net77.lang === "de" ? de : en) }); export const useT = () => usePrefs().t',
  '/lib/session.tsx': 'export const useSession = () => ({ isAdmin: true, user: { name: "test" } })',
})
const sync = await import('../src/lib/fileSync.ts')
const rescue = await import('../src/lib/rescue.ts')
const { SyncOptions } = await import('../src/pages/SyncPlans.tsx')
const { Result } = await import('../src/pages/RescueAssistant.tsx')
const { FileProtection } = await import('../src/pages/FileProtection.tsx')
const { PostCheck } = await import('../src/components/PostCheck.tsx')
const { GrowthNote } = await import('../src/pages/apps/Storage.tsx')
const { PiCard } = await import('../src/components/PiHealth.tsx')

const DE = (text) => text
const EN = (_, text) => text
const HASH = 'ab'.repeat(32)
const DISK = '@backup:usb1'
const FOLDER = '/tank/Recovered-ABCDEFGH2345'
const plan = { revision: 'r1', source: '/tank/daten', targets: [DISK], mode: 'copy', spread: false, daily: false, time: '03:00', onConnect: false, catalog: true, warnDays: 7 }
const html = (component, props, lang = 'de') => {
  net.lang = lang
  return renderToStaticMarkup(h(component, props)).replace(/[\u00a0\u202f]/g, ' ').replaceAll('&quot;', '"')
}
beforeEach(() => { net.lang = 'de'; net.data = {}; net.paths = [] })

test('Probe aller Dateien und Dateirechte gelten nur mit ihren Voraussetzungen', () => {
  const full = { ...plan, drill: true, fullDrill: true, permissions: true }
  const on = (patch) => { const p = sync.normalize({ ...full, ...patch }); return [!!p.fullDrill, !!p.permissions] }
  assert.deepEqual(on({}), [true, true])
  assert.deepEqual(on({ drill: false }), [false, true])
  assert.deepEqual(on({ catalog: false }), [false, false])
  for (const mode of ['mirror', 'both']) assert.equal(on({ mode })[1], false, mode)
  assert.equal(sync.planProblem(full, DE), undefined)
  assert.match(sync.planProblem({ ...full, drill: false }, DE).text, /Probewiederherstellung aktivieren/)
  assert.match(sync.planProblem({ ...full, mode: 'mirror' }, EN).text, /needs Copy and the offline file catalog/)
  for (const key of ['fullDrill', 'permissions']) {
    assert.equal(sync.samePlan(full, { ...full, [key]: false }), false, key)
    assert.equal(sync.samePlan(plan, { ...plan, [key]: false }), true, key)
  }
})

test('Planschalter erscheinen nur, wenn sie wirken, und sind ohne Zutun aus', () => {
  const shown = (patch, lang) => html(SyncOptions, { plan: { ...plan, ...patch }, change() {}, locked: false }, lang)
  const all = /Alle Dateien probeweise wiederherstellen/, rights = /Dateirechte im Katalog sichern/
  const off = shown({})
  assert.doesNotMatch(off, all)
  assert.match(off, rights)
  assert.doesNotMatch(off, /aria-checked="true"[^>]*aria-label="Dateirechte/)
  assert.match(shown({ drill: true }), all)
  assert.doesNotMatch(shown({ catalog: false, drill: false }), all)
  assert.doesNotMatch(shown({ mode: 'mirror', drill: true }), rights)
  // Bereits gesetzte Schalter bleiben sichtbar, damit man sie ausschalten kann.
  assert.match(shown({ mode: 'mirror', permissions: true }), rights)
  assert.match(shown({ portable: true }), /unverschlüsselt auf der Platte/)
  const english = shown({ drill: true, fullDrill: true, permissions: true }, 'en')
  assert.match(english, /Test restore all files/)
  assert.match(english, /Save file permissions in the catalog/)
})

// Text der Klappgruppen (Kopfzeile, Inhalt) und alles, was ohne Aufklappen zu sehen ist
const groups = (markup) => [...markup.matchAll(/<details[^>]*>\s*<summary[^>]*>(.*?)<\/summary>(.*?)<\/details>/gs)].map(([, head, body]) => [head.replace(/<[^>]*>/g, ''), body])
const visible = (markup) => markup.replace(/<details.*?<\/details>/gs, '')

test('Seltene Planoptionen liegen in drei Gruppen, die ihre aktiven Optionen nennen', () => {
  const shown = (patch, lang) => html(SyncOptions, { plan: { ...plan, ...patch }, change() {}, locked: false }, lang)
  const plain = shown({})
  assert.deepEqual(groups(plain).map(([head]) => head), ['Tempo und Neustart', 'Prüfung und Rettung', 'Ausnahmen und Ordnerregeln'])
  for (const label of [/Planname/, /Tempolimit in MiB/, /Offline-Dateikatalog/, /Versionen und Papierkorb/]) assert.match(visible(plain), label)
  const every = { targets: [DISK, '@backup:usb2'], resume: true, fixedSpeed: true, streamMiB: 5, checkDays: 30, drill: true, fullDrill: true, permissions: true, portable: true, requireEncrypted: true, reportFolder: '/tank/bericht', exclude: ['*.tmp'], fillOnly: true, onConnect: true, rules: [{ folder: 'Fotos', copies: 2 }] }
  const [speed, check, rules] = groups(shown(every))
  assert.equal(speed[0], 'Tempo und Neustart · Medienlimit, festes Tempo, Fortsetzen')
  assert.equal(check[0], 'Prüfung und Rettung · Zielprüfung, Probe aller Dateien, Dateirechte, Prüfsummen auf der Platte, nur verschlüsselt, Notfallbericht')
  assert.equal(rules[0], 'Ausnahmen und Ordnerregeln · Ausnahmen, nur Fehlendes, Ordnerregeln')
  // Jede Option bleibt vorhanden.
  for (const label of [/Bei Medienverbindungen/, /Tempo automatisch anpassen/, /Nach Neustart fortsetzen/, /Schnellabgleich/]) assert.match(speed[1], label)
  for (const label of [/Zielprüfung alle/, /Automatische Probewiederherstellung/, /Alle Dateien probeweise/, /Dateirechte im Katalog/, /Prüfsummenkatalog auf der Platte/, /Nur verschlüsselte Platten/, /Automatischer Notfallbericht/]) assert.match(check[1], label)
  for (const label of [/Ausnahmen auf beiden Seiten/, /Nur fehlende Dateien nachsichern/, /Sicherungsregeln pro Ordner/]) assert.match(rules[1], label)
  assert.equal(groups(shown({ drill: true, exclude: [''] }))[1][0], 'Prüfung und Rettung · Probewiederherstellung')
  assert.equal(groups(shown({ exclude: [''] }))[2][0], 'Ausnahmen und Ordnerregeln')
  assert.equal(groups(shown({ quick: true, catalog: false }, 'en'))[0][0], 'Speed and restart · quick comparison')
})

test('Die Probe aller Dateien nennt die Prüfung der Rechte nur, wenn Rechte gesichert werden', () => {
  const shown = (patch, lang) => html(SyncOptions, { plan: { ...plan, drill: true, ...patch }, change() {}, locked: false }, lang)
  assert.match(shown({ permissions: true }), /Kontenzuordnung und Dateirechte in einem privaten Bereich/)
  assert.match(shown({ permissions: true }, 'en'), /account mapping and file permissions in a private area/)
  assert.doesNotMatch(shown({}), /Kontenzuordnung/)
})

test('Wiederaufnahme und Dateirechte gehen nur ausdrücklich und mit bestätigtem Katalog an den Server', () => {
  const choice = { revision: 'r1', folder: FOLDER, strategy: 'both', disks: [DISK], portableHash: HASH }
  const flags = (patch) => { const b = rescue.inspectBody({ ...choice, ...patch }); return [b.reuse, b.restorePermissions] }
  assert.deepEqual(flags({}), [undefined, undefined])
  assert.ok(!('reuse' in rescue.inspectBody(choice)) && !('restorePermissions' in rescue.inspectBody(choice)))
  assert.deepEqual(flags({ reuse: true, restorePermissions: true }), [true, true])
  assert.deepEqual(flags({ reuse: true, restorePermissions: true, portableHash: '' }), [undefined, undefined])
  assert.deepEqual(flags({ reuse: true, restorePermissions: true, disks: undefined }), [undefined, true]) // Plan mit eigenem Katalog
  const resumed = rescue.resumeBody({ id: 's1', request: { ...rescue.inspectBody({ ...choice, reuse: true, restorePermissions: true }), token: 'alt' } })
  assert.equal(resumed.folder, FOLDER)
  assert.equal(resumed.portableHash, HASH)
  assert.deepEqual([resumed.resume, resumed.reuse, resumed.restorePermissions, resumed.token], ['s1', true, true, undefined])
})

test('Als Rettungsordner zählt nur ein von oraOS angelegter Ordner', () => {
  for (const good of [FOLDER, FOLDER + '/', 'Recovered-ABCDEFGH2345']) assert.ok(rescue.reusable(good), good)
  for (const bad of ['', '/tank', '/tank/Recovered-', '/tank/Recovered-abcdefgh2345', '/tank/Recovered-ABCDEFGH1890', FOLDER + 'X', FOLDER + '/bilder', '/tank/Mein-Recovered-ABCDEFGH2345']) assert.ok(!rescue.reusable(bad), bad)
})

test('Notfallbericht unterscheidet Stichprobe und Probe aller Dateien', () => {
  const report = (drillFiles, t) => rescue.reportText({ activeRevision: 'r1', limited: false, matches: [], rescue: [], routes: [
    { name: 'Archiv A', revision: 'r1', plan: 'Fotos', target: DISK, source: '/tank/fotos', kind: 'disk', online: true, catalog: true, stamp: 1766800000, files: 1200, bytes: 5, copied: 0, verified: 1766800000, restored: 0, drillAt: 1766800000, drillFiles, success: 1766800000 },
  ] }, t, new Date('2026-12-28T12:00'))
  assert.match(report(3, DE), /3 Dateien \(Stichprobe\)/)
  assert.doesNotMatch(report(1200, DE), /Stichprobe/)
  assert.match(report(3, DE), /Recovered-/)
  assert.match(report(3, EN), /Recovered-/)
})

test('Rettungsergebnis nennt gesicherte Dateirechte oder ihr Fehlen', () => {
  const r = { token: 't', files: 12, bytes: 4096, free: 1e9, seconds: 5, missing: 0, conflicts: 0, offline: [], stamp: 1766800000, verified: true, spaceOK: true }
  const show = (patch, rights, lang) => html(Result, { rescue: { ...r, ...patch }, name: (id) => id, saved: false, rights }, lang)
  assert.match(show({ permissionFiles: 9 }, true), /Mit gesicherten Dateirechten<\/dt><dd[^>]*>9</)
  assert.match(show({ permissionFiles: 9 }, true, 'en'), /With saved file permissions/)
  assert.match(show({}, true), /keine Dateirechte gesichert/)
  assert.match(show({}, true, 'en'), /No file permissions are saved/)
  assert.doesNotMatch(show({}, false), /Dateirechte/)
})

test('Ausfallsimulation bietet jedes Ziel des Plans auch zusammen mit der Quelle an', () => {
  const route = (patch) => ({ revision: 'r1', plan: 'Fotos', source: '/tank/fotos', target: DISK, name: 'Archiv A', catalog: true, ...patch })
  const routes = [route(), route({ target: '/tank/a+b & c', name: 'Ordner' }), route({ revision: 'r2', target: '@backup:fremd', name: 'Fremd' })]
  const german = html(FileProtection, { routes, query: '' })
  assert.match(german, /<optgroup label="Quelle und Ziel gleichzeitig"><option value="source\+@backup:usb1">Ausfall von Quelle und Archiv A<\/option><option value="source\+\/tank\/a\+b &amp; c">/)
  assert.doesNotMatch(german, /Fremd/)
  assert.match(html(FileProtection, { routes, query: '' }, 'en'), /Failure of source and Archiv A/)
  // Ein Pluszeichen darf auf dem Weg zum Server nicht zum Leerzeichen werden.
  assert.equal(new URL('http://x/?' + new URLSearchParams({ failed: 'source+/tank/a+b & c' })).searchParams.get('failed'), 'source+/tank/a+b & c')
})

test('Raspberry Pi: Modell, Takt und Bremsverlauf nur, wenn gemeldet', () => {
  const show = (pi, lang) => { net.data = { '/system/pi': { pi: true, throttled: false, ...pi } }; return html(PiCard, {}, lang) }
  const german = show({ model: 'Raspberry Pi 5 Model B Rev 1.0', frequencyMHz: 1500, throttleHistory: true })
  assert.match(german, /data-pi-model[^>]*>[^<]*Raspberry Pi 5 Model B/)
  assert.match(german, /Volle Leistung · aktuell 1\.500 MHz/)
  assert.match(german, /seit dem letzten Start mindestens einmal gebremst/)
  assert.match(show({ frequencyMHz: 1500 }, 'en'), /Full speed · currently 1,500 MHz/)
  const plain = show({})
  assert.doesNotMatch(plain, /data-pi-model|MHz|mindestens einmal gebremst|undefined|NaN/)
  assert.doesNotMatch(show({ throttleHistory: false }), /mindestens einmal gebremst/)
})

test('Prüfung nach dem Update: Stand je Bereich, Hinweis nur bei Auffälligem', () => {
  const items = ['database', 'storage', 'docker', 'pi', 'web'].map((id, i) => ({ id, state: ['ok', 'warning', 'unknown', 'ok', 'ok'][i] }))
  const check = { version: '0.77.0', at: 1766800000, items }
  const german = html(PostCheck, { check, current: '0.77.0' })
  for (const word of ['Prüfung nach dem Update', 'Version 0.77.0', 'Datenbank', 'Speicher', 'Docker', 'Raspberry Pi', 'Weboberfläche', 'In Ordnung', 'Auffällig', 'Nicht geprüft', 'Diagnose öffnen']) assert.ok(german.includes(word), word)
  assert.doesNotMatch(german, /anderen Version/)
  const english = html(PostCheck, { check, current: '0.78.0' }, 'en')
  for (const word of ['Check after the update', 'Database', 'Storage', 'Web interface', 'Attention', 'Not checked', 'Open diagnostics', 'different version']) assert.ok(english.includes(word), word)
  const fine = html(PostCheck, { check: { ...check, items: items.map((x) => ({ ...x, state: x.id === 'pi' ? 'unknown' : 'ok' })) }, current: '0.77.0' })
  assert.doesNotMatch(fine, /Diagnose öffnen|Auffällig/)
  assert.match(html(PostCheck, { check: { ...check, items: [{ id: 'neu', state: 'komisch' }] }, current: '0.77.0' }), /neu.*Nicht geprüft/)
})

test('Updateprüfung nennt Ursachen ohne Rohdaten und erklärt Sperren in beiden Sprachen', () => {
  function show(reasons, lang = 'de', state = 'warning', id = 'storage') {
    const check = { version: '0.77.0', at: 1766800000, items: [{ id, state, reasons }] }
    return html(PostCheck, { check, current: check.version }, lang)
  }
  const both = show(['system_disk', 'drive_lock', 'zfs_module'])
  assert.match(both, /Systemplatte.*gesperrt.*ZFS-Kernelmodul/)
  assert.match(show(['system_disk', 'drive_lock', 'zfs_module'], 'en'), /system disk.*blocked.*ZFS kernel module/i)
  assert.match(show(['zfs_missing']), /ZFS ist nicht installiert/)
  assert.doesNotMatch(show(['zfs_missing']), /gesperrt/)
  assert.match(show(['pool'], 'en'), /ZFS pool/)
  const swap = show(['swap_status', 'drive_lock'])
  assert.match(swap, /Auslagerungsspeicher.*gesperrt/)
  assert.doesNotMatch(swap, /Systemplatte/)
  assert.match(show(['no_disks'], 'de', 'unknown'), /Keine Laufwerke/)
  assert.match(show(['power'], 'de', 'warning', 'pi'), /Netzteil/)
  assert.doesNotMatch(show(['zfs_missing'], 'de', 'ok'), /ZFS/)
  assert.doesNotMatch(show(['private-error', 'toString', '__proto__']), /private-error|toString|__proto__|ZFS|gesperrt/)
  assert.doesNotMatch(show(undefined), /ZFS|gesperrt/)
})

test('Speichertrend: Zahlen, wenn vorhanden, und nie die Behauptung eines Lecks', () => {
  const growth = { since: 1766800000, fromBytes: 200e6, toBytes: 900e6 }
  const german = html(GrowthNote, { growth: { ...growth, samples: 1440, bytesPerHour: 25e6, peakBytes: 950e6 } })
  assert.match(german, /Im Schnitt etwa 25 MB mehr pro Stunde · Höchstwert 950 MB · 1\.440 Messwerte/)
  assert.match(german, /kein Beweis für einen Fehler/)
  const english = html(GrowthNote, { growth: { ...growth, samples: 1440, bytesPerHour: 25e6, peakBytes: 950e6 } }, 'en')
  assert.match(english, /About 25 MB more per hour on average · Peak 950 MB · 1,440 readings/)
  assert.match(english, /not proof of a fault/)
  for (const text of [german, english]) assert.doesNotMatch(text, /leck|leak/i)
  assert.doesNotMatch(html(GrowthNote, { growth }), /pro Stunde|Höchstwert|Messwerte|NaN|undefined/)
})

test('Nur Verzeichnisse, vorhandene Teildateien und unsichere Kontenzuordnung', () => {
  const r = { files: 0, bytes: 0, permissionDirs: 2, free: 5000, verified: true, missing: 0, conflicts: 0, spaceOK: true }
  const show = (patch, lang) => html(Result, { rescue: { ...r, ...patch }, name: String, saved: false, rights: true }, lang)
  assert.ok(rescue.recoverable(r))
  assert.ok(rescue.complete(r))
  assert.equal(rescue.complete({ ...r, identityIssue: 'changed' }), false)
  assert.match(show({}), />Ordner mit gesicherten Rechten<\/dt><dd[^>]*>2</)
  assert.doesNotMatch(show({}), /liegt schon|keine Dateien gefunden/)
  assert.match(show({ partialBytes: 1024 }), /Teildateien/)
  assert.match(show({ identityIssue: 'changed' }), /Zuordnung.*geändert/)
  assert.match(show({ identityIssue: 'unknown' }, 'en'), /cannot be identified/)
  assert.match(show({ identityIssue: 'legacy' }, 'en'), /older catalog/)
  assert.doesNotMatch(show({ identityIssue: 'changed' }), /Alle Dateien dieses Datenstands/)
})

test('Rettungsbericht nennt abweichende Rechte und bietet zu jedem Befund die Einträge an', () => {
  const r = { token: 't', files: 3, bytes: 9, free: 5000, seconds: 1, verified: true, missing: 0, conflicts: 0, spaceOK: true }
  const show = (patch, lang) => html(Result, { rescue: { ...r, ...patch }, name: String, saved: false, rights: true }, lang)
  assert.doesNotMatch(show({}), /Abweichende Rechte|Betroffene Einträge/)
  const differs = show({ permissionDifferences: 4 })
  assert.match(differs, /Abweichende Rechte<\/dt><dd[^>]*>4</)
  assert.match(differs, /weichen die Rechte ab oder lassen sich nicht prüfen\. oraOS lässt sie unverändert/)
  assert.match(show({ permissionDifferences: 4 }, 'en'), /Different permissions<\/dt><dd[^>]*>4<.*oraOS leaves them unchanged/s)
  // Abweichende Rechte ändern nichts daran, dass alle Dateien da sind.
  assert.ok(rescue.complete({ ...r, permissionDifferences: 4 }))
  for (const patch of [{ permissionDifferences: 1 }, { damaged: 1 }, { missing: 1 }, { conflicts: 1 }]) {
    assert.match(show(patch), /Betroffene Einträge anzeigen/, JSON.stringify(patch))
    assert.match(show(patch, 'en'), /Show affected items/, JSON.stringify(patch))
  }
})

test('Jede Art von Befund hat einen eigenen Namen in beiden Sprachen', () => {
  const kinds = ['missing', 'conflict', 'damaged', 'permissions']
  assert.deepEqual(kinds.map((k) => rescue.finding(k, DE)), [{ tone: 'crit', text: 'Fehlt' }, { tone: 'warn', text: 'Konflikt' }, { tone: 'warn', text: 'Beschädigt' }, { tone: 'warn', text: 'Rechte' }])
  assert.deepEqual(kinds.map((k) => rescue.finding(k, EN).text), ['Missing', 'Conflict', 'Damaged', 'Permissions'])
})
