import { useContext, useEffect, useId, useRef, useState, useSyncExternalStore } from 'react'
import { api, type S } from '../api/client'
import { grouped, jobAppId, jobIssue, recentJobs, seenKey, targetFor } from '../lib/activity'
import { useEvents } from '../lib/events'
import { canCancelCopy, copyPercent, copyStatus, copyText, requestCopyCancel, stoppingJob } from '../lib/fileCopy'
import { isActive, percentDone, phaseText, type SyncView } from '../lib/fileSync'
import { dateTime } from '../lib/format'
import { PACKAGES_HREF, packageProblem, packagesBusy, type PackageStatus } from '../lib/packageUpdates'
import { usePrefs } from '../lib/prefs'
import { Link } from '../lib/router'
import { useSession } from '../lib/session'
import { updateFailure } from '../lib/updateStatus'
import { jobPace, paceText, syncPace, uploadPace, useJobRates, useSyncRate } from '../lib/transfers'
import { useApi, useInterval } from '../lib/useApi'
import { wasCancelled } from '../lib/jobActions'
import { Transfers } from '../lib/windowActive'
import { CopyCancel } from './CopyCancel'
import { Icon } from './icons'
import { InstallActions } from './InstallActions'
import { IssueDetails } from './IssueDetails'
import { cx } from './ui'
import './activity.css'

function readSeen(key: string) {
  try { return Number(localStorage.getItem(key)) || 0 } catch { return 0 }
}

type Activity = { id: string; to: string; label: string; detail: string; percent?: number; phase?: number; live: boolean; paused?: boolean; failed?: boolean; warning?: boolean; issue?: S['AppIssue']; job?: S['Job'] }

