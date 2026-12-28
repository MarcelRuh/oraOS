// Speicherorte für App- und VM-Sicherungen: lokale Ordner und am Server
// eingehängte externe Ziele. Die Kennung eines Ziels („@backup:…“) geht
// unverändert als folder an die API. Fehlt ein Ziel gerade, bleibt es gewählt –
// auf einen lokalen Ordner wechselt nur, wer das selbst auswählt.
import { useId, useState } from 'react'
import type { S } from '../api/client'
import { Link } from '../lib/router'
import type { operations } from '../api/schema'
import { useApi } from '../lib/useApi'
import { usePrefs } from '../lib/prefs'
import { Alert, Button, cx, Field, IconButton, Input, Select } from '../components/ui'
import { Icon } from '../components/icons'
import { FolderPicker, FOLDER_TONE } from '../components/FolderPicker'
import type { T } from './apps/form'

type TargetList = operations['listBackupTargets']['responses'][200]['content']['application/json']
type Target = TargetList['items'][number]
export type Targets = { items: Target[]; loaded: boolean; busy: boolean; error: string; refresh: () => Promise<void> }

export function useBackupTargets(): Targets {
  const list = useApi<TargetList>('/backup-targets')
  const [busy, setBusy] = useState(false)
  const refresh = async () => {
    setBusy(true)
    await list.reload()
    setBusy(false)
  }
  return { items: list.data?.items ?? [], loaded: !!list.data, busy: busy || list.loading, error: list.error, refresh }
}

const isTarget = (folder: string) => folder.startsWith('@backup:')

// Nur melden, wenn die Liste wirklich da ist – nicht beim Laden oder nach einem Fehler.
export const targetMissing = (folder: string, targets: Targets) => isTarget(folder) && targets.loaded && !targets.items.some((x) => x.id === folder)

function targetName(x: Target, t: T) {
  const kind = { disk: t('Externe Platte', 'External drive'), nas: 'NAS', cloud: 'Cloud' }[x.kind]
  return `${kind} · ${x.name}`
}

function folderLabel(folder: string, targets: Targets, t: T) {
  if (!isTarget(folder)) return folder
  const found = targets.items.find((x) => x.id === folder)
  if (found) return targetName(found, t)
  if (targets.loaded) return t('Gespeichertes Ziel (nicht verfügbar)', 'Saved target (unavailable)')
  return targets.busy ? t('Gespeichertes Ziel (wird geladen …)', 'Saved target (loading …)') : t('Gespeichertes Ziel (Status unbekannt)', 'Saved target (status unknown)')
}

// Wo die Archive wirklich liegen; leer, solange das Ziel nicht bekannt ist.
export function folderPath(folder: string, targets: Targets) {
  if (!isTarget(folder)) return folder.trim().replace(/\/+$/, '')
  const found = targets.items.find((x) => x.id === folder)
  return found ? `${found.name}/oraos-backups` : ''
}

function RefreshTargets({ targets, disabled }: { targets: Targets; disabled?: boolean }) {
  const { t } = usePrefs()
  return (
    <IconButton
      icon="refresh"
      className="shrink-0"
      label={t('Externe Ziele aktualisieren', 'Refresh external targets')}
      disabled={disabled}
      aria-busy={targets.busy}
      onClick={() => {
        if (!targets.busy) void targets.refresh()
      }}
    />
  )
}

function TargetsError({ targets }: { targets: Targets }) {
  const { t } = usePrefs()
  if (!targets.error) return null
  return (
    <Alert tone="warn" title={t('Externe Ziele konnten nicht geladen werden', 'Could not load external targets')}>
      {targets.error}
    </Alert>
  )
}

