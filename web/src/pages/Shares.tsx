// Netzlaufwerke (Samba): anlegen, Zugriff regeln, Adresse kopieren.
import { useId, useState } from 'react'
import { api, errorText, type S } from '../api/client'
import { useApi } from '../lib/useApi'
import { useEvents } from '../lib/events'
import { usePrefs } from '../lib/prefs'
import { useSession } from '../lib/session'
import { bytesToGb, gbToBytes } from '../lib/format'
import { suggestName, targetInput, targetOf, type SharedFolder, type ShareTarget } from '../lib/shareFolders'
import { FOLDER_TONE, FolderPicker } from '../components/FolderPicker'
import { Alert, Badge, Button, Card, CopyText, cx, Empty, ErrorText, Field, Loading, Modal, PageHeader, Select, TextField, Toggle } from '../components/ui'
import { Icon } from '../components/icons'

type Access = S['ShareAccess']

export function SharesPage() {
  const { t } = usePrefs()
  const { isAdmin } = useSession()
  const shares = useApi<{ shares: SharedFolder[] }>('/shares')
  useEvents(['shares.changed', 'ws.reconnected'], () => void shares.reload())
  const [edit, setEdit] = useState<SharedFolder | 'new' | null>(null)
  const [del, setDel] = useState<S['Share'] | null>(null)
  const list = shares.data?.shares ?? []

  return (
    <>
      <PageHeader
        title={t('Freigaben', 'Shares')}
        subtitle={t('Ordner, die im Heimnetz als Netzlaufwerk auf Windows, Mac, Linux und Handy erscheinen.', 'Folders that appear as network drives on Windows, Mac, Linux and phones in your home network.')}
        actions={
          isAdmin && (
            <Button variant="primary" icon="plus" onClick={() => setEdit('new')}>
              {t('Netzlaufwerk anlegen', 'Create network drive')}
            </Button>
          )
        }
      />
      {shares.loading && <Loading />}
      {shares.error && <Alert tone="crit">{shares.error}</Alert>}
      {shares.data && list.length === 0 && (
        <Empty icon="share" title={t('Noch keine Netzlaufwerke', 'No network drives yet')}>
          {isAdmin ? t('Wähle einen Ordner auf deinem RAID, Laufwerk oder Pool und gib ihn hier frei.', 'Choose a folder on your RAID, drive or pool and share it here.') : t('Für dich ist noch nichts freigegeben.', 'Nothing has been shared with you yet.')}
        </Empty>
      )}
      <div className="grid gap-4 lg:grid-cols-2">
        {list.map((s) => (
          <ShareCard key={s.id} share={s} admin={isAdmin} onEdit={() => setEdit(s)} onDelete={() => setDel(s)} />
        ))}
      </div>
      {list.length > 0 && <HowTo />}
      {edit && <ShareModal share={edit === 'new' ? null : edit} onClose={() => setEdit(null)} onSaved={() => void shares.reload()} />}
      {del && <DeleteShare share={del} onClose={() => setDel(null)} onDone={() => void shares.reload()} />}
    </>
  )
}

function ShareCard({ share, admin, onEdit, onDelete }: { share: SharedFolder; admin: boolean; onEdit: () => void; onDelete: () => void }) {
  const { t } = usePrefs()
  return (
    <Card
      icon="share"
      title={share.name}
      actions={
        admin && (
          <div className="flex gap-2">
            <Button size="sm" icon="edit" onClick={onEdit}>
              {t('Bearbeiten', 'Edit')}
            </Button>
            <Button size="sm" variant="danger" icon="trash" onClick={onDelete}>
              {t('Entfernen', 'Remove')}
            </Button>
          </div>
        )
      }
    >
      <div className="space-y-3">
        {share.comment && <p className="text-sm text-stone-600 dark:text-stone-400">{share.comment}</p>}
        {(share.guest || share.timeMachine || !share.folderPath || !share.path) && (
          <div className="flex flex-wrap gap-2">
            {share.guest && <Badge tone="warn">{t('Ohne Anmeldung', 'No login')}</Badge>}
            {share.timeMachine && <Badge tone="info">Time Machine</Badge>}
            {share.folderPath ? !share.path && <Badge tone="warn">{t('Nicht erreichbar', 'Unavailable')}</Badge> : <Badge>{share.dataset}</Badge>}
          </div>
        )}
        {share.folderPath && (
          <p className="flex items-start gap-2">
            <Icon name="folder" className={cx('size-4 shrink-0', FOLDER_TONE)} />
            <span className="sr-only">{t('Ordner:', 'Folder:')}</span>
            <span className="min-w-0 font-mono text-xs break-all">{share.folderPath}</span>
          </p>
        )}
        <div className="space-y-2">
          <p className="text-xs font-semibold text-stone-500 uppercase">Mac / Linux</p>
          <CopyText text={share.url} mono />
          {share.windowsPath && (
            <>
              <p className="text-xs font-semibold text-stone-500 uppercase">Windows</p>
              <CopyText text={share.windowsPath} mono />
            </>
          )}
        </div>
      </div>
    </Card>
  )
}

