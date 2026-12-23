// Grenzen einer VM: Prozessorzeit und Priorität gegenüber dem übrigen System.
// Den Arbeitsspeicher begrenzt schon die Einstellung der VM selbst.
import { useState } from 'react'
import { api, enc, errorText } from '../../api/client'
import { usePrefs } from '../../lib/prefs'
import { Button, ErrorText, Modal } from '../../components/ui'
import { CpuFields, type CpuPriority, limitText, MIN_CPU, parseLimit } from '../apps/limitFields'
import type { Vm } from './types'
import { useLeaveWarning } from './useLeaveWarning'

export function VmLimitsDialog({ vm, maxCpus, onClose, onSaved }: { vm: Vm; maxCpus: number; onClose: () => void; onSaved: (v: Vm) => void }) {
  const { t } = usePrefs()
  const [cpu, setCpu] = useState(limitText(vm.cpuLimit))
  const [priority, setPriority] = useState<CpuPriority>((vm.cpuPriority as CpuPriority | undefined) ?? '')
  const [busy, setBusy] = useState(false)
  const [err, setErr] = useState('')
  useLeaveWarning(busy)

  const max = Math.max(1, maxCpus) * 100
  const cpuLimit = parseLimit(cpu, MIN_CPU, max)
  const same = cpuLimit === (vm.cpuLimit ?? 0) && priority === (vm.cpuPriority ?? '')

  const save = async () => {
    if (cpuLimit === null || same || busy) return
    setBusy(true)
    setErr('')
    try {
      onSaved(await api.put<Vm>(`/vms/${enc(vm.id)}/limits`, { cpuLimit, cpuPriority: priority }))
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
      title={t(`Grenzen: ${vm.name}`, `Limits: ${vm.name}`)}
      footer={
        <>
          <Button className="grow sm:grow-0" disabled={busy} onClick={onClose}>
            {t('Abbrechen', 'Cancel')}
          </Button>
          <Button variant="primary" className="grow sm:grow-0" busy={busy} disabled={cpuLimit === null || same} onClick={() => void save()}>
            {t('Speichern', 'Save')}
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
          {t('Die Änderung gilt sofort, auch bei laufender VM, und bleibt nach einem Neustart erhalten.', 'The change applies immediately, even while the VM is running, and survives a restart.')}
        </p>
        <CpuFields
          cpu={cpu}
          onCpu={setCpu}
          priority={priority}
          onPriority={setPriority}
          max={max}
          disabled={busy}
          hint={t(
            `100 ist ein ganzer Kern dieses Servers, ${max} sind alle. Leer = keine Grenze. Die VM hat ${vm.cpus} ${vm.cpus === 1 ? 'Kern' : 'Kerne'}.`,
            `100 is one full core of this server, ${max} is all of them. Empty = no limit. The VM has ${vm.cpus} ${vm.cpus === 1 ? 'core' : 'cores'}.`,
          )}
          t={t}
        />
        <ErrorText error={err} />
        <button type="submit" hidden />
      </form>
    </Modal>
  )
}
