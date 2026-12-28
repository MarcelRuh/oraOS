import { useState } from 'react'
import { api, enc, type S } from '../api/client'
import { useApi, useInterval } from '../lib/useApi'
import { usePrefs } from '../lib/prefs'
import { archiveTime, backupsByDate } from '../lib/backupDates'
import { bytes } from '../lib/format'
import { Alert, Button, Card, ErrorText, Loading, TextField, Toggle } from '../components/ui'
import { FolderPicker } from '../components/FolderPicker'
import { BackupPlanError } from './BackupPlanError'
import { SourceField, TargetField, useBackupTargets } from './BackupTarget'

const settings = '/folder-backups/settings'
export function FolderBackups() {
  const { t, lang } = usePrefs()
  const view = useApi<S['FolderView']>(settings)
  const targets = useBackupTargets()
  const [draft, setDraft] = useState<S['FolderPlan']>()
  const [error, setError] = useState<unknown>()
  const [day, setDay] = useState('')
  const [pick, setPick] = useState<string>()
  const [source, setSource] = useState<string>()
  const [busy, setBusy] = useState(false)
  const [saved, setSaved] = useState(false)
  const plan = draft ?? view.data?.plan
  const folder = source ?? view.data?.plan.folder
  const running = view.data?.running
  const archives = useApi<{ items: S['SizeEntry'][] }>(folder && !running ? '/folder-backups?folder=' + enc(folder) : null)
  useInterval(() => void view.reload(), 3000, !!running)
  const locked = busy || running
  if (!plan || !view.data)
    return view.error ? (
      <Alert tone="crit">
        {view.error}
        <Button onClick={() => void view.reload()}>{t('Erneut versuchen', 'Retry')}</Button>
      </Alert>
    ) : (
      <Loading />
    )
  const { status } = view.data
  const matches = backupsByDate(archives.data?.items ?? [], day)
  const change = (value: Partial<S['FolderPlan']>) => {
    setDraft({ ...plan, ...value })
    setSaved(false)
  }
  const run = async (mode: 'save' | 'run' | 'restore' | 'load', destination?: string) => {
    if (locked) return
    setBusy(true)
    setError('')
    setSaved(false)
    try {
      if (mode === 'load') {
        view.set(await api.get<S['FolderView']>(settings))
        setDraft(undefined)
        return
      }
      if (mode !== 'restore' && draft) {
        view.set(await api.put<S['FolderView']>(settings, draft))
        setDraft(undefined)
      }
      if (mode === 'save') setSaved(true)
      else await api.post('/folder-backups/' + mode, mode === 'restore' ? { folder, name: pick, destination } : undefined)
      await view.reload()
      await archives.reload()
    } catch (e) {
      setError(e)
    } finally {
      setBusy(false)
    }
  }
  return (
    <div className="space-y-4">
      <BackupPlanError error={error || view.error} reload={() => void run('load')} />
      {running ? (
        <Alert tone="ok">{t('Ordnerauftrag läuft im Hintergrund …', 'Folder job running in the background …')}</Alert>
      ) : saved ? (
        <Alert tone="ok">{t('Zeitplan gespeichert.', 'Schedule saved.')}</Alert>
      ) : (
        status.last && (
          <Alert tone={status.error ? 'crit' : 'ok'}>
            <span className="break-all">
              {new Date(status.last).toLocaleString(lang)} · {status.error || status.result}
              {status.checked && !status.error && t(' · Testwiederherstellung bestanden', ' · Test restore passed')}
            </span>
          </Alert>
        )
      )}
      <div className="grid gap-5 @3xl:grid-cols-2">
        <Card title={t('Ordner sichern', 'Back up folders')} icon="folder">
          <div className="space-y-4 text-sm">
            {plan.paths.map((p) => (
              <div key={p} className="flex items-center justify-between gap-2">
                <span className="break-all">{p}</span>
                <Button disabled={locked} size="sm" onClick={() => change({ paths: plan.paths.filter((x) => x !== p) })}>
                  {t('Entfernen', 'Remove')}
                </Button>
              </div>
            ))}
            <Button icon="folderPlus" disabled={locked || plan.paths.length >= 32} onClick={() => setPick('')}>
              {t('Ordner hinzufügen', 'Add folder')}
            </Button>
            <TargetField
              value={plan.folder}
              onChange={(folder) => change({ folder })}
              targets={targets}
              disabled={locked}
              hint={t(
                'Wähle einen vorhandenen Ordner außerhalb der Quelle oder einen externen Speicher.',
                'Choose an existing folder outside the source or external storage.',
              )}
              placeholder="/DATA/Backups"
              pickTitle={t('Ziel wählen', 'Select target')}
            />
            <Toggle label={t('Jede neue Sicherung testweise wiederherstellen', 'Test restore each new backup')}
              hint={t('Entpackt die Sicherung vorübergehend auf der Systemplatte, auch bei Verschlüsselung. Dafür muss Platz für die entpackten Daten frei sein.', 'Temporarily extracts the backup on the system disk, including encrypted backups. Allow room for the uncompressed data.')}
              checked={!!plan.checkRestore} disabled={locked} onChange={(checkRestore) => change({ checkRestore })} />
            <Toggle label={t('Täglich sichern', 'Daily backup')} checked={plan.enabled} disabled={locked} onChange={(enabled) => change({ enabled })} />
            {plan.enabled && (
              <TextField
                label={t('Uhrzeit am Server', 'Server time')}
                type="time"
                value={plan.time}
                onChange={(e) => change({ time: e.target.value })}
                disabled={locked}
              />
            )}
            {plan.enabled && <TextField type="time" label={t('Start vor (optional)', 'Start before (optional)')} value={plan.until ?? ''} disabled={locked} onChange={e => change({ until: e.target.value })} hint={t('Auch über Mitternacht. Laufende Aufträge dürfen fertig werden.', 'May span midnight. Running jobs finish normally.')} />}
            <p>
              {t(
                'Jeder Lauf erstellt ein vollständiges Archiv. Ältere Sicherungen bleiben erhalten. Links, Papierkorb und Spezialdateien werden ausgelassen. Die Verschlüsselung stellst du unter „Schutz“ ein.',
                'Each run creates a full archive and keeps older copies. Links, trash and special files are excluded. Set encryption under Protection.',
              )}
            </p>
            <div className="flex flex-wrap gap-2">
              <Button disabled={locked || !draft} onClick={() => void run('save')}>
                {t('Speichern', 'Save')}
              </Button>
              <Button variant="primary" disabled={locked || !plan.folder || !plan.paths.length} onClick={() => void run('run')}>
                {draft ? t('Speichern und sichern', 'Save and back up') : t('Jetzt sichern', 'Back up now')}
              </Button>
            </div>
          </div>
        </Card>
        <Card title={t('Ordner wiederherstellen', 'Restore folders')} icon="folder">
          <div className="space-y-4 text-sm">
            <SourceField plan={view.data.plan.folder} path={source} onChange={setSource} targets={targets} onRefresh={() => void archives.reload()} />
            <p>
              {t(
                'Wähle ein Archiv und danach den Zielordner. Die Dateien werden in einem neuen Unterordner abgelegt. Bestehende Dateien bleiben erhalten.',
                'Choose an archive and then its destination. Files go into a new subfolder. Existing files are kept.',
              )}
            </p>
            <TextField type="date" label={t('Stand am Ende des Tages', 'Restore as of the end of the day')} value={day} disabled={locked} onChange={e => setDay(e.target.value)}
              hint={t('Zeigt die letzte verfügbare Sicherung bis zu diesem Tag in deiner Ortszeit.', 'Shows the latest backup up to that date in your local time.')} />
            {day && <Button size="sm" onClick={() => setDay('')}>{t('Alle Sicherungen', 'All backups')}</Button>}
            {day && !!archives.data?.items.length && !matches.length && <p role="status">{t('Bis zu diesem Tag liegt keine Sicherung vor.', 'No backup available on or before this day.')}</p>}
            <ErrorText error={archives.error} />
            {archives.loading && <Loading />}
            {archives.data?.items.length === 0 && <p>{t('Hier liegen noch keine Ordnersicherungen.', 'No folder backups here yet.')}</p>}
            {matches.map((x) => (
                <div key={x.path} className="space-y-2 border-t border-current/10 pt-3">
                  <p className="break-all">
                    <strong className="block">{archiveTime(x.path)?.toLocaleString(lang)}</strong>
                    {x.path} · {bytes(x.bytes, lang)}
                  </p>
                  <Button size="sm" disabled={locked} onClick={() => setPick(x.path)}>
                    {t('Wiederherstellen …', 'Restore …')}
                  </Button>
                </div>
              ))}
          </div>
        </Card>
      </div>
      {pick !== undefined && (
        <FolderPicker
          title={pick ? t('In neuem Unterordner wiederherstellen', 'Restore to a new subfolder') : t('Quellordner wählen', 'Select source folder')}
          onClose={() => setPick(undefined)}
          onPick={(p) => {
            setPick(undefined)
            if (pick) void run('restore', p)
            else change({ paths: [...new Set([...plan.paths, p])] })
          }}
        />
      )}
    </div>
  )
}
