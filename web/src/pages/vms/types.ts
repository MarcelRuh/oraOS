// Virtuelle Maschinen: Antworten der API (/api/v1/vms), Zustände und die Regeln
// für das Formular. Die Grenzen gelten wie im Dienst; geprüft wird dort erneut.
import { bytes } from '../../lib/format'
import type { Lang } from '../../lib/prefs'
import type { IconName } from '../../components/icons'
import type { components, operations } from '../../api/schema'

export type VmDraft = components['schemas']['VMConfig']
export type VmTemplate = NonNullable<VmDraft['template']>
// Grenzen: siehe apps/limitFields.tsx; fehlende Angaben heißen „keine“.
export type Vm = components['schemas']['VM'] & { cpuLimit?: number; cpuPriority?: string }
export type VmState = Vm['state']
export type VmList = operations['listVMs']['responses'][200]['content']['application/json']
export type VmPreview = operations['previewVM']['responses'][200]['content']['application/json']
export type VmEdit = components['schemas']['VMEdit']
export type VmSnapshot = components['schemas']['VMSnapshot']
export type VmSnapshots = operations['listVMSnapshots']['responses'][200]['content']['application/json']
export type VmAction = operations['controlVM']['requestBody']['content']['application/json']['action']
export type T = (de: string, en: string) => string

const MIN_MEMORY = 256
export const MAX_DISK = 2048
const GIB = 1024 ** 3
const ISO_ROOM = 8 // GiB, die eine Vorlage für die Kopie der ISO frei lässt
const RESERVE = 2 * GIB // bleibt auf dem Speicher der VM immer frei
const MAX_ISO = 16 * GIB
export const MAX_ORDER = 99
export const MAX_DELAY = 600 // Sekunden
const NAME = /^[\p{L}\p{N}][\p{L}\p{N} ._-]{0,39}$/u

type Tone = 'ok' | 'warn' | 'crit' | 'info' | 'neutral'

// Speicher einer VM: Systemplatte oder die Einzelfestplatte, die der Dienst gerade anbietet.
// Fehlt die Platte, bleibt die Angabe stehen und gilt als nicht verfügbar, nie als Systemplatte.
export const SYSTEM = 'system'
export type Storages = Pick<VmList, 'freeBytes' | 'singleDisk'>
export const storageOf = (value?: string) => value || SYSTEM
const diskOf = (l: Storages, storage: string) => (l.singleDisk?.id === storage ? l.singleDisk : undefined)

// freeOn ist undefined, wenn der Speicher nicht verfügbar ist.
export const freeOn = (l: Storages, storage: string) => (storage === SYSTEM ? l.freeBytes : diskOf(l, storage)?.freeBytes)

export function storageLabel(l: Storages, storage: string, t: T): string {
  if (storage === SYSTEM) return t('Systemplatte', 'System disk')
  const disk = diskOf(l, storage)
  return disk ? t(`Einzelfestplatte „${disk.name}“`, `Single drive “${disk.name}”`) : t('Einzelfestplatte (nicht verfügbar)', 'Single drive (not available)')
}

// onStorage passt in Sätze: „auf der Systemplatte“ oder „auf „Medien““.
export function onStorage(l: Storages, storage: string, t: T): string {
  if (storage === SYSTEM) return t('auf der Systemplatte', 'on the system disk')
  const disk = diskOf(l, storage)
  return disk ? t(`auf „${disk.name}“`, `on “${disk.name}”`) : t('auf der Einzelfestplatte', 'on the single drive')
}

export const storageError = (l: Storages, storage: string, t: T): string =>
  freeOn(l, storage) === undefined
    ? t('Die Einzelfestplatte ist nicht verfügbar. Schließe sie wieder an oder wähle einen anderen Speicher.', 'The single drive is not available. Reconnect it or choose another storage.')
    : ''

// vmOffline: Die Platte, auf der diese VM liegt, fehlt gerade. Umziehen lässt sie sich nicht.
export const vmOffline = (vm: Vm, l: Storages, t: T): string =>
  freeOn(l, storageOf(vm.storage)) === undefined
    ? t('Die Einzelfestplatte dieser VM ist nicht verfügbar. Schließe sie wieder an, um die VM zu nutzen.', 'The single drive of this VM is not available. Reconnect it to use the VM.')
    : ''

export function stateView(s: VmState, t: T): { label: string; tone: Tone } {
  switch (s) {
    case 'running':
      return { label: t('Läuft', 'Running'), tone: 'ok' }
    case 'starting':
      return { label: t('Startet …', 'Starting …'), tone: 'info' }
    case 'stopping':
      return { label: t('Fährt herunter …', 'Shutting down …'), tone: 'info' }
    case 'broken':
      return { label: t('Einstellungen unlesbar', 'Settings unreadable'), tone: 'crit' }
    case 'failed':
      return { label: t('Fehler', 'Failed'), tone: 'crit' }
    case 'stopped':
      return { label: t('Ausgeschaltet', 'Off'), tone: 'neutral' }
    default:
      return { label: t('Zustand unbekannt', 'State unknown'), tone: 'warn' }
  }
}

