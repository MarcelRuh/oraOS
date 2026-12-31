// Typen und Regeln der LXC-Container. Reine Logik ohne React, damit sie sich einzeln testen lässt.

export type T = (de: string, en: string) => string

export type Container = {
  name: string
  template: string
  running: boolean
  state: string
  cpu: number
  ram: number
  // cpu und ram sind immer Zahlen. Ob sie wirklich gemessen sind, sagen erst diese Angaben.
  cpuPending?: boolean
  cpuUnavailable?: boolean
  ramUnavailable?: boolean
  cores: number
  memory: number
  disk: number
  pool: string
  network: string
  ip: string
  address: string
  auto: boolean
  daily: boolean
  snapshots: string[]
}
export type Template = { id: string; label: string }
// Heimnetz einer Netzwerkkarte, in dem Container eine eigene feste Adresse bekommen. network = „lan:<Karte>“.
export type Lan = { network: string; host: string; prefix: number; gateway?: string }
export type Backup = { id: string; name: string; created: string; size: number }
// Einzelfestplatte, wenn sie gerade angeschlossen ist. Ihre id steht dann auch in pools.
export type SingleDisk = { id: string; name: string; freeBytes: number }
export type LxcList = {
  available: boolean
  reason?: string
  busy: boolean
  pools: string[]
  singleDisk?: SingleDisk
  bridges: string[]
  lans: Lan[]
  templates: Template[]
  containers: Container[]
  backups: Backup[]
  error?: string
}
export type Action =
  | 'create' | 'edit' | 'start' | 'stop' | 'force' | 'restart' | 'delete' | 'backup'
  | 'snapshot' | 'rollback' | 'delete-snapshot' | 'clone' | 'publish' | 'delete-template' | 'restore' | 'delete-backup'
export type Body = {
  action: Action
  name: string
  target?: string
  template?: string
  pool?: string
  cores?: number
  memory?: number
  disk?: number
  network?: string
  ip?: string
  auto?: boolean
  daily?: boolean
}
export type Preview = { confirm: string; warning: string }

// Go liefert leere Listen teils als null.
export function normalize(list: LxcList): LxcList {
  return {
    ...list,
    pools: list.pools ?? [],
    bridges: list.bridges ?? [],
    lans: list.lans ?? [],
    templates: list.templates ?? [],
    containers: (list.containers ?? []).map(c => ({ ...c, snapshots: c.snapshots ?? [] })),
    backups: list.backups ?? [],
  }
}

// Nur gemessene Werte, sonst sähe ein fehlender Messpunkt wie echter Leerlauf aus.
export const measured = (c: Pick<Container, 'cpu' | 'ram' | 'cpuPending' | 'cpuUnavailable' | 'ramUnavailable'>) => ({
  cpu: c.cpuPending || c.cpuUnavailable ? undefined : c.cpu,
  ram: c.ramUnavailable ? undefined : c.ram,
})

export const LOCAL = 'local'
const SINGLE = 'single:'
export const isSingle = (pool: string) => pool.startsWith(SINGLE)
// Auf Systemplatte und Einzelfestplatte gibt es keine Größengrenze, nur ZFS-Pools begrenzen den Platz.
export const unlimited = (pool: string) => pool === LOCAL || isSingle(pool)
export const NAT = 'nat'
const LAN = 'lan:'
export const isLan = (network: string) => network.startsWith(LAN)
export const CUSTOM = 'custom-'
export const LIMITS = { cores: [1, 64], memory: [128, 131072], disk: [2, 2048] } as const

const NAME = /^[a-z][a-z0-9-]*[a-z0-9]$/

export function nameError(name: string, taken: string[], t: T): string {
  if (!name) return t('Bitte einen Namen eingeben.', 'Please enter a name.')
  if (name.length < 2 || name.length > 40) return t('Der Name braucht 2 bis 40 Zeichen.', 'The name needs 2 to 40 characters.')
  if (!NAME.test(name)) return t('Nur Kleinbuchstaben, Ziffern und Bindestriche. Am Anfang steht ein Buchstabe, am Ende kein Bindestrich.', 'Only lowercase letters, digits and hyphens. Start with a letter and do not end with a hyphen.')
  if (taken.includes(name)) return t('Dieser Name ist schon vergeben.', 'This name is already in use.')
  return ''
}

