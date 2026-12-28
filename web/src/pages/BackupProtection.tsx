// Bereich „Schutz“ im Programm „Sicherung“: Verschlüsselung mit Schlüsseldatei,
// regelmäßige Prüfung und Testwiederherstellung. Die Bausteine für den
// Prüfstand einer Sicherung nutzen auch die Listen der Apps und VMs.
// Der geheime Schlüssel steht nur im geöffneten Dialog und nirgends sonst.
import { useId, useMemo, useRef, useState, type FormEvent } from 'react'
import { api, ApiError, errorText, sessionEnd, type S } from '../api/client'
import { useApi, useInterval } from '../lib/useApi'
import { useEvents } from '../lib/events'
import { usePrefs } from '../lib/prefs'
import { dateTime } from '../lib/format'
import { Alert, Badge, Bar, Button, Card, cx, Details, ErrorText, Field, IconButton, Input, Loading, Modal, Select, TextArea, TextField, Toggle } from '../components/ui'
import { Icon } from '../components/icons'
import type { T } from './apps/form'

type Protection = S['BackupProtection']
type Kind = S['BackupCheck']['kind']
type Mode = S['BackupCheck']['mode']
type Stored = { file: string; encrypted: boolean; problem?: string }

const at = (unix: number, lang: 'de' | 'en') => dateTime(new Date(unix * 1000).toISOString(), lang)
const checkKey = (kind: string, folder: string, file: string) => JSON.stringify([kind, folder.replace(/\/+$/, ''), file])
const shortKey = (key: string) => (key.length > 20 ? `${key.slice(0, 10)}…${key.slice(-6)}` : key)

/* ---------------------------------------------------------------- Prüfstand */

export function useBackupChecks() {
  const { data, error, reload } = useApi<S['BackupChecks']>('/backup-checks')
  const running = !!data?.running
  useEvents(['backups'], () => void reload())
  // Falls eine Meldung verloren geht, holt der Takt den Stand nach.
  useInterval(() => void reload(), running ? 5000 : 60000)
  const byFile = useMemo(() => new Map((data?.checks ?? []).map((c) => [checkKey(c.kind, c.folder, c.file), c])), [data])
  return { data, error, reload, running, byFile }
}
export type BackupChecks = ReturnType<typeof useBackupChecks>

export function BackupBadges({ backup: b }: { backup: Stored }) {
  const { t } = usePrefs()
  return (
    <>
      {b.encrypted && (
        <Badge>
          <Icon name="lock" className="size-3.5" />
          {t('verschlüsselt', 'encrypted')}
        </Badge>
      )}
      {b.problem && <Badge tone={b.problem === 'backup_invalid' ? 'crit' : 'warn'}>{b.problem === 'backup_key_missing' ? t('Schlüssel fehlt', 'Key missing') : b.problem === 'backup_invalid' ? t('beschädigt', 'damaged') : t('nicht lesbar', 'not readable')}</Badge>}
    </>
  )
}

// Eine Zeile je Sicherung. Der Wechsel von „wird geprüft“ zum Ergebnis wird vorgelesen.
export function BackupCheckLine({ kind, folder, backup: b, checks }: { kind: Kind; folder: string; backup: Stored; checks: BackupChecks }) {
  const { t, lang } = usePrefs()
  const key = checkKey(kind, folder, b.file)
  const now = checks.data?.progress
  const last = checks.byFile.get(key)
  const when = last ? at(last.checkedAt, lang) : ''
  let text = ''
  let bad = false
  if (now && checkKey(now.kind, now.folder, now.file) === key) {
    text = now.mode === 'restore' ? t('Wird testweise wiederhergestellt …', 'Trial restore in progress …') : t('Wird geprüft …', 'Being checked …')
  } else if (b.problem === 'backup_key_missing') {
    text = t('Lies unter „Schutz“ die passende Schlüsseldatei ein, um diese Sicherung zu öffnen.', 'Import the matching key file under “Protection” to open this backup.')
  } else if (last && !last.ok) {
    bad = true
    text = `${last.mode === 'restore' ? t(`Testwiederherstellung am ${when} fehlgeschlagen`, `Trial restore failed on ${when}`) : t(`Prüfung am ${when} fehlgeschlagen`, `Check failed on ${when}`)}${last.error ? `: ${last.error}` : ''}`
  } else if (last) {
    text = last.mode === 'restore' ? t(`Testwiederherstellung am ${when} erfolgreich`, `Trial restore succeeded on ${when}`) : t(`Geprüft am ${when}: in Ordnung`, `Checked on ${when}: OK`)
    if (last.boot) text += ' · ' + (last.boot === 'passed' ? t('Teststart erfolgreich', 'Boot test passed') : last.boot === 'failed' ? t('Teststart fehlgeschlagen', 'Boot test failed') : t('Teststart übersprungen', 'Boot test skipped'))
    if (last.note && last.boot) text += ' · ' + last.note
    else if (last.note) text += ` · ${t('Keine Testwiederherstellung', 'No trial restore')}: ${last.note}`
  } else if (checks.data) {
    text = t('Noch nicht geprüft', 'Not checked yet')
  }
  return (
    <p aria-live="polite" className={cx('mt-0.5 text-xs break-words', bad ? 'text-red-700 dark:text-red-300' : 'text-stone-500 dark:text-stone-400')}>
      {text}
    </p>
  )
}

