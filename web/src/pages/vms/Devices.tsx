// USB- und GPU-Geräte des Servers an eine ausgeschaltete VM durchreichen. Wählbar ist nur,
// was der Dienst als frei meldet; er prüft beim Speichern und bei jedem Start erneut.
import { useEffect, useRef, useState } from 'react'
import { api, enc, errorText } from '../../api/client'
import type { components, operations } from '../../api/schema'
import { useApi } from '../../lib/useApi'
import { usePrefs } from '../../lib/prefs'
import { Alert, Badge, Button, cx, Empty, ErrorText, Loading, Modal } from '../../components/ui'
import { isOff, type Vm, type VmList } from './types'
import { useLeaveWarning } from './useLeaveWarning'

type Device = components['schemas']['VMDevice']
type DeviceList = operations['listVMDevices']['responses'][200]['content']['application/json']

const MAX_DEVICES = 4

export function DevicesDialog({ vm, list, onSaved, onClose }: { vm: Vm; list: VmList; onSaved: (vm: Vm) => void; onClose: () => void }) {
  const { t } = usePrefs()
  const found = useApi<DeviceList>('/vms/devices')
  const [chosen, setChosen] = useState<string[]>(vm.devices ?? [])
  const [saving, setSaving] = useState(false)
  const [error, setError] = useState('')
  const sent = useRef(false) // gegen doppeltes Speichern, auch vor dem nächsten Rendern
  const result = useRef<HTMLDivElement>(null)
  useLeaveWarning(saving)
  useEffect(() => {
    if (error) result.current?.focus()
  }, [error])

  const off = isOff(vm.state)
  const items = found.data?.items ?? []
  // Zugeteilt, aber gerade nicht am Server: bleibt sichtbar, damit es sich entfernen lässt
  const missing = chosen.filter((id) => found.data && !items.some((d) => d.id === id))
  const full = chosen.length >= MAX_DEVICES
  const toggle = (id: string) => setChosen((c) => (c.includes(id) ? c.filter((v) => v !== id) : [...c, id]))

  const save = async () => {
    if (sent.current || !off) return
    sent.current = true
    setSaving(true)
    setError('')
    try {
      onSaved(await api.put<Vm>(`/vms/${enc(vm.id)}/devices`, { devices: chosen }))
    } catch (e) {
      setError(errorText(e))
      void found.reload()
    } finally {
      sent.current = false
      setSaving(false)
    }
  }

  const row = (d: Device) => {
    const on = chosen.includes(d.id)
    const other = d.vmId && d.vmId !== vm.id ? list.items.find((v) => v.id === d.vmId)?.name || t('eine andere VM', 'another VM') : ''
    const reason = other ? t(`Zugeteilt an ${other}.`, `Assigned to ${other}.`) : d.ready ? '' : d.reason || t('Nicht verfügbar.', 'Not available.')
    const disabled = saving || !off || (!on && (Boolean(reason) || full))
    return (
      <li key={d.id}>
        <label className={cx('flex min-h-11 items-start gap-3 rounded-xl p-3 ring-1 ring-stone-200 dark:ring-stone-800', disabled ? 'cursor-not-allowed' : 'cursor-pointer hover:bg-stone-50 dark:hover:bg-stone-800/50')}>
          <input type="checkbox" className="mt-0.5 size-4 shrink-0 accent-brand-600" checked={on} disabled={disabled} onChange={() => toggle(d.id)} />
          <span className="min-w-0 flex-1 text-sm">
            <span className="block font-medium break-words">{d.name}</span>
            <span className="block font-mono text-xs text-stone-600 dark:text-stone-400">{d.address}</span>
            {reason && <span className="mt-1 block text-xs leading-relaxed text-stone-600 dark:text-stone-400">{reason}</span>}
          </span>
          {!reason && <Badge tone="ok">{t('Frei', 'Available')}</Badge>}
        </label>
      </li>
    )
  }
  const group = (kind: Device['kind'], title: string, none: string) => {
    const rows = items.filter((d) => d.kind === kind)
    return (
      <section aria-label={title}>
        <h3 className="mb-2 text-sm font-semibold">{title}</h3>
        {rows.length ? <ul className="space-y-2">{rows.map(row)}</ul> : <p className="text-sm text-stone-600 dark:text-stone-400">{none}</p>}
      </section>
    )
  }

  return (
    <Modal
      open
      onClose={onClose}
      closeDisabled={saving}
      wide
      title={t(`Geräte für „${vm.name}“`, `Devices for “${vm.name}”`)}
      footer={
        <>
          <Button onClick={onClose} disabled={saving} className="grow sm:grow-0">
            {t('Abbrechen', 'Cancel')}
          </Button>
          <Button variant="primary" icon="check" busy={saving} disabled={!off || !found.data} onClick={() => void save()} className="grow sm:grow-0">
            {t('Speichern', 'Save')}
          </Button>
        </>
      }
    >
      {!off && <Alert tone="warn">{t('Die VM ist nicht mehr ausgeschaltet. Fahre sie herunter, um Geräte zu ändern.', 'The VM is no longer off. Shut it down to change its devices.')}</Alert>}
      <p className="text-sm leading-relaxed text-stone-600 dark:text-stone-400">
        {t(
          'Die VM steuert zugeteilte Geräte direkt und exklusiv. oraOS nimmt dem Server keine Geräte weg: Was er selbst benutzt, ist gesperrt.',
          'The VM controls assigned devices directly and exclusively. oraOS never takes devices away from the server: whatever it uses itself is locked.',
        )}
      </p>
      {found.error && (
        <Alert tone="crit" title={t('Geräte konnten nicht geladen werden', 'Devices could not be loaded')}>
          <p>{found.error}</p>
          <Button size="sm" icon="refresh" className="mt-3" onClick={() => void found.reload()}>
            {t('Erneut versuchen', 'Try again')}
          </Button>
        </Alert>
      )}
      {!found.data && found.loading && <Loading />}
      {found.data && items.length + missing.length === 0 && <Empty icon="cpu" title={t('Keine passenden Geräte gefunden', 'No suitable devices found')} />}
      {found.data && items.length + missing.length > 0 && (
        <>
          {missing.length > 0 && (
            <Alert tone="warn" title={t('Zugeteilt, aber nicht gefunden', 'Assigned but not found')}>
              <p>{t('Ohne diese Geräte startet die VM nicht. Stecke sie wieder an denselben Anschluss oder entferne sie hier.', 'The VM will not start without these devices. Reconnect them to the same port or remove them here.')}</p>
              <ul className="mt-2 space-y-2">
                {missing.map((id) => (
                  <li key={id} className="flex flex-wrap items-center justify-between gap-2">
                    <span className="font-mono text-xs break-all">{id}</span>
                    <Button size="sm" icon="x" disabled={saving || !off} onClick={() => toggle(id)}>
                      {t('Entfernen', 'Remove')}
                    </Button>
                  </li>
                ))}
              </ul>
            </Alert>
          )}
          {group('usb', 'USB', t('Kein USB-Gerät angeschlossen.', 'No USB device connected.'))}
          {group('gpu', t('Grafikkarten', 'Graphics cards'), t('Keine Grafikkarte gefunden.', 'No graphics card found.'))}
          {full && <p className="text-sm text-stone-600 dark:text-stone-400">{t(`Höchstens ${MAX_DEVICES} Geräte je VM.`, `At most ${MAX_DEVICES} devices per VM.`)}</p>}
          <Alert tone="info">
            {t(
              'Ein USB-Gerät gehört zu seinem Anschluss: Nach dem Umstecken wählst du es neu aus, nach dem Abziehen startest du die VM neu. Grafikkarten müssen am Server vorher für VFIO vorbereitet sein; der gesamte RAM der VM bleibt dann belegt.',
              'A USB device belongs to its port: select it again after moving it, and restart the VM after unplugging it. Graphics cards must be prepared for VFIO on the server first; all memory of the VM then stays allocated.',
            )}
          </Alert>
        </>
      )}
      <div ref={result} tabIndex={-1} className="outline-none">
        <ErrorText error={error} />
      </div>
    </Modal>
  )
}
