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
  raid: { icon: 'server', tone: 'text-ora-purple dark:text-[#a98bff]' },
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

// Drive: eine Festplatte in „Dateien“ mit den Hauptordnern, die wirklich darauf
// liegen. Nur zum Navigieren – gelesen und geschrieben wird immer in den Ordnern.
export type Drive = { kind: Root['kind']; label: string; folders: Root[] }

// fileDrives: jede Platte einmal, Systemplatte zuerst, dann Einzellaufwerk, Pools,
// Linux-RAID und USB. Liegt /DATA auf dem Einzellaufwerk, gehört es dorthin.
export function fileDrives(roots: Root[], t: T): Drive[] {
  const of = (kind: Root['kind']) => roots.filter((r) => r.kind === kind)
  const alone = (r: Root): Drive => ({ kind: r.kind, label: r.name, folders: [r] })
  const byName = (a: Root, b: Root) => baseName(a.path).localeCompare(baseName(b.path))
  const system = of('system').filter((r) => !dataDriveName(r)).sort(byName)
  const away = of('system').filter(dataDriveName)
  const singles = of('single').map((own): Drive => {
    // Ältere Server nennen das Laufwerk nur bei /DATA, dann entscheidet der Name.
    const data = away.filter((r) => dataDriveName(r) === (r.dataDrive ? own.dataDrive : own.name))
    return { kind: 'single', label: own.name, folders: [...data, own] }
  })
  const lost = away.filter((r) => !singles.some((drive) => drive.folders.includes(r)))
  return [
    ...(system.length ? [{ kind: 'system' as const, label: t('Systemplatte', 'System disk'), folders: system }] : []),
    ...lost.map((r): Drive => ({ kind: 'single', label: dataDriveName(r)!, folders: [r] })),
    ...singles,
    ...of('pool').map(alone),
    ...of('raid').map(alone),
    ...of('usb').map(alone),
  ]
}

export const driveOf = (path: string | undefined, drives: Drive[]) => drives.find((drive) => drive.folders.some((r) => r.path === path))

// placeName: Name eines Hauptordners außerhalb seiner Platte. Hat sie mehrere,
// steht die Platte davor („SSD · Files“).
export function placeName(r: Root, drives: Drive[], t: T): string {
  const drive = driveOf(r.path, drives)
  if (!drive) return rootLabel(r, t)
  return drive.folders.length > 1 ? `${drive.label} · ${baseName(r.path)}` : drive.label
}

// favPlace: wie favView, Hauptordner heißen aber wie in „Dateien“.
export function favPlace(f: Fav, roots: Root[], t: T): ReturnType<typeof favView> {
  const root = f.key ? undefined : roots.find((r) => r.path === f.path)
  if (!root) return favView(f, roots, t)
  const drives = fileDrives(roots, t)
  return { ...rootIcon[driveOf(root.path, drives)?.kind ?? root.kind], label: placeName(root, drives, t) }
}
