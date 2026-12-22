// Rückfrage vor „Sofort ausschalten“, „Löschen“ und „ISO entfernen“.
import { useState, type FormEvent } from 'react'
import { usePrefs } from '../../lib/prefs'
import { Alert, Button, ErrorText, Input, Loading, Modal } from '../../components/ui'
import { ACTION_ICON } from './types'
import type { Asking } from './useVmConfirm'

export function ConfirmVm({ asking, onConfirm, onRetry, onClose }: { asking: Asking; onConfirm: (name: string) => void; onRetry: () => void; onClose: () => void }) {
  const { t } = usePrefs()
  const [name, setName] = useState('')
  const { vm, action, phase } = asking
  const running = phase === 'running'
  const eject = action === 'eject'
  const matches = eject || name === vm.name
  const title =
    action === 'delete'
      ? t('Virtuelle Maschine löschen', 'Delete virtual machine')
      : action === 'stop'
        ? t('Sofort ausschalten', 'Switch off immediately')
        : t('ISO entfernen', 'Remove ISO')
  const label = action === 'delete' ? t('Endgültig löschen', 'Delete permanently') : title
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
              `Die ISO-Kopie in „${vm.name}“ wird entfernt. Danach startet die VM direkt von ihrer Systemplatte. Die Originaldatei in „Dateien“ bleibt erhalten.`,
              `The ISO copy in “${vm.name}” will be removed. The VM then boots straight from its system disk. The original file in “Files” is kept.`,
            )}
          </p>
        ) : (
          <>
            {phase === 'loading' && <Loading label={t('Vorschau wird geladen …', 'Loading preview …')} />}
            {asking.message && <Alert tone="warn">{asking.message}</Alert>}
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
        <ErrorText error={asking.error} />
      </form>
    </Modal>
  )
}
