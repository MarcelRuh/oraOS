// Rückfrage vor „Sofort ausschalten“, „Löschen“, „ISO entfernen“ und den
// Aktionen eines Snapshots.
import { useState, type FormEvent } from 'react'
import { usePrefs } from '../../lib/prefs'
import { dateTime } from '../../lib/format'
import { Alert, Button, ErrorText, Input, Loading, Modal } from '../../components/ui'
import { ACTION_ICON, type T } from './types'
import type { AskAction, Asking } from './useVmConfirm'

// wording: Titel, Aufschrift des Knopfs, Ergänzung zur Vorschau und Text,
// während die Aktion läuft. Die Vorschau des Servers gibt es nur auf Deutsch,
// die englische Ergänzung nennt die Folgen deshalb vollständig.
function wording(action: AskAction, t: T): { title: string; label?: string; note?: string; running?: string } {
  switch (action) {
    case 'delete':
      return {
        title: t('Virtuelle Maschine löschen', 'Delete virtual machine'),
        label: t('Endgültig löschen', 'Delete permanently'),
        note: t('', 'The virtual disk and all snapshots of this VM are deleted permanently.'),
      }
    case 'stop':
      return { title: t('Sofort ausschalten', 'Switch off immediately') }
    case 'eject':
      return { title: t('ISO entfernen', 'Remove ISO') }
    case 'snapshot-restore':
      return {
        title: t('Auf Snapshot zurücksetzen', 'Restore snapshot'),
        label: t('Zurücksetzen', 'Restore'),
        note: t(
          'Name, ISO, Netzwerk und Autostart bleiben, wie sie jetzt sind.',
          'Disk, CPU, memory and, if present, UEFI and TPM return to the state of the snapshot. Everything changed since then is lost. Name, ISO, network and autostart stay as they are now.',
        ),
        running: t(
          'Die VM wird zurückgesetzt. Bei großen Platten dauert das einige Minuten. Lass diesen Browser-Tab geöffnet.',
          'Restoring the VM. This may take a few minutes for large disks. Keep this browser tab open.',
        ),
      }
    case 'snapshot-delete':
      return {
        title: t('Snapshot löschen', 'Delete snapshot'),
        label: t('Endgültig löschen', 'Delete permanently'),
        note: t('Die VM selbst bleibt unverändert.', 'The snapshot is deleted permanently. The VM itself stays unchanged.'),
      }
  }
}

export function ConfirmVm({ asking, onConfirm, onRetry, onClose }: { asking: Asking; onConfirm: (name: string) => void; onRetry: () => void; onClose: () => void }) {
  const { t, lang } = usePrefs()
  const [name, setName] = useState('')
  const { vm, action, snapshot, phase } = asking
  const running = phase === 'running'
  const eject = action === 'eject'
  const matches = eject || name === vm.name
  const { title, label = title, note, running: wait } = wording(action, t)
  const submit = (e: FormEvent) => {
    e.preventDefault()
    if (phase !== 'ready' || !matches) return
    // Eine neue Vorschau nach einem Fehler erfordert eine neue Eingabe.
    setName('')
    onConfirm(name)
  }

  return (
    <Modal
      open
      onClose={onClose}
      closeDisabled={running}
      title={title}
      footer={
        <>
          <Button onClick={onClose} disabled={running} data-autofocus={eject || undefined} className="grow sm:grow-0">
            {t('Abbrechen', 'Cancel')}
          </Button>
          {phase === 'failed' ? (
            <Button icon="refresh" onClick={onRetry} className="grow sm:grow-0">
              {t('Erneut versuchen', 'Try again')}
            </Button>
          ) : (
            <Button
              type="submit"
              form="vm-confirm"
              variant={eject ? 'primary' : 'danger'}
              icon={ACTION_ICON[action]}
              busy={running}
              disabled={phase !== 'ready' || !matches}
              className="grow sm:grow-0"
            >
              {label}
            </Button>
          )}
        </>
      }
    >
      <form id="vm-confirm" onSubmit={submit} className="space-y-4">
        {eject ? (
          <p className="text-sm leading-relaxed">
            {t(
              `Die ISO-Kopie in „${vm.name}“ wird entfernt. Danach startet die VM direkt von ihrer Systemplatte. Eigene ISOs in „Dateien“ bleiben erhalten.`,
              `The ISO copy in “${vm.name}” will be removed. The VM then boots straight from its system disk. Your ISOs in “Files” are kept.`,
            )}
          </p>
        ) : (
          <>
            {phase === 'loading' && <Loading label={t('Vorschau wird geladen …', 'Loading preview …')} />}
            {asking.message && <Alert tone="warn">{asking.message}</Alert>}
            {snapshot && (
              <p className="text-sm break-words">
                <span className="font-medium">{snapshot.name}</span> · {dateTime(snapshot.createdAt, lang)}
              </p>
            )}
            {note && <p className="text-sm leading-relaxed">{note}</p>}
            {phase !== 'failed' && (
              <div className="space-y-2 text-sm">
                <label htmlFor="vm-confirm-name" className="block">
                  {t('Zum Bestätigen bitte den Namen eintippen:', 'To confirm, please type the name:')}{' '}
                  <span className="rounded bg-stone-200 px-1.5 py-0.5 font-mono break-words dark:bg-stone-800">{vm.name}</span>
                </label>
                <Input id="vm-confirm-name" value={name} onChange={(e) => setName(e.target.value)} readOnly={running} autoComplete="off" autoCapitalize="off" spellCheck={false} data-autofocus />
              </div>
            )}
          </>
        )}
        {wait && (
          <p role="status" className="text-sm empty:hidden">
            {running && wait}
          </p>
        )}
        <ErrorText error={asking.error} />
      </form>
    </Modal>
  )
}
