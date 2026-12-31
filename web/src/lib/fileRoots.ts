// Gemeinsame Helfer für Orte aus „Dateien“: Hauptordner (Systemplatte,
// Speicher-Pools), Favoriten und Pfade. Genutzt von „Dateien“ und der
// Ordnerauswahl im App-Store.
import type { S } from '../api/client'
import type { IconName } from '../components/icons'

export type Root = S['FileRoot']
export type Fav = S['FileFavorite']
export type FavKey = NonNullable<Fav['key']>
export type RootsResponse = { roots: Root[]; favorites?: Fav[] }
type T = (de: string, en: string) => string

export const join = (dir: string, name: string) => (dir.endsWith('/') ? dir + name : dir + '/' + name)
export const parentOf = (p: string) => p.slice(0, Math.max(p.lastIndexOf('/'), 1))
export const baseName = (p: string) => p.slice(p.lastIndexOf('/') + 1) || p

export const inside = (p: string, root: string) => p === root || p.startsWith(root.endsWith('/') ? root : root + '/')

export function rootFor(p: string, roots: Root[]): Root | undefined {
  let best: Root | undefined
  for (const r of roots) if (inside(p, r.path) && (!best || r.path.length > best.path.length)) best = r
  return best
}

// storageRoots: die Hauptordner unter „Speicher“. Der alte App-Datenordner aus
// oraOS 0.3 bleibt erreichbar (Pfade, Apps), steht aber nicht mehr in der Liste.
export const storageRoots = (roots: Root[]) => roots.filter((r) => r.kind !== 'legacy' && r.kind !== 'usb')

// usbRoots: eingehängte USB-Laufwerke. Der Server nennt sie nur mit ?usb=1 („Dateien“).
export const usbRoots = (roots: Root[]) => roots.filter((r) => r.kind === 'usb')

// dataDrive: Name des Einzellaufwerks, solange /DATA dort liegt. Der Server nennt
// ihn dann bei /DATA und bei der eigenen Ablage auf demselben Laufwerk.
type RootInfo = Pick<Root, 'kind' | 'name' | 'dataDrive'>

// dataDriveName: auf welchem Laufwerk /DATA liegt. Ältere Server melden das nur
// über den Namen „Laufwerksname · /DATA“.
export function dataDriveName(r: RootInfo | undefined): string | undefined {
  const suffix = ' · /DATA'
  if (r?.kind !== 'system') return undefined
  return r.dataDrive ?? (r.name.endsWith(suffix) ? r.name.slice(0, -suffix.length) : undefined)
}

// dataLocation: Zusatz zum Namen, wenn er den Ort allein nicht erklärt. Die eigene
// Ablage nennt keinen freien Platz, denn es ist derselbe wie bei /DATA.
export function dataLocation(r: RootInfo, t: T): string | undefined {
  if (r.dataDrive) return r.kind === 'single' ? t('Außerhalb von /DATA', 'Outside /DATA') : undefined
  const drive = dataDriveName(r)
  return drive ? t(`/DATA auf „${drive}“`, `/DATA on “${drive}”`) : undefined
}

export function rootLabel(r: RootInfo, t: T): string {
  if (r.kind === 'system') return r.dataDrive ?? (dataDriveName(r) ? r.name : t('Systemplatte', 'System disk'))
  if (r.kind === 'single' && r.dataDrive) return t(`${r.name} · Eigene Dateien`, `${r.name} · My files`)
  if (r.kind === 'legacy') return t('App-Daten (oraOS 0.3)', 'App data (oraOS 0.3)')
  return r.name
}

export const rootIcon: Record<Root['kind'], { icon: IconName; tone: string }> = {
  system: { icon: 'disk', tone: 'text-ora-cyan' },
  pool: { icon: 'server', tone: 'text-ora-purple dark:text-[#a98bff]' },
  single: { icon: 'disk', tone: 'text-ora-green' },
  usb: { icon: 'disk', tone: 'text-ora-orange' },
  legacy: { icon: 'apps', tone: 'text-amber-500 dark:text-amber-300' },
}

export const favLook: Record<FavKey, { icon: IconName; tone: string; de: string; en: string }> = {
  documents: { icon: 'file', tone: 'text-ora-orange', de: 'Dokumente', en: 'Documents' },
  downloads: { icon: 'download', tone: 'text-ora-cyan', de: 'Downloads', en: 'Downloads' },
  gallery: { icon: 'image', tone: 'text-brand-500', de: 'Galerie', en: 'Gallery' },
  media: { icon: 'media', tone: 'text-ora-purple dark:text-[#a98bff]', de: 'Medien', en: 'Media' },
  backup: { icon: 'backup', tone: 'text-ora-green', de: 'Sicherungen', en: 'Backup' },
  appdata: { icon: 'apps', tone: 'text-amber-500 dark:text-amber-300', de: 'AppData', en: 'AppData' },
}

// favView: so erscheint ein Favorit – Standardordner mit eigenem Symbol,
// Hauptordner wie unter „Speicher“, alle anderen als Ordner mit ihrem Namen.
export function favView(f: Fav, roots: Root[], t: T): { icon: IconName; tone: string; label: string } {
  if (f.key) {
    const l = favLook[f.key]
    return { icon: l.icon, tone: l.tone, label: t(l.de, l.en) }
  }
  const r = roots.find((x) => x.path === f.path)
  if (r) return { ...rootIcon[r.kind], label: rootLabel(r, t) }
  return { icon: 'folder', tone: 'text-ora-purple dark:text-[#a98bff]', label: f.name }
}
