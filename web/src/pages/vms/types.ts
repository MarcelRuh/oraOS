// Virtuelle Maschinen: Antworten der API (/api/v1/vms), Zustände und die Regeln
// für das Formular. Die Grenzen gelten wie im Dienst; geprüft wird dort erneut.
import { bytes } from '../../lib/format'
import type { Lang } from '../../lib/prefs'
import type { IconName } from '../../components/icons'
import type { components, operations } from '../../api/schema'

export type VmDraft = components['schemas']['VMConfig']
export type VmTemplate = NonNullable<VmDraft['template']>
export type Vm = components['schemas']['VM']
export type VmState = Vm['state']
export type VmList = operations['listVMs']['responses'][200]['content']['application/json']
export type VmPreview = operations['previewVM']['responses'][200]['content']['application/json']
export type VmAction = operations['controlVM']['requestBody']['content']['application/json']['action']
export type T = (de: string, en: string) => string

const MIN_MEMORY = 256
export const MAX_DISK = 2048
const GIB = 1024 ** 3
const ISO_ROOM = 8 // GiB, die eine Vorlage für die Kopie der ISO frei lässt
const RESERVE = 2 * GIB // bleibt auf der Systemplatte immer frei
const MAX_ISO = 16 * GIB
const NAME = /^[\p{L}\p{N}][\p{L}\p{N} ._-]{0,39}$/u

type Tone = 'ok' | 'warn' | 'crit' | 'info' | 'neutral'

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

type Size = { cpus: number; memoryMiB: number; diskGiB: number }

// Vorlagen: Vorschlag und Untergrenze für die Ausstattung. Die Hardware dahinter
// legt der Dienst fest; „machine“ beschreibt sie nur.
export const TEMPLATES: Record<VmTemplate, { min: Size; suggest?: Size; machine: string }> = {
  custom: { min: { cpus: 1, memoryMiB: MIN_MEMORY, diskGiB: 1 }, machine: 'BIOS, VirtIO' },
  debian13: { min: { cpus: 1, memoryMiB: 512, diskGiB: 4 }, suggest: { cpus: 2, memoryMiB: 2048, diskGiB: 20 }, machine: 'BIOS, VirtIO' },
  windows11: { min: { cpus: 2, memoryMiB: 4096, diskGiB: 64 }, suggest: { cpus: 4, memoryMiB: 8192, diskGiB: 80 }, machine: 'UEFI, Secure Boot, TPM 2.0' },
}
export const TEMPLATE_ORDER: VmTemplate[] = ['custom', 'debian13', 'windows11']

export function templateName(v: VmTemplate, t: T): string {
  return v === 'windows11' ? 'Windows 11' : v === 'debian13' ? 'Debian 13' : t('Benutzerdefiniert', 'Custom')
}

// blocked nennt den Grund, wenn das Gerät die Untergrenze der Vorlage nicht schafft.
export function blocked(v: VmTemplate, l: VmList, t: T, lang: Lang): string {
  const { min } = TEMPLATES[v]
  if (v === 'custom') return ''
  if (l.maxCpus < min.cpus) return t(`Braucht mindestens ${min.cpus} CPU-Kerne, möglich: ${l.maxCpus}.`, `Needs at least ${min.cpus} CPU cores, available: ${l.maxCpus}.`)
  if (l.maxMemoryMiB < min.memoryMiB)
    return t(
      `Braucht mindestens ${memory(min.memoryMiB, lang)} RAM, möglich: ${memory(l.maxMemoryMiB, lang)}.`,
      `Needs at least ${memory(min.memoryMiB, lang)} of memory, available: ${memory(l.maxMemoryMiB, lang)}.`,
    )
  if (needed(min.diskGiB, 0) > l.freeBytes)
    return t(
      `Braucht mindestens ${bytes(needed(min.diskGiB, 0), lang)} auf der Systemplatte, frei: ${bytes(l.freeBytes, lang)}.`,
      `Needs at least ${bytes(needed(min.diskGiB, 0), lang)} on the system disk, free: ${bytes(l.freeBytes, lang)}.`,
    )
  return ''
}

// Form hält die Eingaben als Text, damit Felder beim Tippen leer sein dürfen.
export type FormField = 'name' | 'cpus' | 'memoryMiB' | 'diskGiB' | 'iso'
export type IsoSource = 'file' | 'auto' | 'auto:en' | 'link'
export type Form = Record<FormField, string> & { template: VmTemplate; source: IsoSource; link: string }
export type FormErrors = Partial<Record<FormField, string>>
export const FIELD_ORDER: FormField[] = ['name', 'iso', 'cpus', 'memoryMiB', 'diskGiB']