export const isOff = (s: VmState) => s === 'stopped' || s === 'failed'
export const inTransit = (s: VmState) => s === 'starting' || s === 'stopping'

// memory zeigt RAM in GiB, krumme und kleine Werte in MiB.
export function memory(mib: number, lang: Lang): string {
  const locale = lang === 'de' ? 'de-DE' : 'en-GB'
  if (mib >= 1024 && mib % 256 === 0) return `${(mib / 1024).toLocaleString(locale, { maximumFractionDigits: 2 })} GiB`
  return `${mib.toLocaleString(locale)} MiB`
}

export type Size = { cpus: number; memoryMiB: number; diskGiB: number }

// Vorlagen: Vorschlag und Untergrenze für die Ausstattung. Die Hardware dahinter
// legt der Dienst fest; „machine“ beschreibt sie nur.
export const TEMPLATES: Record<VmTemplate, { min: Size; suggest?: Size; machine: string }> = {
  custom: { min: { cpus: 1, memoryMiB: MIN_MEMORY, diskGiB: 1 }, machine: 'BIOS, VirtIO' },
  debian13: { min: { cpus: 1, memoryMiB: 512, diskGiB: 4 }, suggest: { cpus: 2, memoryMiB: 2048, diskGiB: 20 }, machine: 'BIOS, VirtIO' },
  ubuntu2604: { min: { cpus: 1, memoryMiB: 2048, diskGiB: 10 }, suggest: { cpus: 2, memoryMiB: 4096, diskGiB: 25 }, machine: 'BIOS, VirtIO' },
  almalinux10: { min: { cpus: 1, memoryMiB: 2048, diskGiB: 10 }, suggest: { cpus: 2, memoryMiB: 4096, diskGiB: 25 }, machine: 'BIOS, VirtIO' },
  windows11: { min: { cpus: 2, memoryMiB: 4096, diskGiB: 64 }, suggest: { cpus: 4, memoryMiB: 8192, diskGiB: 80 }, machine: 'UEFI, Secure Boot, TPM 2.0' },
}
export const TEMPLATE_ORDER: VmTemplate[] = ['custom', 'debian13', 'ubuntu2604', 'almalinux10', 'windows11']

// profileOf: VMs ohne oder mit unbekannter Vorlage gelten als benutzerdefiniert.
export const profileOf = (vm: Vm): VmTemplate => (vm.template && vm.template in TEMPLATES ? vm.template : 'custom')

const TEMPLATE_NAMES: Partial<Record<VmTemplate, string>> = { debian13: 'Debian 13', ubuntu2604: 'Ubuntu Server 26.04', almalinux10: 'AlmaLinux 10', windows11: 'Windows 11' }
export const templateName = (v: VmTemplate, t: T): string => TEMPLATE_NAMES[v] ?? t('Benutzerdefiniert', 'Custom')

// blocked nennt den Grund, wenn das Gerät oder der gewählte Speicher die Untergrenze der Vorlage nicht schafft.
export function blocked(v: VmTemplate, l: VmList, storage: string, t: T, lang: Lang): string {
  const { min } = TEMPLATES[v]
  if (v === 'custom') return ''
  if (l.maxCpus < min.cpus) return t(`Braucht mindestens ${min.cpus} CPU-Kerne, möglich: ${l.maxCpus}.`, `Needs at least ${min.cpus} CPU cores, available: ${l.maxCpus}.`)
  if (l.maxMemoryMiB < min.memoryMiB)
    return t(
      `Braucht mindestens ${memory(min.memoryMiB, lang)} RAM, möglich: ${memory(l.maxMemoryMiB, lang)}.`,
      `Needs at least ${memory(min.memoryMiB, lang)} of memory, available: ${memory(l.maxMemoryMiB, lang)}.`,
    )
  const free = freeOn(l, storage)
  if (free === undefined) return t('Der gewählte Speicher ist nicht verfügbar.', 'The chosen storage is not available.')
  if (needed(min.diskGiB, 0) > free) {
    const where = onStorage(l, storage, t)
    return t(
      `Braucht mindestens ${bytes(needed(min.diskGiB, 0), lang)} ${where}, frei: ${bytes(free, lang)}.`,
      `Needs at least ${bytes(needed(min.diskGiB, 0), lang)} ${where}, free: ${bytes(free, lang)}.`,
    )
  }
  return ''
}