export function BackupCheckButton({ name, date, disabled, onClick }: { name: string; date: string; disabled?: boolean; onClick: () => void }) {
  const { t, lang } = usePrefs()
  return <IconButton icon="shield" label={t(`Sicherung von ${name} vom ${dateTime(date, lang)} prüfen`, `Check backup of ${name} from ${dateTime(date, lang)}`)} disabled={disabled} onClick={onClick} />
}

export function BackupCheckDialog({ kind, folder, file, name, checks, onClose }: { kind: Kind; folder: string; file: string; name: string; checks: BackupChecks; onClose: () => void }) {
  const { t } = usePrefs()
  const id = useId()
  const [boot, setBoot] = useState(false)
  const [mode, setMode] = useState<Mode>('check')
  const [busy, setBusy] = useState(false)
  const [err, setErr] = useState('')
  const start = async () => {
    setBusy(true)
    setErr('')
    try {
      await api.post('/backup-checks', { kind, folder, file, mode, boot: boot && mode === 'restore' && kind === 'app' })
      void checks.reload()
      onClose()
    } catch (e) {
      setErr(errorText(e))
      setBusy(false)
    }
  }
  const options: { mode: Mode; label: string; hint: string }[] = [
    { mode: 'check', label: t('Prüfen', 'Check'), hint: t('Liest die ganze Sicherung und findet beschädigte oder veränderte Stellen.', 'Reads the entire backup and finds damaged or altered parts.') },
    {
      mode: 'restore',
      label: t('Testweise wiederherstellen', 'Trial restore'),
      hint: t(
        'Entpackt sie zusätzlich in einen vorübergehenden Ordner, der danach wieder verschwindet. Braucht freien Speicherplatz. Vorhandene Apps, VMs und Daten bleiben unverändert.',
        'Also unpacks it into a temporary folder that is removed afterwards. Needs free storage space. Existing apps, VMs and data stay unchanged.',
      ),
    },
  ]
  return (
    <Modal
      open
      onClose={onClose}
      closeDisabled={busy}
      title={t(`Sicherung von „${name}“ prüfen`, `Check backup of “${name}”`)}
      footer={
        <>
          <Button variant="ghost" disabled={busy} onClick={onClose}>
            {t('Abbrechen', 'Cancel')}
          </Button>
          <Button variant="primary" icon="shield" busy={busy} disabled={checks.running} onClick={() => void start()}>
            {t('Starten', 'Start')}
          </Button>
        </>
      }
    >
      <p className="font-mono text-xs break-all text-stone-500 dark:text-stone-400">{file}</p>
      <fieldset disabled={busy} className="space-y-2">
        <legend className="mb-1 text-sm font-medium">{t('Was soll passieren?', 'What should happen?')}</legend>
        {options.map((o) => (
          <label key={o.mode} className="flex min-h-11 items-start gap-3 py-1 text-sm">
            <input type="radio" name={id} className="mt-0.5 size-4 shrink-0 accent-brand-600" checked={mode === o.mode} aria-describedby={`${id}-${o.mode}`} onChange={() => setMode(o.mode)} />
            <span>
              <span className="font-medium">{o.label}</span>
              <span id={`${id}-${o.mode}`} className="block text-stone-600 dark:text-stone-400">
                {o.hint}
              </span>
            </span>
          </label>
        ))}
      </fieldset>
      {kind === 'app' && mode === 'restore' && <TrialToggle value={boot} disabled={busy || checks.running} change={setBoot} />}
      {checks.running ? (
        <Alert>{t('Es läuft schon eine Prüfung. Warte, bis sie fertig ist.', 'A check is already running. Wait until it has finished.')}</Alert>
      ) : (
        <p className="text-sm text-stone-600 dark:text-stone-400">{t('Das läuft auf dem Server weiter, auch wenn du dieses Fenster schließt.', 'This continues on the server even if you close this window.')}</p>
      )}
      <ErrorText error={err} />
    </Modal>
  )
}

/* ---------------------------------------------------------------- Seite */

export function BackupProtection() {
  const { t } = usePrefs()
  const { data, error, loading, reload, set } = useApi<Protection>('/backup-protection')
  const checks = useBackupChecks()
  const refresh = async () => {
    await reload()
    void checks.reload()
  }
  if (loading && !data) return <Loading />
  if (!data)
    return (
      <Alert tone="crit">
        <p>{error}</p>
        <Button size="sm" icon="refresh" onClick={() => void refresh()}>
          {t('Erneut versuchen', 'Try again')}
        </Button>
      </Alert>
    )
  const onSaved = (p: Protection) => {
    set(p)
    void checks.reload()
  }
  return (
    <div className="grid gap-6 @4xl:grid-cols-[minmax(0,1fr)_20rem]">
      <div className="min-w-0 space-y-6">
        {error && <Alert tone="crit">{error}</Alert>}
        <EncryptionCard data={data} reload={refresh} onSaved={onSaved} t={t} />
        <ScheduleCard data={data} reload={refresh} onSaved={onSaved} t={t} />
      </div>
      <div className="min-w-0 space-y-6">
        <StatusCard checks={checks} />
      </div>
    </div>
  )
}

