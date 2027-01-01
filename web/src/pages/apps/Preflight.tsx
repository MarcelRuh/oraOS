// Vorprüfung im Installationsformular: läuft von selbst, sobald alles
// ausgefüllt ist, und steht über den Knöpfen, damit sie niemand übersieht.
import { useEffect, useId, useState } from 'react'
import { api, ApiError, errorText } from '../../api/client'
import { usePrefs } from '../../lib/prefs'
import { bytes } from '../../lib/format'
import { type Preflight, permissionBody, type PreflightDone, preflightState, type PreflightState } from '../../lib/preflight'
import { Button, cx, Spinner } from '../../components/ui'
import { Icon } from '../../components/icons'
import { EditSection } from './form'

// Beim Tippen erst prüfen, wenn kurz Ruhe ist.
const QUIET = 600
// Antwortet der Server so lange nicht, hält die Vorprüfung nicht länger auf.
const PATIENCE = 20_000

/**
 * body = Inhalt der Installation als JSON, null solange sie nicht möglich ist.
 * view = Ansicht des Formulars. Prüfung und gewählte Berechtigungen gelten nur
 * für genau diesen Stand: Jede Änderung prüft neu und verwirft die Auswahl.
 */
export function usePreflight(path: string, body: string | null, view = '') {
  const [done, setDone] = useState<PreflightDone>()
  const [stand, setStand] = useState({ body, view, round: 0 })
  const [chosen, setChosen] = useState<string[]>([])
  // Die Auswahl ging durch eine Änderung verloren – das soll niemand übersehen.
  const [dropped, setDropped] = useState(false)
  const drop = () => {
    if (chosen.length > 0) setDropped(true)
    setChosen([])
  }
  if (stand.body !== body || stand.view !== view) {
    setStand({ body, view, round: stand.body === body ? stand.round : stand.round + 1 })
    drop()
  }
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
    // Während neu geprüft wird, bleiben die letzten Ordner gesperrt stehen, damit nichts springt.
    folders: done?.result?.permissionFolders ?? [],
    ready: check.state === 'ok' || check.state === 'warn',
    chosen,
    dropped,
    body: permissionBody(key, done, chosen),
    toggle: (id: string, on: boolean) => {
      setDropped(false)
      setChosen((c) => (on ? [...c.filter((v) => v !== id), id] : c.filter((v) => v !== id)))
    },
  }
  const recheck = () => {
    setStand((s) => ({ ...s, round: s.round + 1 }))
    drop()
  }
  return { check, recheck, permissions }
}

/** „Berechtigung setzen“: ein Haken je Ordner, immer aus, bis ihn jemand setzt. */
export function PermissionOptions({ permissions: p, disabled }: { permissions: ReturnType<typeof usePreflight>['permissions']; disabled: boolean }) {
  const { t } = usePrefs()
  const hint = useId()
  const title = t('Berechtigung setzen', 'Set permissions')
  const note = 'text-xs text-stone-500 dark:text-stone-400'
  return (
    <EditSection title={title}>
      {p.folders.length > 0 ? (
        <div role="group" aria-label={title} aria-describedby={hint} data-permissions={p.ready ? 'ready' : 'waiting'} className="space-y-2">
          <p id={hint} className={note}>
            {t(
              'Der Freigabebenutzer darf lesen, schreiben und den Ordner betreten. Das gilt nur für den gewählten Ordner selbst. Besitzer und Rechte der Inhalte bleiben unverändert. Die App muss die angezeigte UID verwenden. Die Freigabe gilt dauerhaft, auch für andere Dienste mit derselben UID.',
              'The share user gains read, write and search access only on the selected folder itself. Ownership and permissions of its contents stay unchanged. The app must use the UID shown. Access persists after installation and also applies to other services with the same UID.',
            )}
          </p>
          <ul className="divide-y divide-stone-200 rounded-md ring-1 ring-stone-200 dark:divide-white/10 dark:ring-white/10">
            {p.folders.map((f) => {
              const locked = disabled || !p.ready
              return (
                <li key={f.id}>
                  <label className={cx('flex min-h-11 items-center gap-3 px-3 py-2 text-sm', locked ? 'opacity-60' : 'cursor-pointer')}>
                    <input type="checkbox" className="size-5 shrink-0 accent-brand-600" checked={p.ready && p.chosen.includes(f.id)} disabled={locked} onChange={(e) => p.toggle(f.id, e.target.checked)} />
                    <span className="flex min-w-0 flex-1 flex-wrap items-baseline justify-between gap-x-3">
                      <span className="min-w-0 font-mono text-xs wrap-anywhere">{f.path}</span>
                      <span className={cx('shrink-0', note)}>{t(`Freigabebenutzer · UID ${f.uid}`, `Share user · UID ${f.uid}`)}</span>
                    </span>
                  </label>
                </li>
              )
            })}
          </ul>
        </div>
      ) : (
        <p data-permissions={p.ready ? 'none' : 'waiting'} className={note}>
          {p.ready
            ? t('Keine passenden Ordner. Das geht nur bei vorhandenen Unterordnern auf RAID, Pool oder Einzellaufwerk, in die die App schreiben darf.', 'No suitable folders. This only works for existing subfolders on a RAID, pool or single drive that the app may write to.')
            : t('Passende Ordner stehen hier nach der Vorprüfung.', 'Suitable folders appear here after the pre-check.')}
        </p>
      )}
      <p role="status" className={p.dropped ? 'text-xs text-amber-800 dark:text-amber-300' : 'sr-only'}>
        {p.dropped && t('Seit der Auswahl hat sich etwas geändert. Die Haken sind deshalb wieder aus.', 'Something changed since you made your selection, so the boxes are unticked again.')}
      </p>
    </EditSection>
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
            {t('Die Vorprüfung war nicht möglich. Bei der Installation prüft oraOS noch einmal.', 'The pre-check was not possible. oraOS checks again during installation.')} {check.error}
          </p>
          {again}
        </div>
      )}
    </div>
  )
}

export const installLabel = (check: PreflightState, t: (de: string, en: string) => string) => (check.state === 'warn' ? t('Trotzdem installieren', 'Install anyway') : t('Installieren', 'Install'))
