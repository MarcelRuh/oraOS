// Bestätigung riskanter Aktionen: Vorschau (Probelauf) → Namen eintippen → ausführen.
import { useId, useRef, useState } from 'react'
import { api, enc, errorText, type S } from '../api/client'
import { bytes } from '../lib/format'
import { usePrefs } from '../lib/prefs'
import { JobProgress } from './JobProgress'
import { Alert, Button, Details, ErrorText, Input, Modal } from './ui'

type SummaryDisk = { byId: string; label?: string; serial: string; sizeBytes: number; sizeText?: string; hasData?: boolean; dataHints?: string[] }
type Summary = { text?: string; warnings?: string[]; disks?: SummaryDisk[]; wipe?: (SummaryDisk | string)[] }

export function ConfirmPlan({ preview, title, onClose, onDone }: { preview: S['Preview'] | null; title: string; onClose: () => void; onDone?: () => void }) {
  const { t, lang } = usePrefs()
  const confirmId = useId()
  const executing = useRef(false)
  const [typed, setTyped] = useState('')
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')
  const [jobId, setJobId] = useState('')
  const [finished, setFinished] = useState(false)

  const close = () => {
    if (executing.current) return
    if (preview && !jobId) void api.del('/plans/' + enc(preview.id)).catch(() => {})
    setTyped('')
    setError('')
    setJobId('')
    setFinished(false)
    onClose()
  }

  const sum = (preview?.summary ?? {}) as Summary
  const what =
    preview?.confirmKind === 'serial'
      ? t('die Seriennummer der neuen Platte', 'the serial number of the new disk')
      : preview?.confirmKind === 'pool'
        ? t('den Namen des Speichers', 'the storage name')
        : t('den Namen', 'the name')

  const run = async () => {
    if (!preview || !ok || jobId || executing.current) return
    executing.current = true
    setBusy(true)
    setError('')
    try {
      const r = await api.post<S['JobStarted']>('/plans/' + enc(preview.id) + '/execute', { confirm: typed })
      setJobId(r.jobId)
    } catch (e) {
      setError(errorText(e))
    } finally {
      executing.current = false
      setBusy(false)
    }
  }

  const disks = sum.disks ?? []
  // Nur das Einzellaufwerk nennt das Löschen im Knopf, alle anderen Aktionen bleiben wie gewohnt.
  const erase = preview?.action === 'disk.create' && (!!disks[0]?.hasData || !!sum.wipe?.length)
  const ok = preview && preview.state !== 'expired' && typed === preview.confirmText

  return (
    <Modal
      open={preview !== null}
      onClose={close}
      closeDisabled={busy}
      title={title}
      wide
      footer={
        jobId ? (
          <Button variant="primary" onClick={close}>
            {finished ? t('Schließen', 'Close') : t('Im Hintergrund weiterlaufen lassen', 'Keep running in background')}
          </Button>
        ) : (
          <>
            <Button disabled={busy} onClick={close}>{t('Abbrechen', 'Cancel')}</Button>
            <Button variant="danger" disabled={!ok} busy={busy} onClick={run}>
              {erase ? t('Laufwerk löschen und einrichten', 'Erase and set up drive') : t('Jetzt ausführen', 'Run now')}
            </Button>
          </>
        )
      }
    >
      {preview && !jobId && (
        <div className="space-y-4 [overflow-wrap:anywhere]">
          <Alert tone="warn" title={t('Bitte genau prüfen', 'Please check carefully')}>
            {sum.text || t('Diese Aktion lässt sich nicht rückgängig machen.', 'This cannot be undone.')}
          </Alert>
          {(sum.warnings ?? []).map((w) => (
            <Alert key={w} tone="crit">
              {w}
            </Alert>
          ))}
          {disks.length > 0 && (
            <div>
              <p className="mb-2 text-sm font-medium">{t('Betroffene Platten', 'Affected disks')}</p>
              <ul className="divide-y divide-stone-200 rounded-xl ring-1 ring-stone-200 dark:divide-stone-800 dark:ring-stone-800">
                {disks.map((d) => (
                  <li key={d.byId} className="flex flex-wrap items-center justify-between gap-2 px-4 py-3 text-sm">
                    <span className="font-medium">{d.label || d.byId}</span>
                    <span className="text-stone-600 dark:text-stone-400">
                      {t('Seriennr.', 'Serial')} <span className="font-mono">{d.serial}</span> · {d.sizeText || bytes(d.sizeBytes, lang)}
                      {d.hasData && <span className="ml-2 font-semibold text-red-700 dark:text-red-400">{t('enthält Daten', 'contains data')}</span>}
                    </span>
                    {erase && !!d.dataHints?.length && <span className="w-full">{t('Befund:', 'Findings:')} {d.dataHints.join(' · ')}</span>}
                  </li>
                ))}
              </ul>
            </div>
          )}
          <Details summary={t('Technische Details (Befehle)', 'Technical details (commands)')}>
            <pre className="overflow-x-auto rounded-md bg-ink p-3 font-mono text-xs text-ora-cyan ring-1 ring-ora-purple/25">{preview.commands.map((c) => c.join(' ')).join('\n')}</pre>
          </Details>
          {preview.state === 'expired' ? (
            <Alert tone="warn">{t('Diese Vorschau ist abgelaufen. Bitte schließen und neu starten.', 'This preview expired. Please close and start again.')}</Alert>
          ) : (
            <div className="space-y-2">
              <label htmlFor={confirmId} className="block text-sm font-medium">
                {t('Zum Bestätigen bitte ', 'To confirm, type ')}
                {what}
                {t(' eintippen:', ':')} <span className="rounded bg-stone-200 px-1.5 py-0.5 font-mono dark:bg-stone-800">{preview.confirmText}</span>
              </label>
              <Input
                id={confirmId}
                disabled={busy}
                value={typed}
                autoComplete="off"
                spellCheck={false}
                onChange={(e) => setTyped(e.target.value)}
                onKeyDown={(e) => {
                  if (e.key === 'Enter' && ok) void run()
                }}
              />
            </div>
          )}
          <ErrorText error={error} />
        </div>
      )}
      {jobId && (
        <JobProgress
          jobId={jobId}
          steps={preview?.commands}
          onDone={(success) => {
            setFinished(true)
            if (success) onDone?.()
          }}
        />
      )}
    </Modal>
  )
}

// usePlan erstellt einen Plan (Probelauf) und liefert ihn für ConfirmPlan.
export function usePlan() {
  const [preview, setPreview] = useState<S['Preview'] | null>(null)
  const [title, setTitle] = useState('')
  const [error, setError] = useState('')
  const [busy, setBusy] = useState(false)
  const starting = useRef(false)
  const start = async (heading: string, body: object): Promise<boolean> => {
    // Eine zweite Vorschau würde die erste unter der eingetippten Bestätigung austauschen.
    if (starting.current) return false
    starting.current = true
    setBusy(true)
    setError('')
    try {
      const p = await api.post<S['Preview']>('/plans', body)
      setTitle(heading)
      setPreview(p)
      return true
    } catch (e) {
      setError(errorText(e))
      return false
    } finally {
      starting.current = false
      setBusy(false)
    }
  }
  return { preview, title, error, busy, start, clear: () => setPreview(null), setError }
}
