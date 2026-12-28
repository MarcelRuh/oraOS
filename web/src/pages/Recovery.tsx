import { useState } from 'react'
import type { S } from '../api/client'
import { Alert, Button, Card, ErrorText, Loading } from '../components/ui'
import { useApi } from '../lib/useApi'
import { usePrefs } from '../lib/prefs'
import { Link } from '../lib/router'
import { ExternalStorage } from './ExternalStorage'
import { useBackupTargets } from './BackupTarget'

const link = 'inline-flex min-h-11 items-center underline underline-offset-4 font-medium'
export function Recovery() {
  const { t } = usePrefs()
  const [step, setStep] = useState(0)
  const steps = [
    t('Datenträger erkennen', 'Identify disks'),
    t('Einstellungen und Schlüssel', 'Settings and keys'),
    t('Daten prüfen und zurückholen', 'Verify and recover data'),
    t('Automatik freigeben', 'Enable automation'),
  ]
  return <Card title={t('Nach Ausfall der Systemplatte oder SD-Karte', 'After a system disk or SD card failure')}>
    <div className="space-y-5 text-sm wrap-anywhere">
      <ol className="grid gap-2 @xl:grid-cols-2 @4xl:grid-cols-4">
        {steps.map((label, i) => <li key={i}>
          <button type="button" className="h-full min-h-12 w-full rounded-lg border border-current/20 p-3 text-left hover:bg-current/5 aria-[current=step]:border-brand-600 aria-[current=step]:bg-brand-500/10 aria-[current=step]:font-semibold dark:aria-[current=step]:border-brand-300" aria-current={step === i ? 'step' : undefined} onClick={() => setStep(i)}>{i+1}. {label}</button>
        </li>)}
      </ol>
      <h3 className="font-semibold" aria-live="polite">{step+1} / 4 · {steps[step]}</h3>
      {step === 0 && <Inventory />}
      {step === 1 && <>
        <p>{t('Öffne deine verschlüsselte .oraosbak mit dem Sicherungspasswort. Wähle „Nur prüfen“ und vergleiche die Pool-IDs. Bei älteren Sicherungen fehlen diese Kennungen. Prüfe den Sicherungsschlüssel. Die Übernahme ersetzt die Einstellungen und startet oraOS neu. Melde dich anschließend mit dem gesicherten Konto an.', 'Open the encrypted .oraosbak with its backup password. Choose “Check only” and compare pool IDs. Older backups lack these IDs. Review the backup key. Applying replaces settings and restarts oraOS. Sign in with the restored account.')}</p>
        <p>{t('Ohne Systemkopie benötigst du für verschlüsselte Archive den separat gesicherten Schlüssel.', 'Without a system backup you need a separate copy of the key for encrypted archives.')}</p>
        <div className="flex flex-wrap gap-x-6"><Link className={link} to="/backup?tab=settings">{t('Systemkopie öffnen', 'Open system backup')}</Link><Link className={link} to="/backup?tab=protection">{t('Schlüssel verwalten', 'Manage keys')}</Link></div>
      </>}
      {step === 2 && <>
        <p>{t('Prüfe zuerst die Archive. Stelle einen Ordner an einem freien Ort wieder her und öffne Stichproben. Prüfe Freigaben und App-Daten, bevor du Dienste startest.', 'Verify the archives first. Restore a folder to an unused location and open sample files. Check shares and app data before starting services.')}</p>
        <div className="flex flex-wrap gap-x-6">
          <Link className={link} to="/backup?tab=protection">{t('Archive prüfen', 'Check archives')}</Link>
          <Link className={link} to="/backup?tab=folders">{t('Ordner', 'Folders')}</Link>
          <Link className={link} to="/backup?tab=apps">Apps</Link>
          <Link className={link} to="/backup?tab=vms">VMs</Link>
        </div>
      </>}
      {step === 3 && <Schedules />}
      <div className="flex flex-wrap justify-between gap-3">
        <Button disabled={!step} onClick={() => setStep(step-1)}>{t('Zurück', 'Back')}</Button>
        {step < 3 ? <Button variant="primary" onClick={() => setStep(step+1)}>{t('Weiter', 'Next')}</Button> : <Link className={link} to="/system?tab=reports&section=coverage">{t('Sicherungsübersicht', 'Backup coverage')}</Link>}
      </div>
    </div>
  </Card>
}

