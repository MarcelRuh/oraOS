// Verfolgt einen Hintergrund-Auftrag (Live über WebSocket, sonst Abfrage).
import { useCallback, useEffect, useRef, useState } from 'react'
import { api, ApiError, enc, type S } from '../api/client'
import { onEvent, useEvents } from '../lib/events'
import { useInterval } from '../lib/useApi'
import { usePrefs, useT } from '../lib/prefs'
import { downloadText, jobDownload } from '../lib/download'
import { jobIssue } from '../lib/activity'
import { Alert, cx, Spinner } from './ui'
import { Icon } from './icons'
import { failedInstall, wasCancelled } from '../lib/jobActions'
import { InstallActions } from './InstallActions'
import { IssueDetails } from './IssueDetails'

type JobLite = Pick<S['Job'], 'id' | 'state' | 'progress' | 'message' | 'error' | 'result'> & { kind?: string }

export function useJob(jobId: string | undefined, initial?: JobLite) {
  const [job, setJob] = useState<JobLite | undefined>(initial)
  const current = job?.id === jobId ? job : initial?.id === jobId ? initial : undefined
  const finished = !!current && current.state !== 'running' && current.state !== 'queued'
  useEffect(() => {
    if (!jobId || finished) return
    let request: AbortController | undefined
    const poll = async () => {
      if (request) return
      const controller = new AbortController()
      request = controller
      try {
        const update = await api.get<S['Job']>('/jobs/' + enc(jobId), controller.signal)
        if (!controller.signal.aborted) setJob(update)
      } catch (e) {
        // Fehlt der Auftrag, endet das Warten. Sonst nächster Versuch beim nächsten Takt.
        if (e instanceof ApiError && e.status === 404) setJob({ id: jobId, state: 'failed', progress: 0, message: '', error: e.message })
      } finally {
        request = undefined
      }
    }
    const unsubscribe = onEvent(['job'], (m) => {
      const update = m.data as JobLite | undefined
      if (update?.id !== jobId) return
      request?.abort()
      setJob(update)
    })
    void poll()
    const timer = window.setInterval(() => {
      if (document.visibilityState === 'visible') void poll()
    }, 2500)
    return () => {
      window.clearInterval(timer)
      unsubscribe()
      request?.abort()
    }
  }, [jobId, finished])
  // Ob sich eine gescheiterte Installation wiederholen lässt, steht nur in der Antwort
  // für die auftraggebende Person, nie im Ereignis an alle.
  const ask = !!current && failedInstall(current)
  useEffect(() => {
    if (!jobId || !ask) return
    const controller = new AbortController()
    api
      .get<S['Job']>('/jobs/' + enc(jobId), controller.signal)
      .then((update) => !controller.signal.aborted && setJob(update))
      .catch(() => {}) // ohne Antwort eben kein Knopf
    return () => controller.abort()
  }, [jobId, ask])
  return current
}

// Verständlicher Name für einen Befehl aus der Vorschau (wie progressText im Backend).
export function stepLabel(cmd: string[], t: (de: string, en: string) => string): string {
  const prog = (cmd[0] ?? '').split('/').pop() ?? ''
  const sub = cmd[1] ?? ''
  const dev = cmd.find((a) => a.startsWith('/dev/'))?.split('/').pop()
  if (prog === 'wipefs') return t(`Alte Daten löschen${dev ? ': ' + dev : ''}`, `Erase old data${dev ? ': ' + dev : ''}`)
  if (prog === 'udevadm') return t('Auf das System warten', 'Wait for the system')
  if (prog === 'zpool') {
    if (sub === 'create') return t('Speicher (RAID) anlegen', 'Create storage (RAID)')
    if (sub === 'destroy') return t('Speicher löschen', 'Delete storage')
    if (sub === 'replace') return t('Platte tauschen', 'Replace disk')
    if (sub === 'attach' || sub === 'add') return t('Speicher erweitern', 'Expand storage')
    if (sub === 'set') return t('Einstellungen setzen', 'Apply settings')
  }
  if (prog === 'zfs') {
    if (sub === 'create') return t('Ordner anlegen', 'Create folder')
    if (sub === 'destroy') return t('Löschen', 'Delete')
    if (sub === 'rollback') return t('Zurücksetzen', 'Roll back')
    if (sub === 'set') return t('Einstellungen setzen', 'Apply settings')
  }
  if (prog === 'docker') return t('App stoppen', 'Stop app')
  return prog
}

