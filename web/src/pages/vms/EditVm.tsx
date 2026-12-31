// Bearbeiten einer ausgeschalteten VM: Name, Ausstattung, Netzwerk und Autostart.
// Die Platte kann nur wachsen; davor fragt ein zweiter Dialog nach.
import { useEffect, useRef, useState, type FormEvent } from 'react'
import { api, enc, errorText } from '../../api/client'
import { usePrefs } from '../../lib/prefs'
import { Alert, Button, ErrorText, Modal } from '../../components/ui'
import { AutostartFields, HardwareFields, NameField, NetworkField } from './fields'
import { firstError, isOff, profileOf, settingsOf, storageOf, TEMPLATES, toEdit, validateEdit, vmOffline, type Settings, type Vm, type VmList } from './types'
import { useLeaveWarning } from './useLeaveWarning'

const PREFIX = 'vm-edit-'

export function EditVm({ vm, list, onSaved, onClose }: { vm: Vm; list: VmList; onSaved: (vm: Vm) => void; onClose: () => void }) {
  const { t, lang } = usePrefs()
  const [form, setForm] = useState(() => settingsOf(vm))
  const [checked, setChecked] = useState(false) // Fehler erst nach dem ersten Speichern zeigen
  const [growing, setGrowing] = useState(false)
  const [saving, setSaving] = useState(false)
  const [error, setError] = useState('')
  const sent = useRef(false) // gegen doppeltes Speichern, auch vor dem nächsten Rendern
  const formRef = useRef<HTMLFormElement>(null)
  const result = useRef<HTMLDivElement>(null)
  useLeaveWarning(saving)

  // Fehler stehen unten im Dialog – ins Bild holen und dort weiterlesen lassen
  useEffect(() => {
    if (error) result.current?.focus()
  }, [error])

  const off = isOff(vm.state)
  const found = validateEdit(form, vm, list, t, lang)
  const missing = vmOffline(vm, list, t)
  const next = toEdit(form)
  const shared = {
    prefix: PREFIX,
    form,
    errors: checked ? found : {},
    list,
    disabled: saving || !off,
    set: (change: Partial<Settings>) => setForm((p) => ({ ...p, ...change })),
  }

  const save = async () => {
    if (sent.current || !off) return
    sent.current = true
    setGrowing(false)
    setSaving(true)
    setError('')
    try {
      onSaved(await api.put<Vm>(`/vms/${enc(vm.id)}`, next))
    } catch (e) {
      setError(errorText(e))
    } finally {
      sent.current = false
      setSaving(false)
    }
  }

  const submit = (e: FormEvent) => {
    e.preventDefault()
    if (sent.current || !off) return
    setChecked(true)
    const first = firstError(found)
    if (first) formRef.current?.querySelector<HTMLElement>('#' + PREFIX + first)?.focus()
    else if (next.diskGiB > vm.diskGiB) setGrowing(true)
    else void save()
  }

  return (
    <>
      <Modal
        open
        onClose={onClose}
        closeDisabled={saving}
        wide
        title={t(`„${vm.name}“ bearbeiten`, `Edit “${vm.name}”`)}
        footer={
          <>
            <Button onClick={onClose} disabled={saving} className="grow sm:grow-0">
              {t('Abbrechen', 'Cancel')}
            </Button>
            <Button type="submit" form="vm-edit" variant="primary" icon="check" busy={saving} disabled={!off} className="grow sm:grow-0">
              {t('Speichern', 'Save')}
            </Button>
          </>
        }
      >
        {!off && <Alert tone="warn">{t('Die VM ist nicht mehr ausgeschaltet. Fahre sie herunter, um sie zu bearbeiten.', 'The VM is no longer off. Shut it down to edit it.')}</Alert>}
        {missing && <Alert tone="warn">{missing}</Alert>}
        <form id="vm-edit" ref={formRef} noValidate onSubmit={submit} className="space-y-4">
          <NameField {...shared} />
          <HardwareFields {...shared} min={TEMPLATES[profileOf(vm)].min} current={vm.diskGiB} storage={storageOf(vm.storage)} />
          <NetworkField {...shared} />
          <AutostartFields {...shared} />
        </form>
        <p className="text-sm text-stone-600 dark:text-stone-400">{t('Vorlage, Speicher und ISO bleiben unverändert.', 'Template, storage and ISO stay unchanged.')}</p>
        <div ref={result} tabIndex={-1} className="outline-none">
          <ErrorText error={error} />
        </div>
      </Modal>
      {growing && (
        <Modal
          open
          onClose={() => setGrowing(false)}
          title={t('Platte vergrößern', 'Enlarge disk')}
          footer={
            <>
              <Button onClick={() => setGrowing(false)} data-autofocus className="grow sm:grow-0">
                {t('Zurück', 'Back')}
              </Button>
              {/* Der zweite Klick eines Doppelklicks auf „Speichern“ kann hier landen – nicht werten */}
              <Button variant="primary" onClick={(e) => e.detail < 2 && void save()} className="grow select-none sm:grow-0">
                {t('Vergrößern und speichern', 'Enlarge and save')}
              </Button>
            </>
          }
        >
          <p className="text-sm leading-relaxed">
            {t(
              `Die Systemplatte von „${vm.name}“ wächst von ${vm.diskGiB} auf ${next.diskGiB} GiB. Verkleinern geht danach nicht mehr, außer du setzt die VM auf einen älteren Snapshot zurück.`,
              `The system disk of “${vm.name}” grows from ${vm.diskGiB} to ${next.diskGiB} GiB. It cannot be made smaller again, except by restoring an older snapshot.`,
            )}
          </p>
          <Alert tone="info">
            {t(
              'Der neue Platz ist im Betriebssystem der VM erst nutzbar, wenn du dort die Partition vergrößerst.',
              'The operating system in the VM can only use the new space after you extend the partition there.',
            )}
          </Alert>
        </Modal>
      )}
    </>
  )
}