// Gesendet wird immer der ganze Stand, geändert nur ein Teil. Deshalb wird
// nacheinander gespeichert und jedes Mal auf dem Stand des Servers aufgebaut.
let saving: Promise<unknown> = Promise.resolve()
const settingsChanged = (e: unknown) => e instanceof ApiError && e.code === 'backup_settings_changed'
const saveError = (e: unknown, t: T) =>
  settingsChanged(e)
    ? t('Der Sicherungsschutz wurde zwischenzeitlich geändert. Prüfe den aktuellen Stand, bevor du erneut speicherst.', 'Backup protection has changed. Check the current settings before saving again.')
    : errorText(e)
const save = (change: Partial<Protection>, seen?: Protection, keySaved = false) => {
  const session = sessionEnd()
  const next = saving.then(async () => {
    session.throwIfAborted()
    const { encrypt, key, checkDays, checkTime, checkRestore, checkBoot } = await api.get<Protection>('/backup-protection')
    session.throwIfAborted()
    // Beim Schlüsselwechsel gilt der angezeigte Stand. Nur der Prüfplan
    // darf den zuletzt auf dem Server gewählten Schlüssel direkt übernehmen.
    const expected = { encrypt: seen?.encrypt ?? encrypt, key: seen?.key ?? key, checkDays, checkTime, checkRestore, checkBoot }
    return api.put<Protection>('/backup-protection', { ...expected, ...change, keySaved, expected })
  })
  saving = next.catch(() => {})
  return next
}

/* ---------------------------------------------------------------- Verschlüsselung */

function KeySaved({ checked, onChange, t }: { checked: boolean; onChange: (v: boolean) => void; t: T }) {
  return (
    <label className="flex min-h-11 items-center gap-3 text-sm">
      <input type="checkbox" className="size-4 shrink-0 accent-brand-600" checked={checked} onChange={(e) => onChange(e.target.checked)} />
      {t('Die Schlüsseldatei liegt sicher außerhalb dieses Servers.', 'The key file is stored safely outside this server.')}
    </label>
  )
}

