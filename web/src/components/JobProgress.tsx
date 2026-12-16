// Verfolgt einen Hintergrund-Auftrag (Live über WebSocket, sonst Abfrage).
import { useEffect, useState } from 'react'
import { api, enc, type S } from '../api/client'
import { useEvents } from '../lib/events'
import { useInterval } from '../lib/useApi'
import { useT } from '../lib/prefs'
import { Alert, Spinner } from './ui'

type JobLite = Pick<S['Job'], 'id' | 'state' | 'progress' | 'message' | 'error'>

export function useJob(jobId: string | undefined, initial?: JobLite) {
  const [job, setJob] = useState<JobLite | undefined>(initial)
  useEvents(['job'], (m) => {
    const j = m.data as JobLite | undefined
    if (j && j.id === jobId) setJob(j)
  })
  const poll = async () => {
    if (!jobId) return
    try {
      setJob(await api.get<S['Job']>('/jobs/' + enc(jobId)))
    } catch {
      // nächster Versuch beim nächsten Takt
    }
  }
  useInterval(() => {
    if (jobId && (!job || job.state === 'running')) void poll()
  }, 2500)
  useEffect(() => {
    if (!jobId) return
    let live = true
    api
      .get<S['Job']>('/jobs/' + enc(jobId))
      .then((j) => live && setJob(j))
      .catch(() => {})
    return () => {
      live = false
    }
  }, [jobId])
  return job
}

export function JobProgress({ jobId, onDone }: { jobId: string; onDone?: (ok: boolean) => void }) {
  const t = useT()
  const job = useJob(jobId)
  const state = job?.state
  useEffect(() => {
    if (state === 'done') onDone?.(true)
    if (state === 'failed') onDone?.(false)
    // onDone absichtlich nicht als Abhängigkeit – nur auf Zustandswechsel reagieren
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [state])
  if (!job || job.state === 'running') {
    const p = job ? Math.round(job.progress * 100) : 0
    return (
      <div className="space-y-3" role="status">
        <div className="flex items-center gap-3">
          <Spinner />
          <span className="font-medium">{job?.message || t('Wird ausgeführt …', 'Working …')}</span>
        </div>
        <progress className="bar" value={p} max={100} aria-label={t('Fortschritt', 'Progress')} />
        <p className="text-xs text-stone-500">{t('Du kannst dieses Fenster schließen – die Aktion läuft weiter.', 'You can close this window – the task keeps running.')}</p>
      </div>
    )
  }
  if (job.state === 'done')
    return (
      <Alert tone="ok" title={t('Fertig', 'Done')}>
        {job.message}
      </Alert>
    )
  return (
    <Alert tone="crit" title={t('Das hat nicht geklappt', 'That did not work')}>
      {job.error || job.message || t('Details stehen im Protokoll.', 'Details are in the log.')}
    </Alert>
  )
}