// Settings und Form halten die Eingaben als Text, damit Felder beim Tippen leer
// sein dürfen. Settings gilt für Anlegen und Bearbeiten, Form nur für Anlegen.
export type SettingField = 'name' | keyof Size | 'startOrder' | 'startDelay'
export type Settings = Record<SettingField, string> & { autostart: boolean; lanInterface: string }
export type IsoSource = 'file' | 'auto' | 'auto:en' | 'link'
export type Form = Settings & { storage: string; iso: string; template: VmTemplate; source: IsoSource; link: string }
export type FormField = SettingField | 'storage' | 'iso' | 'lanInterface'
export type FormErrors = Partial<Record<FormField, string>>
const FIELD_ORDER: FormField[] = ['storage', 'name', 'iso', 'cpus', 'diskGiB', 'memoryMiB', 'lanInterface', 'startOrder', 'startDelay']
export const firstError = (e: FormErrors) => FIELD_ORDER.find((f) => e[f])

// suggestion ist der Vorschlag der Vorlage, begrenzt auf das, was Gerät und Speicher hergeben.
export function suggestion(v: VmTemplate, l: VmList, storage: string): Size {
  const { min, suggest } = TEMPLATES[v]
  const free = Math.floor(((freeOn(l, storage) ?? 0) - RESERVE) / GIB)
  const want = suggest ?? { cpus: 2, memoryMiB: 2048, diskGiB: 32 }
  return {
    cpus: Math.max(min.cpus, Math.min(want.cpus, l.maxCpus)),
    memoryMiB: Math.max(min.memoryMiB, Math.min(want.memoryMiB, l.maxMemoryMiB)),
    diskGiB: Math.max(min.diskGiB, Math.min(want.diskGiB, suggest ? free - ISO_ROOM : Math.floor(free / 2))),
  }
}

export function sizeFields(s: Size): Pick<Form, keyof Size> {
  return { cpus: String(s.cpus), memoryMiB: String(s.memoryMiB), diskGiB: String(s.diskGiB) }
}

// withStorage wechselt den Speicher. Eine selbst eingetragene Plattengröße bleibt stehen, der Vorschlag passt sich an.
export function withStorage(f: Form, storage: string, l: VmList): Form {
  const size = (s: string) => String(suggestion(f.template, l, s).diskGiB)
  return { ...f, storage, diskGiB: f.diskGiB === size(f.storage) ? size(storage) : f.diskGiB }
}

export function initialForm(l: VmList): Form {
  return { storage: SYSTEM, template: 'custom', name: '', iso: '', source: 'file', link: '', autostart: false, startOrder: '0', startDelay: '0', lanInterface: '', ...sizeFields(suggestion('custom', l, SYSTEM)) }
}

export function settingsOf(vm: Vm): Settings {
  return {
    name: vm.name,
    ...sizeFields(vm),
    autostart: vm.autostart ?? false,
    startOrder: String(vm.startOrder ?? 0),
    startDelay: String(vm.startDelay ?? 0),
    lanInterface: vm.lanInterface ?? '',
  }
}

const whole = (s: string) => (/^\d{1,9}$/.test(s.trim()) ? Number(s) : NaN)

// toEdit: Ohne Autostart sind Reihenfolge und Wartezeit ausgeblendet; dort
// stehengebliebene ungültige Eingaben werden zu 0 statt zu einem Fehler.
export function toEdit(f: Settings): VmEdit {
  const start = (s: string, max: number) => (f.autostart || whole(s) <= max ? whole(s) : 0)
  return {
    name: f.name.trim(),
    cpus: whole(f.cpus),
    memoryMiB: whole(f.memoryMiB),
    diskGiB: whole(f.diskGiB),
    autostart: f.autostart,
    startOrder: start(f.startOrder, MAX_ORDER),
    startDelay: start(f.startDelay, MAX_DELAY),
    lanInterface: f.lanInterface,
  }
}

export function toDraft(f: Form): VmDraft {
  return { template: f.template, storage: f.storage, ...toEdit(f), iso: f.source === 'file' ? f.iso.trim() : f.source === 'link' ? f.link.trim() : f.source }
}

// needed = Platz auf dem Speicher der VM: volle Platte, Kopie der ISO, Reserve.
export const needed = (diskGiB: number, isoBytes: number) => diskGiB * GIB + isoBytes + RESERVE

// nameError gilt für VMs und Snapshots; taken sind die vergebenen Namen.
export function nameError(name: string, taken: string[], t: T): string {
  if (!name) return t('Bitte einen Namen eingeben.', 'Enter a name.')
  if (!NAME.test(name))
    return t(
      'Höchstens 40 Zeichen: Buchstaben, Ziffern, Leerzeichen, Punkt, Unterstrich und Bindestrich; am Anfang ein Buchstabe oder eine Ziffer.',
      'Up to 40 characters: letters, digits, spaces, dots, underscores and hyphens; starting with a letter or digit.',
    )
  if (taken.some((v) => v.toLocaleLowerCase() === name.toLocaleLowerCase())) return t('Diesen Namen gibt es schon.', 'This name is already in use.')
  return ''
}