function EncryptionCard({ data, reload, onSaved, t }: { data: Protection; reload: () => Promise<void>; onSaved: (p: Protection) => void; t: T }) {
  const id = useId()
  const [edit, setEdit] = useState<{ encrypt?: boolean; key?: string }>({})
  const [confirmedKey, setConfirmedKey] = useState('')
  const [dialog, setDialog] = useState<'' | 'create' | 'show' | 'import'>('')
  const [busy, setBusy] = useState(false)
  const [err, setErr] = useState('')
  const [msg, setMsg] = useState('')

  const known = (key?: string) => !!key && data.keys.some((k) => k.recipient === key)
  const newest = data.keys[data.keys.length - 1]?.recipient ?? ''
  const key = [edit.key, data.key].find(known) ?? newest
  const encrypt = edit.encrypt ?? data.encrypt
  const saved = !!key && confirmedKey === key
  const changedKey = encrypt && (!data.encrypt || key !== data.key)
  const dirty = encrypt !== data.encrypt || changedKey
  const change = (e: typeof edit) => {
    setEdit((o) => ({ ...o, ...e }))
    setConfirmedKey('')
    setMsg('')
  }
  const reset = (text: string) => {
    setEdit({})
    setConfirmedKey('')
    setMsg(text)
  }
  const submit = async () => {
    setBusy(true)
    setErr('')
    setMsg('')
    try {
      onSaved(await save({ encrypt, key }, data, saved))
      reset(encrypt ? t('Neue Sicherungen werden ab jetzt verschlüsselt.', 'New backups are encrypted from now on.') : t('Neue Sicherungen werden nicht mehr verschlüsselt.', 'New backups are no longer encrypted.'))
    } catch (e) {
      if (settingsChanged(e)) {
        reset('')
        await reload()
      }
      setErr(saveError(e, t))
    } finally {
      setBusy(false)
    }
  }

  return (
    <Card title={t('Verschlüsselung', 'Encryption')} icon="lock" actions={data.encrypt ? <Badge tone="ok">{t('An', 'On')}</Badge> : <Badge>{t('Aus', 'Off')}</Badge>}>
      <div className="space-y-4">
        <p className="text-sm text-stone-600 dark:text-stone-400">
          {t(
            'Verschlüsselt neue Sicherungen von Ordnern, Apps und VMs, bevor sie den Speicherort erreichen. Vorhandene Sicherungen bleiben, wie sie sind, und lassen sich weiter wiederherstellen.',
            'Encrypts new folder, app and VM backups before they reach the storage location. Existing backups stay as they are and can still be restored.',
          )}
        </p>
        {data.keyError && (
          <Alert tone="crit" title={t('Schlüssel nicht lesbar', 'Key not readable')}>
            {data.keyError}
          </Alert>
        )}
        {!data.keyError && data.encrypt && !known(data.key) && (
          <Alert tone="crit" title={t('Schlüssel fehlt', 'Key missing')}>
            {t('Neue Sicherungen schlagen fehl. Lies die Schlüsseldatei ein oder wähle einen anderen Schlüssel.', 'New backups fail. Import the key file or choose another key.')}
          </Alert>
        )}
        {data.keys.length === 0 ? (
          <Alert title={t('Zuerst einen Schlüssel anlegen', 'Create a key first')}>
            {t('Danach speicherst du die Schlüsseldatei außerhalb dieses Servers und schaltest die Verschlüsselung ein. Auf einem neuen Server liest du deine vorhandene Schlüsseldatei ein.', 'Then store the key file outside this server and turn on encryption. On a new server, import your existing key file.')}
          </Alert>
        ) : (
          <>
            <Toggle checked={encrypt} disabled={busy} onChange={(v) => change({ encrypt: v })} label={t('Neue Sicherungen verschlüsseln', 'Encrypt new backups')} hint={t('Gilt für geplante, manuelle und vor Updates angelegte Sicherungen.', 'Applies to scheduled and manual backups and those made before updates.')} />
            {data.keys.length > 1 ? (
              <Field label={t('Schlüssel für neue Sicherungen', 'Key for new backups')} htmlFor={id} hint={t('Die anderen Schlüssel bleiben für ältere Sicherungen erhalten.', 'The other keys are kept for older backups.')}>
                <Select id={id} aria-describedby={`${id}-hint`} disabled={busy || !encrypt} value={key} onChange={(e) => change({ key: e.target.value })}>
                  {data.keys.map((k) => (
                    <option key={k.recipient} value={k.recipient}>
                      {shortKey(k.recipient)}
                      {k.active && data.encrypt ? t(' (in Verwendung)', ' (in use)') : ''}
                    </option>
                  ))}
                </Select>
              </Field>
            ) : (
              <p className="text-sm">
                {t('Schlüssel', 'Key')}: <span className="font-mono">{shortKey(newest)}</span>
              </p>
            )}
            {changedKey && (
              <Alert tone="warn" title={t('Ohne Schlüsseldatei keine Wiederherstellung', 'No restore without the key file')}>
                <p>{t('Fällt dieser Server aus und der Schlüssel fehlt, sind verschlüsselte Sicherungen verloren. Lege die Datei z. B. in einen Passwortmanager oder auf einen USB-Stick.', 'If this server fails and the key is missing, encrypted backups are lost. Keep the file in a password manager or on a USB stick, for example.')}</p>
                <KeySaved checked={saved} onChange={(v) => setConfirmedKey(v ? key : '')} t={t} />
              </Alert>
            )}
            {!encrypt && data.encrypt && <Alert tone="warn">{t('Neue Sicherungen kann dann jeder lesen, der an den Speicherort kommt. Verschlüsselte Sicherungen bleiben verschlüsselt.', 'Anyone with access to the storage location can then read new backups. Encrypted backups stay encrypted.')}</Alert>}
          </>
        )}
        <ErrorText error={err} />
        {msg && <Alert tone="ok">{msg}</Alert>}
        <div className="flex flex-wrap gap-2">
          {data.keys.length > 0 && (
            <Button variant="primary" icon="check" busy={busy} disabled={!dirty || (changedKey && !saved)} onClick={() => void submit()}>
              {t('Speichern', 'Save')}
            </Button>
          )}
          {data.keys.length > 0 && (
            <Button icon="key" disabled={busy} onClick={() => setDialog('show')}>
              {t('Schlüsseldatei anzeigen', 'Show key file')}
            </Button>
          )}
          <Button variant={data.keys.length ? 'secondary' : 'primary'} icon="plus" disabled={busy || !!data.keyError} onClick={() => setDialog('create')}>
            {data.keys.length ? t('Neuer Schlüssel', 'New key') : t('Schlüssel erstellen', 'Create key')}
          </Button>
          <Button icon="upload" disabled={busy || !!data.keyError} onClick={() => setDialog('import')}>
            {t('Schlüsseldatei einlesen', 'Import key file')}
          </Button>
        </div>
        <Details summary={t('Auf einem neuen Server wiederherstellen', 'Restore on a new server')}>
          <ol className="list-decimal space-y-1 pl-5 text-stone-600 dark:text-stone-400">
            <li>{t('oraOS installieren und den Speicherort mit den Sicherungen einhängen.', 'Install oraOS and mount the storage location with the backups.')}</li>
            <li>{t('Hier die Schlüsseldatei einlesen. Alternativ unter „Einstellungen“ die Sicherungsdatei von oraOS einspielen – sie enthält den Schlüssel ebenfalls.', 'Import the key file here. Or restore the oraOS backup file under “Settings”, which also contains the key.')}</li>
            <li>{t('Unter „Ordner“, „App-Daten“ oder „VMs“ die Quelle öffnen und wiederherstellen.', 'Open the source under “Folders”, “App data” or “VMs” and restore.')}</li>
          </ol>
        </Details>
      </div>
      {(dialog === 'create' || dialog === 'show') && (
        <KeyDialog
          create={dialog === 'create'}
          data={data}
          reload={reload}
          onClose={() => setDialog('')}
          onEnabled={(p) => {
            setDialog('')
            onSaved(p)
            reset(t('Neue Sicherungen werden ab jetzt mit dem neuen Schlüssel verschlüsselt.', 'New backups are encrypted with the new key from now on.'))
          }}
          t={t}
        />
      )}
      {dialog === 'import' && (
        <ImportDialog
          onClose={() => setDialog('')}
          onDone={async (n) => {
            setDialog('')
            await reload()
            reset(n ? t(`${n} Schlüssel eingelesen.`, n === 1 ? '1 key imported.' : `${n} keys imported.`) : t('Diese Schlüssel waren schon vorhanden.', 'These keys were already present.'))
          }}
          t={t}
        />
      )}
    </Card>
  )
}

