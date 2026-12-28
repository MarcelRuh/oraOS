// Notfallassistent, Notfallbericht und Ampel: alles, was sich ohne Oberfläche
// aus dem Verzeichnis der Datenwege (/file-sync/catalog) ableiten lässt.
import type { S } from '../api/client'

type T = (de: string, en: string) => string
type Inventory = S['SyncInventory']
export type Route = Inventory['routes'][number]
export type Rescue = S['SyncRescue']
export type Session = NonNullable<Inventory['sessions']>[number]
export type Strategy = 'both' | 'first'

/* ---------------------------------------------------------------- Assistent */

export type PlanGroup = { revision: string; name: string; source: string; routes: Route[]; online: Route[]; offline: Route[] }

/** Pläne mit Katalog; alle Ziele eines Plans gehören zusammen. Angehaltene Pläne lehnt der Server ab. */
export function planGroups(routes: Route[]): PlanGroup[] {
  const groups = new Map<string, PlanGroup>()
  for (const r of routes) {
    if (!r.revision || !r.catalog || r.held) continue
    const g = groups.get(r.revision) ?? { revision: r.revision, name: r.plan || r.source, source: r.source, routes: [], online: [], offline: [] }
    g.routes.push(r)
    ;(r.online ? g.online : g.offline).push(r)
    groups.set(r.revision, g)
  }
  return [...groups.values()]
}

/** Prüfsumme aus dem Bericht: leer = keine, undefined = ungültig. */
export function sha256(input: string): string | undefined {
  const hash = input.replace(/\s/g, '').toLowerCase()
  return hash === '' || /^[0-9a-f]{64}$/.test(hash) ? hash : undefined
}

/** Zeitpunkt aus datetime-local in Unix-Sekunden: 0 = keiner, undefined = ungültig oder in der Zukunft. */
export function pointInTime(input: string, now = Date.now()): number | undefined {
  if (!input) return 0
  const ms = new Date(input).getTime()
  return ms > 0 && ms <= now ? Math.floor(ms / 1000) : undefined
}

/** Liegt der Zielordner in einem der Originalordner, ist er kein getrenntes Ziel. */
export const insideOf = (folder: string, originals: string[]): boolean =>
  originals.some(o => o.startsWith('/') && (folder + '/').startsWith(o.replace(/\/+$/, '') + '/'))

export type Choice = { revision: string; folder: string; strategy: Strategy; at?: number; disks?: string[]; portableHash?: string; priority?: string[]; reuse?: boolean; restorePermissions?: boolean }

export const inspectBody = (c: Choice): S['SyncRecovery'] => ({
  mode: 'inspect', revision: c.revision, folder: c.folder, path: '.', prefix: '.', stamp: 0, digest: '', target: '', confirm: false,
  strategy: c.disks ? c.strategy : 'both',
  ...(c.disks ? { disks: c.disks, ...(c.portableHash ? { portableHash: c.portableHash } : {}) } : c.at ? { at: c.at } : {}),
  ...(c.priority?.length ? { priority: c.priority } : {}),
  // Beides nur auf ausdrücklichen Wunsch und nur mit bestätigtem Katalog.
  ...(c.reuse && c.disks && c.portableHash ? { reuse: true } : {}),
  ...(c.restorePermissions && (!c.disks || c.portableHash) ? { restorePermissions: true } : {}),
})
/** Gerettet wird genau das, was geprüft wurde. */
/** Von oraOS angelegter Rettungsordner; nur solche nimmt der Server wieder auf. */
export const reusable = (folder: string): boolean => /(^|\/)Recovered-[A-Z2-7]{12}\/*$/.test(folder)

export const salvageBody = (checked: S['SyncRecovery'], token: string): S['SyncRecovery'] => ({ ...checked, mode: 'salvage', confirm: true, token })

/** Nur ein gegen den Katalog bestätigter Datenstand ohne Lücken gilt als vollständig. */
export const complete = (r: Rescue): boolean => r.verified && !r.identityIssue && recoverable(r) && !r.missing && !r.conflicts
/** Auch wenn nichts mehr zu kopieren ist, schließt der letzte Lauf eine begonnene Rettung ab. */
export const recoverable = (r: Rescue): boolean => r.files > 0 || (r.already ?? 0) > 0 || (r.permissionDirs ?? 0) > 0

