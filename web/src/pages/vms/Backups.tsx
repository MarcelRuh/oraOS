// Sicherungen von ausgeschalteten VMs. Bei der Wiederherstellung bleibt die
// ursprüngliche Maschine unverändert, auch wenn sie noch vorhanden ist.
import { useId, useState } from 'react'
import { api, enc, errorText, type S } from '../../api/client'
import { useApi, useInterval } from '../../lib/useApi'
import { usePrefs } from '../../lib/prefs'
import { bytes, dateTime } from '../../lib/format'
import { Alert, Button, Card, Empty, ErrorText, Field, IconButton, Input, Loading, Modal, TextField, Toggle } from '../../components/ui'
import { FolderPicker } from '../../components/FolderPicker'
import type { Vm, VmList } from './types'

type Settings = S['VMBackupSettings']
type Plan = S['VMBackupUpdate']
type Backup = S['VMBackupInfo']

function Folder({ value, onChange, disabled }: { value: string; onChange: (path: string) => void; disabled: boolean }) {
  const { t } = usePrefs()
  const id = useId()
  const [pick, setPick] = useState(false)
  return (
    <>
      <Field
        label={t('Zielordner', 'Target folder')}
        htmlFor={id}
        hint={t(
          'Das Archiv enthält auch Schlüssel und ist unverschlüsselt. Wähle einen geschützten Ordner auf einem anderen Laufwerk.',
          'Archives contain keys and are not encrypted. Choose a private folder on another drive.',
        )}
      >
        <div className="flex items-center gap-2">
          <Input
            id={id}
            aria-describedby={id + '-hint'}
            className="min-w-0 flex-1 font-mono"
            autoComplete="off"
            spellCheck={false}
            disabled={disabled}
            value={value}
            onChange={(e) => onChange(e.target.value)}
            placeholder="/DATA/Backups"
          />
          <Button disabled={disabled} icon="folder" onClick={() => setPick(true)} aria-label={t('Ordner wählen', 'Choose folder')} />
        </div>
      </Field>
      {pick && (
        <FolderPicker
          value={value || undefined}
          title={t('Zielordner für VM-Sicherungen', 'VM backup folder')}
          onPick={(path) => {
            onChange(path)
            setPick(false)
          }}
          onClose={() => setPick(false)}
        />
      )}
    </>
  )
}

function Wait() {
  const { t } = usePrefs()
  return <Alert>{t('Das kann bei großen Platten länger dauern. Lass diesen Tab geöffnet.', 'Large disks can take a while. Keep this tab open.')}</Alert>
}

export function VmBackupDialog({ vm, onClose }: { vm: Vm; onClose: () => void }) {
  const { t, lang } = usePrefs()
  const settings = useApi<Settings>('/vm-backups/settings')
  const [path, setPath] = useState<string>()
  const [err, setErr] = useState('')
  const [busy, setBusy] = useState(false)
  const [result, setResult] = useState<S['VMBackupResult']>()
  const folder = path ?? settings.data?.folder ?? ''
  useInterval(() => {
    if (settings.data?.running) void settings.reload()
  }, 5000)
  const backup = async () => {
    if (busy || !folder.trim()) return
    setBusy(true)
    setErr('')
    try {
      setResult(await api.post<S['VMBackupResult']>(`/vms/${enc(vm.id)}/backup`, { folder: folder.trim() }))
    } catch (e) {
      setErr(errorText(e))
    } finally {
      setBusy(false)
    }
  }
  return (
    <Modal
      open
      onClose={onClose}
      closeDisabled={busy}
      title={t(`„${vm.name}“ sichern`, `Back up “${vm.name}”`)}
      footer={
        <>
          <Button disabled={busy} onClick={onClose}>
            {result ? t('Fertig', 'Done') : t('Abbrechen', 'Cancel')}
          </Button>
          {!result && (
            <Button variant="primary" icon="backup" busy={busy} disabled={!folder.trim() || settings.data?.running} onClick={() => void backup()}>
              {t('Jetzt sichern', 'Back up now')}
            </Button>
          )}
        </>
      }
    >
      {result ? (
        <Alert tone="ok" title={t('Sicherung gespeichert', 'Backup saved')}>
          <p className="break-all">
            {folder.trim().replace(/\/$/, '')}/{result.file} · {bytes(result.size, lang)}
          </p>
          <p>{t('Unter „Sicherung → VMs“ kannst du diesen Ordner öffnen und die VM wiederherstellen.', 'Open this folder under “Backup → VMs” to restore the VM.')}</p>
        </Alert>
      ) : (
        <>
          <p>{t('Die Sicherung umfasst die virtuelle Platte, Einstellungen und gegebenenfalls ISO, UEFI und TPM.', 'The backup includes the virtual disk, settings and, if present, ISO, UEFI and TPM.')}</p>
          <ErrorText error={settings.error} />
          <Folder value={folder} onChange={setPath} disabled={busy} />
          {settings.data?.running && <Alert>{t('Der Sicherungsplan läuft gerade. Versuche es danach erneut.', 'The scheduled backup is running. Please try again later.')}</Alert>}
          {busy && <Wait />}
          <ErrorText error={err} />
        </>
      )}
    </Modal>
  )
}

