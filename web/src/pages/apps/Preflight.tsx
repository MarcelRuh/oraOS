// Vorprüfung im Installationsformular: läuft von selbst, sobald alles
// ausgefüllt ist, und steht über den Knöpfen, damit sie niemand übersieht.
import { useEffect, useState } from 'react'
import { api, ApiError, errorText } from '../../api/client'
import { usePrefs } from '../../lib/prefs'
import { bytes } from '../../lib/format'
import { type Preflight, type PreflightDone, preflightState, type PreflightState } from '../../lib/preflight'
import { Button, cx, Spinner } from '../../components/ui'
import { Icon } from '../../components/icons'

// Beim Tippen erst prüfen, wenn kurz Ruhe ist.
const QUIET = 600
// Antwortet der Server so lange nicht, hält die Vorprüfung nicht länger auf.
const PATIENCE = 20_000

/** body = Inhalt der Installation als JSON, null solange sie nicht möglich ist. */
export function usePreflight(path: string, body: string | null) {
  const [done, setDone] = useState<PreflightDone>()
  const [round, setRound] = useState(0)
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

  return { check: preflightState(key, done), recheck: () => setRound((n) => n + 1) }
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
