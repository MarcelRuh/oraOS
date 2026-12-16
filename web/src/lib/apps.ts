// Die „Programme“ der Oberfläche: Jeder Bereich öffnet sich als eigenes Fenster.
import type { IconName } from '../components/icons'

export type SystemApp = {
  path: string
  icon: IconName
  de: string
  en: string
  descDe: string
  descEn: string
  // Farbverlauf der Kachel (Tailwind-Klassen, damit keine Inline-Styles nötig sind)
  tile: string
  adminOnly: boolean
}

export const systemApps: SystemApp[] = [
  {
    path: '/storage',
    icon: 'storage',
    de: 'Speicher',
    en: 'Storage',
    descDe: 'Speicherbereiche, Ordner und Sicherungspunkte',
    descEn: 'Storage pools, folders and snapshots',
    tile: 'from-teal-400 to-teal-700',
    adminOnly: true,
  },
  {
    path: '/disks',
    icon: 'disk',
    de: 'Festplatten',
    en: 'Disks',
    descDe: 'Eingebaute Laufwerke und ihr Zustand',
    descEn: 'Installed drives and their health',
    tile: 'from-slate-400 to-slate-700',
    adminOnly: true,
  },
  {
    path: '/shares',
    icon: 'share',
    de: 'Freigaben',
    en: 'Shares',
    descDe: 'Ordner im Netzwerk teilen',
    descEn: 'Share folders on your network',
    tile: 'from-amber-300 to-orange-500',
    adminOnly: false,
  },
  {
    path: '/apps',
    icon: 'apps',
    de: 'Apps',
    en: 'Apps',
    descDe: 'Programme installieren und verwalten',
    descEn: 'Install and manage applications',
    tile: 'from-violet-400 to-indigo-600',
    adminOnly: true,
  },
  {
    path: '/accounts',
    icon: 'users',
    de: 'Benutzer',
    en: 'Users',
    descDe: 'Wer darf was – Konten und Rechte',
    descEn: 'Who can do what – accounts and rights',
    tile: 'from-sky-400 to-blue-600',
    adminOnly: true,
  },
  {
    path: '/notifications',
    icon: 'bell',
    de: 'Benachrichtigungen',
    en: 'Notifications',
    descDe: 'Hinweise per E-Mail und Verlauf',
    descEn: 'E-mail alerts and history',
    tile: 'from-rose-400 to-red-600',
    adminOnly: true,
  },
  {
    path: '/system',
    icon: 'settings',
    de: 'System',
    en: 'System',
    descDe: 'Name, Updates, Sicherung, Neustart',
    descEn: 'Name, updates, backup, restart',
    tile: 'from-stone-400 to-stone-700',
    adminOnly: true,
  },
  {
    path: '/me',
    icon: 'key',
    de: 'Mein Konto',
    en: 'My account',
    descDe: 'Passwort und Anmeldungen',
    descEn: 'Password and sign-ins',
    tile: 'from-fuchsia-400 to-purple-600',
    adminOnly: false,
  },
]

export function appsFor(isAdmin: boolean): SystemApp[] {
  return systemApps.filter((a) => isAdmin || !a.adminOnly)
}

// Ordnet einen Pfad (auch Unterpfade wie /apps/123) seinem Fenster zu.
export function appForPath(path: string, isAdmin: boolean): SystemApp | undefined {
  return appsFor(isAdmin).find((a) => path === a.path || path.startsWith(a.path + '/'))
}
