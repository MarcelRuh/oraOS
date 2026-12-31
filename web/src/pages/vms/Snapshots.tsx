// Lokale Snapshots einer ausgeschalteten VM: erstellen, zurücksetzen, löschen.
import { useEffect, useRef, useState, type FormEvent } from 'react'
import { api, enc, errorText } from '../../api/client'
import { useApi } from '../../lib/useApi'
import { usePrefs } from '../../lib/prefs'
import { bytes, dateTime } from '../../lib/format'
import { Alert, Button, Empty, ErrorText, Loading, Modal, TextField } from '../../components/ui'
import { ConfirmVm } from './ConfirmVm'
import { ACTION_ICON, isOff, nameError, onStorage, storageOf, type Storages, type Vm, type VmSnapshot, type VmSnapshots } from './types'
import { useLeaveWarning } from './useLeaveWarning'
import { useVmConfirm } from './useVmConfirm'

export function SnapshotsDialog({ vm, storages, onChanged, onClose }: { vm: Vm; storages: Storages; onChanged: () => void; onClose: () => void }) {
  const { t, lang } = usePrefs()
  const where = onStorage(storages, storageOf(vm.storage), t)
  const path = `/vms/${enc(vm.id)}/snapshots`
  const list = useApi<VmSnapshots>(path)
  const [name, setName] = useState('')
  const [checked, setChecked] = useState(false)
  const [creating, setCreating] = useState(false)
  const [error, setError] = useState('')
  const [notice, setNotice] = useState('')
  const sent = useRef(false) // gegen doppeltes Erstellen, auch vor dem nächsten Rendern
  const status = useRef<HTMLParagraphElement>(null)
  const result = useRef<HTMLDivElement>(null)
  const title = useRef<HTMLHeadingElement>(null)
  useLeaveWarning(creating)

  // Der gedrückte Knopf ist nach dem Löschen weg: Die Meldung bekommt den Fokus
  useEffect(() => {
    if (notice) status.current?.focus()
  }, [notice])
  useEffect(() => {
    if (error) result.current?.focus()
  }, [error])

  const confirm = useVmConfirm({
    onDone: (_, action, snapshot) => {
      const shown = snapshot?.name ?? ''
      setError('')
      setNotice(
        action === 'snapshot-restore'
          ? t(`„${vm.name}“ ist wieder auf dem Stand von „${shown}“.`, `“${vm.name}” is back to the state of “${shown}”.`)
          : t(`Der Snapshot „${shown}“ wurde gelöscht.`, `The snapshot “${shown}” was deleted.`),
      )
      void list.reload()
      onChanged()
    },
    onFailed: () => {
      void list.reload()
      onChanged()
    },
  })

  const items = list.data?.items ?? []
  const off = isOff(vm.state)
  const locked = creating || !off
  const wanted = name.trim()
  const invalid = nameError(
    wanted,
    items.map((s) => s.name),
    t,
  )

  const create = async (e: FormEvent) => {
    e.preventDefault()
    if (sent.current || locked) return
    setChecked(true)
    setNotice('')
    if (invalid) {
      document.getElementById('vm-snapshot-name')?.focus()
      return
    }
    sent.current = true
    setCreating(true)
    setError('')
    try {
      const made = await api.post<VmSnapshot>(path, { name: wanted })
      setName('')
      setChecked(false)
      setNotice(t(`Der Snapshot „${made.name}“ wurde erstellt.`, `The snapshot “${made.name}” was created.`))
    } catch (err) {
      setError(errorText(err))
    }
    sent.current = false
    setCreating(false)
    void list.reload()
    onChanged() // freier Platz hat sich geändert
  }

  const ask = (action: 'snapshot-restore' | 'snapshot-delete', s: VmSnapshot) => {
    setNotice('')
    confirm.ask(vm, action, s)
  }

  return (
    <>
      <Modal
        open
        onClose={onClose}
        closeDisabled={creating}
        wide
        title={t(`Snapshots von „${vm.name}“`, `Snapshots of “${vm.name}”`)}
        footer={
          <Button onClick={onClose} disabled={creating} className="grow sm:grow-0">
            {t('Schließen', 'Close')}
          </Button>
        }
      >
        <p className="text-sm leading-relaxed">
          {t(
            'Ein Snapshot hält Platte, CPU, RAM und gegebenenfalls UEFI und TPM fest, die ISO nicht. Du kannst die VM später auf diesen Stand zurücksetzen.',
            'A snapshot keeps the disk, CPU, memory and, if present, UEFI and TPM, but not the ISO. You can return the VM to this state later.',
          )}
        </p>
        <Alert tone="info" title={t('Kein Ersatz für eine Sicherung', 'Not a replacement for a backup')}>
          {t(
            'Snapshots liegen nur auf diesem Server, sind nicht in VM-Sicherungen enthalten und werden mit der VM gelöscht.',
            'Snapshots exist only on this server, are not part of VM backups and are deleted together with the VM.',
          )}
        </Alert>
        {!off && <Alert tone="warn">{t('Die VM ist nicht mehr ausgeschaltet. Fahre sie herunter, um Snapshots zu nutzen.', 'The VM is no longer off. Shut it down to use snapshots.')}</Alert>}
        <form noValidate onSubmit={(e) => void create(e)} className="space-y-3">
          <TextField
            id="vm-snapshot-name"
            label={t('Name des neuen Snapshots', 'Name of the new snapshot')}
            maxLength={40}
            autoComplete="off"
            spellCheck={false}
            required
            value={name}
            onChange={(e) => setName(e.target.value)}
            disabled={locked}
            error={checked ? invalid : ''}
            hint={t(`Braucht Platz ${where}, je nach Inhalt der VM.`, `Needs space ${where}, depending on the contents of the VM.`)}
          />
          <Button type="submit" variant="primary" icon="camera" busy={creating} disabled={!off}>
            {t('Snapshot erstellen', 'Create snapshot')}
          </Button>
        </form>
        <p ref={status} role="status" tabIndex={-1} className="text-sm font-medium break-words outline-none empty:hidden">
          {creating
            ? t('Der Snapshot wird erstellt. Bei großen Platten dauert das einige Minuten. Lass diesen Browser-Tab geöffnet.', 'Creating the snapshot. This may take a few minutes for large disks. Keep this browser tab open.')
            : notice}
        </p>
        <div ref={result} tabIndex={-1} className="outline-none empty:hidden">
          <ErrorText error={error} />
        </div>
        <section aria-labelledby="vm-snapshots-title" className="space-y-3">
          <h3 ref={title} id="vm-snapshots-title" tabIndex={-1} className="text-sm font-semibold outline-none">
            {t('Vorhandene Snapshots', 'Existing snapshots')}
          </h3>
          {!list.data && list.loading && <Loading />}
          {list.error && (
            <Alert tone="crit" title={t('Snapshots konnten nicht geladen werden', 'Snapshots could not be loaded')}>
              <p>{list.error}</p>
              <Button
                size="sm"
                icon="refresh"
                className="mt-3"
                onClick={() => {
                  title.current?.focus() // der Knopf verschwindet
                  void list.reload()
                }}
              >
                {t('Erneut versuchen', 'Try again')}
              </Button>
            </Alert>
          )}
          {list.data && items.length === 0 && <Empty icon="camera" title={t('Noch keine Snapshots', 'No snapshots yet')} />}
          {items.length > 0 && (
            <ul className="divide-y divide-stone-200 rounded-md ring-1 ring-stone-200 dark:divide-ora-purple/15 dark:ring-ora-purple/20">
              {items.map((s) => (
                <li key={s.id} className="flex flex-col gap-3 p-4 sm:flex-row sm:items-center">
                  <div className="min-w-0 flex-1 text-sm">
                    <p className="font-medium break-words">{s.name}</p>
                    <p className="text-xs text-stone-600 dark:text-stone-400">
                      {dateTime(s.createdAt, lang)} · {s.diskGiB > 0 ? t(`Platte ${s.diskGiB} GiB`, `Disk ${s.diskGiB} GiB`) : t('Nur Löschen möglich', 'Can only be deleted')} · {t(`belegt ${bytes(s.sizeBytes, lang)}`, `uses ${bytes(s.sizeBytes, lang)}`)}
                    </p>
                  </div>
                  <div className="flex flex-wrap gap-2">
                    <Button size="sm" icon={ACTION_ICON['snapshot-restore']} disabled={locked || s.diskGiB === 0} aria-label={t(`Zurücksetzen auf ${s.name}`, `Restore ${s.name}`)} onClick={() => ask('snapshot-restore', s)}>
                      {t('Zurücksetzen', 'Restore')}
                    </Button>
                    <Button size="sm" icon={ACTION_ICON['snapshot-delete']} disabled={locked} aria-label={t(`Löschen: ${s.name}`, `Delete ${s.name}`)} onClick={() => ask('snapshot-delete', s)}>
                      {t('Löschen', 'Delete')}
                    </Button>
                  </div>
                </li>
              ))}
            </ul>
          )}
        </section>
      </Modal>
      {confirm.asking && (
        <ConfirmVm
          key={confirm.asking.action + confirm.asking.snapshot?.id}
          asking={confirm.asking}
          onConfirm={(typed) => void confirm.confirm(typed)}
          onRetry={confirm.retry}
          onClose={confirm.close}
        />
      )}
    </>
  )
}
