// Vorprüfung im Installationsformular: läuft von selbst, sobald alles
// ausgefüllt ist, und steht über den Knöpfen, damit sie niemand übersieht.
// Dazu die Ordnerberechtigungen: beim Installieren und Speichern automatisch, für
// installierte Apps auch einzeln. Zu wählen gibt es dabei nichts.
import { useEffect, useState } from 'react'
import { api, ApiError, enc, errorText, type S } from '../../api/client'
import { usePrefs } from '../../lib/prefs'
import { useApi } from '../../lib/useApi'
import { bytes } from '../../lib/format'
import { installPermissions, type PermissionFolder, type Preflight, type PreflightDone, preflightState, type PreflightState, updatePermissions } from '../../lib/preflight'
import { Alert, Button, cx, ErrorText, Spinner } from '../../components/ui'
import { Icon } from '../../components/icons'
import { EditSection } from './form'

// Beim Tippen erst prüfen, wenn kurz Ruhe ist.
const QUIET = 600
// Antwortet der Server so lange nicht, hält die Vorprüfung nicht länger auf.
const PATIENCE = 20_000

/**
 * body = Inhalt der Installation als JSON, null solange sie nicht möglich ist.
 * Prüfung und Ordner gelten nur für genau diesen Stand: Jede Änderung prüft neu,
 * auch zurück zu einem schon geprüften Stand.
 */
export function usePreflight(path: string, body: string | null) {
  const [done, setDone] = useState<PreflightDone>()
  const [stand, setStand] = useState({ body, round: 0 })
  if (stand.body !== body) setStand({ body, round: stand.round + 1 })
  const { round } = stand
  const key = body === null ? null : `${round} ${body}`

  useEffect(() => {
    if (body === null) return
    const k = `${round} ${body}`
    let current = true
    let limit = 0
    const finish = (d: Omit<PreflightDone, 'key'>) => {
      window.clearTimeout(limit)
      if (current) setDone({ key: k, ...d })
      current = false
    }
    const start = window.setTimeout(() => {
      limit = window.setTimeout(() => finish({ error: '' }), PATIENCE)
      api.post<Preflight>(path, JSON.parse(body)).then(
        (result) => finish({ result }),
        (e: unknown) => finish({ error: errorText(e), status: e instanceof ApiError ? e.status : undefined }),
      )
    }, QUIET)
    return () => {
      current = false
      window.clearTimeout(start)
      window.clearTimeout(limit)
    }
  }, [path, body, round])

  const check = preflightState(key, done)
  const permissions = {
    check,
    // Während neu geprüft wird, bleiben die letzten Ordner blass stehen, damit nichts springt.
    folders: done?.result?.permissionFolders ?? [],
    body: installPermissions(key, done),
  }
  const recheck = () => setStand((s) => ({ ...s, round: s.round + 1 }))
  return { check, recheck, permissions }
}

/**
 * Gespeicherte Ordner einer installierten App. Geladen wird nur, solange active
 * gilt, und jedes Mal neu. body gibt es nur zur Liste, die gerade dasteht.
 */
export function useAppPermissions(appId: string, active: boolean) {
  const list = useApi<S['AppPermissionOptions']>(active ? `/apps/${enc(appId)}/permissions` : null)
  const [checking, setChecking] = useState(false)
  // Scheitert das Laden, gilt auch eine ältere Liste nicht mehr.
  const folders = list.error ? [] : (list.data?.permissionFolders ?? [])
  const ready = !!list.data && !list.error && !checking
  const recheck = async () => {
    setChecking(true)
    await list.reload()
    setChecking(false)
  }
  return { folders, ready, body: ready ? updatePermissions(folders) : null, error: list.error, checking, recheck }
}

const small = 'text-xs text-stone-500 dark:text-stone-400'
const sectionTitle = (t: (de: string, en: string) => string) => t('Ordnerberechtigungen', 'Folder permissions')