// Passwort abfragen, dann die Schlüsseldatei zeigen. Beim Schließen verschwindet sie aus dem Speicher der Seite.
function KeyDialog({ create, data, reload, onClose, onEnabled, t }: { create: boolean; data: Protection; reload: () => Promise<void>; onClose: () => void; onEnabled: (p: Protection) => void; t: T }) {
  const id = useId()
  const [password, setPassword] = useState('')
  const [file, setFile] = useState<S['BackupKeyFile']>()
  const [saved, setSaved] = useState(false)
  const [copied, setCopied] = useState('')
  const [busy, setBusy] = useState(false)
  const [err, setErr] = useState('')

  const run = async (fn: () => Promise<void>) => {
    setBusy(true)
    setErr('')
    try {
      await fn()
    } catch (e) {
      if (settingsChanged(e)) {
        setSaved(false)
        await reload()
      }
      setErr(saveError(e, t))
    } finally {
      setBusy(false)
    }
  }
  const request = (e: FormEvent) => {
    e.preventDefault()
    if (busy || !password) return
    void run(async () => {
      setFile(await api.post<S['BackupKeyFile']>(create ? '/backup-protection/key' : '/backup-protection/key/show', { password }))
      setPassword('')
      if (create) void reload()
    })
  }
  const enable = () =>
    run(async () => {
      if (!file) return
      onEnabled(await save({ encrypt: true, key: file.key }, data, true))
    })
  const download = () => {
    if (!file) return
    const url = URL.createObjectURL(new Blob([file.file], { type: 'text/plain' }))
    const a = document.createElement('a')
    a.href = url
    a.download = file.name
    document.body.appendChild(a)
    a.click()
    a.remove()
    setTimeout(() => URL.revokeObjectURL(url), 10000)
  }
  const copy = async () => {
    if (!file) return
    try {
      await navigator.clipboard.writeText(file.file)
      setCopied(t('Kopiert.', 'Copied.'))
    } catch {
      setCopied(t('Kopieren ist hier nicht möglich. Markiere den Text und kopiere ihn von Hand.', 'Copying is not possible here. Select the text and copy it manually.'))
    }
  }

  return (
    <Modal
      open
      onClose={onClose}
      closeDisabled={busy}
      title={create ? t('Schlüssel erstellen', 'Create key') : t('Schlüsseldatei anzeigen', 'Show key file')}
      footer={
        file ? (
          <>
            <Button variant={create ? 'ghost' : 'primary'} disabled={busy} onClick={onClose}>
              {create ? t('Später einschalten', 'Turn on later') : t('Fertig', 'Done')}
            </Button>
            {create && (
              <Button variant="primary" icon="lock" busy={busy} disabled={!saved} onClick={() => void enable()}>
                {t('Damit verschlüsseln', 'Encrypt with this key')}
              </Button>
            )}
          </>
        ) : (
          <>
            <Button variant="ghost" disabled={busy} onClick={onClose}>
              {t('Abbrechen', 'Cancel')}
            </Button>
            <Button type="submit" form={id} variant="primary" icon="key" busy={busy} disabled={!password}>
              {create ? t('Erstellen', 'Create') : t('Anzeigen', 'Show')}
            </Button>
          </>
        )
      }
    >
      {file ? (
        <>
          <Alert tone="warn" title={t('Jetzt außerhalb dieses Servers speichern', 'Store it outside this server now')}>
            {t(
              'Wer diese Datei hat, kann deine Sicherungen lesen. Ohne sie lassen sich verschlüsselte Sicherungen nach einem Ausfall des Servers nicht mehr öffnen. Geeignet sind ein Passwortmanager oder ein USB-Stick, nicht der Speicherort der Sicherungen.',
              'Anyone with this file can read your backups. Without it, encrypted backups cannot be opened after a server failure. A password manager or USB stick is suitable, the backup location is not.',
            )}
          </Alert>
          <Field label={t('Inhalt der Schlüsseldatei', 'Key file contents')} htmlFor={`${id}-file`}>
            <TextArea id={`${id}-file`} readOnly rows={6} spellCheck={false} value={file.file} onFocus={(e) => e.target.select()} />
          </Field>
          <div className="flex flex-wrap items-center gap-2">
            <Button icon="download" data-autofocus onClick={download}>
              {t('Herunterladen', 'Download')}
            </Button>
            <Button icon="copy" onClick={() => void copy()}>
              {t('Kopieren', 'Copy')}
            </Button>
            <span role="status" className="text-sm">
              {copied}
            </span>
          </div>
          {create && <KeySaved checked={saved} onChange={setSaved} t={t} />}
        </>
      ) : (
        <form id={id} onSubmit={request} className="space-y-4">
          <p className="text-sm">
            {create
              ? data.keys.length
                ? t('Der neue Schlüssel gilt für neue Sicherungen. Die bisherigen bleiben für ältere Sicherungen erhalten, deshalb enthält die neue Schlüsseldatei alle.', 'The new key applies to new backups. Existing keys are kept for older backups, so the new key file contains all of them.')
                : t('oraOS erstellt einen Schlüssel und zeigt dir danach die Schlüsseldatei zum Speichern.', 'oraOS creates a key and then shows the key file for you to store.')
              : t('Die Schlüsseldatei öffnet alle verschlüsselten Sicherungen dieses Servers.', 'The key file opens all encrypted backups of this server.')}
          </p>
          <TextField label={t('Dein Passwort', 'Your password')} hint={t('Zur Bestätigung, dass du es bist.', 'To confirm it is you.')} type="password" autoComplete="current-password" required data-autofocus disabled={busy} value={password} onChange={(e) => setPassword(e.target.value)} />
        </form>
      )}
      <ErrorText error={err} />
    </Modal>
  )
}