export function VmBackups() {
  const { t } = usePrefs()
  const settings = useApi<Settings>('/vm-backups/settings')
  const list = useApi<VmList>('/vms')
  const s = settings.data
  useInterval(() => void settings.reload(), s?.running ? 3000 : 30000)
  const reload = () => {
    void settings.reload()
    void list.reload()
  }
  if (!s && settings.loading) return <Loading />
  return (
    <div className="space-y-6">
      {(settings.error || list.error) && (
        <Alert tone="crit">
          <p>{settings.error || list.error}</p>
          <Button icon="refresh" size="sm" onClick={reload}>
            {t('Erneut versuchen', 'Try again')}
          </Button>
        </Alert>
      )}
      {s && (
        <>
          <Schedule s={s} items={list.data?.items ?? []} reload={settings.reload} />
          <Archives s={s} items={list.data?.items ?? []} reload={reload} />
        </>
      )}
    </div>
  )
}

function planOf(s: Settings): Plan {
  return { enabled: s.enabled, folder: s.folder, time: s.time, keep: s.keep, vms: s.vms ?? [] }
}

function Schedule({ s, items, reload }: { s: Settings; items: Vm[]; reload: () => Promise<void> }) {
  const { t, lang } = usePrefs()
  const [draft, setDraft] = useState<Plan>()
  const [err, setErr] = useState('')
  const [message, setMessage] = useState('')
  const [busy, setBusy] = useState<'' | 'save' | 'run'>('')
  const f = draft ?? planOf(s)
  const dirty = JSON.stringify(f) !== JSON.stringify(planOf(s))
  const set = (p: Partial<Plan>) => {
    setDraft({ ...f, ...p })
    setErr('')
    setMessage('')
  }
  const locked = Boolean(s.running || busy)
  const missing = f.vms.filter((id) => !items.some((vm) => vm.id === id))
  const valid = (!f.enabled || !!f.folder.trim()) && !!f.time && Number.isInteger(f.keep) && f.keep >= 1 && f.keep <= 365

  const submit = async (action: 'save' | 'run') => {
    if (locked) return
    setBusy(action)
    setErr('')
    setMessage('')
    try {
      if (action === 'save') {
        await api.put<Settings>('/vm-backups/settings', { ...f, folder: f.folder.trim() })
        await reload()
        setDraft(undefined)
        setMessage(t('Zeitplan gespeichert.', 'Schedule saved.'))
      } else {
        await api.post('/vm-backups/run')
        await reload()
      }
    } catch (e) {
      setErr(errorText(e))
    } finally {
      setBusy('')
    }
  }
  return (
    <Card icon="backup" title={t('VM-Sicherungen', 'VM backups')}>
      <div className="space-y-4">
        <Toggle
          checked={f.enabled}
          disabled={locked}
          onChange={(enabled) => set({ enabled })}
          label={t('Jeden Tag automatisch sichern', 'Back up automatically every day')}
          hint={t('Fahre die VMs vorher herunter. Laufende Maschinen bleiben an und werden übersprungen.', 'Shut down the VMs first. Running machines stay on and are skipped.')}
        />
        <Folder value={f.folder} onChange={(folder) => set({ folder })} disabled={locked} />
        <div className="grid gap-4 @md:grid-cols-2">
          <TextField type="time" required value={f.time} label={t('Uhrzeit am Server', 'Server time')} disabled={locked} onChange={(e) => set({ time: e.target.value })} />
          <TextField
            type="number"
            inputMode="numeric"
            min={1}
            max={365}
            value={Number.isNaN(f.keep) ? '' : f.keep}
            label={t('Sicherungen je VM aufbewahren', 'Backups to keep per VM')}
            hint={t('1 bis 365. Auch manuelle Sicherungen im Zielordner zählen und können gelöscht werden.', '1 to 365. Manual backups in this folder also count and can be deleted.')}
            disabled={locked}
            onChange={(e) => set({ keep: e.target.valueAsNumber })}
          />
        </div>
        <fieldset disabled={locked} className="space-y-1">
          <legend className="font-medium">{t('Welche VMs?', 'Which VMs?')}</legend>
          <p className="text-sm">{f.vms.length ? t(`${f.vms.length} ausgewählt`, `${f.vms.length} selected`) : t('Ohne Auswahl werden alle VMs berücksichtigt.', 'Leave empty to include all VMs.')}</p>
          <div className="grid gap-x-4 @md:grid-cols-2">
            {[...items, ...missing.map((id) => ({ id, name: id + t(' (nicht verfügbar)', ' (unavailable)') }))].map((vm) => (
              <label key={vm.id} className="flex min-h-11 items-center gap-2 text-sm">
                <input
                  type="checkbox"
                  className="size-4 shrink-0 accent-brand-600"
                  checked={f.vms.includes(vm.id)}
                  onChange={(e) => set({ vms: e.target.checked ? [...f.vms, vm.id] : f.vms.filter((id) => id !== vm.id) })}
                />
                <span className="break-all">{vm.name}</span>
              </label>
            ))}
          </div>
        </fieldset>
        {s.running ? (
          <Alert>{t('Sicherung läuft …', 'Backup in progress …')}</Alert>
        ) : (
          <>
            {!!s.lastRun && (
              <p className="text-sm">
                {t('Letzter Lauf', 'Last run')} · {dateTime(new Date(s.lastRun * 1000).toISOString(), lang)}
              </p>
            )}
            <ErrorText error={s.lastError ?? ''} />
          </>
        )}
        <ErrorText error={err} />
        {message && <Alert tone="ok">{message}</Alert>}
        <div className="flex flex-wrap justify-end gap-2">
          <Button icon="backup" disabled={locked || dirty || !s.folder} busy={busy === 'run'} onClick={() => void submit('run')}>
            {t('Jetzt sichern', 'Back up now')}
          </Button>
          <Button icon="check" variant="primary" disabled={locked || !dirty || !valid} busy={busy === 'save'} onClick={() => void submit('save')}>
            {t('Speichern', 'Save')}
          </Button>
        </div>
      </div>
    </Card>
  )
}

