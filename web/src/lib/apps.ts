// Die „Programme“ der Oberfläche: Jeder Bereich öffnet sich als eigenes Fenster.
import type { TileColor } from '../components/AppIcon'
import type { IconName } from '../components/icons'

export type SystemApp = {
  path: string
  icon: IconName
  de: string
  en: string
  descDe: string
  descEn: string
  // Farbe der Kachel (Palette in AppIcon.tsx)
  tile: TileColor
  adminOnly: boolean
  // Fenster ohne Innenabstand: Die Seite füllt den ganzen Fensterinhalt selbst aus
  // (eigene Seitenleiste, eigene Scrollbereiche).
  bleed?: boolean
}

// Reihenfolge im Standard-Dock und im Startmenü: Daten, Programme, Verwaltung.
// Ein selbst angepasstes Dock behält seine eigene Reihenfolge (lib/dock.ts).
export const systemApps: SystemApp[] = [
  {
    path: '/storage',
    icon: 'storage',
    de: 'Speicher',
    en: 'Storage',
    descDe: 'Speicherbereiche, Ordner und Sicherungspunkte',
    descEn: 'Storage pools, folders and restore points',
    tile: 'teal',
    adminOnly: true,
  },
  {
    path: '/disks',
    icon: 'disk',
    de: 'Festplatten',
    en: 'Disks',
    descDe: 'Eingebaute Laufwerke und ihr Zustand',
    descEn: 'Installed drives and their health',
    tile: 'slate',
    adminOnly: true,
  },
  {
    path: '/files',
    icon: 'folder',
    de: 'Dateien',
    en: 'Files',
    descDe: 'Ordner durchsuchen, hoch- und herunterladen',
    descEn: 'Browse folders, upload and download',
    tile: 'orange',
    adminOnly: true,
    bleed: true,
  },
  {
    path: '/shares',
    icon: 'share',
    de: 'Freigaben',
    en: 'Shares',
    descDe: 'Ordner im Netzwerk teilen',
    descEn: 'Share folders on your network',
    tile: 'amber',
    adminOnly: false,
  },
  {
    path: '/backup',
    icon: 'backup',
    de: 'Sicherung',
    en: 'Backup',
    descDe: 'Apps, VMs, Ordner und Einstellungen sichern',
    descEn: 'Back up apps, VMs, folders and settings',
    tile: 'green',
    adminOnly: true,
  },
  {
    path: '/apps',
    icon: 'apps',
    de: 'Apps',
    en: 'Apps',
    descDe: 'Programme installieren und verwalten',
    descEn: 'Install and manage applications',
    tile: 'violet',
    adminOnly: true,
    bleed: true,
  },
  {
    path: '/vms',
    icon: 'vm',
    de: 'Virtualisierung',
    en: 'Virtualization',
    descDe: 'VMs und LXC-Container starten und bedienen',
    descEn: 'Run and control VMs and LXC containers',
    tile: 'graphite',
    adminOnly: true,
  },
  {
    path: '/tasks',
    icon: 'cpu',
    de: 'Aufgabenmanager',
    en: 'Task manager',
    descDe: 'Verbrauch von Apps, VMs, LXC-Containern und Prozessen',
    descEn: 'Resource usage by apps, VMs, LXC containers and processes',
    tile: 'teal',
    adminOnly: true,
  },
  {
    path: '/terminal',
    icon: 'terminal',
    de: 'Terminal',
    en: 'Terminal',
    descDe: 'Kommandozeile dieses Geräts',
    descEn: 'Command line of this device',
    tile: 'brand',
    adminOnly: true,
    bleed: true,
  },
  {
    path: '/accounts',
    icon: 'users',
    de: 'Benutzer',
    en: 'Users',
    descDe: 'Wer darf was – Konten und Rechte',
    descEn: 'Who can do what – accounts and rights',
    tile: 'blue',
    adminOnly: true,
  },
  {
    path: '/notifications',
    icon: 'bell',
    de: 'Benachrichtigungen',
    en: 'Notifications',
    descDe: 'Meldungen per E-Mail, ntfy oder Telegram',
    descEn: 'Alerts by e-mail, ntfy or Telegram',
    tile: 'rose',
    adminOnly: true,
  },
  {
    path: '/system',
    icon: 'settings',
    de: 'System',
    en: 'System',
    descDe: 'Netzwerk, Updates, Energie, Neustart',
    descEn: 'Network, updates, energy, restart',
    tile: 'stone',
    adminOnly: true,
  },
  {
    path: '/me',
    icon: 'key',
    de: 'Mein Konto',
    en: 'My account',
    descDe: 'Passwort, Passkeys und Darstellung',
    descEn: 'Password, passkeys and appearance',
    tile: 'fuchsia',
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
