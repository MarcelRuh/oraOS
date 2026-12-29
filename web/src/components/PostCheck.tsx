// Ergebnis der automatischen Prüfung nach einem Update, gezeigt unter System → Update.
import { useId } from 'react'
import type { S } from '../api/client'
import { dateTime } from '../lib/format'
import { usePrefs } from '../lib/prefs'
import { Link, navigate } from '../lib/router'
import { Badge, Button } from './ui'

type PostCheckData = NonNullable<S['UpdateStatus']['postCheck']>
type Item = PostCheckData['items'][number]
type Reason = NonNullable<Item['reasons']>[number]

// Wo der heutige Stand zur Ursache steht: Festplatten nennt Sperren samt Grund,
// Speicher den Zustand der Pools. Alles ohne Eintrag zeigt die Diagnose.
const places: Partial<Record<Reason, '/disks' | '/storage'>> = {
  inventory: '/disks', system_disk: '/disks', drive_lock: '/disks', mounts: '/disks', swap_status: '/disks', disk_ids: '/disks', container: '/disks',
  zfs_missing: '/storage', zfs_module: '/storage', zfs_status: '/storage', pool: '/storage',
}

/** Ergebnis der automatischen Prüfung nach dem letzten Update. */
export function PostCheck({ check, current }: { check: PostCheckData; current: string }) {
  const { t, lang } = usePrefs()
  const label: Record<Item['id'], string> = {
    database: t('Datenbank', 'Database'),
    storage: t('Speicher', 'Storage'),
    docker: 'Docker',
    pi: 'Raspberry Pi',
    web: t('Weboberfläche', 'Web interface'),
  }
  const state = {
    ok: { tone: 'ok', text: t('In Ordnung', 'OK') },
    warning: { tone: 'warn', text: t('Auffällig', 'Attention') },
    unknown: { tone: 'neutral', text: t('Nicht geprüft', 'Not checked') },
  } as const
  const hints: Record<Reason, string> = {
    inventory: t('Laufwerke konnten nicht erfasst werden. Prüfe die Anschlüsse und die Laufwerksübersicht.', 'Could not list drives. Check the connections and the drive overview.'),
    system_disk: t('Die Systemplatte konnte nicht sicher erkannt werden. Prüfe die Laufwerkszuordnung.', 'The system disk could not be identified safely. Check the drive assignments.'),
    drive_lock: t('Änderungen an Laufwerken sind gesperrt.', 'Drive changes are blocked.'),
    mounts: t('Eingehängte Dateisysteme waren nicht lesbar. Prüfe die Einhängepunkte.', 'Could not list mounted file systems. Check the mount points.'),
    swap_status: t('Auslagerungsspeicher konnte nicht zugeordnet werden. Prüfe die Swap-Dateien und Partitionen.', 'Could not identify swap storage. Check swap files and partitions.'),
    container: t('oraOS läuft in einem Container. Verwalte die Laufwerke auf dem Host.', 'oraOS runs in a container. Manage drives on the host.'),
    zfs_missing: t('ZFS ist nicht installiert. Nur wenn du ZFS-Pools nutzt, musst du die Installation prüfen.', 'ZFS is not installed. Check the installation only if you use ZFS pools.'),
    zfs_module: t('Das ZFS-Kernelmodul ist nicht geladen. Prüfe bei ZFS-Pools, ob das Modul zum laufenden Kernel passt.', 'The ZFS kernel module is not loaded. If you use ZFS pools, check that the module matches the running kernel.'),
    zfs_status: t('Der ZFS-Status war nicht lesbar. Prüfe die ZFS-Dienste und den Poolstatus.', 'Could not read the ZFS status. Check ZFS services and pool status.'),
    pool: t('Ein ZFS-Pool meldet Probleme. Prüfe den Pool und seine Laufwerke.', 'A ZFS pool reported a problem. Check the pool and its drives.'),
    disk_ids: t('Laufwerkskennungen waren nicht lesbar. Prüfe die Zuordnung der Laufwerke.', 'Could not read drive IDs. Check the drive assignments.'),
    no_disks: t('Keine Laufwerke erkannt. Prüfe die Anschlüsse und die Stromversorgung.', 'No drives detected. Check the connections and power supply.'),
    power: t('Unterspannung erkannt. Prüfe Netzteil und Kabel.', 'Low voltage detected. Check the power supply and cable.'),
    heat: t('Hohe Temperatur oder gedrosselte CPU. Prüfe Kühlung und Auslastung.', 'High temperature or CPU throttling detected. Check cooling and load.'),
    throttle: t('Die CPU wurde gedrosselt. Prüfe Kühlung und Stromversorgung.', 'The CPU was throttled. Check cooling and power.'),
    memory: t('Wenig Arbeitsspeicher verfügbar. Prüfe den App-Verbrauch.', 'Low available memory. Check app usage.'),
    swap: t('Der Auslagerungsspeicher ist fast voll. Beende ungenutzte Apps.', 'Swap usage is high. Stop unused apps.'),
    sdBusy: t('Hohe Schreiblast auf der SD-Karte. Lege App-Daten auf einer SSD ab.', 'Heavy writes to the SD card. Move app data to an SSD.'),
  }
  function advice(item: Item) {
    if (item.state === 'ok') return ''
    if (item.state === 'warning') {
      switch (item.id) {
        case 'database': return t('Einstellungen konnten nicht gelesen werden. Prüfe freien Speicherplatz und Zugriffsrechte.', 'Could not read settings. Check free disk space and permissions.')
        case 'docker': return t('Docker hat keine Version gemeldet. Prüfe, ob der Dienst läuft.', 'Docker did not report a version. Check that the service is running.')
        case 'web': return t('Dateien der Oberfläche fehlen oder sind nicht lesbar. Prüfe die Installation.', 'Web files are missing or unreadable. Check the installation.')
      }
    }
    return known(item).map((code) => hints[code]).join(' ')
  }
  function known(item: Item) {
    return Array.isArray(item.reasons) ? item.reasons.filter((code) => typeof code === 'string' && Object.hasOwn(hints, code)) : []
  }
  const names = { '/disks': t('Festplatten öffnen', 'Open disks'), '/storage': t('Speicher öffnen', 'Open storage') }
  const id = useId()
  return (
    <section aria-labelledby={id} className="rounded-lg border border-stone-400/30 p-3 text-sm">
      <h3 id={id} className="font-semibold">{t('Prüfung nach dem Update', 'Check after the update')}</h3>
      <p className="text-xs text-stone-600 dark:text-stone-400">
        {t('Version', 'Version')} {check.version} · {dateTime(new Date(check.at * 1000).toISOString(), lang)}
        {check.version !== current && ` · ${t('gehört zu einer anderen Version als der installierten', 'belongs to a different version than the installed one')}`}
      </p>
      <ul className="mt-2 divide-y divide-stone-400/30">
        {check.items.map((item) => {
          const hint = advice(item)
          const links = item.state === 'warning' ? [...new Set(known(item).flatMap((code) => places[code] ?? []))] : []
          const status = Object.hasOwn(state, item.state) ? state[item.state] : state.unknown
          return (
            <li key={item.id} className="flex flex-wrap items-center justify-between gap-x-2 gap-y-1 py-1.5">
              <span>{Object.hasOwn(label, item.id) ? label[item.id] : item.id}</span>
              <Badge tone={status.tone}>{status.text}</Badge>
              {hint && <p className="basis-full text-stone-700 dark:text-stone-300">{hint}</p>}
              {links.length > 0 && (
                <div className="flex basis-full flex-wrap gap-x-4">
                  {links.map((to) => (
                    <Link key={to} to={to} className="inline-flex min-h-9 items-center font-semibold underline underline-offset-2 pointer-coarse:min-h-11">{names[to]}</Link>
                  ))}
                </div>
              )}
            </li>
          )
        })}
      </ul>
      {check.items.some((item) => item.state === 'warning') && (
        <div className="mt-2 space-y-2">
          <p>{t('Der Stand gilt für den Zeitpunkt der Prüfung. Die Diagnose zeigt die aktuellen Werte.', 'This shows the state at the time of the check. Diagnostics shows current readings.')}</p>
          <Button size="sm" onClick={() => navigate('/system?tab=diagnostics')}>{t('Diagnose öffnen', 'Open diagnostics')}</Button>
        </div>
      )}
    </section>
  )
}