const MAX_KEY_FILE = 64 * 1024

function ImportDialog({ onClose, onDone, t }: { onClose: () => void; onDone: (added: number) => Promise<void>; t: T }) {
  const id = useId()
  const [text, setText] = useState('')
  const [password, setPassword] = useState('')
  const [busy, setBusy] = useState(false)
  const [err, setErr] = useState('')
  const picked = useRef<File>(undefined)
  const pick = async (f?: File) => {
    picked.current = f
    setErr('')
    setText('')
    if (!f) return
    if (f.size > MAX_KEY_FILE) {
      setErr(t('Das ist keine Schlüsseldatei: Sie ist zu groß.', 'This is not a key file: it is too large.'))
      return
    }
    try {
      const content = await f.text()
      if (picked.current === f) setText(content)
    } catch {
      if (picked.current === f) setErr(t('Die Datei lässt sich nicht lesen.', 'The file cannot be read.'))
    }
  }
  const submit = async (e: FormEvent) => {
    e.preventDefault()
    if (busy || !text.trim() || !password) return
    setBusy(true)
    setErr('')
    try {
      const r = await api.post<{ added: string[] | null }>('/backup-protection/key/import', { password, file: text })
      void onDone(r.added?.length ?? 0)
    } catch (e) {
      setErr(errorText(e))
      setBusy(false)
    }
  }
  return (
    <Modal
      open
      onClose={onClose}
      closeDisabled={busy}
      title={t('Schlüsseldatei einlesen', 'Import key file')}
      footer={
        <>
          <Button variant="ghost" disabled={busy} onClick={onClose}>
            {t('Abbrechen', 'Cancel')}
          </Button>
          <Button type="submit" form={id} variant="primary" icon="upload" busy={busy} disabled={!text.trim() || !password}>
            {t('Einlesen', 'Import')}
          </Button>
        </>
      }
    >
      <form id={id} onSubmit={(e) => void submit(e)} className="space-y-4">
        <p className="text-sm">{t('Damit lassen sich Sicherungen öffnen, die mit diesem Schlüssel verschlüsselt wurden. Vorhandene Schlüssel bleiben erhalten.', 'This opens backups encrypted with this key. Existing keys are kept.')}</p>
        <Field label={t('Schlüsseldatei', 'Key file')} htmlFor={`${id}-pick`}>
          <Input id={`${id}-pick`} type="file" data-autofocus disabled={busy} onChange={(e) => void pick(e.target.files?.[0])} />
        </Field>
        <Field label={t('Oder Inhalt einfügen', 'Or paste its contents')} htmlFor={`${id}-text`}>
          <TextArea id={`${id}-text`} rows={4} spellCheck={false} autoComplete="off" disabled={busy} value={text} onChange={(e) => {
            picked.current = undefined
            setErr('')
            setText(e.target.value)
          }} />
        </Field>
        <TextField label={t('Dein Passwort', 'Your password')} hint={t('Zur Bestätigung, dass du es bist.', 'To confirm it is you.')} type="password" autoComplete="current-password" required disabled={busy} value={password} onChange={(e) => setPassword(e.target.value)} />
      </form>
      <ErrorText error={err} />
    </Modal>
  )
}

/* ---------------------------------------------------------------- Prüfung */