/** Warum ein Auftrag gescheitert ist: mit Befund samt Abhilfe, sonst die Meldung des Auftrags. */
export function JobFailure({ job }: { job: JobLite }) {
  const t = useT()
  const issue = jobIssue(job)
  if (wasCancelled(job))
    return (
      <Alert tone="info" title={t('Installation abgebrochen', 'Installation cancelled')}>
        {t('Die App wurde nicht gestartet. Du kannst sie jederzeit neu installieren.', 'The app was not started. You can install it again at any time.')}
      </Alert>
    )
  if (issue)
    return (
      <Alert tone="crit" title={t(issue.title, issue.titleEn)}>
        <IssueDetails issue={issue} />
      </Alert>
    )
  return (
    <Alert tone="crit" title={t('Das hat nicht geklappt', 'That did not work')}>
      {job.error || job.message || t('Details stehen im Protokoll.', 'Details are in the log.')}
    </Alert>
  )
}

export function JobSuccess({ job }: { job: JobLite }) {
  const t = useT()
  const changed = job.result?.permissionsChanged
  const skipped = job.result?.permissionsSkipped
  const unavailable = job.result?.permissionsUnavailable
  return (
    <>
      <Alert tone="ok" title={t('Fertig', 'Done')}>
        {typeof changed !== 'number'
          ? job.message
          : changed === 1
            ? t('oraOS hat die Rechte für einen Eintrag geändert.', 'oraOS changed permissions for one entry.')
            : t(`oraOS hat die Rechte für ${changed} Einträge geändert.`, `oraOS changed permissions for ${changed} entries.`)}
      </Alert>
      {typeof unavailable === 'number' && unavailable > 0 && (
        <Alert tone="warn" title={t(`Ordner ohne automatische Freigabe (${unavailable})`, `Folders without automatic access (${unavailable})`)}>
          {t('Prüfe Schreibschutz, ACLs und Ordnergröße. Unter „Bearbeiten“ → „Berechtigungen“ → „Berechtigungen aktualisieren“ kannst du die Rechte erneut setzen.', 'Check write protection, ACLs and folder size. Try again under “Edit” → “Permissions” → “Update permissions”.')}
        </Alert>
      )}
      {typeof skipped === 'number' && skipped > 0 && (
        <Alert tone="warn">
          {skipped === 1
            ? t('oraOS hat einen Eintrag übersprungen.', 'oraOS skipped one entry.')
            : t(`oraOS hat ${skipped} Einträge übersprungen.`, `oraOS skipped ${skipped} entries.`)}{' '}
          {t('Mögliche Gründe sind eine abweichende oder unbekannte Benutzer-ID, Schreibschutz, Verknüpfungen, Hardlinks oder weitere eingehängte Laufwerke.', 'Possible reasons include a different or unknown user ID, read-only mounts, symbolic links, hard links or other mounted drives.')}
        </Alert>
      )}
    </>
  )
}

/** Was gerade wirklich aus dem Netz kommt – getrennt vom Fortschritt des ganzen Auftrags. */
function DownloadLine({ job }: { job: JobLite }) {
  const { lang } = usePrefs()
  const d = jobDownload(job.result)
  if (!d) return null
  const { amount, percent, pace } = downloadText(d, lang)
  return (
    // Die Zahlen ändern sich ständig: nicht jedes Mal vorlesen lassen.
    <div aria-live="off" data-download="" className="rounded-lg bg-stone-100/80 px-3 py-2 text-sm dark:bg-white/[0.05]">
      <div className="flex flex-wrap items-baseline justify-between gap-x-3 tabular-nums">
        <span className="font-medium">Download: {amount}</span>
        {percent !== undefined && <span className="text-stone-600 dark:text-stone-400">{percent}{lang === 'en' ? '%' : ' %'}</span>}
      </div>
      {percent !== undefined && <progress className="bar mt-1.5" value={percent} max={100} aria-label="Download" />}
      {pace && <p className="mt-1 text-xs tabular-nums text-stone-600 dark:text-stone-400">{pace}</p>}
    </div>
  )
}

