// Snapshots eines Containers. Ansehen geht immer, ändern nur, wenn er aus ist.
import { useId, useState } from 'react'
import { Alert, Button, ErrorText, Modal, Spinner, TextField } from '../../components/ui'
import { usePrefs } from '../../lib/prefs'
import { ConfirmLxc } from './ConfirmLxc'
import { type Body, type Container, freeName, nameError, progressText, snapshotName, stateView } from './types'
import type { Lxc } from './useLxc'

export function LxcSnapshots({ ct, lxc, onClose }: { ct: Container; lxc: Lxc; onClose: () => void }) {
  const { t } = usePrefs()
  const suggest = () => freeName(snapshotName(new Date(), t), ct.snapshots)
  const [name, setName] = useState(suggest)
  const [checked, setChecked] = useState(false)
  const [error, setError] = useState('')
  const [asking, setAsking] = useState<Body | null>(null)
  const id = useId()
  const off = !ct.running && !stateView(ct, t).moving
  const creating = lxc.op?.action === 'snapshot' && lxc.op.name === ct.name
  const problem = checked && !creating ? nameError(name.trim(), ct.snapshots, t) : ''

  const create = async () => {
    setChecked(true)
    if (!off || lxc.busy) return
    if (nameError(name.trim(), ct.snapshots, t)) return document.getElementById(`${id}-name`)?.focus()
    setError('')
    const failure = await lxc.run({ action: 'snapshot', name: ct.name, target: name.trim() })
    if (failure !== null) return setError(failure)
    setChecked(false)
    setName('')
  }
  const close = () => {
    if (error) lxc.dismiss()
    onClose()
  }

  return (
    <>
      <Modal
        open
        onClose={close}
        title={t(`Snapshots von „${ct.name}“`, `Snapshots of “${ct.name}”`)}
        footer={
          <Button onClick={close} className="grow sm:grow-0">
            {t('Schließen', 'Close')}
          </Button>
        }
      >
        <div className="space-y-5">
          <p className="text-sm text-stone-600 dark:text-stone-400">
            {t('Ein Snapshot merkt sich den Stand des Containers auf demselben Speicher. Er ersetzt keine Sicherung.', 'A snapshot remembers the state of the container on the same storage. It does not replace a backup.')}
          </p>
          {off ? (
            <form
              noValidate
              className="space-y-3"
              onSubmit={(e) => {
                e.preventDefault()
                void create()
              }}
            >
              <TextField
                id={`${id}-name`}
                label={t('Name des neuen Snapshots', 'Name of the new snapshot')}
                hint={t('Kleinbuchstaben, Ziffern und Bindestriche', 'Lowercase letters, digits and hyphens')}
                error={problem}
                value={name}
                onChange={(e) => setName(e.target.value)}
                readOnly={creating}
                maxLength={40}
                autoComplete="off"
                autoCapitalize="off"
                spellCheck={false}
              />
              <div className="flex flex-wrap gap-2">
                <Button type="submit" variant="primary" icon="camera" busy={creating} disabled={lxc.busy}>
                  {t('Snapshot erstellen', 'Create snapshot')}
                </Button>
                {name.trim() === '' && (
                  <Button variant="ghost" onClick={() => setName(suggest())}>
                    {t('Name vorschlagen', 'Suggest a name')}
                  </Button>
                )}
              </div>
            </form>
          ) : (
            <Alert tone="info">{t('Zum Erstellen, Zurücksetzen oder Löschen bitte erst den Container herunterfahren.', 'To create, roll back or delete, please shut down the container first.')}</Alert>
          )}
          <p role="status" className="flex items-center gap-2 text-sm empty:hidden">
            {lxc.op ? (
              <>
                <Spinner className="size-4 shrink-0" />
                {progressText(lxc.op, t)}
              </>
            ) : (
              lxc.notice
            )}
          </p>
          <ErrorText error={error} />
          {ct.snapshots.length > 0 ? (
            <ul aria-label={t('Vorhandene Snapshots', 'Existing snapshots')} className="divide-y divide-stone-200 rounded-md ring-1 ring-stone-200 dark:divide-ora-purple/15 dark:ring-ora-purple/20">
              {ct.snapshots.map((snapshot) => (
                <li key={snapshot} className="flex flex-col gap-3 p-4 sm:flex-row sm:items-center">
                  <p className="min-w-0 flex-1 font-medium break-words">{snapshot}</p>
                  {off && (
                    <div role="group" aria-label={t(`Aktionen für ${snapshot}`, `Actions for ${snapshot}`)} className="flex flex-wrap gap-2">
                      <Button size="sm" icon="undo" disabled={lxc.busy} onClick={() => setAsking({ action: 'rollback', name: ct.name, target: snapshot })}>
                        {t('Zurücksetzen', 'Roll back')}
                      </Button>
                      <Button size="sm" variant="ghost" icon="trash" disabled={lxc.busy} onClick={() => setAsking({ action: 'delete-snapshot', name: ct.name, target: snapshot })}>
                        {t('Löschen', 'Delete')}
                      </Button>
                    </div>
                  )}
                </li>
              ))}
            </ul>
          ) : (
            <p className="text-sm text-stone-600 dark:text-stone-400">{t('Noch keine Snapshots.', 'No snapshots yet.')}</p>
          )}
        </div>
      </Modal>
      {asking && <ConfirmLxc body={asking} label={asking.target ?? ''} detail={t(`Container: ${ct.name}`, `Container: ${ct.name}`)} lxc={lxc} onClose={() => setAsking(null)} />}
    </>
  )
}
