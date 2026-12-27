// Grenzen einer App: Prozessor, Arbeitsspeicher und CPU-Priorität.
import { useState } from 'react'
import { api, enc, errorText, type S } from '../../api/client'
import { usePrefs } from '../../lib/prefs'
import { Alert, Button, ErrorText, Modal, TextField } from '../../components/ui'
import { CpuFields, type CpuPriority, limitText, MIN_CPU, parseLimit } from './limitFields'

export type AppLimits = { cpuLimit: number; memoryMiB: number; cpuPriority: CpuPriority }

const MAX_CPU = 100_000
const MIN_MEMORY = 32
const MAX_MEMORY = 4 << 20

export function AppLimitsModal({
  app,
  limits,
  suggest,
  running,
  onClose,
  onJob,
}: {
  app: { id: string; name: string }
  limits: AppLimits | undefined
  /** Empfohlene RAM-Grenze als Vorschlag im Feld */
  suggest?: number
  running: boolean
  onClose: () => void
  onJob: (jobId: string) => void
}) {
  const { t } = usePrefs()
  const [cpu, setCpu] = useState(limitText(limits?.cpuLimit))
  const [memory, setMemory] = useState(limitText(suggest ?? limits?.memoryMiB))
  const [priority, setPriority] = useState<CpuPriority>(limits?.cpuPriority ?? '')
  const [busy, setBusy] = useState(false)
  const [err, setErr] = useState('')

  const cpuLimit = parseLimit(cpu, MIN_CPU, MAX_CPU)
  const memoryMiB = parseLimit(memory, MIN_MEMORY, MAX_MEMORY)
  const same = cpuLimit === (limits?.cpuLimit ?? 0) && memoryMiB === (limits?.memoryMiB ?? 0) && priority === (limits?.cpuPriority ?? '')
  const ready = cpuLimit !== null && memoryMiB !== null && !same

  const save = async () => {
    if (!ready || busy) return
    setBusy(true)
    setErr('')
    try {
      const r = await api.put<S['JobStarted']>(`/apps/${enc(app.id)}/limits`, { cpuLimit, memoryMiB, cpuPriority: priority })
      onJob(r.jobId)
    } catch (e) {
      setErr(errorText(e))
      setBusy(false)
    }
  }

  return (
    <Modal
      open
      onClose={onClose}
      closeDisabled={busy}
      title={t(`Grenzen: ${app.name}`, `Limits: ${app.name}`)}
      footer={
        <>
          <Button className="grow sm:grow-0" disabled={busy} onClick={onClose}>
            {t('Abbrechen', 'Cancel')}
          </Button>
          <Button variant="primary" className="grow sm:grow-0" busy={busy} disabled={!ready} onClick={() => void save()}>
            {running ? t('Speichern und neu starten', 'Save and restart') : t('Speichern', 'Save')}
          </Button>
        </>
      }
    >
      <form
        className="space-y-4"
        onSubmit={(e) => {
          e.preventDefault()
          void save()
        }}
      >
        <p className="text-sm text-stone-600 dark:text-stone-400">
          {t('Die Grenzen gelten für jeden Container der App einzeln und bleiben bei Updates erhalten.', 'The limits apply to each container of the app separately and survive updates.')}
        </p>
        <CpuFields
          cpu={cpu}
          onCpu={setCpu}
          priority={priority}
          onPriority={setPriority}
          max={MAX_CPU}
          disabled={busy}
          hint={t('100 ist ein ganzer Kern, 150 sind anderthalb. Leer = keine Grenze.', '100 is one full core, 150 is one and a half. Empty = no limit.')}
          t={t}
        />
        <TextField
          label={t('Arbeitsspeicher-Grenze in MiB', 'Memory limit in MiB')}
          inputMode="numeric"
          autoComplete="off"
          placeholder={t('keine Grenze', 'no limit')}
          value={memory}
          disabled={busy}
          onChange={(e) => setMemory(e.target.value)}
          error={memoryMiB === null ? t(`Bitte eine ganze Zahl von ${MIN_MEMORY} bis ${MAX_MEMORY} eintragen oder leer lassen.`, `Enter a whole number from ${MIN_MEMORY} to ${MAX_MEMORY}, or leave it empty.`) : undefined}
          hint={t('1024 MiB sind 1 GiB. Braucht ein Container mehr, beendet ihn das System.', '1024 MiB is 1 GiB. A container that needs more is stopped by the system.')}
        />
        {running && <Alert tone="info">{t('Zum Übernehmen startet die App kurz neu.', 'The app restarts briefly to apply the change.')}</Alert>}
        <ErrorText error={err} />
        <button type="submit" hidden />
      </form>
    </Modal>
  )
}