function Inventory() {
  const { t } = usePrefs()
  const scan = useApi<S['RecoveryScan']>('/system/recovery')
  const pools = useApi<{pools: {name: string; health: string}[]}>('/pools')
  const targets = useBackupTargets()
  const [connect, setConnect] = useState(false)
  return <>
    <Alert tone="warn">{t('Datenplatten nicht initialisieren oder formatieren. Bei RAID 5 oder RAIDZ zuerst alle Mitglieder zuordnen. Die Suche importiert keinen Pool.', 'Do not initialize or format data disks. Identify all members of RAID 5 or RAIDZ first. This scan does not import any pool.')}</Alert>
    <ErrorText error={scan.error || pools.error || targets.error} />
    {scan.loading || pools.loading || targets.busy ? <Loading /> : <div className="grid gap-4 @2xl:grid-cols-3">
      <div><h4 className="mb-1 font-semibold">{t('Aktive Pools', 'Active pools')}</h4>{pools.data && (pools.data.pools.length ? pools.data.pools.map(p => <p key={p.name}>{p.name} · {p.health}</p>) : t('Keine', 'None'))}</div>
      <div><h4 className="mb-1 font-semibold">{t('Weitere ZFS-Pools', 'Other ZFS pools')}</h4>{!scan.data?.available ? t('Suche nicht verfügbar', 'Scan unavailable') : scan.data.candidates.length ? scan.data.candidates.map(p => <p key={p.id}>{p.name} · {p.state} · ID {p.id}</p>) : t('Keine gefunden', 'None found')}</div>
      <div><h4 className="mb-1 font-semibold">{t('Eingehängte Ziele', 'Mounted targets')}</h4>{targets.loaded && (targets.items.length ? targets.items.map(d => <p key={d.id}>{d.name}</p>) : t('Keine', 'None'))}</div>
    </div>}
    <p>{t('Fehlt ein Pool oder ist er nicht aktiv, prüfe die Zuordnung vor der Wiederherstellung. Ein nötiger Import erfolgt separat. Fremde RAID-Verbünde werden hier nicht zusammengesetzt.', 'If a pool is missing or inactive, check disk assignments before restoring. Import separately if needed. Other RAID sets are not assembled here.')}</p>
    <details onToggle={(e) => setConnect(e.currentTarget.open)}>
      <summary className="cursor-pointer py-3 font-semibold">{t('USB-Platte oder Netzwerkfreigabe wieder verbinden', 'Reconnect a USB drive or network share')}</summary>
      <p className="mb-3">{t('Verwende denselben Namen, dieselbe Quelle und bei SMB denselben Benutzernamen. Wähle anschließend „Erneut suchen“ und vergleiche die Ziele. Entferne keine gespeicherte Verbindung.', 'Use the same name, source and, for SMB, username. Then rescan and compare the targets. Keep existing connections.')}</p>
      {connect && <ExternalStorage />}
    </details>
    <div className="flex flex-wrap items-center gap-x-6"><Button icon="refresh" disabled={scan.loading || pools.loading || targets.busy} onClick={() => { void scan.reload(); void pools.reload(); void targets.refresh() }}>{t('Erneut suchen', 'Rescan')}</Button><Link to="/storage" className={link}>{t('Speicher öffnen', 'Open storage')}</Link></div>
  </>
}

function Schedules() {
  const { t } = usePrefs()
  const sync = useApi<S['FileSyncView']>('/file-sync')
  return <>
    <p>{t('Nach der Systemwiederherstellung sind Sync-Zeitpläne angehalten. Vergleiche bei jedem Plan Quelle und Ziel in der Vorschau. Erst erneutes Speichern gibt die Automatik frei.', 'Sync schedules are paused after system recovery. Preview each plan to compare source and destination. Save each plan again to enable automation.')}</p>
    <ErrorText error={sync.error} />
    {sync.loading && <Loading />}
    <ul>{sync.data?.plans?.filter(p => p.source).map(p => <li className="border-b border-current/15 py-2" key={p.revision}>{p.name || p.source} · {p.held ? t('Angehalten', 'Paused') : p.daily || p.onConnect ? t('Automatisch', 'Automatic') : t('Manuell', 'Manual')}</li>)}</ul>
    <p>{t('Öffne unter Synchronisation den Papierkorb, um gesicherte Versionen von den ursprünglichen Laufwerken zurückzuholen. Abweichende Dateien beim beidseitigen Abgleich immer zuerst vergleichen.', 'Open Trash under Sync to recover saved versions from the original drives. Review conflicting files before two-way synchronization.')}</p>
    <Link className={link} to="/backup?tab=sync">{t('Sync-Pläne prüfen', 'Review sync plans')}</Link>
  </>
}