// Nur ganze Zahlen; „1e3“ oder „2.5“ gelten nicht.
function numberError(value: string, [min, max]: readonly [number, number], t: T): string {
  const n = Number(value)
  return /^\d+$/.test(value) && n >= min && n <= max ? '' : t(`Bitte eine ganze Zahl von ${min} bis ${max} eingeben.`, `Please enter a whole number from ${min} to ${max}.`)
}

// Vergeben ist eine Adresse, wenn ein anderer Container sie fest eingetragen hat oder gerade nutzt, egal in welchem Netz.
function takenError(ip: string, containers: Container[], t: T, name?: string): string {
  const other = containers.find(c => c.name !== name && (c.ip === ip || c.address === ip))
  return other ? t(`Diese Adresse nutzt schon ein anderer Container: ${other.name}.`, `Another container already uses this address: ${other.name}.`) : ''
}

// name ist der Container, der geändert wird. Seine eigene Adresse darf er behalten.
export function ipError(ip: string, containers: Container[], t: T, name?: string): string {
  if (!ip) return ''
  const last = /^10\.77\.70\.([1-9]\d{0,2})$/.exec(ip)?.[1]
  if (!last || Number(last) < 2 || Number(last) > 254) return t('Bitte eine Adresse von 10.77.70.2 bis 10.77.70.254 eingeben oder das Feld leer lassen.', 'Please enter an address from 10.77.70.2 to 10.77.70.254 or leave the field empty.')
  return takenError(ip, containers, t, name)
}

// IPv4 als Zahl, sonst null. Führende Nullen und Zusätze wie „/24“ gelten nicht.
function ipNumber(ip: string): number | null {
  const parts = ip.split('.')
  if (parts.length !== 4 || !parts.every(p => /^(0|[1-9]\d{0,2})$/.test(p) && Number(p) <= 255)) return null
  return parts.reduce((sum, p) => sum * 256 + Number(p), 0)
}
const ipText = (n: number) => [24, 16, 8, 0].map(shift => Math.floor(n / 2 ** shift) % 256).join('.')

// Erste und letzte Adresse für Geräte, also ohne Netz- und Broadcast-Adresse (die gibt es ab /31 nicht).
export function lanRange({ host, prefix }: Lan): { first: string; last: string } {
  const size = 2 ** (32 - prefix)
  const start = Math.floor((ipNumber(host) ?? 0) / size) * size
  const edge = prefix < 31 ? 1 : 0
  return { first: ipText(start + edge), last: ipText(start + size - 1 - edge) }
}

// Zwei Karten können im selben Heimnetz stecken, deshalb zählen alle Karten und alle anderen Container.
export function lanIpError(ip: string, lan: Lan, list: Pick<LxcList, 'lans' | 'containers'>, t: T, name?: string): string {
  if (!ip) return t('Bitte eine feste Adresse eingeben.', 'Please enter a fixed address.')
  const n = ipNumber(ip)
  if (n === null) return t('Bitte nur eine IPv4-Adresse eingeben, vier Zahlen mit Punkten und ohne Zusatz wie „/24“.', 'Please enter just an IPv4 address: four numbers with dots and nothing like “/24” after it.')
  const { first, last } = lanRange(lan)
  if (n < (ipNumber(first) ?? 0) || n > (ipNumber(last) ?? 0)) return t(`Die Adresse muss zwischen ${first} und ${last} liegen.`, `The address must be between ${first} and ${last}.`)
  if (list.lans.some(l => l.host === ip)) return t('Diese Adresse nutzt dieses Gerät selbst.', 'This device itself uses this address.')
  if (list.lans.some(l => l.gateway === ip)) return t('Diese Adresse nutzt der Router.', 'The router uses this address.')
  return takenError(ip, list.containers, t, name)
}

