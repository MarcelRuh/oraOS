// Debian und ZFS kommen aus einem gemeinsamen Paketplan. Was nicht frisch und
// fehlerfrei gesucht wurde, gilt nie als aktuell und lässt sich nicht installieren.
import type { S } from '../api/client'

export type PackageStatus = S['PackageStatus']
export type PackageChange = PackageStatus['packages'][number]
type T = (de: string, en: string) => string

/** Führt direkt zur Karte unter System → Updates. */
export const PACKAGES_HREF = '/system?tab=update&section=packages'

export const packagesBusy = (p: PackageStatus) => p.state === 'checking' || p.state === 'installing'

export function splitPackages(list: readonly PackageChange[]) {
  return { debian: list.filter((p) => !p.zfs), zfs: list.filter((p) => p.zfs) }
}

/** Die letzte Suche ist gelungen und ihr Ergebnis gilt noch. */
export const packagesFresh = (p: PackageStatus) => p.state === 'ready' && !p.error && !!p.checkedAt

/** Nur ein frischer Plan lässt sich bestätigen. Nach jedem Fehler ist zuerst eine neue Suche nötig. */
export const installable = (p: PackageStatus): p is PackageStatus & { plan: string } => packagesFresh(p) && !!p.plan && p.packages.length > 0

/** Die Liste beschreibt ausstehende Updates: frisch gesucht oder gerade in Arbeit. */
export const packagesPending = (p: PackageStatus) => p.packages.length > 0 && (packagesFresh(p) || p.state === 'installing')

export type PackageProblem = {
  tone: 'warn' | 'crit'
  title: string
  text: string
  /** Kurzform für das Aktivitätszentrum. */
  short: string
  /** Rein lesender Befehl für die lokale Konsole. */
  command?: string
}

export function packageProblem(p: PackageStatus, t: T): PackageProblem | undefined {
  if (packagesBusy(p) || p.state === 'disabled' || (p.state !== 'failed' && !p.error)) return undefined
  const unfinished = {
    text: t(
      'Einzelne Pakete können bereits aktualisiert sein. Starte dein Gerät noch nicht neu und prüfe zuerst an der lokalen Konsole, ob Pakete unvollständig eingerichtet sind:',
      'Some packages may already be updated. Do not restart your device yet. First check at the local console whether any packages are only partly set up:',
    ),
    command: 'sudo dpkg --audit',
  }
  switch (p.error) {
    case 'check':
      return {
        tone: 'warn',
        title: t('Die Suche nach Debian- und ZFS-Updates hat nicht geklappt.', 'Could not check for Debian and ZFS updates.'),
        text: t('Ob Updates fehlen, ist deshalb nicht bekannt. Prüfe die Internetverbindung des Geräts und suche erneut.', 'It is not known whether updates are missing. Check the internet connection of the device and check again.'),
        short: t('Suche fehlgeschlagen', 'Check failed'),
      }
    case 'busy':
      return {
        tone: 'warn',
        title: t('Die Paketverwaltung ist gerade belegt.', 'The package manager is busy.'),
        text: t('Ein anderer Vorgang läuft noch. Warte, bis er fertig ist, und suche dann erneut.', 'Another task is still running. Wait for it to finish, then check again.'),
        short: t('Paketverwaltung belegt', 'Package manager busy'),
      }
    case 'changed':
      return {
        tone: 'warn',
        title: t('Die Updates haben sich seit deiner Bestätigung geändert.', 'The updates have changed since you confirmed them.'),
        text: t('Die bestätigte Liste wurde nicht installiert. Suche erneut und prüfe die neue Liste.', 'The list you confirmed was not installed. Check again and review the new list.'),
        short: t('Updates haben sich geändert', 'Updates have changed'),
      }
    case 'blocked':
      return {
        tone: 'warn',
        title: t('Debian- und ZFS-Updates lassen sich gerade nicht sicher installieren.', 'Debian and ZFS updates cannot be installed safely right now.'),
        text: t('oraOS hat nichts installiert. Paketquellen oder Abhängigkeiten passen nicht zusammen, oder auf dem Systemlaufwerk fehlt Platz. Prüfe beides und suche dann erneut.', 'oraOS did not install anything. Package sources or dependencies do not match, or the system drive is short of space. Review both, then check again.'),
        short: t('Nicht sicher installierbar', 'Cannot be installed safely'),
      }
    case 'module':
      return {
        tone: 'crit',
        title: t('Prüfe das ZFS-Modul, bevor du neu startest.', 'Check the ZFS module before you restart.'),
        text: t('Für den Kernel nach dem Neustart ist kein passendes ZFS-Modul bestätigt. Nach einem Neustart könnten deine ZFS-Speicher fehlen. Prüfe den Stand an der lokalen Konsole:', 'No matching ZFS module is confirmed for the kernel used after a restart. Your ZFS storage could be missing after restarting. Check the status at the local console:'),
        short: t('ZFS-Modul prüfen', 'Check ZFS module'),
        command: 'sudo dkms status',
      }
    case 'interrupted':
      return { tone: 'crit', title: t('Der Paketvorgang wurde unterbrochen.', 'The package task was interrupted.'), short: t('Vorgang unterbrochen', 'Task interrupted'), ...unfinished }
    case 'install':
      return { tone: 'crit', title: t('Die Installation der Pakete wurde nicht abgeschlossen.', 'The package installation was not completed.'), short: t('Installation fehlgeschlagen', 'Installation failed'), ...unfinished }
    default:
      return {
        tone: 'crit',
        title: t('Der letzte Paketvorgang ist fehlgeschlagen.', 'The last package task failed.'),
        text: t('Der Stand von Debian und ZFS ist nicht sicher bekannt. Suche erneut nach Updates.', 'The state of Debian and ZFS is not known for certain. Check for updates again.'),
        short: t('Vorgang fehlgeschlagen', 'Task failed'),
      }
  }
}