/** Wer wann Zugriff bekommt, wie lange und was ausgenommen ist. */
function PermissionNote({ action }: { action: 'install' | 'save' | 'update' }) {
  const { t } = usePrefs()
  const how = {
    install: t('beim Installieren automatisch', 'automatically during installation'),
    save: t('beim Speichern automatisch', 'automatically when you save'),
    update: t('mit „Berechtigungen aktualisieren“', 'with “Update permissions”'),
  }[action]
  return (
    <p data-permission-note={action} className={small}>
      {t(
        `Läuft die App mit der UID von oraos-share, erhält sie ${how} Lese- und Schreibzugriff auf ihre beschreibbaren freigegebenen Ordner, auch auf vorhandene Inhalte.`,
        `If the app runs with the UID of oraos-share, it gets read and write access to its writable shared folders ${how}, including existing contents.`,
      )}{' '}
      <span className="font-medium text-stone-700 dark:text-stone-200">
        {t('Das gilt dauerhaft und auch für andere Dienste mit derselben UID.', 'This is permanent and also applies to other services with the same UID.')}
      </span>{' '}
      {t('Geschützte Pfade und Links sind ausgenommen.', 'Protected paths and links are left out.')}
    </p>
  )
}

function FolderList({ label, folders, ready }: { label: string; folders: readonly PermissionFolder[]; ready: boolean }) {
  return (
    <div data-permissions={ready ? 'ready' : 'waiting'} className={cx('space-y-1.5', !ready && 'opacity-60')}>
      <p className={small}>{label}</p>
      <ul aria-label={label} aria-busy={!ready} className="divide-y divide-stone-200 rounded-md ring-1 ring-stone-200 dark:divide-white/10 dark:ring-white/10">
        {folders.map((f) => (
          <li key={f.id} className="flex flex-wrap items-baseline justify-between gap-x-3 px-3 py-2">
            <span className="min-w-0 font-mono text-xs wrap-anywhere">{f.path}</span>
            <span className={cx('shrink-0', small)}>oraos-share · UID {f.uid}</span>
          </li>
        ))}
      </ul>
    </div>
  )
}

function NoFolders() {
  const { t } = usePrefs()
  return (
    <p data-permissions="none" className={small}>
      {t('Keine passenden Ordner. Das geht nur bei vorhandenen Unterordnern auf RAID, Pool oder Einzellaufwerk, in die die App schreiben darf.', 'No suitable folders. This only works for existing subfolders on a RAID, pool or single drive that the app may write to.')}
    </p>
  )
}

/** Installationsformular: mögliche Ordner der Vorprüfung, ohne Auswahl. */
export function InstallPermissions({ permissions: { check, folders } }: { permissions: ReturnType<typeof usePreflight>['permissions'] }) {
  const { t } = usePrefs()
  const ready = check.state === 'ok' || check.state === 'warn'
  return (
    <EditSection title={sectionTitle(t)}>
      {check.state === 'skipped' ? (
        <p data-permissions="skipped" className="text-xs text-amber-800 dark:text-amber-300">
          {t(
            'Ohne Vorprüfung setzt oraOS beim Installieren keine Berechtigungen. Prüfe erneut oder hole es nach der Installation unter „Bearbeiten“ → „Berechtigungen“ nach.',
            'Without the pre-check, oraOS sets no permissions during installation. Check again, or do it after installation under “Edit” → “Permissions”.',
          )}
        </p>
      ) : ready && folders.length === 0 ? (
        <NoFolders />
      ) : (
        <>
          <PermissionNote action="install" />
          {folders.length > 0 ? (
            <FolderList label={t('Mögliche Ordner. Ob die UID passt, prüft oraOS beim Installieren.', 'Possible folders. oraOS checks during installation whether the UID matches.')} folders={folders} ready={ready} />
          ) : (
            <p data-permissions="waiting" className={small}>
              {t('Mögliche Ordner stehen hier nach der Vorprüfung.', 'Possible folders appear here after the pre-check.')}
            </p>
          )}
        </>
      )}
    </EditSection>
  )
}

/** Hinweis beim Bearbeiten: Auch das Speichern setzt die Berechtigungen. */
export function SavePermissions() {
  const { t } = usePrefs()
  return (
    <EditSection title={sectionTitle(t)}>
      <PermissionNote action="save" />
    </EditSection>
  )
}