// Formularwerte bleiben Text, damit halbe Eingaben nicht umspringen.
export type Form = {
  name: string
  template: string
  cores: string
  memory: string
  pool: string
  disk: string
  network: string
  ip: string
  auto: boolean
  daily: boolean
}
export type FormErrors = Partial<Record<keyof Form, string>>

export function newForm(list: LxcList): Form {
  const template = list.templates.find(x => x.id === 'debian') ?? list.templates[0]
  return { name: '', template: template?.id ?? '', cores: '2', memory: '1024', pool: list.pools[0] ?? LOCAL, disk: '10', network: NAT, ip: '', auto: false, daily: false }
}

export function editForm(c: Container): Form {
  return { name: c.name, template: c.template, cores: String(c.cores), memory: String(c.memory), pool: c.pool, disk: String(c.disk), network: c.network, ip: c.ip, auto: c.auto, daily: c.daily }
}

// Eine Adresse gilt nur in ihrem Netz. Nur zurück im gespeicherten Netz steht wieder die gespeicherte da.
export const withNetwork = (form: Form, network: string, ct?: Container): Form => ({ ...form, network, ip: ct?.network === network ? ct.ip : '' })

// Mit ct wird geprüft, ob sich dieser Container so ändern lässt, sonst ein neuer.
export function formErrors(form: Form, list: LxcList, t: T, ct?: Container): FormErrors {
  const errors: FormErrors = {}
  const add = (key: keyof Form, text: string) => {
    if (text) errors[key] = text
  }
  if (!ct) {
    add('name', nameError(form.name, list.containers.map(c => c.name), t))
    if (!list.templates.some(x => x.id === form.template)) add('template', t('Bitte ein Betriebssystem auswählen.', 'Please choose an operating system.'))
    if (!list.pools.includes(form.pool)) add('pool', isSingle(form.pool) ? t('Die Einzelfestplatte ist nicht verfügbar. Schließe sie wieder an oder wähle einen anderen Speicherort.', 'The single drive is not available. Reconnect it or choose another storage location.') : t('Bitte einen Speicherort auswählen.', 'Please choose a storage location.'))
  }
  add('cores', numberError(form.cores, LIMITS.cores, t))
  add('memory', numberError(form.memory, LIMITS.memory, t))
  if (!unlimited(form.pool)) {
    add('disk', numberError(form.disk, LIMITS.disk, t))
    if (ct && !errors.disk && Number(form.disk) < ct.disk) add('disk', t(`Der Speicherplatz lässt sich nur vergrößern, mindestens ${ct.disk} GiB.`, `Disk space can only grow, at least ${ct.disk} GiB.`))
  }
  const lan = list.lans.find(l => l.network === form.network)
  if (form.network !== NAT && !lan && !list.bridges.includes(form.network)) add('network', t('Dieses Netzwerk gibt es nicht mehr. Bitte ein anderes auswählen.', 'This network no longer exists. Please choose another one.'))
  if (form.network === NAT) add('ip', ipError(form.ip, list.containers, t, ct?.name))
  if (lan) add('ip', lanIpError(form.ip, lan, list, t, ct?.name))
  return errors
}

export function formBody(form: Form, edit: boolean): Body {
  const body: Body = {
    action: edit ? 'edit' : 'create',
    name: form.name,
    cores: Number(form.cores),
    memory: Number(form.memory),
    disk: unlimited(form.pool) ? 0 : Number(form.disk),
    network: form.network,
    ip: form.network === NAT || isLan(form.network) ? form.ip : '',
    auto: form.auto,
    daily: form.daily,
  }
  return edit ? body : { ...body, template: form.template, pool: form.pool }
}

const KNOWN: Record<string, string> = { debian: 'Debian 13', ubuntu: 'Ubuntu 24.04', alpine: 'Alpine', fedora: 'Fedora' }
export const templateLabel = (id: string, templates: Template[]) =>
  templates.find(x => x.id === id)?.label || KNOWN[id] || (id.startsWith(CUSTOM) ? id.slice(CUSTOM.length) : id)