function HowTo() {
  const { t } = usePrefs()
  return (
    <Card title={t('So verbindest du dich', 'How to connect')} icon="info" className="mt-6">
      <ul className="list-disc space-y-2 pl-5 text-sm">
        <li>{t('Windows: Explorer öffnen, die Windows-Adresse oben in die Adresszeile einfügen, Enter. Mit deinem oraOS-Namen und Passwort anmelden.', 'Windows: open Explorer, paste the Windows address into the address bar, press Enter. Sign in with your oraOS name and password.')}</li>
        <li>{t('Mac: Im Finder ⌘K drücken, die Mac-Adresse einfügen, „Verbinden“.', 'Mac: press ⌘K in Finder, paste the Mac address, click “Connect”.')}</li>
        <li>{t('Handy: Eine Datei-App mit „SMB“-Unterstützung nutzen und die Adresse eintragen.', 'Phone: use a file app with “SMB” support and enter the address.')}</li>
      </ul>
    </Card>
  )
}

function ShareModal({ share, onClose, onSaved }: { share: SharedFolder | null; onClose: () => void; onSaved: () => void }) {
  const { t } = usePrefs()
  const ds = useApi<{ datasets: S['Dataset'][] }>('/datasets')
  const users = useApi<{ users: S['Account'][] }>('/users')
  const groups = useApi<{ groups: S['Group'][] }>('/groups')
  const datasets = (ds.data?.datasets ?? []).filter((d) => d.kind === 'folder')
  const [name, setName] = useState(share?.name ?? '')
  const [suggested, setSuggested] = useState('')
  const [target, setTarget] = useState(() => targetOf(share))
  const [comment, setComment] = useState(share?.comment ?? '')
  const [guest, setGuest] = useState(share?.guest ?? false)
  const [tm, setTm] = useState(share?.timeMachine ?? false)
  const [tmQuota, setTmQuota] = useState(bytesToGb(share?.timeMachineQuotaBytes ?? 0))
  const [access, setAccess] = useState<Access[]>(share?.access ?? [{ kind: 'everyone', level: 'write' }])
  const [busy, setBusy] = useState(false)
  const [err, setErr] = useState('')
  // Ordner lassen sich auch ohne ZFS freigeben: Eine fehlende Dataset-Liste sperrt nur Datasets.
  const loadError = users.error || groups.error
  const ready = (ds.data || ds.error) && users.data && groups.data && !loadError
  const targetOk = target.mode === 'folder' ? target.folder !== '' : datasets.some((d) => d.name === target.dataset)
  const nameOk = /^[A-Za-z0-9][A-Za-z0-9 _-]{0,47}$/.test(name)

  // Der Vorschlag folgt dem Ordner, bis jemand den Namen selbst ändert.
  const choose = (next: Partial<ShareTarget>, path: string) => {
    setTarget({ ...target, ...next })
    if (name && name !== suggested) return
    setName(suggestName(path))
    setSuggested(suggestName(path))
  }

  const save = async () => {
    setBusy(true)
    setErr('')
    const body: S['ShareInput'] = { name, ...targetInput(target, share), comment, guest, timeMachine: tm, timeMachineQuotaBytes: tm ? gbToBytes(tmQuota) : 0, access }
    try {
      if (share) await api.put(`/shares/${share.id}`, body)
      else await api.post('/shares', body)
      onSaved()
      onClose()
    } catch (e) {
      setErr(errorText(e))
    } finally {
      setBusy(false)
    }
  }

  const keyOf = (a: Access) => `${a.kind}:${a.id ?? 0}`
  const has = (a: Access) => access.some((x) => keyOf(x) === keyOf(a))
  type Opt = { a: Access; label: string }
  const everyone: Opt = { a: { kind: 'everyone', level: 'read' }, label: t('Alle Benutzer', 'All users') }
  const addOptions: Opt[] = [
    everyone,
    ...(groups.data?.groups ?? []).map((g): Opt => ({ a: { kind: 'group', id: g.id, level: 'read' }, label: `${t('Gruppe', 'Group')}: ${g.name}` })),
    ...(users.data?.users ?? []).map((u): Opt => ({ a: { kind: 'user', id: u.id, level: 'read' }, label: u.name })),
  ].filter((o) => !has(o.a))
  const labelOf = (a: Access) => {
    if (a.kind === 'everyone') return t('Alle Benutzer', 'All users')
    if (a.kind === 'group') return `${t('Gruppe', 'Group')}: ${groups.data?.groups.find((g) => g.id === a.id)?.name ?? '#' + a.id}`
    return users.data?.users.find((u) => u.id === a.id)?.name ?? '#' + a.id
  }

  return (
    <Modal
      open
      wide
      onClose={onClose}
      closeDisabled={busy}
      title={share ? t(`„${share.name}“ bearbeiten`, `Edit “${share.name}”`) : t('Netzlaufwerk anlegen', 'Create network drive')}
      footer={
        <>
          <Button disabled={busy} onClick={onClose}>{t('Abbrechen', 'Cancel')}</Button>
          <Button variant="primary" busy={busy} disabled={!ready || !nameOk || !targetOk} onClick={() => void save()}>
            {t('Speichern', 'Save')}
          </Button>
        </>
      }
    >
      {loadError ? (
        <Alert tone="crit">
          <p>{loadError}</p>
          <Button icon="refresh" onClick={() => { void users.reload(); void groups.reload() }}>
            {t('Erneut versuchen', 'Try again')}
          </Button>
        </Alert>
      ) : !ready ? (
        <Loading />
      ) : (
        <>
          <TargetField target={target} saved={share} datasets={datasets} error={ds.error} onRetry={() => void ds.reload()} onMode={(mode) => setTarget({ ...target, mode })} onChoose={choose} />
          <TextField
            label={t('Name im Netzwerk', 'Name on the network')}
            value={name}
            maxLength={48}
            onChange={(e) => setName(e.target.value)}
            error={name && !nameOk ? t('Buchstaben, Ziffern, Leerzeichen, - und _ (max. 48).', 'Letters, digits, spaces, - and _ (max. 48).') : undefined}
          />
          <TextField label={t('Beschreibung (optional)', 'Description (optional)')} value={comment} maxLength={120} onChange={(e) => setComment(e.target.value)} />

          <div className="space-y-2">
            <p className="text-sm font-medium">{t('Wer darf zugreifen?', 'Who may access it?')}</p>
            {access.length === 0 && !guest && <Alert tone="warn">{t('Niemand hat Zugriff. Füge mindestens einen Eintrag hinzu.', 'Nobody has access. Add at least one entry.')}</Alert>}
            <ul className="space-y-2">
              {access.map((a, i) => (
                <li key={keyOf(a)} className="flex flex-wrap items-center gap-2 rounded-xl p-2 ring-1 ring-stone-200 dark:ring-stone-800">
                  <Icon name={a.kind === 'user' ? 'users' : 'shield'} className="size-4 text-stone-400" />
                  <span className="min-w-0 flex-1 text-sm">{labelOf(a)}</span>
                  <Select
                    aria-label={t('Recht', 'Permission')}
                    className="w-auto"
                    value={a.level}
                    onChange={(e) => setAccess(access.map((x, j) => (j === i ? { ...x, level: e.target.value as Access['level'] } : x)))}
                  >
                    <option value="read">{t('Nur lesen', 'Read only')}</option>
                    <option value="write">{t('Lesen und schreiben', 'Read and write')}</option>
                  </Select>
                  <Button size="sm" variant="ghost" icon="x" onClick={() => setAccess(access.filter((_, j) => j !== i))}>
                    <span className="sr-only">{t('Entfernen', 'Remove')}</span>
                  </Button>
                </li>
              ))}
            </ul>
            {addOptions.length > 0 && (
              <Select
                aria-label={t('Zugriff hinzufügen', 'Add access')}
                value=""
                onChange={(e) => {
                  const o = addOptions[Number(e.target.value)]
                  if (o) setAccess([...access, o.a])
                }}
              >
                <option value="">{t('+ Person oder Gruppe hinzufügen …', '+ Add person or group …')}</option>
                {addOptions.map((o, i) => (
                  <option key={keyOf(o.a)} value={i}>
                    {o.label}
                  </option>
                ))}
              </Select>
            )}
          </div>

          <Toggle checked={guest} onChange={setGuest} label={t('Ohne Anmeldung erreichbar (Gast)', 'Accessible without login (guest)')} hint={t('Jeder im Heimnetz kann dann lesen. Nur für unkritische Dateien wie Musik.', 'Everyone on your home network can then read. Only for non-sensitive files like music.')} />
          <Toggle checked={tm} onChange={setTm} label={t('Als Time-Machine-Ziel für Macs anbieten', 'Offer as Time Machine target for Macs')} hint={t('Macs können sich dann automatisch hierhin sichern.', 'Macs can then back up here automatically.')} />
          {tm && <TextField label={t('Höchstgröße für Time Machine in GB (optional)', 'Maximum Time Machine size in GB (optional)')} inputMode="decimal" value={tmQuota} onChange={(e) => setTmQuota(e.target.value)} />}
          <ErrorText error={err} />
        </>
      )}
    </Modal>
  )
}

