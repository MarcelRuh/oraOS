// Typen und Regeln der LXC-Container. Reine Logik ohne React, damit sie sich einzeln testen lässt.

export type T = (de: string, en: string) => string

export type Container = {
  name: string
  template: string
  running: boolean
  state: string
  cpu: number
  ram: number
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
export type Backup = { id: string; name: string; created: string; size: number }
export type LxcList = {
  available: boolean
  reason?: string
  busy: boolean
  pools: string[]
  bridges: string[]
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
    templates: list.templates ?? [],
    containers: (list.containers ?? []).map(c => ({ ...c, snapshots: c.snapshots ?? [] })),
    backups: list.backups ?? [],
  }
}

export const LOCAL = 'local'
export const NAT = 'nat'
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

export function ipError(ip: string, used: string[], t: T): string {
  if (!ip) return ''
  const last = /^10\.77\.70\.([1-9]\d{0,2})$/.exec(ip)?.[1]
  if (!last || Number(last) < 2 || Number(last) > 254) return t('Bitte eine Adresse von 10.77.70.2 bis 10.77.70.254 eingeben oder das Feld leer lassen.', 'Please enter an address from 10.77.70.2 to 10.77.70.254 or leave the field empty.')
  return used.includes(ip) ? t('Diese Adresse nutzt schon ein anderer Container.', 'Another container already uses this address.') : ''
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

// Mit ct wird geprüft, ob sich dieser Container so ändern lässt, sonst ein neuer.
export function formErrors(form: Form, list: LxcList, t: T, ct?: Container): FormErrors {
  const errors: FormErrors = {}
  const add = (key: keyof Form, text: string) => {
    if (text) errors[key] = text
  }
  if (!ct) {
    add('name', nameError(form.name, list.containers.map(c => c.name), t))
    if (!list.templates.some(x => x.id === form.template)) add('template', t('Bitte ein Betriebssystem auswählen.', 'Please choose an operating system.'))
    if (!list.pools.includes(form.pool)) add('pool', t('Bitte einen Speicherort auswählen.', 'Please choose a storage location.'))
  }
  add('cores', numberError(form.cores, LIMITS.cores, t))
  add('memory', numberError(form.memory, LIMITS.memory, t))
  if (form.pool !== LOCAL) {
    add('disk', numberError(form.disk, LIMITS.disk, t))
    if (ct && !errors.disk && Number(form.disk) < ct.disk) add('disk', t(`Der Speicherplatz lässt sich nur vergrößern, mindestens ${ct.disk} GiB.`, `Disk space can only grow, at least ${ct.disk} GiB.`))
  }
  if (form.network !== NAT && !list.bridges.includes(form.network)) add('network', t('Dieses Netzwerk gibt es nicht mehr. Bitte ein anderes auswählen.', 'This network no longer exists. Please choose another one.'))
  if (form.network === NAT) add('ip', ipError(form.ip, list.containers.filter(c => c.name !== ct?.name && c.network === NAT).map(c => c.ip), t))
  return errors
}

export function formBody(form: Form, edit: boolean): Body {
  const body: Body = {
    action: edit ? 'edit' : 'create',
    name: form.name,
    cores: Number(form.cores),
    memory: Number(form.memory),
    disk: form.pool === LOCAL ? 0 : Number(form.disk),
    network: form.network,
    ip: form.network === NAT ? form.ip : '',
    auto: form.auto,
    daily: form.daily,
  }
  return edit ? body : { ...body, template: form.template, pool: form.pool }
}

const KNOWN: Record<string, string> = { debian: 'Debian 13', ubuntu: 'Ubuntu 24.04', alpine: 'Alpine', fedora: 'Fedora' }
export const templateLabel = (id: string, templates: Template[]) =>
  templates.find(x => x.id === id)?.label || KNOWN[id] || (id.startsWith(CUSTOM) ? id.slice(CUSTOM.length) : id)

export const poolLabel = (pool: string, t: T) => (pool === LOCAL ? t('Systemplatte', 'System disk') : pool)
export const networkLabel = (network: string, t: T) => (network === NAT ? t('Privates Netz', 'Private network') : network)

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

// Fehler gehören an die Karte des Containers, wenn es ihn schon gibt.
export const ownerOf = (body: Body): string | null =>
  body.action === 'create' || body.action === 'restore' || body.action === 'delete-template' || body.action === 'delete-backup' ? null : body.name
