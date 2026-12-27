// Eine laufende Installation abbrechen, eine gescheiterte mit einem Klick wiederholen.
import { useEffect, useState } from 'react'
import { api, enc, errorText, type S } from '../api/client'
import { canCancel, retryUntil } from '../lib/jobActions'
import { useT } from '../lib/prefs'
import { Button, ErrorText } from './ui'

type InstallJob = Pick<S['Job'], 'id' | 'state' | 'progress' | 'result'> & { kind?: string }

/** Der Server nennt die Frist nur, solange sie gilt. Läuft sie beim Zusehen ab, geht der Knopf weg. */
function useOffer(until: number): boolean {
  const [ended, setEnded] = useState(0)
  useEffect(() => {
    const left = until * 1000 - Date.now()
    if (until === 0 || left <= 0) return // abgelaufen trotz frischer Antwort: Die Uhr hier geht falsch
    const timer = window.setTimeout(() => setEnded(until), Math.min(left, 2 ** 31 - 1))
    return () => window.clearTimeout(timer)
  }, [until])
  return until > 0 && ended !== until
}

export function InstallActions({ job, name = '', className, onRetry, onCancel }: { job: InstallJob; name?: string; className?: string; onRetry: (next: S['JobStarted']) => void; onCancel?: () => void }) {
  const t = useT()
  const [busy, setBusy] = useState(false)
  // Der Abbruch ist angenommen, der Auftrag räumt aber noch auf.
  const [stopping, setStopping] = useState('')
  const [err, setErr] = useState('')
  const offer = useOffer(retryUntil(job))
  const cancel = canCancel(job)
  if (!cancel && !offer) return null

  const send = async (what: 'cancel' | 'retry') => {
    if (busy) return
    setBusy(true)
    setErr('')
    try {
      if (what === 'cancel') {
        await api.post(`/jobs/${enc(job.id)}/cancel`, {})
        setStopping(job.id)
        onCancel?.()
      } else onRetry(await api.post<S['JobStarted']>(`/jobs/${enc(job.id)}/retry`, {}))
    } catch (e) {
      setErr(errorText(e))
    } finally {
      setBusy(false)
    }
  }
  const named = (text: string) => (name ? `${text}: ${name}` : undefined)
  const wait = stopping === job.id
  const label = cancel ? (wait ? t('Wird abgebrochen …', 'Cancelling …') : t('Installation abbrechen', 'Cancel installation')) : t('Erneut versuchen', 'Try again')
  return (
    <div className={className}>
      <Button size="sm" icon={cancel ? 'x' : 'refresh'} variant={cancel ? 'secondary' : 'primary'} busy={busy || (cancel && wait)} disabled={cancel && wait} aria-label={named(label)} onClick={() => void send(cancel ? 'cancel' : 'retry')}>
        {label}
      </Button>
      <ErrorText error={err} />
    </div>
  )
}