export function JobProgress({ jobId, steps, onDone }: { jobId: string; steps?: string[][]; onDone?: (ok: boolean) => void }) {
  const t = useT()
  // „Erneut versuchen“ legt einen neuen Auftrag an, der hier gleich weiterläuft.
  const [retry, setRetry] = useState<{ of: string; next: S['JobStarted'] }>()
  const next = retry?.of === jobId ? retry.next : undefined
  const job = useJob(next?.jobId ?? jobId, next?.job)
  const state = job?.state
  useEffect(() => {
    if (state === 'done') onDone?.(true)
    if (state === 'failed') onDone?.(false)
    // onDone absichtlich nicht als Abhängigkeit – nur auf Zustandswechsel reagieren
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [state])
  const n = steps?.length ?? 0
  // Das Backend meldet vor Schritt i den Fortschritt i/n.
  const current = !job ? 0 : job.state === 'done' ? n : Math.min(n - 1, Math.round(job.progress * n))
  const list =
    n > 1 ? (
      <ol className="space-y-1.5 text-sm">
        {steps!.map((c, i) => {
          const done = job?.state === 'done' || i < current
          const active = !done && i === current && job?.state !== 'failed'
          const failed = job?.state === 'failed' && i === current
          return (
            <li key={i} className={cx('flex min-w-0 items-start gap-2', !done && !active && !failed && 'text-stone-500')}>
              <span className="mt-0.5 grid size-5 shrink-0 place-items-center">
                {done ? <Icon name="check" className="size-4 text-emerald-600 dark:text-emerald-400" /> : active ? <Spinner className="size-4" /> : failed ? <Icon name="x" className="size-4 text-red-700 dark:text-red-400" /> : <span className="size-2 rounded-full bg-stone-400/60" />}
              </span>
              <span className="min-w-0">
                <span className={cx(active && 'font-medium')}>{stepLabel(c, t)}</span>
                <span className="block truncate font-mono text-xs text-stone-600 dark:text-stone-400">{c.join(' ')}</span>
              </span>
            </li>
          )
        })}
      </ol>
    ) : null
  const actions = job && <InstallActions job={job} className="space-y-2" onRetry={(started) => setRetry({ of: jobId, next: started })} />
  if (!job || job.state === 'running' || job.state === 'queued') {
    const p = job ? Math.round(job.progress * 100) : 0
    return (
      <div className="space-y-3" role="status">
        <div className="flex items-center gap-3">
          <Spinner />
          <span className="min-w-0 font-medium">{job?.message || t('Wird ausgeführt …', 'Working …')}</span>
        </div>
        <div className="flex items-center gap-3">
          <progress className="bar" value={p} max={100} aria-label={t('Fortschritt', 'Progress')} />
          <span className="shrink-0 text-sm tabular-nums text-stone-600 dark:text-stone-400">
            {n > 1 ? t(`Schritt ${current + 1} von ${n}`, `Step ${current + 1} of ${n}`) + ' · ' : ''}
            {t(`${p} %`, `${p}%`)}
          </span>
        </div>
        {job && <DownloadLine job={job} />}
        {list}
        {actions}
        <p className="text-xs text-stone-500">{t('Du kannst dieses Fenster schließen – die Aktion läuft weiter.', 'You can close this window – the task keeps running.')}</p>
      </div>
    )
  }
  if (job.state === 'done')
    return (
      <div className="space-y-3">
        <JobSuccess job={job} />
        {list}
      </div>
    )
  return (
    <div className="space-y-3">
      <JobFailure job={job} />
      {actions}
      {list}
    </div>
  )
}

function runningFor(job: JobLite, prefix: string) {
  return (job.state === 'running' || job.state === 'queued') && (!job.kind || job.kind.startsWith(prefix))
}

// Laufende Aufträge (z. B. Speicher wird angelegt) als Hinweis auf einer Seite.
export function RunningJobs({ prefix }: { prefix: string }) {
  const t = useT()
  const [jobs, setJobs] = useState<JobLite[]>([])
  const pending = useRef<{ controller: AbortController; updates: Map<string, JobLite> } | null>(null)
  const load = useCallback(() => {
    pending.current?.controller.abort()
    const request = { controller: new AbortController(), updates: new Map<string, JobLite>() }
    pending.current = request
    return api.get<{ jobs: S['Job'][] }>('/jobs?limit=20&includeActive=true', request.controller.signal)
      .then(({ jobs }) => {
        if (request.controller.signal.aborted) return
        // Meldungen während des Abrufs sind aktueller als die Liste, auch bei abgeschlossenen Aufträgen.
        const current = new Map<string, JobLite>(jobs.map((j) => [j.id, j]))
        for (const [id, job] of request.updates) current.set(id, job)
        setJobs([...current.values()].filter((job) => runningFor(job, prefix)))
      })
      .catch(() => {}) // Bei einem Ausfall den letzten Stand bis zur nächsten Abfrage behalten.
      .finally(() => {
        if (pending.current === request) pending.current = null
      })
  }, [prefix])
  useEffect(() => {
    void load()
    return () => pending.current?.controller.abort()
  }, [load])
  useEvents(['ws.reconnected'], () => void load())
  useEvents(['job'], (m) => {
    const j = m.data as JobLite | undefined
    if (!j) return
    pending.current?.updates.set(j.id, j)
    setJobs((list) => {
      const rest = list.filter((x) => x.id !== j.id)
      return runningFor(j, prefix) ? [...rest, j] : rest
    })
  })
  useInterval(load, 3000, jobs.length > 0)
  if (jobs.length === 0) return null
  return (
    <div className="space-y-2">
      {jobs.map((j) => (
        <Alert key={j.id} tone="info" title={j.message || t('Wird ausgeführt …', 'Working …')}>
          <div className="mt-1 flex items-center gap-3">
            <Spinner className="size-4" />
            <progress className="bar" value={Math.round(j.progress * 100)} max={100} aria-label={t('Fortschritt', 'Progress')} />
            <span className="shrink-0 text-sm tabular-nums">{t(`${Math.round(j.progress * 100)} %`, `${Math.round(j.progress * 100)}%`)}</span>
          </div>
        </Alert>
      ))}
    </div>
  )
}