// Eine fehlende Einzelfestplatte heißt auch so, statt ihre Kennung zu zeigen.
export function poolLabel(pool: string, list: Pick<LxcList, 'singleDisk'>, t: T): string {
  if (pool === LOCAL) return t('Systemplatte', 'System disk')
  if (!isSingle(pool)) return pool
  const disk = list.singleDisk
  return disk?.id === pool ? t(`Einzelfestplatte „${disk.name}“`, `Single drive “${disk.name}”`) : t('Einzelfestplatte (nicht verfügbar)', 'Single drive (not available)')
}
export const poolMissing = (pool: string, list: Pick<LxcList, 'singleDisk'>) => isSingle(pool) && list.singleDisk?.id !== pool
export function networkLabel(network: string, t: T): string {
  if (network === NAT) return t('Privates Netz', 'Private network')
  if (isLan(network)) return t(`Heimnetz · feste IP (${network.slice(LAN.length)})`, `Home network · fixed IP (${network.slice(LAN.length)})`)
  return t(`Heimnetz über ${network}`, `Home network via ${network}`)
}

export type View = { label: string; tone: 'ok' | 'warn' | 'crit' | 'neutral'; moving: boolean }
export function stateView(c: Pick<Container, 'state' | 'running'>, t: T): View {
  switch (c.state.toLowerCase()) {
    case 'running': return { label: t('Läuft', 'Running'), tone: 'ok', moving: false }
    case 'stopped': return { label: t('Aus', 'Off'), tone: 'neutral', moving: false }
    case 'frozen': return { label: t('Angehalten', 'Paused'), tone: 'warn', moving: false }
    case 'error': return { label: t('Fehler', 'Error'), tone: 'crit', moving: false }
    case 'starting': return { label: t('Startet', 'Starting'), tone: 'warn', moving: true }
    case 'stopping': return { label: t('Fährt herunter', 'Shutting down'), tone: 'warn', moving: true }
    case 'freezing': case 'thawed': case 'aborting': return { label: t('Einen Moment', 'One moment'), tone: 'warn', moving: true }
    case '': return c.running ? { label: t('Läuft', 'Running'), tone: 'ok', moving: false } : { label: t('Aus', 'Off'), tone: 'neutral', moving: false }
    default: return { label: c.state, tone: 'warn', moving: false }
  }
}

// Vorschlag wie „stand-2026-12-23-1530“ in Ortszeit.
export function snapshotName(now: Date, t: T): string {
  const two = (n: number) => String(n).padStart(2, '0')
  return `${t('stand', 'state')}-${now.getFullYear()}-${two(now.getMonth() + 1)}-${two(now.getDate())}-${two(now.getHours())}${two(now.getMinutes())}`
}

// Freier Name aus einem Vorschlag: web, web-2, web-3 …
export function freeName(wish: string, taken: string[]): string {
  const base = wish.slice(0, 36).replace(/-+$/, '')
  if (!taken.includes(base)) return base
  let n = 2
  while (taken.includes(`${base}-${n}`)) n++
  return `${base}-${n}`
}

// Was gerade läuft, in ganzen Worten für Statuszeile und Ansage.
export function progressText(body: Body, t: T): string {
  const { action, name, target = '' } = body
  switch (action) {
    case 'create': return t(`Container „${name}“ wird erstellt …`, `Creating container “${name}” …`)
    case 'edit': return t(`Änderungen an „${name}“ werden gespeichert …`, `Saving changes to “${name}” …`)
    case 'start': return t(`„${name}“ startet …`, `Starting “${name}” …`)
    case 'stop': return t(`„${name}“ fährt herunter …`, `Shutting down “${name}” …`)
    case 'force': return t(`„${name}“ wird sofort ausgeschaltet …`, `Turning off “${name}” immediately …`)
    case 'restart': return t(`„${name}“ startet neu …`, `Restarting “${name}” …`)
    case 'delete': return t(`„${name}“ wird gelöscht …`, `Deleting “${name}” …`)
    case 'backup': return t(`„${name}“ wird gesichert …`, `Backing up “${name}” …`)
    case 'snapshot': return t(`Snapshot „${target}“ von „${name}“ wird erstellt …`, `Creating snapshot “${target}” of “${name}” …`)
    case 'rollback': return t(`„${name}“ wird auf „${target}“ zurückgesetzt …`, `Rolling “${name}” back to “${target}” …`)
    case 'delete-snapshot': return t(`Snapshot „${target}“ wird gelöscht …`, `Deleting snapshot “${target}” …`)
    case 'clone': return t(`„${name}“ wird als „${target}“ geklont …`, `Cloning “${name}” as “${target}” …`)
    case 'publish': return t(`Vorlage „${target}“ wird erstellt …`, `Creating template “${target}” …`)
    case 'delete-template': return t(`Vorlage „${name.slice(CUSTOM.length)}“ wird gelöscht …`, `Deleting template “${name.slice(CUSTOM.length)}” …`)
    case 'restore': return t(`Sicherung wird als „${target}“ wiederhergestellt …`, `Restoring the backup as “${target}” …`)
    case 'delete-backup': return t('Sicherung wird gelöscht …', 'Deleting the backup …')
  }
}