function ScheduleCard({ data, reload, onSaved, t }: { data: Protection; reload: () => Promise<void>; onSaved: (p: Protection) => void; t: T }) {
  const id = useId()
  const [edit, setEdit] = useState<Partial<Pick<Protection, 'checkDays' | 'checkTime' | 'checkRestore' | 'checkBoot'>>>({})
  const [busy, setBusy] = useState(false)
  const [err, setErr] = useState('')
  const [msg, setMsg] = useState('')
  const f = { ...data, ...edit }
  const off = f.checkDays === 0
  const dirty = f.checkDays !== data.checkDays || f.checkTime !== data.checkTime || f.checkRestore !== data.checkRestore || !!f.checkBoot !== !!data.checkBoot
  const change = (e: typeof edit) => {
    setEdit((o) => ({ ...o, ...e }))
    setMsg('')
  }
  const submit = async () => {
    setBusy(true)
    setErr('')
    setMsg('')
    try {
      onSaved(await save(edit))
      setEdit({})
      setMsg(t('Gespeichert.', 'Saved.'))
    } catch (e) {
      if (settingsChanged(e)) await reload()
      setErr(saveError(e, t))
    } finally {
      setBusy(false)
    }
  }
  const days = [0, 1, 7, 14, 30, 90]
  const label = (n: number) => (n === 0 ? t('Aus', 'Off') : n === 1 ? t('Jeden Tag', 'Every day') : t(`Alle ${n} Tage`, `Every ${n} days`))
  return (
    <Card title={t('Regelmäßige Prüfung', 'Regular check')} icon="shield">
      <div className="space-y-4">
        <p className="text-sm text-stone-600 dark:text-stone-400">
          {t(
            'Liest die Sicherungen aus den Speicherorten der beiden Zeitpläne vollständig und meldet Schäden. Beschädigte Sicherungen werden nie automatisch gelöscht.',
            'Reads all backups in the storage locations of both schedules and reports damage. Damaged backups are never deleted automatically.',
          )}
        </p>
        <div className="grid gap-4 @md:grid-cols-2">
          <Field label={t('Wie oft?', 'How often?')} htmlFor={id}>
            <Select id={id} disabled={busy} value={f.checkDays} onChange={(e) => change({ checkDays: Number(e.target.value) })}>
              {(days.includes(data.checkDays) ? days : [...days, data.checkDays].sort((a, b) => a - b)).map((n) => (
                <option key={n} value={n}>
                  {label(n)}
                </option>
              ))}
            </Select>
          </Field>
          <TextField type="time" required label={t('Uhrzeit am Server', 'Server time')} disabled={busy || off} value={f.checkTime} onChange={(e) => change({ checkTime: e.target.value })} />
        </div>
        <Toggle
          checked={f.checkRestore}
          disabled={busy || off}
          onChange={(v) => change({ checkRestore: v, checkBoot: v && !!f.checkBoot })}
          label={t('Neueste Sicherungen testweise wiederherstellen', 'Trial-restore the newest backups')}
          hint={t('Je App und VM die neueste, in einen vorübergehenden Ordner. Braucht freien Speicherplatz und dauert länger. Bestehende Daten bleiben unverändert.', 'The newest one per app and VM, into a temporary folder. Needs free storage space and takes longer. Existing data stays unchanged.')}
        />
        {f.checkRestore && <TrialToggle disabled={busy || off} value={!!f.checkBoot} change={checkBoot => change({ checkBoot })} />}
        <ErrorText error={err} />
        {msg && <Alert tone="ok">{msg}</Alert>}
        <Button variant="primary" icon="check" busy={busy} disabled={!dirty || !f.checkTime} onClick={() => void submit()}>
          {t('Speichern', 'Save')}
        </Button>
      </div>
    </Card>
  )
}

function downloadReport(data: S['BackupChecks']) {
  const blob = new Blob([JSON.stringify({
    generatedAt: new Date().toISOString(),
    lastRun: data.last ?? null,
    latestResultPerFile: data.checks,
  }, null, 2)], { type: 'application/json' })
  const link = document.createElement('a')
  link.download = 'oraOS-backup-report.json'
  link.href = URL.createObjectURL(blob)
  link.click()
  setTimeout(() => URL.revokeObjectURL(link.href), 30000)
}

function TrialToggle({ value, disabled, change }: { value: boolean; disabled: boolean; change: (v: boolean) => void }) {
  const { t } = usePrefs()
  return <Toggle checked={value} disabled={disabled} onChange={change}
    label={t('App isoliert starten und Antwort prüfen', 'Start app in isolation and check response')}
    hint={t('Für Radarr, Sonarr und Prowlarr mit lokalem Image. Verwendet eine temporäre Kopie ohne externes Netzwerk. Andere Apps werden nur entpackt.', 'For Radarr, Sonarr and Prowlarr with a local image. Uses a temporary copy without external networking. Other apps are only unpacked.')} />
}

