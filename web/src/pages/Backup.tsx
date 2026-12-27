// Programm „Sicherung“: App-Daten, virtuelle Maschinen, Schutz der Sicherungen
// und Einstellungen (verschlüsselte .oraosbak-Datei herunterladen/einspielen).
// Früher lag das eine im App-Store, das andere unter System.
import { useState } from 'react'
import { navigate, useQuery } from '../lib/router'
import { api, errorText, type S } from '../api/client'
import { useApi } from '../lib/useApi'
import { useEvents } from '../lib/events'
import { usePrefs } from '../lib/prefs'
import { dateTime } from '../lib/format'
import { Alert, Button, Card, ErrorText, Field, Input, Loading, Modal, PageHeader, Tabs, TextField } from '../components/ui'
import { Backups } from './apps/Backups'
import { VmBackups } from './vms/Backups'
import { BackupProtection } from './BackupProtection'

import { FileSync } from './FileSync'
import { FolderBackups } from './FolderBackups'
import { Migration } from './Migration'

type Tab = 'apps' | 'vms' | 'folders' | 'sync' | 'move' | 'protection' | 'settings'

export function BackupPage() {
  const { t } = usePrefs()
  const requested = useQuery('tab')
  const [chosen, choose] = useState<Tab>('apps')
  // Hinweise verlinken diese Reiter direkt.
  const linked = requested === 'protection' || requested === 'sync'
  const tab = linked ? requested : chosen
  const setTab = (next: Tab) => {
    choose(next)
    if (linked) navigate('/backup', true)
  }
  return (
    <>
      <PageHeader title={t('Sicherung', 'Backup')} subtitle={t('Apps, virtuelle Maschinen, Ordner und Einstellungen sichern.', 'Back up apps, virtual machines, folders and settings.')} />
      <Tabs<Tab>
        value={tab}
        onChange={setTab}
        tabs={[
          { id: 'apps', label: t('App-Daten', 'App data') },
          { id: 'vms', label: 'VMs' },
          { id: 'folders', label: t('Ordner', 'Folders') },
          { id: 'sync', label: t('Synchronisation', 'Sync') },
          { id: 'move', label: t('Serverumzug', 'Migration') },
          { id: 'protection', label: t('Schutz', 'Protection') },
          { id: 'settings', label: t('Einstellungen', 'Settings') },
        ]}
      />
      <div className="@container">{tab === 'move' ? <Migration settings={<SettingsBackup />} apps={<AppData />} /> : tab === 'folders' ? <FolderBackups /> : tab === 'sync' ? <FileSync /> : tab === 'apps' ? <AppData /> : tab === 'vms' ? <VmBackups /> : tab === 'protection' ? <BackupProtection /> : <SettingsBackup />}</div>
    </>
  )
}

// ---------- App-Daten ----------

function AppData() {
  const { t } = usePrefs()
  const apps = useApi<{ apps: S['App'][] }>('/apps')
  useEvents(['apps.changed', 'job'], (m) => {
    if (m.type === 'job' && (m.data as { state?: string } | undefined)?.state === 'running') return
    void apps.reload()
  })
  if (apps.loading && !apps.data) return <Loading />
  if (apps.error && !apps.data)
    return (
      <Alert tone="crit">
        <p>{apps.error}</p>
        <Button size="sm" icon="refresh" onClick={() => void apps.reload()}>
          {t('Erneut versuchen', 'Try again')}
        </Button>
      </Alert>
    )
  return <Backups apps={apps.data?.apps ?? []} onChanged={() => void apps.reload()} />
}

// ---------- Einstellungen (.oraosbak) ----------

