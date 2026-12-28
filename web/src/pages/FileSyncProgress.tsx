// Fortschritt der Dateisynchronisation mit Pause, Fortsetzen und Abbrechen –
// auf der Sicherungsseite und als Hinweis auf der Startseite.
import { useId, useMemo } from 'react'
import { Alert, Button, ErrorText, Spinner } from '../components/ui'
import { Icon } from '../components/icons'
import { remaining } from '../lib/download'
import { countSteps, isActive, percentDone, phaseText, type Action, type Status } from '../lib/fileSync'
import { bytes, percentSign, rate } from '../lib/format'
import { usePrefs } from '../lib/prefs'
import { Link } from '../lib/router'
import { syncPace, useSyncRate } from '../lib/transfers'
import { useFileSync, type FileSyncState } from '../lib/useFileSync'

const muted = 'text-xs text-stone-600 dark:text-stone-400'

export function SyncProgress({ status }: { status: Status }) {
  const { t, lang } = usePrefs()
  const percent = percentDone(status)
  const measured = useSyncRate(useMemo(() => ({ status }), [status]))
  const pace = syncPace(status, measured)
  const speed = pace?.bytesPerSecond || status.speed
  const left = pace?.etaSeconds ?? status.eta
  // Beim Vergleichen – auch pausiert – steht noch nicht fest, wie viel zu tun ist.
  if (status.phase === 'scanning' || status.total === 0) return status.current ? <p className={`${muted} truncate`} title={status.current}>{status.current}</p> : null
  return (
    <div className="space-y-1.5">
      <progress className="bar block w-full" value={percent} max={100} aria-label={t('Fortschritt', 'Progress')} />
      <p className={`${muted} flex flex-wrap gap-x-3 tabular-nums`}>
        {percent !== undefined && <span>{percent}{percentSign(lang)}</span>}
        {status.bytes > 0 && <span>{t(`${bytes(status.transferred, lang)} von ${bytes(status.bytes, lang)}`, `${bytes(status.transferred, lang)} of ${bytes(status.bytes, lang)}`)}</span>}
        <span>{countSteps(status, t)}</span>
        {status.phase === 'copying' && !!speed && <span>{rate(speed, lang)}</span>}
        {status.phase === 'copying' && left !== undefined && left > 0 && <span>{t(`noch etwa ${remaining(left, lang)}`, `about ${remaining(left, lang)} left`)}</span>}
      </p>
      {status.current && <p className={`${muted} truncate`} title={status.current}>{status.current}</p>}
    </div>
  )
}

// aria-busy statt disabled: Ein gesperrter Knopf verlöre den Tastaturfokus.
export function SyncControls({ sync }: { sync: FileSyncState }) {
  const { t } = usePrefs()
  if (!sync.data || !isActive(sync.data.status.phase)) return null
  const { plan, status } = sync.data
  const paused = status.phase === 'paused'
  const act = (action: Action) => void sync.act(action, plan.revision)
  return (
    <div className="flex flex-wrap gap-2">
      <Button size="sm" variant={paused ? 'primary' : 'secondary'} icon={paused ? 'play' : undefined} aria-busy={sync.busy === 'pause' || sync.busy === 'resume'} onClick={() => act(paused ? 'resume' : 'pause')}>
        {paused ? t('Fortsetzen', 'Resume') : t('Pause', 'Pause')}
      </Button>
      <Button size="sm" icon="x" aria-busy={sync.busy === 'cancel'} onClick={() => act('cancel')}>
        {t('Abbrechen', 'Cancel')}
      </Button>
    </div>
  )
}

export function StaleNote({ error }: { error: string }) {
  const { t } = usePrefs()
  if (!error) return null
  return <p className={muted}>{t('Der Stand ist gerade nicht abrufbar. oraOS versucht es weiter.', 'The status is unavailable right now. oraOS keeps trying.')}</p>
}

/** Startseite: nur sichtbar, solange etwas läuft oder der letzte Lauf gescheitert ist. */
export function FileSyncNotice({ active }: { active: boolean }) {
  const { t } = usePrefs()
  const title = useId()
  const sync = useFileSync(30_000, active)
  const status = sync.data?.status
  if (!status) return null
  const link = (text: string) => <Link to="/backup?tab=sync" className="inline-flex items-center text-sm font-medium underline pointer-coarse:min-h-11">{text}</Link>
  if (status.phase === 'error')
    return (
      <Alert tone="warn" title={phaseText('error', t)}>
        {status.message && <p className="wrap-anywhere">{status.message}</p>}
        {link(t('Zur Synchronisation', 'Go to sync'))}
      </Alert>
    )
  if (!isActive(status.phase)) return null
  return (
    <section aria-labelledby={title} className="flex gap-3 rounded-md border-l-2 border-sky-500 bg-sky-50 p-4 text-sm text-stone-900 ring-1 ring-sky-200 dark:bg-sky-500/8 dark:text-stone-100 dark:ring-sky-500/25">
      {status.phase === 'paused' ? <Icon name="clock" className="mt-0.5 size-5 shrink-0" /> : <Spinner className="mt-0.5 size-5 shrink-0" />}
      <div className="min-w-0 flex-1 space-y-2">
        <div role="status"><h2 id={title} className="font-semibold">{phaseText(status.phase, t)}</h2></div>
        <SyncProgress status={status} />
        <StaleNote error={sync.loadError} />
        {sync.error && <ErrorText error={sync.error} />}
        <div className="flex flex-wrap items-center gap-x-4 gap-y-2">
          <SyncControls sync={sync} />
          {link(t('Details', 'Details'))}
        </div>
      </div>
    </section>
  )
}