function StatusCard({ checks }: { checks: BackupChecks }) {
  const { t, lang } = usePrefs()
  const [busy, setBusy] = useState<'' | Mode | 'stop'>('')
  const [err, setErr] = useState('')
  const { data, running } = checks
  const run = async (kind: Mode | 'stop') => {
    setBusy(kind)
    setErr('')
    try {
      if (kind === 'stop') await api.del('/backup-checks')
      else await api.post('/backup-checks', { mode: kind })
      await checks.reload()
    } catch (e) {
      setErr(errorText(e))
    } finally {
      setBusy('')
    }
  }
  const p = data?.progress
  const last = data?.last
  const failed = (data?.checks ?? []).filter((c) => !c.ok)
  return (
    <Card title={t('Prüfstand', 'Check status')} icon="info">
      <div className="space-y-4 text-sm">
        {checks.error && !data && <Alert tone="crit">{checks.error}</Alert>}
        <div role="status">
          {running
            ? p
              ? p.total > 1
                ? t(`Sicherung ${p.done + 1} von ${p.total} wird geprüft …`, `Checking backup ${p.done + 1} of ${p.total} …`)
                : t('Eine Sicherung wird geprüft …', 'Checking one backup …')
              : t('Prüfung läuft …', 'Check in progress …')
            : t('Gerade läuft keine Prüfung.', 'No check is running.')}
        </div>
        {running && p && (
          <>
            {p.total > 1 && <Bar value={p.done} max={p.total} label={t('Fortschritt der Prüfung', 'Check progress')} />}
            <p className="font-mono text-xs break-all text-stone-500 dark:text-stone-400">{p.file}</p>
          </>
        )}
        {data && (
          <dl className="space-y-3">
            <div>
              <dt className="text-xs text-stone-500 dark:text-stone-400">{t('Nächste Prüfung', 'Next check')}</dt>
              <dd className="mt-0.5 font-medium">{data.nextRun ? at(data.nextRun, lang) : t('Keine geplant', 'None scheduled')}</dd>
            </div>
            <div>
              <dt className="text-xs text-stone-500 dark:text-stone-400">{t('Letzte Prüfung aller Sicherungen', 'Last check of all backups')}</dt>
              <dd className="mt-0.5 space-y-1">
                {last ? (
                  <>
                    <p className="flex flex-wrap items-center gap-2">
                      <span className="font-medium">{at(last.at, lang)}</span>
                      {last.failed > 0 || last.error ? <Badge tone="crit">{t('Mit Fehlern', 'With errors')}</Badge>
                        : last.checked === 0 ? <Badge>{t('Keine Sicherungen geprüft', 'No backups checked')}</Badge>
                        : last.skipped || (last.restoreRequested && !last.restored) ? <Badge tone="warn">{t('Unvollständig', 'Incomplete')}</Badge>
                        : <Badge tone="ok">{t('In Ordnung', 'OK')}</Badge>}
                      <Badge>{last.scheduled ? t('geplant', 'scheduled') : t('von Hand', 'manual')}</Badge>
                    </p>
                    <p className="text-xs text-stone-500 dark:text-stone-400">
                      {t(`${last.checked} geprüft · ${last.failed} fehlgeschlagen · ${last.restored} testweise wiederhergestellt`, `${last.checked} checked · ${last.failed} failed · ${last.restored} trial-restored`)}
                    </p>
                    {!!last.skipped && <p>{t(`${last.skipped} Testwiederherstellungen übersprungen`, `${last.skipped} trial restores skipped`)}</p>}
                    {last.error && <p className="text-xs break-words text-red-700 dark:text-red-300">{last.error}</p>}
                  </>
                ) : (
                  t('Noch keine', 'None yet')
                )}
              </dd>
            </div>
          </dl>
        )}
        {data?.checks.some(c => c.boot === 'failed') && <Alert tone="warn">{t('Mindestens ein Teststart ist fehlgeschlagen. Details stehen im Prüfbericht.', 'At least one boot test failed. See the report for details.')}</Alert>}
        {data && (data.last || !!data.checks.length) && <details>
          <summary className="min-h-11 cursor-pointer py-3 font-semibold">{t('Prüfbericht je Datei', 'Report by file')}</summary>
          <p className="mb-2">{t('Letztes Ergebnis je Datei, auch aus früheren Läufen.', 'Latest result for each file, including earlier runs.')}</p>
          <Button icon="download" onClick={() => downloadReport(data)}>{t('Bericht herunterladen', 'Download report')} · JSON</Button>
          <ul className="mt-2 max-h-80 divide-y divide-current/15 overflow-auto">
            {data.checks.map(c => <li key={checkKey(c.kind, c.folder, c.file)} className="py-2 [overflow-wrap:anywhere]">
              <strong>{c.file}</strong> · {c.kind} · {at(c.checkedAt, lang)}
              <p>{c.folder}</p>
              <p>{!c.ok ? c.error || t('Fehlgeschlagen', 'Failed') : c.mode === 'restore' ? t('Testweise wiederhergestellt', 'Trial restore succeeded') : t('Geprüft', 'Checked')} {c.note}</p>
              {c.boot && <Badge tone={c.boot === 'passed' ? 'ok' : c.boot === 'failed' ? 'crit' : 'warn'}>{c.boot === 'passed' ? t('Teststart erfolgreich', 'Boot test passed') : c.boot === 'failed' ? t('Teststart fehlgeschlagen', 'Boot test failed') : t('Teststart übersprungen', 'Boot test skipped')}</Badge>}
            </li>)}
          </ul>
        </details>}
        {failed.length > 0 && (
          <div className="space-y-2">
            <h3 className="font-medium">{t('Fehlgeschlagen', 'Failed')}</h3>
            <ul className="space-y-2">
              {failed.map((c) => (
                <li key={checkKey(c.kind, c.folder, c.file)} className="flex items-start gap-2 text-xs">
                  <Icon name="alert" className="mt-0.5 size-3.5 shrink-0 text-red-700 dark:text-red-400" />
                  <span className="min-w-0">
                    <span className="font-mono break-all">{c.file}</span>
                    <span className="block break-words text-red-700 dark:text-red-300">{c.error || t('Nicht lesbar', 'Not readable')}</span>
                    <span className="block text-stone-500 dark:text-stone-400">{at(c.checkedAt, lang)}</span>
                  </span>
                </li>
              ))}
            </ul>
          </div>
        )}
        <ErrorText error={err} />
        <div className="flex flex-wrap gap-2">
          {running ? (
            <Button icon="stop" busy={busy === 'stop'} disabled={busy !== ''} onClick={() => void run('stop')}>
              {t('Prüfung stoppen', 'Stop check')}
            </Button>
          ) : (
            <>
              <Button icon="shield" busy={busy === 'check'} disabled={!data || busy !== ''} onClick={() => void run('check')}>
                {t('Alle jetzt prüfen', 'Check all now')}
              </Button>
              <Button icon="undo" busy={busy === 'restore'} disabled={!data || busy !== ''} onClick={() => void run('restore')}>
                {t('Mit Testwiederherstellung', 'With trial restore')}
              </Button>
            </>
          )}
        </div>
      </div>
    </Card>
  )
}