/** Reiter „Berechtigungen“: eigene Aktion, die weder speichert noch neu startet. */
export function AppPermissions({ state: { folders, ready, error, checking, recheck }, unsaved, disabled }: { state: ReturnType<typeof useAppPermissions>; unsaved: boolean; disabled: boolean }) {
  const { t } = usePrefs()
  return (
    <>
      <Alert tone="info">{t('Die App startet dabei nicht neu und ihre Einstellungen bleiben, wie sie sind.', 'The app does not restart and its settings stay as they are.')}</Alert>
      {unsaved && (
        <Alert tone="warn">{t('Du hast ungespeicherte Änderungen. Ordner daraus erscheinen hier erst nach dem Speichern.', 'You have unsaved changes. Folders from them appear here only after saving.')}</Alert>
      )}
      <ErrorText error={error} />
      {error ? (
        <Button size="sm" icon="refresh" busy={checking} disabled={disabled} onClick={() => void recheck()}>
          {t('Erneut laden', 'Load again')}
        </Button>
      ) : (
        <EditSection title={sectionTitle(t)}>
          {folders.length > 0 ? (
            <>
              <PermissionNote action="update" />
              <FolderList label={t('Gespeicherte Ordner der App', 'Saved folders of the app')} folders={folders} ready={ready} />
            </>
          ) : ready ? (
            <NoFolders />
          ) : (
            <p data-permissions="waiting" className={small}>{t('Ordner werden geladen …', 'Loading folders …')}</p>
          )}
        </EditSection>
      )}
    </>
  )
}

export function PreflightNote({ check, recheck }: { check: PreflightState; recheck: () => void }) {
  const { t, lang } = usePrefs()
  const free = 'freeBytes' in check && check.freeBytes !== undefined ? t(`${bytes(check.freeBytes, lang)} frei`, `${bytes(check.freeBytes, lang)} free`) : ''
  const again = (
    <Button size="sm" variant="ghost" icon="refresh" className="shrink-0" onClick={recheck}>
      {t('Erneut prüfen', 'Check again')}
    </Button>
  )
  return (
    <div role="status" data-preflight={check.state} className={check.state === 'idle' ? 'sr-only' : 'mb-1 w-full basis-full text-sm'}>
      {check.state === 'checking' && (
        <p className="flex items-center gap-2 text-stone-600 dark:text-stone-400">
          <Spinner className="size-4" /> {t('Vorprüfung läuft …', 'Running pre-check …')}
        </p>
      )}
      {check.state === 'ok' && (
        <p className="flex items-center gap-2 text-emerald-700 dark:text-emerald-300">
          <Icon name="check" className="size-4 shrink-0" />
          {[t('Vorprüfung bestanden', 'Pre-check passed'), free].filter(Boolean).join(' · ')}
        </p>
      )}
      {check.state === 'warn' && (
        <div className="flex items-start gap-2 text-amber-800 dark:text-amber-300">
          <Icon name="alert" className="mt-0.5 size-4 shrink-0" />
          <div className="min-w-0 flex-1">
            <p className="font-medium">{[t('Bitte vorher lesen', 'Please read first'), free].filter(Boolean).join(' · ')}</p>
            {/* Viele Hinweise scrollen in sich, damit auf kleinen Bildschirmen das Formular Platz behält. */}
            <ul
              tabIndex={check.warnings.length > 2 ? 0 : undefined}
              aria-label={t('Hinweise', 'Notes')}
              className={cx('max-h-[22dvh] overflow-y-auto', check.warnings.length > 1 && 'list-disc space-y-0.5 pl-4')}
            >
              {check.warnings.map((w) => (
                <li key={w.de} className="wrap-anywhere">
                  {t(w.de, w.en)}
                </li>
              ))}
            </ul>
          </div>
        </div>
      )}
      {check.state === 'error' && (
        <div className="flex flex-wrap items-start justify-between gap-2 text-red-700 dark:text-red-300">
          <div className="flex min-w-0 flex-1 basis-52 items-start gap-2">
            <Icon name="alert" className="mt-0.5 size-4 shrink-0" />
            <div className="min-w-0">
              <p className="font-medium">{t('So geht es noch nicht', 'Not ready yet')}</p>
              <p className="wrap-anywhere whitespace-pre-line">{check.error}</p>
            </div>
          </div>
          {again}
        </div>
      )}
      {check.state === 'skipped' && (
        <div className="flex flex-wrap items-start justify-between gap-2 text-stone-600 dark:text-stone-400">
          <p className="min-w-0 flex-1 basis-52 wrap-anywhere">
            {t(
              'Die Vorprüfung war nicht möglich. Bei der Installation prüft oraOS noch einmal, setzt dann aber keine Ordnerberechtigungen.',
              'The pre-check was not possible. oraOS checks again during installation but then sets no folder permissions.',
            )} {check.error}
          </p>
          {again}
        </div>
      )}
    </div>
  )
}

export const installLabel = (check: PreflightState, t: (de: string, en: string) => string) => (check.state === 'warn' ? t('Trotzdem installieren', 'Install anyway') : t('Installieren', 'Install'))