// Speicherort beim Sichern: lokaler Ordner oder externes Ziel.
export function TargetField({
  value,
  onChange,
  targets,
  hint,
  placeholder,
  pickTitle,
  error,
  disabled,
}: {
  value: string
  onChange: (folder: string) => void
  targets: Targets
  hint: string
  placeholder: string
  pickTitle: string
  error?: string
  disabled?: boolean
}) {
  const { t } = usePrefs()
  const id = useId()
  const [pick, setPick] = useState(false)
  const [lastLocal, setLastLocal] = useState('')
  const external = isTarget(value)
  const protection = useApi<S['BackupProtection']>(external ? '/backup-protection' : null)
  const missing = targetMissing(value, targets)
  return (
    <div className="space-y-4">
      <div className="space-y-2">
        <Field
          label={t('Speicherort', 'Storage location')}
          htmlFor={id}
          hint={t(
            'Externe Platten, NAS (SMB/NFS) und Cloud (rclone, WebDAV) vorher am Server unter /mnt oder /media einhängen. Sicherungen landen dort im Ordner „oraos-backups“. Verschlüsseln kannst du sie unter „Sicherung → Schutz“; sonst nimm nur Ziele, denen du vertraust.',
            'Mount external drives, NAS (SMB/NFS) and cloud storage (rclone, WebDAV) on the server under /mnt or /media first. Backups go into the “oraos-backups” folder there. You can encrypt them under “Backup → Protection”; otherwise only use targets you trust.',
          )}
        >
          <div className="flex items-center gap-2">
            <Select
              id={id}
              className="min-w-0 flex-1 truncate"
              aria-describedby={`${id}-hint ${id}-state`}
              disabled={disabled}
              value={external ? value : ''}
              onChange={(e) => {
                if (!external) setLastLocal(value)
                onChange(e.target.value || lastLocal)
              }}
            >
              <option value="">{t('Lokaler Ordner', 'Local folder')}</option>
              {external && !targets.items.some((x) => x.id === value) && <option value={value}>{folderLabel(value, targets, t)}</option>}
              {targets.items.map((x) => (
                <option key={x.id} value={x.id}>
                  {targetName(x, t)}
                </option>
              ))}
            </Select>
            <RefreshTargets targets={targets} disabled={disabled} />
          </div>
        </Field>
        <p id={`${id}-state`} role="status" className="text-xs break-all text-stone-500 empty:hidden dark:text-stone-400">
          {targets.busy
            ? t('Externe Ziele werden geladen …', 'Loading external targets …')
            : external
              ? folderPath(value, targets)
              : targets.loaded && !targets.error && targets.items.length === 0
                ? t('Keine externen Ziele gefunden.', 'No external targets found.')
                : ''}
        </p>
        {external && !protection.loading && (
          <Alert tone={protection.data?.encrypt ? 'info' : 'warn'}>
            {!protection.data ? t('Verschlüsselungsstatus unbekannt.', 'Encryption status unknown.') : protection.data.encrypt
              ? t('Neue Sicherungsarchive werden verschlüsselt. Bewahre den Schlüssel getrennt auf.', 'New backup archives will be encrypted. Store the key separately.')
              : t('Neue Sicherungsarchive werden unverschlüsselt geschrieben.', 'New backup archives will be unencrypted.')}
            {' '}<Link className="underline" to="/backup?tab=protection">{t('Schutz prüfen', 'Review protection')}</Link>
          </Alert>
        )}
        {missing && (
          <Alert tone="warn" title={t('Ziel gerade nicht verfügbar', 'Target currently unavailable')}>
            {t(
              'Es bleibt ausgewählt. Bis der Speicher wieder am selben Ort eingehängt ist, schlagen Sicherungen fehl.',
              'It stays selected. Backups fail until the storage is mounted at the same place again.',
            )}
          </Alert>
        )}
        <TargetsError targets={targets} />
      </div>

      {!external && (
        <Field label={t('Zielordner', 'Target folder')} htmlFor={`${id}-path`} error={error} hint={hint}>
          <div className="flex gap-2">
            <div className="relative min-w-0 flex-1">
              <Icon name="folder" className={cx('pointer-events-none absolute top-1/2 left-3 size-4 -translate-y-1/2', FOLDER_TONE)} />
              <Input
                id={`${id}-path`}
                className="pl-9 font-mono"
                aria-describedby={`${id}-path-${error ? 'error' : 'hint'}`}
                aria-invalid={!!error}
                placeholder={placeholder}
                disabled={disabled}
                value={value}
                onChange={(e) => onChange(e.target.value)}
                spellCheck={false}
                autoComplete="off"
              />
            </div>
            <Button icon="folder" disabled={disabled} onClick={() => setPick(true)} aria-label={t('Ordner wählen', 'Choose folder')}>
              <span className="hidden @md:inline">{t('Wählen', 'Choose')}</span>
            </Button>
          </div>
        </Field>
      )}
      {pick && (
        <FolderPicker
          value={value || undefined}
          title={pickTitle}
          onPick={(p) => {
            onChange(p)
            setPick(false)
          }}
          onClose={() => setPick(false)}
        />
      )}
    </div>
  )
}

// Ordner, dessen Sicherungen die Liste zeigt. Ohne eigene Wahl (path) gilt der
// Speicherort aus dem Zeitplan. Der Knopf lädt auch die Liste neu.
export function SourceField({ path, plan, onChange, targets, onRefresh }: { path?: string; plan: string; onChange: (path?: string) => void; targets: Targets; onRefresh: () => void }) {
  const { t } = usePrefs()
  const id = useId()
  const [pick, setPick] = useState(false)
  const folder = path ?? plan
  const others = targets.items.filter((x) => x.id !== plan)
  const own = path && path !== plan ? path : ''
  return (
    <div className="space-y-2">
      <Field label={t('Sicherungen aus', 'Backups from')} htmlFor={id}>
        <div className="flex flex-wrap items-center gap-2">
          <Select id={id} className="min-w-0 flex-1 basis-48 truncate" aria-describedby={`${id}-path`} value={own} onChange={(e) => onChange(e.target.value || undefined)}>
            <option value="">{plan ? `${t('Zeitplan', 'Schedule')}: ${folderLabel(plan, targets, t)}` : t('Bitte wählen', 'Please choose')}</option>
            {others.map((x) => (
              <option key={x.id} value={x.id}>
                {targetName(x, t)}
              </option>
            ))}
            {own && !others.some((x) => x.id === own) && <option value={own}>{folderLabel(own, targets, t)}</option>}
          </Select>
          <div className="flex items-center gap-2">
            <Button icon="folder" onClick={() => setPick(true)}>
              {t('Ordner öffnen', 'Open folder')}
            </Button>
            <IconButton icon="refresh" label={t('Sicherungen neu laden', 'Reload backups')} aria-busy={targets.busy} onClick={onRefresh} />
          </div>
        </div>
      </Field>
      <p id={`${id}-path`} className="font-mono text-xs break-all text-stone-500 empty:hidden dark:text-stone-400">
        {folder && folderPath(folder, targets)}
      </p>
      <TargetsError targets={targets} />
      {pick && (
        <FolderPicker
          value={folder && !isTarget(folder) ? folder : undefined}
          title={t('Sicherungsordner öffnen', 'Open backup folder')}
          onPick={(p) => {
            onChange(p)
            setPick(false)
          }}
          onClose={() => setPick(false)}
        />
      )}
    </div>
  )
}