function SettingsBackup() {
  const { t } = usePrefs()
  const [pass, setPass] = useState('')
  const [pass2, setPass2] = useState('')
  const [busy, setBusy] = useState(false)
  const [err, setErr] = useState('')
  const [ok, setOk] = useState(false)

  const [file, setFile] = useState<File | null>(null)
  const [rpass, setRpass] = useState('')
  const [confirmRestore, setConfirmRestore] = useState(false)
  const [rbusy, setRbusy] = useState<'' | 'try' | 'restore'>('')
  const [rerr, setRerr] = useState('')
  // Inhalt der geprüften Datei; done = eingespielt, sonst war es nur der Probelauf.
  const [result, setResult] = useState<{ content: S['SystemBackupContent']; done: boolean } | null>(null)

  const download = async () => {
    setBusy(true)
    setErr('')
    setOk(false)
    try {
      const r = await api.raw('POST', '/system/backup', { passphrase: pass })
      const blob = await r.blob()
      const m = /filename="?([^";]+)"?/.exec(r.headers.get('Content-Disposition') ?? '')
      const name = m?.[1] ?? `oraos-backup-${new Date().toISOString().slice(0, 10)}.oraosbak`
      const url = URL.createObjectURL(blob)
      const a = document.createElement('a')
      a.href = url
      a.download = name
      document.body.appendChild(a)
      a.click()
      a.remove()
      setTimeout(() => URL.revokeObjectURL(url), 10000)
      setOk(true)
      setPass('')
      setPass2('')
    } catch (e) {
      setErr(errorText(e))
    } finally {
      setBusy(false)
    }
  }

  const restore = async (dryRun: boolean) => {
    if (!file) return
    setRbusy(dryRun ? 'try' : 'restore')
    setRerr('')
    setResult(null)
    try {
      const fd = new FormData()
      fd.append('file', file)
      fd.append('passphrase', rpass)
      fd.append('dryRun', String(dryRun))
      const r = await api.raw('POST', '/system/restore', fd)
      setResult({ content: (await r.json()) as S['SystemBackupContent'], done: !dryRun })
      if (!dryRun) setRpass('')
    } catch (e) {
      setRerr(errorText(e))
    } finally {
      setRbusy('')
      setConfirmRestore(false)
    }
  }

  return (
    <div className="grid gap-6 lg:grid-cols-2">
      <Card title={t('Einstellungen sichern', 'Back up settings')} icon="download">
        <div className="space-y-4">
          <p className="text-sm text-stone-600 dark:text-stone-400">
            {t('Die verschlüsselte Sicherungsdatei enthält Konten, Freigaben, App-Einstellungen, Benachrichtigungen und die Schlüssel für App- und VM-Sicherungen. Deine Dateien bleiben auf den Festplatten.', 'The encrypted backup includes accounts, shares, app settings, notifications and the keys for app and VM backups. Your files stay on the disks.')}
          </p>
          <TextField label={t('Passwort für die Sicherung', 'Backup password')} type="password" autoComplete="new-password" hint={t('Mindestens 8 Zeichen. Ohne dieses Passwort lässt sich die Sicherung nicht öffnen – gut aufheben!', 'At least 8 characters. The backup cannot be opened without it – keep it safe!')} disabled={busy} value={pass} onChange={(e) => setPass(e.target.value)} />
          <TextField label={t('Passwort wiederholen', 'Repeat password')} type="password" autoComplete="new-password" disabled={busy} value={pass2} error={pass2 && pass2 !== pass ? t('Die Passwörter stimmen nicht überein.', 'Passwords do not match.') : undefined} onChange={(e) => setPass2(e.target.value)} />
          {ok && <Alert tone="ok">{t('Sicherung heruntergeladen. Lege sie an einem sicheren Ort ab, z. B. auf einem USB-Stick.', 'Backup downloaded. Store it somewhere safe, e.g. on a USB stick.')}</Alert>}
          <ErrorText error={err} />
          <Button variant="primary" icon="download" busy={busy} disabled={[...pass].length < 8 || pass !== pass2} onClick={() => void download()}>
            {t('Sicherung herunterladen', 'Download backup')}
          </Button>
        </div>
      </Card>
      <Card title={t('Sicherung wiederherstellen', 'Restore backup')} icon="upload">
        {result?.done ? (
          <Alert tone="ok" title={t('Sicherung geprüft', 'Backup verified')}>
            <BackupContent content={result.content} />
            <p className="mt-2">{t('oraOS startet jetzt neu und übernimmt die Einstellungen. Melde dich danach mit den Zugangsdaten aus der Sicherung an.', 'oraOS now restarts and applies the settings. Afterwards sign in with the credentials from the backup.')}</p>
          </Alert>
        ) : (
          <div className="space-y-4">
            <p className="text-sm text-stone-600 dark:text-stone-400">{t('Übernimmt die Einstellungen aus der Sicherung. Dateien auf den Festplatten bleiben unverändert. Passkeys und Energieoptionen musst du danach neu einrichten.', 'Applies settings from the backup. Files on the disks stay unchanged. Set up passkeys and power options again afterwards.')}</p>
            <Field label={t('Sicherungsdatei (.oraosbak)', 'Backup file (.oraosbak)')} htmlFor="restore-file">
              <Input id="restore-file" type="file" accept=".oraosbak,application/octet-stream" disabled={rbusy !== ''} onChange={(e) => { setFile(e.target.files?.[0] ?? null); setResult(null); setRerr('') }} />
            </Field>
            <TextField label={t('Passwort der Sicherung', 'Backup password')} type="password" autoComplete="off" disabled={rbusy !== ''} value={rpass} onChange={(e) => setRpass(e.target.value)} />
            <ErrorText error={rerr} />
            {result && (
              <Alert tone="ok" title={t('Probelauf erfolgreich', 'Trial run successful')}>
                <BackupContent content={result.content} />
                <p className="mt-2">{t('An diesem Server wurde nichts geändert.', 'Nothing was changed on this server.')}</p>
              </Alert>
            )}
            <div className="flex flex-wrap gap-2">
              <Button icon="shield" busy={rbusy === 'try'} disabled={!file || rpass === '' || rbusy !== ''} onClick={() => void restore(true)}>
                {t('Nur prüfen', 'Check only')}
              </Button>
              <Button variant="danger" icon="upload" busy={rbusy === 'restore'} disabled={!file || rpass === '' || rbusy !== ''} onClick={() => setConfirmRestore(true)}>
                {t('Wiederherstellen', 'Restore')}
              </Button>
            </div>
          </div>
        )}
      </Card>
      {file && (
        <Modal open={confirmRestore} closeDisabled={rbusy !== ''} onClose={() => setConfirmRestore(false)} title={t('Einstellungen ersetzen?', 'Replace settings?')}
          footer={<>
            <Button disabled={rbusy !== ''} onClick={() => setConfirmRestore(false)}>{t('Abbrechen', 'Cancel')}</Button>
            <Button variant="danger" busy={rbusy !== ''} onClick={() => void restore(false)}>{t('Einstellungen ersetzen', 'Replace settings')}</Button>
          </>}>
          <p>{t(`„${file.name}“ ersetzt die aktuellen Konten, Freigaben und Einstellungen. Danach startet der oraOS-Dienst neu.`, `“${file.name}” replaces the current accounts, shares and settings. The oraOS service then restarts.`)}</p>
        </Modal>
      )}
    </div>
  )
}

function BackupContent({ content: c }: { content: S['SystemBackupContent'] }) {
  const { t, lang } = usePrefs()
  return (
    <>
      <p>{t(`Gerät „${c.hostname}“, Version ${c.version}, erstellt ${dateTime(c.createdAt, lang)}.`, `Device “${c.hostname}”, version ${c.version}, created ${dateTime(c.createdAt, lang)}.`)}</p>
      {c.apps?.length > 0 && <p>Apps: {c.apps.join(', ')}</p>}
      <p>{c.backupKey ? t('Enthält den Schlüssel für verschlüsselte App- und VM-Sicherungen.', 'Contains the key for encrypted app and VM backups.') : t('Enthält keinen Schlüssel für App- und VM-Sicherungen.', 'Does not contain a key for app and VM backups.')}</p>
    </>
  )
}