// TargetField: was freigegeben wird – ein Ordner aus „Dateien“ oder, wenn es
// welche gibt, ein ganzes ZFS-Dataset.
function TargetField({ target, saved, datasets, error, onRetry, onMode, onChoose }: { target: ShareTarget; saved: SharedFolder | null; datasets: S['Dataset'][]; error: string; onRetry: () => void; onMode: (mode: ShareTarget['mode']) => void; onChoose: (next: Partial<ShareTarget>, path: string) => void }) {
  const { t } = usePrefs()
  const id = useId()
  const [pick, setPick] = useState(false)
  const modes: { id: ShareTarget['mode']; label: string; hint: string }[] = [
    { id: 'folder', label: t('Ordner', 'Folder'), hint: t('Unterordner auf RAID, Laufwerk oder Pool', 'Subfolder on a RAID, drive or pool') },
    { id: 'dataset', label: t('Ganzes ZFS-Dataset', 'Whole ZFS dataset'), hint: t('Eigener Speicherbereich aus „Speicher → Ordner“', 'Separate storage area from “Storage → Folders”') },
  ]
  const offline = !!saved?.folderPath && !saved.path && target.folder === saved.folderPath
  return (
    <div className="space-y-3">
      {(datasets.length > 0 || target.mode === 'dataset') && (
        <fieldset>
          <legend className="mb-1.5 text-sm font-medium">{t('Was möchtest du freigeben?', 'What do you want to share?')}</legend>
          <div className="grid gap-2 sm:grid-cols-2">
            {modes.map((m) => (
              <label key={m.id} className="flex cursor-pointer items-start gap-3 rounded-md px-3 py-3 text-sm ring-1 ring-stone-200 hover:bg-stone-50 has-checked:ring-2 has-checked:ring-brand-500/60 has-focus-visible:ring-2 has-focus-visible:ring-brand-500 dark:ring-ora-purple/20 dark:hover:bg-ora-purple/10">
                <input type="radio" name={`${id}-mode`} value={m.id} className="mt-0.5 size-4 shrink-0 accent-brand-600" checked={target.mode === m.id} onChange={() => onMode(m.id)} />
                <span className="min-w-0">
                  <span className="block font-medium">{m.label}</span>
                  <span className="block text-xs text-stone-500 dark:text-stone-400">{m.hint}</span>
                </span>
              </label>
            ))}
          </div>
        </fieldset>
      )}
      {target.mode === 'folder' ? (
        <div className="space-y-1.5">
          <p id={`${id}-label`} className="text-sm font-medium">{t('Ordner', 'Folder')}</p>
          <div className="flex flex-wrap items-center gap-2 rounded-md p-2 pl-3 ring-1 ring-stone-200 dark:ring-ora-purple/20">
            <Icon name="folder" className={cx('size-4 shrink-0', FOLDER_TONE)} />
            <span id={`${id}-path`} className={cx('min-w-0 flex-1 text-sm', target.folder ? 'font-mono break-all' : 'text-stone-500 dark:text-stone-400')}>
              {target.folder || t('Noch kein Ordner gewählt', 'No folder chosen yet')}
            </span>
            <Button icon="folder" aria-describedby={`${id}-label ${id}-path`} autoFocus={!saved} data-autofocus={!saved || undefined} onClick={() => setPick(true)}>
              {target.folder ? t('Ändern', 'Change') : t('Ordner wählen', 'Choose folder')}
            </Button>
          </div>
          {target.folder && target.folder !== saved?.folderPath && (
            <p className="text-xs text-stone-600 dark:text-stone-400">
              {t('oraOS passt Eigentümer und Rechte des gewählten Ordners für Samba an. Die Rechte vorhandener Dateien und Unterordner bleiben erhalten.', 'oraOS sets ownership and permissions on the selected folder for Samba. Existing files and subfolders keep their permissions.')}
            </p>
          )}
          {offline && <Alert tone="warn">{t('Der Speicher mit diesem Ordner ist gerade nicht erreichbar. Das Ziel bleibt gespeichert.', 'The storage with this folder is currently unavailable. The target stays saved.')}</Alert>}
        </div>
      ) : (
        <Field label={t('ZFS-Dataset', 'ZFS dataset')} htmlFor={`${id}-ds`}>
          <Select id={`${id}-ds`} value={target.dataset} onChange={(e) => onChoose({ dataset: e.target.value }, e.target.value)}>
            {!target.dataset && <option value="" disabled>{t('Bitte wählen …', 'Please choose …')}</option>}
            {target.dataset && !datasets.some((d) => d.name === target.dataset) && <option value={target.dataset} disabled>{t(`${target.dataset} (nicht verfügbar)`, `${target.dataset} (unavailable)`)}</option>}
            {datasets.map((d) => (
              <option key={d.name} value={d.name}>
                {d.name}
              </option>
            ))}
          </Select>
        </Field>
      )}
      {error && (
        <Alert tone="warn" title={t('ZFS-Datasets konnten nicht geladen werden', 'ZFS datasets could not be loaded')}>
          <p>{error}</p>
          <Button size="sm" icon="refresh" onClick={onRetry}>
            {t('Erneut versuchen', 'Try again')}
          </Button>
        </Alert>
      )}
      {pick && (
        <FolderPicker
          purpose="share"
          value={target.folder || undefined}
          onClose={() => setPick(false)}
          onPick={(folder) => {
            onChoose({ folder }, folder)
            setPick(false)
          }}
        />
      )}
    </div>
  )
}

function DeleteShare({ share, onClose, onDone }: { share: S['Share']; onClose: () => void; onDone: () => void }) {
  const { t } = usePrefs()
  const [busy, setBusy] = useState(false)
  const [err, setErr] = useState('')
  const run = async () => {
    setBusy(true)
    setErr('')
    try {
      await api.del(`/shares/${share.id}`)
      onDone()
      onClose()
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
      title={t(`„${share.name}“ entfernen?`, `Remove “${share.name}”?`)}
      footer={
        <>
          <Button disabled={busy} onClick={onClose}>{t('Abbrechen', 'Cancel')}</Button>
          <Button variant="danger" busy={busy} onClick={() => void run()}>
            {t('Entfernen', 'Remove')}
          </Button>
        </>
      }
    >
      <p>{t('Das Netzlaufwerk verschwindet aus dem Netzwerk. Die Dateien im Ordner bleiben erhalten.', 'The network drive disappears from the network. The files in the folder are kept.')}</p>
      <ErrorText error={err} />
    </Modal>
  )
}