export const MAX_PRIORITY = 16
/** Übliche Ordnernamen in beiden Sprachen. Was es in der Sicherung nicht gibt, ändert nichts. */
export const IMPORTANT = { documents: ['Dokumente', 'Documents'], photos: ['Fotos', 'Bilder', 'Photos', 'Pictures'] }

/** Zuerst zu rettende Ordner, einer pro Zeile, relativ zum gesicherten Ordner. */
export function priorityFolders(input: string): { folders: string[]; bad?: string; many?: boolean } {
  const folders = [...new Set(input.split('\n').map(line => line.trim().replace(/^\.\//, '').replace(/([^/])\/+$/, '$1')).filter(Boolean))]
  const bad = folders.find(d => d.includes('\\') || d.includes('\0') || new TextEncoder().encode(d).length > 512 || d.split('/').some(part => !part || part === '.' || part === '..'))
  return { folders, ...(bad !== undefined ? { bad } : {}), ...(folders.length > MAX_PRIORITY ? { many: true } : {}) }
}
/** Ergänzt Vorschläge am Ende und lässt eigene Zeilen unverändert. */
export function addFolders(input: string, names: string[]): string {
  const known = priorityFolders(input).folders
  const next = names.filter(name => !known.includes(name))
  return next.length ? [input.replace(/\s+$/, ''), ...next].filter(Boolean).join('\n') : input
}

/* ------------------------------------------------------ Begonnene Rettungen */

export type SessionState = 'complete' | 'ready' | 'plan' | 'offline'
/** Fortsetzen geht nur mit demselben Plan und mindestens einer erreichbaren Quelle. */
export function sessionState(s: Session, inventory: Inventory): SessionState {
  if (s.complete) return 'complete'
  if (s.request.disks?.length) {
    if (s.request.revision !== inventory.activeRevision) return 'plan'
    return inventory.rescue?.length ? 'ready' : 'offline'
  }
  const group = planGroups(inventory.routes).find(g => g.revision === s.request.revision)
  return !group ? 'plan' : group.online.length ? 'ready' : 'offline'
}
/** Ursprünglicher Auftrag mit unverändertem Ziel; weitere Platten nur hinten und nur bei der Rettung ohne Plan. */
export function resumeBody(s: Session, extra: string[] = []): S['SyncRecovery'] {
  const body: S['SyncRecovery'] = { ...s.request, mode: 'inspect', confirm: false, resume: s.id }
  delete body.token
  // Bei erneutem Abbruch bleibt die Wahl des vorhandenen Ordners an die Sitzung gebunden.
  const disks = s.request.disks
  if (disks?.length) body.disks = [...disks, ...extra.filter(id => !disks.includes(id))]
  return body
}
export const rescueLog = (id: string): string => '/api/v1/file-sync/rescue-log?' + new URLSearchParams({ id })

export function duration(seconds: number, t: T): string {
  if (!(seconds > 0)) return t('unbekannt', 'unknown')
  const minutes = Math.ceil(seconds / 60)
  if (minutes < 60) return t(`etwa ${minutes} Min.`, `about ${minutes} min`)
  return t(`etwa ${Math.floor(minutes / 60)} Std. ${minutes % 60} Min.`, `about ${Math.floor(minutes / 60)} h ${minutes % 60} min`)
}

/* ------------------------------------------------------------------ Probleme */

export type RouteProblem = 'failed' | 'held' | 'missing' | 'overdue' | 'pending' | 'unproven'
export function routeProblems(r: Route): RouteProblem[] {
  return [
    r.held ? 'held' : r.failed && 'failed',
    r.missing && !r.online && 'missing',
    r.overdue && 'overdue',
    !r.success && 'pending',
    !!r.success && !!r.catalog && !r.verified && 'unproven',
  ].filter((p): p is RouteProblem => !!p)
}

const problemText = (p: RouteProblem, t: T): string => ({
  failed: t('Letzter Auftrag fehlgeschlagen', 'Last job failed'),
  held: t('Automatik angehalten', 'Automation paused'),
  missing: t('Platte fehlt seit längerem', 'Drive has been missing for a while'),
  overdue: t('Abgleich überfällig', 'Sync overdue'),
  pending: t('Noch kein erfolgreicher Abgleich', 'No successful sync yet'),
  unproven: t('Zielkopie noch nicht geprüft', 'Target copy not verified yet'),
}[p])

/** Name und Gewicht eines Eintrags im Rettungsbericht. */
export const finding = (kind: S['RescuePage']['rows'][number]['kind'], t: T): { tone: 'crit' | 'warn'; text: string } => ({
  missing: { tone: 'crit' as const, text: t('Fehlt', 'Missing') },
  conflict: { tone: 'warn' as const, text: t('Konflikt', 'Conflict') },
  damaged: { tone: 'warn' as const, text: t('Beschädigt', 'Damaged') },
  permissions: { tone: 'warn' as const, text: t('Rechte', 'Permissions') },
}[kind])

/* --------------------------------------------------------------------- Ampel */

export type Quota = {
  state: 'none' | 'unscanned' | 'running' | 'partial' | 'ready' | 'error'
  files: number
  short: number
  unprotected: number
  unknown: number
  percent?: number
  stale?: boolean
}
export type Light = { tone: 'crit' | 'warn' | 'ok' | 'neutral'; text: string; action: string; more: number }

/** Dringendstes zuerst. Grün gibt es nur, wenn alle Angaben vorliegen und nichts offen ist. */
export function trafficLight(quota: Quota | undefined, routes: Route[] | undefined, t: T): Light {
  if (!quota?.state || !Array.isArray(routes))
    return { tone: 'neutral', text: t('Der Stand ist gerade nicht vollständig bekannt.', 'The status is not fully known right now.'), action: t('Datenwege öffnen und aktualisieren.', 'Open data routes and refresh.'), more: 0 }
  const found: Omit<Light, 'more'>[] = []
  const add = (tone: Light['tone'], text: string, action: string) => found.push({ tone, text, action })
  const having = (p: RouteProblem) => routes.filter(r => routeProblems(r).includes(p))
  const count = (n: number) => n.toLocaleString(t('de-DE', 'en-GB'))
  const away = routes.find(r => r.kind === 'disk' && !r.online)

  for (const r of having('failed'))
    add('crit', t(`Der letzte Auftrag von „${r.plan}“ ist fehlgeschlagen.`, `The last job of “${r.plan}” failed.`), t('Verlauf unter Synchronisation prüfen und den Abgleich neu starten.', 'Check the history under Sync and run it again.'))
  if (quota.state === 'ready' && quota.unprotected > 0)
    add('crit', t(`${count(quota.unprotected)} Dateien haben keine unabhängige Kopie.`, `${count(quota.unprotected)} files have no independent copy.`),
      away ? t(`Platte „${away.name}“ anschließen und abgleichen.`, `Connect drive “${away.name}” and run a sync.`) : t('Abgleich starten oder ein unabhängiges Ziel ergänzen.', 'Run a sync or add an independent target.'))
  if (quota.state === 'none')
    add('warn', t('Für deine Dateien gibt es keinen Sicherungsplan.', 'Your files have no backup plan.'), t('Synchronisationsplan mit einer externen Platte anlegen.', 'Create a sync plan with an external drive.'))
  for (const r of having('held'))
    add('warn', t(`Die Automatik von „${r.plan}“ ist angehalten.`, `Automation of “${r.plan}” is paused.`), t('Plan unter Synchronisation prüfen und neu speichern.', 'Check the plan under Sync and save it again.'))
  for (const r of having('missing'))
    add('warn', t(`Platte „${r.name}“ fehlt seit längerem.`, `Drive “${r.name}” has been missing for a while.`), t('Platte anschließen und abgleichen.', 'Connect the drive and run a sync.'))
  for (const r of having('overdue').filter(r => !routeProblems(r).includes('missing')))
    add('warn', t(`Der Abgleich von „${r.plan}“ ist überfällig.`, `Sync of “${r.plan}” is overdue.`), r.online ? t('Abgleich jetzt starten.', 'Run the sync now.') : t(`Ziel „${r.name}“ verbinden und abgleichen.`, `Connect target “${r.name}” and run a sync.`))
  for (const r of having('pending'))
    add('warn', t(`„${r.plan}“ wurde noch nie vollständig abgeglichen.`, `“${r.plan}” has never completed a sync.`), t('Ersten Abgleich starten.', 'Run the first sync.'))
  if (quota.state === 'ready') {
    if (quota.short > 0)
      add('warn', t(`${count(quota.short)} Dateien haben zu wenige unabhängige Kopien.`, `${count(quota.short)} files have too few independent copies.`),
        away ? t(`Platte „${away.name}“ anschließen und abgleichen.`, `Connect drive “${away.name}” and run a sync.`) : t('Ein weiteres unabhängiges Ziel ergänzen.', 'Add another independent target.'))
    if (quota.unknown > 0)
      add('warn', t(`Bei ${count(quota.unknown)} Dateien ist der Schutz unklar.`, `Protection of ${count(quota.unknown)} files is unclear.`), t('Zielkopien im Synchronisationsplan prüfen lassen.', 'Verify the target copies in the sync plan.'))
    if (quota.stale)
      add('warn', t('Die Dateiliste ist veraltet.', 'The file list is outdated.'), t('Abgleich starten, um neue Dateien zu erfassen.', 'Run a sync to include new files.'))
    if (!quota.files || quota.percent === undefined)
      add('neutral', t('Der Plan enthält noch keine Dateien.', 'The plan contains no files yet.'), t('Quelle im Synchronisationsplan prüfen.', 'Check the source in the sync plan.'))
  }
  if (quota.state === 'error' || quota.state === 'partial')
    add('warn', t('Der Schutz ließ sich nicht vollständig zählen.', 'Protection could not be counted completely.'), t('Meldungen unter Synchronisation prüfen.', 'Check the messages under Sync.'))
  if (quota.state === 'unscanned')
    add('warn', t('Der Schutz ist noch unbekannt.', 'Protection is not known yet.'), t('Ersten Abgleich starten.', 'Run the first sync.'))
  if (quota.state === 'running')
    add('neutral', t('Dateien werden gerade gezählt.', 'Files are being counted.'), t('Kurz warten.', 'Wait a moment.'))

  const rank = { crit: 0, warn: 1, neutral: 2, ok: 3 }
  const first = found.sort((a, b) => rank[a.tone] - rank[b.tone])[0]
  if (first) return { ...first, more: found.length - 1 }
  return { tone: 'ok', text: t('Alle erfassten Dateien sind ausreichend gesichert.', 'All indexed files have enough backups.'), action: t('Nichts zu tun. Notfallbericht gelegentlich neu speichern.', 'Nothing to do. Save a new emergency report from time to time.'), more: 0 }
}

/* ------------------------------------------------------------ Notfallbericht */

/** Namen kommen aus dem Dateisystem: Zeilenumbrüche, Steuer- und Richtungszeichen dürfen keine Zeilen vortäuschen. */
const plain = (text: string) => text.replace(/[\p{Cc}\p{Cf}\p{Zl}\p{Zp}]/gu, '\uFFFD')

/** Reiner Text, damit der Bericht ohne oraOS lesbar und druckbar bleibt. Entsteht nur im Browser. */
export function reportText(inventory: Inventory, t: T, now = new Date()): string {
  const locale = t('de-DE', 'en-GB')
  const when = (ts?: number) => ts ? new Date(ts * 1000).toLocaleString(locale) : t('nie', 'never')
  const number = (n: number) => n.toLocaleString(locale)
  const kinds: Record<string, string> = { disk: t('externe Platte', 'external drive'), nas: 'NAS', folder: t('lokaler Ordner', 'local folder') }
  const modes: Record<string, string> = { copy: t('Kopieren', 'Copy'), mirror: t('Spiegeln', 'Mirror'), both: t('Beide Richtungen', 'Both ways') }
  const lines = [
    t('oraOS-NOTFALLBERICHT', 'oraOS EMERGENCY REPORT'),
    '======================',
    t('VERTRAULICH: Enthält Ordner- und Plattennamen. Getrennt von Server und Platten aufbewahren, zum Beispiel ausgedruckt.', 'CONFIDENTIAL: Contains folder and drive names. Keep it apart from server and drives, for example printed.'),
    `${t('Erstellt', 'Created')}: ${now.toLocaleString(locale)}`,
    t('Der Bericht zeigt den Stand zu diesem Zeitpunkt und beweist keine vollständige Sicherung.', 'This report shows the state at that time. It does not prove a complete backup.'),
    '',
    t('DATENWEGE', 'DATA ROUTES'),
    '---------',
  ]
  if (!inventory.routes.length) lines.push(t('Keine Ziele eingerichtet.', 'No targets configured.'), '')
  inventory.routes.forEach((r, i) => {
    const problems = routeProblems(r).map(p => problemText(p, t))
    lines.push(
      `${i + 1}. ${plain(r.plan || r.source)}`,
      `   ${t('Quelle', 'Source')}: ${plain(r.source)}`,
      `   ${t('Ziel', 'Target')}: ${plain(r.name)} (${kinds[r.kind] ?? t('extern', 'external')}, ${r.online ? t('verbunden', 'connected') : t('nicht verbunden', 'not connected')})`,
      `   ${t('Kennung', 'ID')}: ${plain(r.target)}`,
      ...(r.mode ? [`   ${t('Verfahren', 'Method')}: ${modes[r.mode] ?? r.mode}`] : []),
      `   ${t('Letzter erfolgreicher Abgleich', 'Last successful sync')}: ${when(r.success)}`,
      `   ${t('Zielkopie zuletzt geprüft', 'Target copy last verified')}: ${when(r.verified)}`,
      `   ${t('Katalogstand', 'Catalog state')}: ${r.catalog && r.stamp ? `${when(r.stamp)}, ${number(r.files)} ${t('Dateien', 'files')}, ${number(r.bytes)} Byte` : t('kein Katalog', 'no catalog')}`,
      `   ${t('Letzte Probewiederherstellung', 'Last test restore')}: ${r.drillAt ? `${when(r.drillAt)}, ${number(r.drillFiles ?? 0)} ${r.files && (r.drillFiles ?? 0) >= r.files ? t('Dateien', 'files') : t('Dateien (Stichprobe)', 'files (sample)')}` : t('keine', 'none')}`,
      `   ${t('SHA-256 des Katalogs auf der Platte', 'SHA-256 of the catalog on the drive')}: ${r.portableHash ? plain(r.portableHash) : t('nicht vorhanden', 'not available')}`,
      `   ${t('Probleme', 'Problems')}: ${problems.join('; ') || t('keine bekannt', 'none known')}`,
      '',
    )
  })
  if (inventory.rescue?.length) lines.push(
    t('EINGEHÄNGTE PLATTEN MIT SICHERUNGSORDNER', 'MOUNTED DRIVES WITH A BACKUP FOLDER'),
    '----------------------------------------',
    ...inventory.rescue.map(d => `- ${plain(d.name)} (${plain(d.id)})`), '')
  lines.push(
    t('ANLEITUNG FÜR DEN NOTFALL', 'WHAT TO DO IN AN EMERGENCY'),
    '-------------------------',
    ...[
      t('Ruhe bewahren. Auf die Originale und Sicherungsplatten nichts schreiben und keine Platte formatieren.', 'Stay calm. Do not write to the originals or backup drives and do not format any drive.'),
      t('Vorhandene Sicherungsplatten anschließen und einhängen. Für die Rettung ein getrenntes Ziel mit genügend Platz bereithalten.', 'Connect and mount the backup drives. Have a separate destination with enough space ready.'),
      t('In oraOS „Sicherung“, „Wiederherstellen“, dann „Datenwege“ öffnen und den Notfallassistenten starten.', 'In oraOS open “Backup”, “Restore”, then “Data routes”, and start the emergency assistant.'),
      t('Gibt es den Plan noch, den Plan wählen. Sonst „Platten ohne Plan“ wählen und die neueste Platte nach oben stellen.', 'If the plan still exists, choose it. Otherwise choose “Drives without a plan” and put the most recent drive first.'),
      t('Bei Platten ohne Plan die SHA-256 aus diesem Bericht eingeben. Nur dann ist der Katalog auf der Platte bestätigt.', 'For drives without a plan, enter the SHA-256 from this report. Only then is the catalog on the drive confirmed.'),
      t('Wurde eine Rettung durch eine Neuinstallation unterbrochen: mit dieser SHA-256 im Schritt „Ziel“ den vorhandenen Ordner „Recovered-…“ wählen.', 'If a reinstallation interrupted a recovery: with this SHA-256, choose the existing “Recovered-…” folder in the “Destination” step.'),
      t('Fehlende Dateien und Konflikte ansehen. Erst danach die Rettung bestätigen.', 'Review missing files and conflicts. Confirm the recovery only after that.'),
      t('Gerettete Dateien stichprobenartig öffnen, bevor Platten weiterverwendet werden.', 'Open some of the recovered files before you reuse any drive.'),
    ].map((step, i) => `${i + 1}. ${step}`),
    '')
  return lines.join('\r\n')
}