/** „9 Debian-Pakete · 1 ZFS-Paket“, Gruppen ohne Änderung fehlen. */
export function packageCounts(list: readonly PackageChange[], t: T): string {
  const { debian, zfs } = splitPackages(list)
  return [
    debian.length > 0 && (debian.length === 1 ? t('1 Debian-Paket', '1 Debian package') : t(`${debian.length} Debian-Pakete`, `${debian.length} Debian packages`)),
    zfs.length > 0 && (zfs.length === 1 ? t('1 ZFS-Paket', '1 ZFS package') : t(`${zfs.length} ZFS-Pakete`, `${zfs.length} ZFS packages`)),
  ].filter(Boolean).join(' · ')
}

/** Hinweis für die Startseite: das Dringendste zuerst, sonst nichts. */
export function packageNotice(p: PackageStatus, t: T): { tone: 'info' | 'warn' | 'crit'; title: string; text?: string; link: string } | undefined {
  if (p.state === 'installing' || p.state === 'disabled') return undefined
  const problem = packageProblem(p, t)
  // Eine misslungene Suche steht bei den Updates. Hier zählt, was jemand entscheiden muss.
  if (problem && (problem.tone === 'crit' || p.error === 'blocked')) return { tone: problem.tone, title: problem.title, link: t('Zu den Updates', 'Go to updates') }
  if (packagesFresh(p) && p.packages.length > 0) {
    const { debian, zfs } = splitPackages(p.packages)
    const what = debian.length && zfs.length ? t('Debian und ZFS', 'Debian and ZFS') : zfs.length ? 'ZFS' : 'Debian'
    return {
      tone: 'info',
      title: t(`Updates für ${what} verfügbar`, `Updates for ${what} available`),
      text: packageCounts(p.packages, t),
      link: t('Updates ansehen', 'View updates'),
    }
  }
  if (p.rebootRequired) return { tone: 'warn', title: t('Neustart nach Updates nötig', 'Restart needed after updates'), link: t('Zu den Updates', 'Go to updates') }
  return undefined
}