type Action = { backup: Backup; folder: string; remove: boolean }

function Archives({ s, items, reload }: { s: Settings; items: Vm[]; reload: () => void }) {
  const { t } = usePrefs()
  const [path, setPath] = useState<string>()
  const folder = path ?? s.folder
  const [pick, setPick] = useState(false)
  const [action, setAction] = useState<Action>()
  const [revision, refresh] = useState(0)
  const [message, setMessage] = useState('')
  return (
    <Card title={t('Vorhandene Sicherungen', 'Saved backups')} icon="folder">
      <div className="space-y-4">
        <div className="flex flex-wrap items-center gap-2">
          <p className="min-w-0 flex-1 basis-40 font-mono text-sm break-all">{folder || t('Wähle den Ordner mit deinen Sicherungen.', 'Choose your backup folder.')}</p>
          {path && path !== s.folder && (
            <Button size="sm" onClick={() => setPath(undefined)}>
              {t('Zum Zielordner', 'Use target folder')}
            </Button>
          )}
          <Button icon="folder" size="sm" onClick={() => setPick(true)}>
            {t('Ordner öffnen', 'Open folder')}
          </Button>
        </div>
        {message && <Alert tone="ok">{message}</Alert>}
        {folder && <BackupList key={JSON.stringify([folder, s.running, s.lastRun, revision])} folder={folder} running={!!s.running} select={setAction} />}
      </div>
      {pick && (
        <FolderPicker
          value={folder || undefined}
          title={t('Sicherungsordner öffnen', 'Open backup folder')}
          onPick={(p) => {
            setPath(p)
            setMessage('')
            setPick(false)
          }}
          onClose={() => setPick(false)}
        />
      )}
      {action && (
        <ArchiveDialog
          action={action}
          items={items}
          onClose={() => setAction(undefined)}
          done={(msg) => {
            setAction(undefined)
            setMessage(msg)
            refresh((n) => n + 1)
            reload()
          }}
        />
      )}
    </Card>
  )
}