export function ActivityCenter({ className }: { className: string }) {
  const { t, lang } = usePrefs()
  const { user } = useSession()
  const key = seenKey(user.id, user.name)
  const id = useId()
  const panel = useRef<HTMLDivElement>(null)
  const [open, setOpen] = useState(false)
  const [seen, setSeen] = useState(() => readSeen(key))
  // Der Kopierauftrag, dessen Abbruch der Server angenommen hat.
  const [stopping, setStopping] = useState('')
  const channel = useContext(Transfers)
  const transfer = useSyncExternalStore(channel.subscribe, channel.read, channel.read)
  const log = useApi<{ notifications: S['Notification'][] }>('/notify/log?limit=32')
  const jobs = useApi<{ jobs: S['Job'][] }>('/jobs?limit=20&includeActive=true')
  const update = useApi<S['UpdateStatus']>('/system/update')
  const packages = useApi<PackageStatus>('/system/packages')
  const checks = useApi<S['BackupChecks']>('/backup-checks')
  const sync = useApi<SyncView>('/file-sync')
  const syncing = isActive(sync.data?.status.phase)
  // Der Abgleich meldet keine Ereignisse. Schnell gefragt wird nur, solange jemand hinsieht.
  useInterval(() => sync.reload(), !syncing ? 60_000 : open ? 2000 : 15_000)
  const syncRate = useSyncRate(sync.data)
  const rates = useJobRates(jobs.data)
  const list = log.data?.notifications ?? []
  const unseen = list.filter(n => n.id > seen).length
  const mark = () => {
    if (!list.length) return
    const latest = Math.max(readSeen(key), seen, ...list.map(n => n.id))
    try { localStorage.setItem(key, String(latest)) } catch { /* private browsing */ }
    setSeen(latest)
  }
  useEffect(() => {
    const sync = (e: StorageEvent) => { if (e.key === key || !e.key) setSeen(readSeen(key)) }
    window.addEventListener('storage', sync)
    return () => window.removeEventListener('storage', sync)
  }, [key])

  const refresh = () => Promise.all([jobs.reload(), update.reload(), packages.reload(), checks.reload(), log.reload(), sync.reload()])
  useEvents(['notification'], () => void log.reload())
  useEvents(['update'], () => void update.reload())
  useEvents(['packages'], () => void packages.reload())
  const backupDirty = useRef(false)
  useEvents(['backups'], () => { backupDirty.current = true })
  useEvents(['ws.reconnected'], refresh)
  // Coalesce bursts of progress events, including the final state.
  const dirty = useRef(false)
  useEvents(['job'], () => { dirty.current = true })
  useInterval(() => {
    if (!backupDirty.current) return
    backupDirty.current = false
    return checks.reload()
  }, 900)
  useInterval(() => {
    if (!dirty.current) return
    dirty.current = false
    return jobs.reload()
  }, 900)

  const rows: Activity[] = []
  if (transfer) {
    const [done, total, percent, errors, paused] = transfer.split(',').map(Number)
    const live = done + errors + paused < total
    rows.push({ id: 'upload', to: '/files', label: t('Dateiimport', 'File upload'), live, percent, paused: paused > 0, failed: errors > 0,
      detail: [t(`${done} von ${total} gespeichert`, `${done} of ${total} saved`), live && paceText(uploadPace(transfer), lang), errors && t(`${errors} Fehler`, `${errors} failed`), paused && t(`${paused} pausiert`, `${paused} paused`)].filter(Boolean).join(' · ') })
  }
  const copy = sync.data?.status
  if (copy && syncing) {
    rows.push({ id: 'sync', to: '/backup?tab=sync', label: t('Dateiabgleich', 'File sync'), live: true, paused: copy.phase === 'paused',
      percent: copy.phase === 'scanning' ? undefined : percentDone(copy),
      detail: [phaseText(copy.phase, t), paceText(syncPace(copy, syncRate), lang)].filter(Boolean).join(' · ') })
  }
  const up = update.data
  if (up && up.state !== 'idle') {
    const failure = updateFailure(up)
    const state = {
      failed: failure ? {
        download: t('Vorbereitung fehlgeschlagen', 'Preparation failed'), install: t('Installation fehlgeschlagen', 'Installation failed'), unknown: t('Update fehlgeschlagen', 'Update failed'),
      }[failure] : t('Suche fehlgeschlagen', 'Check failed'),
      checking: t('Suche läuft', 'Checking'), downloading: t('Laden und prüfen', 'Downloading and verifying'),
      installing: t('Installation läuft', 'Installing'), done: t('Installiert', 'Installed'),
    }[up.state]
    rows.push({ id: 'update', to: '/system?tab=update', label: 'oraOS Update', detail: state, phase: ['checking', 'downloading', 'installing'].indexOf(up.state) + 1, live: up.state !== 'failed' && up.state !== 'done', failed: !!failure, warning: up.state === 'failed' && !failure })
  }
  const pk = packages.data
  const problem = pk && packageProblem(pk, t)
  if (pk && (problem || packagesBusy(pk) || pk.state === 'done')) {
    rows.push({ id: 'packages', to: PACKAGES_HREF, label: t('Debian und ZFS', 'Debian and ZFS'), live: packagesBusy(pk), failed: problem?.tone === 'crit', warning: problem?.tone === 'warn',
      detail: problem?.short ?? (pk.state === 'checking' ? t('Suche läuft', 'Checking') : pk.state === 'installing' ? t('Installation läuft', 'Installing') : t('Installiert', 'Installed')) })
  }
  if (checks.data?.running) {
    const p = checks.data.progress
    rows.push({ id: 'check', to: '/backup?tab=protection', live: true, label: p?.mode === 'restore' ? t('Testwiederherstellung', 'Trial restore') : t('Sicherungen prüfen', 'Checking backups'),
      detail: p ? t(`${p.done} von ${p.total} geprüft`, `${p.done} of ${p.total} checked`) : t('Läuft', 'Running'),
      percent: p && p.total > 0 ? Math.floor(100 * p.done / p.total) : undefined })
  }
  const all = (jobs.data?.jobs ?? []).map(j => j.id === stopping ? stoppingJob(j) : j)
  const running = all.filter(j => j.state === 'running' || j.state === 'queued')
  for (const j of [...running, ...recentJobs(all)]) {
    const live = j.state === 'running' || j.state === 'queued'
    const issue = jobIssue(j)
    const app = issue && jobAppId(j)
    const cancelled = wasCancelled(j)
    const pace = jobPace(j, rates[j.id], lang)
    const copying = copyText(j, pace, t)
    const step = copying?.label ?? (j.message || j.kind)
    const name = app && !step.toLowerCase().includes(app.toLowerCase()) ? `${app} · ${step}` : step
    const state = cancelled ? t('Abgebrochen', 'Cancelled') : j.state === 'failed' ? t('Fehlgeschlagen', 'Failed') : t('Abgeschlossen', 'Completed')
    rows.push({ id: 'job-' + j.id, to: targetFor(j.kind), label: name, live, failed: j.state === 'failed' && !cancelled, warning: copying?.waiting, issue, job: j,
      detail: live
        ? copying?.detail ?? (j.state === 'queued' ? t('Wartet', 'Queued') : [j.kind, pace].filter(Boolean).join(' · '))
        : (copying?.detail || state) + ' · ' + dateTime(j.finishedAt ?? j.createdAt, lang),
      percent: copying ? copyPercent(j) : j.state === 'running' ? Math.floor(j.progress * 100) : undefined })
  }
  const active = rows.filter(r => r.live)
  const finished = rows.filter(r => !r.live)
  useInterval(refresh, 6000, open && active.some(r => r.id !== 'upload' && r.id !== 'sync'))
  const error = jobs.error || checks.error || update.error || packages.error || log.error
  const hide = () => panel.current?.hidePopover()
  const title = t('Aktivitätszentrum', 'Activity centre')
  const label = [title, active.length && t(`${active.length} aktiv`, `${active.length} active`), unseen && t(`${unseen} neu`, `${unseen} new`)].filter(Boolean).join(' · ')
  const cancelCopy = async (id: string) => {
    if (await requestCopyCancel(api, id)) setStopping(id)
    await jobs.reload()
  }
  const actions = (r: Activity, className: string) => {
    const { job } = r
    const own = job && r.live && copyStatus(job)
    if (own) return canCancelCopy(own) && <CopyCancel key={job.id} className={className} onCancel={() => cancelCopy(job.id)} />
    return job && (
      <InstallActions job={job} name={r.label} className={cx('space-y-2', className)} onRetry={() => void jobs.reload()} onCancel={() => void jobs.reload()} />
    )
  }
  const render = (r: Activity) => r.issue ? (
    <li key={r.id}>
      <details className="activity-group">
        <summary className="activity-row cursor-pointer">
          <Icon name="alert" className="mt-0.5 size-5 text-red-700 dark:text-red-300" />
          <span className="min-w-0 flex-1"><strong>{r.label}</strong>
            <span className="block">{t(r.issue.title, r.issue.titleEn)}</span>
            <span className="activity-note block">{r.detail}</span></span>
          <Icon name="chevron" className="activity-arrow size-4" />
        </summary>
        <div className="px-3 py-2">
          <IssueDetails issue={r.issue} />
          {actions(r, 'py-2')}
          <Link to={r.to} className="activity-action" onClick={hide}>{t('Bereich öffnen', 'Open section')}</Link>
        </div>
      </details>
    </li>
  ) : (
    <li key={r.id}>
      <Link to={r.to} onClick={hide} className="activity-row">
        <Icon name={r.failed || r.warning ? 'alert' : r.live || r.paused ? 'clock' : r.job && wasCancelled(r.job) ? 'x' : 'check'} className={cx('mt-0.5 size-5', r.failed ? 'text-red-700 dark:text-red-300' : r.warning ? 'text-amber-800 dark:text-amber-300' : 'text-brand-700 dark:text-brand-300')} />
        <div className="min-w-0 flex-1">
          <div className="flex items-start justify-between gap-2 font-semibold"><span>{r.label}</span>{r.live && r.percent != null && <span className="tabular-nums">{r.percent}%</span>}</div>
          {r.live && r.percent != null && <progress className="bar my-1 block w-full" value={r.percent} max={100} aria-label={r.label} />}
          {r.live && !!r.phase && <div className="activity-phases" aria-hidden="true">
            {[1, 2, 3].map(step => <i key={step} data-state={step === r.phase ? 'current' : step < (r.phase ?? 0) ? 'past' : 'next'} />)}
          </div>}
          <div className="activity-note">{r.detail}</div>
        </div>
      </Link>
      {actions(r, 'pr-3 pb-2 pl-11')}
    </li>
  )
  return <>
    <button type="button" className={cx(className, 'relative w-9 px-0')} popoverTarget={id} title={label} aria-label={label}>
      <Icon name="bell" className="size-[18px]" />
      {!!active.length && <span className="absolute bottom-1 h-0.5 w-4 rounded-full bg-teal-700 dark:bg-teal-300" />}
      {!!unseen && <span aria-hidden="true" className="absolute top-0 right-0 min-w-4.5 pointer-coarse:top-1 rounded-full bg-brand-700 px-1 text-xs font-bold text-white">{unseen > 9 ? '9+' : unseen}</span>}
    </button>
    <div id={id} ref={panel} popover="auto" className="menu-panel glass-strong scroll-thin activity" aria-labelledby={id+'-title'}
      onToggle={e => {
        const visible = e.newState === 'open'
        setOpen(visible)
        if (visible) refresh()
      }}>
      <h2 className="px-3 pt-2 text-xl font-bold tracking-tight" id={id+'-title'}>{title}</h2>
      {error && <p className="px-3 py-2 text-sm text-red-700 dark:text-red-300" role="status">{t('Stand möglicherweise veraltet.', 'Status may be outdated.')} {error}</p>}
      <p className="activity-caption" role="status">{active.length ? t(`${active.length} aktiv`, `${active.length} active`) : jobs.loading || checks.loading || update.loading || packages.loading ? t('Wird geladen …', 'Loading …') : error ? t('Status unvollständig', 'Partial status') : t('Keine laufenden Vorgänge', 'No active tasks')}</p>
      <p className="sr-only" role="status">{running.some(j => copyStatus(j)?.phase === 'stopping') && t('Kopieren wird abgebrochen', 'Cancelling copying')}</p>
      <ul>{active.map(render)}</ul>
      {!!finished.length && <details open={!active.length}><summary className="activity-caption cursor-pointer">{t('Zuletzt', 'Recent')} ({finished.length})</summary><ul>{finished.map(render)}</ul></details>}
      <div className="mt-2 flex flex-wrap items-center justify-between gap-x-2 border-t border-current/15 px-3 pt-2">
        <h3 className="font-bold">{t('Mitteilungen', 'Notifications')}</h3>
        <Link className="activity-action" to="/notifications" onClick={hide}>{t('Alle anzeigen', 'Show all')}</Link>
      </div>
      {!!unseen && <button className="activity-action px-3" type="button" onClick={mark}>{t('Angezeigte als gelesen markieren', 'Mark displayed as read')}</button>}
      {log.data && !list.length && <p className="activity-note px-3 py-2">{t('Keine Mitteilungen.', 'No notifications.')}</p>}
      {grouped(list).map(group => {
        const n = group[0]
        const to = targetFor(n.source ?? '', n.title)
        return <details key={JSON.stringify([n.source,n.level,n.title])} className="activity-group">
          <summary className="activity-row cursor-pointer">
            <Icon name={n.level === 'info' ? 'info' : 'alert'} className={cx('mt-0.5 size-5', n.level === 'critical' ? 'text-red-700 dark:text-red-300' : n.level === 'warning' ? 'text-amber-800 dark:text-amber-300' : 'text-sky-700 dark:text-sky-300')} />
            <span className="min-w-0 flex-1"><strong>{n.title}</strong> {group.length > 1 && <span>×{group.length}</span>}
              <span className="activity-note block">{n.id > seen && <b>{t('Neu', 'New')} · </b>}{dateTime(n.at, lang)}</span></span>
            <Icon name="chevron" className="activity-arrow size-4" />
          </summary>
          <div className="px-3 pb-2 text-sm">{group.map(m => <p className="mb-2" key={m.id}><span className="activity-note block">{dateTime(m.at, lang)}</span>{m.message}</p>)}
            <Link to={to} className="activity-action" onClick={hide}>{t('Bereich öffnen', 'Open section')}</Link>
          </div>
        </details>
      })}
    </div>
  </>
}