// suggestion ist der Vorschlag der Vorlage, begrenzt auf das, was das Gerät hergibt.
export function suggestion(v: VmTemplate, l: VmList): Size {
  const { min, suggest } = TEMPLATES[v]
  const free = Math.floor((l.freeBytes - RESERVE) / GIB)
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

export function initialForm(l: VmList): Form {
  return { template: 'custom', name: '', iso: '', source: 'file', link: '', ...sizeFields(suggestion('custom', l)) }
}

const whole = (s: string) => (/^\d{1,9}$/.test(s.trim()) ? Number(s) : NaN)

export function toDraft(f: Form): VmDraft {
  return {
    template: f.template,
    name: f.name.trim(),
    cpus: whole(f.cpus),
    memoryMiB: whole(f.memoryMiB),
    diskGiB: whole(f.diskGiB),
    iso: f.source === 'file' ? f.iso.trim() : f.source === 'link' ? f.link.trim() : f.source,
  }
}

// needed = Platz auf der Systemplatte: volle Platte, Kopie der ISO, Reserve.
export const needed = (diskGiB: number, isoBytes: number) => diskGiB * GIB + isoBytes + RESERVE

export function validate(f: Form, l: VmList, isoBytes: number, t: T, lang: Lang): FormErrors {
  const d = toDraft(f)
  const e: FormErrors = {}
  const range = (n: number, min: number, max: number, unit: string) =>
    n >= min && n <= max ? '' : t(`Bitte eine ganze Zahl von ${min} bis ${max}${unit} eingeben.`, `Enter a whole number from ${min} to ${max}${unit}.`)

  if (!d.name) e.name = t('Bitte einen Namen eingeben.', 'Enter a name.')
  else if (!NAME.test(d.name))
    e.name = t(
      'Höchstens 40 Zeichen: Buchstaben, Ziffern, Leerzeichen, Punkt, Unterstrich und Bindestrich; am Anfang ein Buchstabe oder eine Ziffer.',
      'Up to 40 characters: letters, digits, spaces, dots, underscores and hyphens; starting with a letter or digit.',
    )
  else if (l.items.some((v) => v.name.toLocaleLowerCase() === d.name.toLocaleLowerCase())) e.name = t('Diesen Namen gibt es schon.', 'This name is already in use.')

  if (f.source === 'link') {
    if (!/^https:\/\/[^/]+\.microsoft\.com\/[^?#]+\.iso(?:\?|$)/i.test(d.iso)) e.iso = t('Kopiere den direkten x64-Downloadlink von Microsoft.', 'Copy the direct x64 download link from Microsoft.')
  } else if (f.source === 'file') {
    if (!d.iso) e.iso = t('Bitte eine ISO-Datei auswählen.', 'Choose an ISO file.')
    else if (!d.iso.startsWith('/') || d.iso.endsWith('/') || !/\.iso$/i.test(d.iso))
      e.iso = t('Bitte den vollen Pfad zu einer Datei mit der Endung .iso angeben.', 'Enter the full path to a file ending in .iso.')
    else if (isoBytes > MAX_ISO) e.iso = t('Die ISO-Datei ist größer als 16 GiB.', 'The ISO file is larger than 16 GiB.')
  }

  const { min } = TEMPLATES[f.template]
  const cpus = range(d.cpus, min.cpus, l.maxCpus, '')
  const ram = range(d.memoryMiB, min.memoryMiB, l.maxMemoryMiB, ' MiB')
  const disk = range(d.diskGiB, min.diskGiB, MAX_DISK, ' GiB')
  if (cpus) e.cpus = cpus
  if (ram) e.memoryMiB = ram
  if (disk) e.diskGiB = disk
  else if (needed(d.diskGiB, isoBytes) > l.freeBytes)
    e.diskGiB = t(
      `Zu wenig Platz: Mit ISO-Kopie und 2 GiB Reserve werden ${bytes(needed(d.diskGiB, isoBytes), lang)} gebraucht, frei sind ${bytes(l.freeBytes, lang)}.`,
      `Not enough space: with the ISO copy and a 2 GiB reserve this needs ${bytes(needed(d.diskGiB, isoBytes), lang)}, ${bytes(l.freeBytes, lang)} are free.`,
    )
  return e
}

export const ACTION_ICON: Record<VmAction, IconName> = { start: 'play', shutdown: 'power', eject: 'eject', stop: 'stop', delete: 'trash' }