function BackupList({ folder, running, select }: { folder: string; running: boolean; select: (action: Action) => void }) {
  const { t, lang } = usePrefs()
  const list = useApi<S['VMBackupList']>(`/vm-backups?folder=${enc(folder)}`)
  const entries = list.data?.backups ?? []
  return (
    <>
      <Button size="sm" icon="refresh" onClick={() => void list.reload()}>
        {t('Aktualisieren', 'Refresh')}
      </Button>
      {list.loading ? (
        <Loading />
      ) : list.error ? (
        <ErrorText error={list.error} />
      ) : entries.length === 0 ? (
        <Empty icon="backup" title={t('Keine VM-Sicherungen gefunden', 'No VM backups found')} />
      ) : (
        <ul className="divide-y divide-stone-200 dark:divide-ora-purple/15">
          {entries.map((b) => (
            <li key={b.file} className="flex flex-wrap items-center gap-2 py-3">
              <div className="min-w-0 flex-1 basis-48">
                <p className="font-medium break-words">{b.diskGiB ? b.name : t('Beschädigte Sicherung', 'Damaged backup')}</p>
                <p className="text-xs">
                  {dateTime(b.createdAt, lang)} · {bytes(b.size, lang)}
                  {b.diskGiB > 0 && ` · ${t('Platte', 'Disk')} ${b.diskGiB} GiB`}
                </p>
              </div>
              <div className="flex items-center gap-1">
                <Button icon="undo" size="sm" disabled={running || !b.diskGiB} onClick={() => select({ backup: b, folder, remove: false })}>
                  {t('Wiederherstellen', 'Restore')}
                </Button>
                <IconButton icon="trash" label={t(`Sicherung von ${b.name} löschen`, `Delete backup of ${b.name}`)} disabled={running} onClick={() => select({ backup: b, folder, remove: true })} />
              </div>
            </li>
          ))}
        </ul>
      )}
    </>
  )
}

function ArchiveDialog({ action: { backup: b, folder, remove }, items, onClose, done }: { action: Action; items: Vm[]; onClose: () => void; done: (msg: string) => void }) {
  const { t, lang } = usePrefs()
  const [name, setName] = useState(() => (items.some((vm) => vm.name.toLowerCase() === b.name.toLowerCase()) ? b.name.slice(0, 34).trimEnd() + t(' Kopie', ' Copy') : b.name))
  const [err, setErr] = useState('')
  const [busy, setBusy] = useState(false)
  const execute = async () => {
    if (busy) return
    setBusy(true)
    setErr('')
    try {
      if (remove) {
        await api.del(`/vm-backups?folder=${enc(folder)}&file=${enc(b.file)}`)
        done(t(`Sicherung von „${b.name}“ gelöscht.`, `Deleted backup of “${b.name}”.`))
      } else {
        const restored = await api.post<Vm>('/vm-backups/restore', { folder, file: b.file, name: name.trim() })
        done(t(`„${restored.name}“ wurde als ausgeschaltete VM wiederhergestellt.`, `Restored “${restored.name}” as a powered-off VM.`))
      }
    } catch (e) {
      setErr(errorText(e))
      setBusy(false)
    }
  }
  return (
    <Modal
      open
      title={remove ? t('Sicherung löschen?', 'Delete backup?') : t('VM wiederherstellen', 'Restore VM')}
      onClose={onClose}
      closeDisabled={busy}
      footer={
        <>
          <Button onClick={onClose} disabled={busy} data-autofocus={remove || undefined}>
            {t('Abbrechen', 'Cancel')}
          </Button>
          <Button icon={remove ? 'trash' : 'undo'} variant={remove ? 'danger' : 'primary'} busy={busy} disabled={!remove && !name.trim()} onClick={() => void execute()}>
            {remove ? t('Löschen', 'Delete') : t('Wiederherstellen', 'Restore')}
          </Button>
        </>
      }
    >
      <p>
        {b.name} · {dateTime(b.createdAt, lang)} · {bytes(b.size, lang)}
      </p>
      <p className="break-all font-mono text-xs">{b.file}</p>
      {remove ? (
        <Alert tone="warn">{t('Die Sicherung wird endgültig gelöscht.', 'The backup will be permanently deleted.')}</Alert>
      ) : (
        <>
          <p>
            {t(
              `Die neue VM braucht ${b.diskGiB} GiB für ihre Platte und gegebenenfalls Platz für die ISO. Bestehende VMs bleiben unverändert.`,
              `The new VM needs ${b.diskGiB} GiB for its disk plus space for any ISO. Existing VMs stay unchanged.`,
            )}
          </p>
          <TextField label={t('Name der neuen VM', 'New VM name')} required data-autofocus maxLength={40} disabled={busy} value={name} onChange={(e) => setName(e.target.value)} />
        </>
      )}
      {busy && !remove && <Wait />}
      <ErrorText error={err} />
    </Modal>
  )
}