export function doneText(body: Body, t: T): string {
  const { action, name, target = '' } = body
  switch (action) {
    case 'create': return t(`Container „${name}“ ist erstellt und noch aus.`, `Container “${name}” has been created and is still off.`)
    case 'edit': return t(`Änderungen an „${name}“ sind gespeichert.`, `Changes to “${name}” have been saved.`)
    case 'start': return t(`„${name}“ läuft.`, `“${name}” is running.`)
    case 'stop': case 'force': return t(`„${name}“ ist aus.`, `“${name}” is off.`)
    case 'restart': return t(`„${name}“ wurde neu gestartet.`, `“${name}” has been restarted.`)
    case 'delete': return t(`„${name}“ ist gelöscht.`, `“${name}” has been deleted.`)
    case 'backup': return t(`„${name}“ ist gesichert.`, `“${name}” has been backed up.`)
    case 'snapshot': return t(`Snapshot „${target}“ ist erstellt.`, `Snapshot “${target}” has been created.`)
    case 'rollback': return t(`„${name}“ ist auf dem Stand von „${target}“.`, `“${name}” is back at “${target}”.`)
    case 'delete-snapshot': return t(`Snapshot „${target}“ ist gelöscht.`, `Snapshot “${target}” has been deleted.`)
    case 'clone': return t(`„${target}“ ist als Klon von „${name}“ erstellt.`, `“${target}” has been created as a clone of “${name}”.`)
    case 'publish': return t(`Vorlage „${target}“ ist erstellt.`, `Template “${target}” has been created.`)
    case 'delete-template': return t('Die Vorlage ist gelöscht.', 'The template has been deleted.')
    case 'restore': return t(`„${target}“ ist wiederhergestellt und noch aus.`, `“${target}” has been restored and is still off.`)
    case 'delete-backup': return t('Die Sicherung ist gelöscht.', 'The backup has been deleted.')
  }
}

// Was der Dienst abgelehnt hat. code „ip“ heißt: Es liegt an der festen Adresse.
export type Failure = { body: Body; owner: string | null; code: string; text: string }

// Meldung des Dienstes für das Adressfeld. Sie gilt, bis Netzwerk oder Adresse geändert sind. Dieselbe Adresse darf
// trotzdem noch einmal gespeichert werden, denn das andere Gerät kann inzwischen weg sein. Beim Bearbeiten zählt auch
// ein gescheiterter Start mit der gespeicherten Adresse.
export function ipRejected(form: Form, failure: Failure | null, ct?: Container): string {
  if (failure?.code !== 'ip') return ''
  const { action, name, network = ct?.network, ip = ct?.ip } = failure.body
  const mine = ct ? name === ct.name && (action === 'edit' || action === 'start' || action === 'restart') : action === 'create'
  return mine && form.network === network && form.ip === ip ? failure.text : ''
}

// Fehler gehören an die Karte des Containers, wenn es ihn schon gibt.
export const ownerOf = (body: Body): string | null =>
  body.action === 'create' || body.action === 'restore' || body.action === 'delete-template' || body.action === 'delete-backup' ? null : body.name
