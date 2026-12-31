// Eine ausgeschaltete VM kopieren. Das dauert je nach Platte; die Anfrage bricht ab, wenn
// der Tab geschlossen wird, deshalb bleibt der Dialog so lange offen.
import { useEffect, useRef, useState, type FormEvent } from 'react'
import { api, enc, errorText } from '../../api/client'
import { usePrefs } from '../../lib/prefs'
import { bytes } from '../../lib/format'
import { Alert, Button, ErrorText, Modal, Spinner, TextField } from '../../components/ui'
import { StorageField } from './fields'
import { freeOn, isOff, nameError, onStorage, storageError, storageOf, vmOffline, type Vm, type VmList } from './types'
import { useLeaveWarning } from './useLeaveWarning'

export function CloneVm({ vm, list, onCloned, onClose }: { vm: Vm; list: VmList; onCloned: (vm: Vm) => void; onClose: () => void }) {
  const { t, lang } = usePrefs()
  const [name, setName] = useState(() => vm.name.slice(0, 32).trimEnd() + t(' Kopie', ' copy'))
  const [storage, setStorage] = useState(() => storageOf(vm.storage))
  const [checked, setChecked] = useState(false)
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')
  const sent = useRef(false) // gegen doppeltes Klonen, auch vor dem nächsten Rendern
  const result = useRef<HTMLDivElement>(null)
  useLeaveWarning(busy)
  useEffect(() => {
    if (error) result.current?.focus()
  }, [error])

  const off = isOff(vm.state)
  const missing = vmOffline(vm, list, t) // ohne die Platte der Quelle gibt es nichts zu kopieren
  const ready = off && !missing
  const free = freeOn(list, storage)
  const wanted = name.trim()
  const invalid = nameError(
    wanted,
    list.items.map((v) => v.name),
    t,
  )

  const submit = async (e: FormEvent) => {
    e.preventDefault()
    setChecked(true)
    if (sent.current || !ready) return
    if (invalid) {
      document.getElementById('vm-clone-name')?.focus()
      return
    }
    if (storageError(list, storage, t)) {
      document.getElementById('vm-clone-storage')?.focus()
      return
    }
    sent.current = true
    setBusy(true)
    setError('')
    try {
      onCloned(await api.post<Vm>(`/vms/${enc(vm.id)}/clone`, { name: wanted, storage }))
    } catch (e) {
      setError(errorText(e))
    } finally {
      sent.current = false
      setBusy(false)
    }
  }

  return (
    <Modal
      open
      onClose={onClose}
      closeDisabled={busy}
      title={t(`„${vm.name}“ klonen`, `Clone “${vm.name}”`)}
      footer={
        <>
          <Button onClick={onClose} disabled={busy} className="grow sm:grow-0">
            {t('Abbrechen', 'Cancel')}
          </Button>
          <Button type="submit" form="vm-clone" variant="primary" icon="copy" busy={busy} disabled={!ready} className="grow sm:grow-0">
            {t('Klonen', 'Clone')}
          </Button>
        </>
      }
    >
      {!off && <Alert tone="warn">{t('Die VM ist nicht mehr ausgeschaltet. Fahre sie herunter, um sie zu klonen.', 'The VM is no longer off. Shut it down to clone it.')}</Alert>}
      {missing && <Alert tone="warn">{missing}</Alert>}
      <form id="vm-clone" noValidate onSubmit={(e) => void submit(e)} className="space-y-4">
        <TextField
          id="vm-clone-name"
          label={t('Name der Kopie', 'Name of the copy')}
          value={name}
          maxLength={40}
          onChange={(e) => setName(e.target.value)}
          error={checked ? invalid : ''}
          disabled={busy || !ready}
          autoComplete="off"
          required
          data-autofocus
        />
        {!missing && <StorageField id="vm-clone-storage" value={storage} list={list} disabled={busy || !off} onChange={setStorage} />}
      </form>
      <p className="text-sm leading-relaxed text-stone-600 dark:text-stone-400">
        {t(
          `Kopiert werden Platte (${vm.diskGiB} GiB), Ausstattung und ISO.${free === undefined ? '' : ` Frei ${onStorage(list, storage, t)}: ${bytes(free, lang)}.`} Die Kopie bekommt eine neue MAC-Adresse und startet mit NAT, ohne Autostart, Snapshots und durchgereichte Geräte.`,
          `The disk (${vm.diskGiB} GiB), hardware settings and ISO are copied.${free === undefined ? '' : ` Free ${onStorage(list, storage, t)}: ${bytes(free, lang)}.`} The copy gets a new MAC address and starts with NAT, without autostart, snapshots or assigned devices.`,
        )}
      </p>
      <Alert tone="info" title={t('Das System in der Kopie ist identisch', 'The system in the copy is identical')}>
        {t(
          'Rechnername, Benutzer, SSH-Schlüssel und Lizenzen werden mitkopiert. Ändere sie in der Kopie, bevor beide VMs im selben Netz laufen. Windows vorher mit Sysprep vorbereiten.',
          'Host name, users, SSH keys and licences are copied too. Change them in the copy before running both VMs on the same network. Prepare Windows with Sysprep first.',
        )}
      </Alert>
      {busy && (
        <p role="status" className="flex items-center gap-3 text-sm">
          <Spinner />
          {t('VM wird kopiert. Lass diesen Browser-Tab geöffnet.', 'Copying the VM. Keep this browser tab open.')}
        </p>
      )}
      <div ref={result} tabIndex={-1} className="outline-none">
        <ErrorText error={error} />
      </div>
    </Modal>
  )
}