// checkSettings prüft alles, was beim Anlegen und Bearbeiten gleich ist.
function checkSettings(d: VmEdit, l: VmList, min: Size, t: T, own = ''): FormErrors {
  const e: FormErrors = {}
  const range = (f: SettingField, n: number, from: number, to: number, unit = '') => {
    if (!(n >= from && n <= to)) e[f] = t(`Bitte eine ganze Zahl von ${from} bis ${to}${unit} eingeben.`, `Enter a whole number from ${from} to ${to}${unit}.`)
  }
  const name = nameError(
    d.name,
    l.items.filter((v) => v.id !== own).map((v) => v.name),
    t,
  )
  if (name) e.name = name
  range('cpus', d.cpus, min.cpus, l.maxCpus)
  range('memoryMiB', d.memoryMiB, min.memoryMiB, l.maxMemoryMiB, ' MiB')
  range('diskGiB', d.diskGiB, min.diskGiB, MAX_DISK, ' GiB')
  range('startOrder', d.startOrder, 0, MAX_ORDER)
  range('startDelay', d.startDelay, 0, MAX_DELAY, t(' Sekunden', ' seconds'))
  if (d.lanInterface && !l.lanInterfaces.includes(d.lanInterface))
    e.lanInterface = t(`„${d.lanInterface}“ ist nicht verfügbar. Wähle NAT oder eine andere Schnittstelle.`, `“${d.lanInterface}” is not available. Choose NAT or another interface.`)
  return e
}

export function validateEdit(f: Settings, vm: Vm, l: VmList, t: T, lang: Lang): FormErrors {
  const d = toEdit(f)
  const e = checkSettings(d, l, { ...TEMPLATES[profileOf(vm)].min, diskGiB: vm.diskGiB }, t, vm.id)
  const more = d.diskGiB - vm.diskGiB
  if (e.diskGiB || !(more > 0)) return e
  const free = freeOn(l, storageOf(vm.storage))
  if (free === undefined) e.diskGiB = vmOffline(vm, l, t)
  else if (needed(more, 0) > free)
    e.diskGiB = t(
      `Zu wenig Platz: Mit 2 GiB Reserve werden weitere ${bytes(needed(more, 0), lang)} gebraucht, frei sind ${bytes(free, lang)}.`,
      `Not enough space: with a 2 GiB reserve this needs another ${bytes(needed(more, 0), lang)}, ${bytes(free, lang)} are free.`,
    )
  return e
}

export function validate(f: Form, l: VmList, isoBytes: number, t: T, lang: Lang): FormErrors {
  const d = toDraft(f)
  const e = checkSettings(toEdit(f), l, TEMPLATES[f.template].min, t)

  if (f.source === 'link') {
    if (!/^https:\/\/[^/]+\.microsoft\.com\/[^?#]+\.iso(?:\?|$)/i.test(d.iso)) e.iso = t('Kopiere den direkten x64-Downloadlink von Microsoft.', 'Copy the direct x64 download link from Microsoft.')
  } else if (f.source === 'file') {
    if (!d.iso) e.iso = t('Bitte eine ISO-Datei auswählen.', 'Choose an ISO file.')
    else if (!d.iso.startsWith('/') || d.iso.endsWith('/') || !/\.iso$/i.test(d.iso))
      e.iso = t('Bitte den vollen Pfad zu einer Datei mit der Endung .iso angeben.', 'Enter the full path to a file ending in .iso.')
    else if (isoBytes > MAX_ISO) e.iso = t('Die ISO-Datei ist größer als 16 GiB.', 'The ISO file is larger than 16 GiB.')
  }

  const free = freeOn(l, f.storage)
  if (free === undefined) e.storage = storageError(l, f.storage, t)
  else if (!e.diskGiB && needed(d.diskGiB, isoBytes) > free)
    e.diskGiB = t(
      `Zu wenig Platz: Mit ISO-Kopie und 2 GiB Reserve werden ${bytes(needed(d.diskGiB, isoBytes), lang)} gebraucht, frei sind ${bytes(free, lang)}.`,
      `Not enough space: with the ISO copy and a 2 GiB reserve this needs ${bytes(needed(d.diskGiB, isoBytes), lang)}, ${bytes(free, lang)} are free.`,
    )
  return e
}

export const ACTION_ICON: Record<VmAction, IconName> = { start: 'play', shutdown: 'power', eject: 'eject', stop: 'stop', delete: 'trash', 'snapshot-restore': 'undo', 'snapshot-delete': 'trash' }
