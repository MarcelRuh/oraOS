// Eine installierte App entfernen (Startseite und App-Store): wahlweise samt
// Daten – dann über den bestätigten Plan, sonst direkt als Hintergrund-Auftrag.
import { useState } from 'react'
import { api, enc, errorText, type S } from '../api/client'
import { usePrefs } from '../lib/prefs'
import { Button, ErrorText, Modal, Toggle } from './ui'
import { ConfirmPlan, usePlan } from './ConfirmPlan'

export function AppRemoveModal({ app, onClose, onJob, onDone }: { app: S['App']; onClose: () => void; onJob: (id: string) => void; onDone: () => void }) {
  const { t } = usePrefs()
  const [deleteData, setDeleteData] = useState(false)
  const [busy, setBusy] = useState(false)
  const [err, setErr] = useState('')
  const plan = usePlan()
  const run = async () => {
    if (deleteData) {
      await plan.start(t(`${app.name} samt Daten entfernen`, `Remove ${app.name} including data`), { action: 'app.remove', appRemove: { id: app.id, deleteData: true } })
      return
    }
    setBusy(true)
    setErr('')
    try {
      const r = await api.del<S['JobStarted']>(`/apps/${enc(app.id)}`)
      onJob(r.jobId)
    } catch (e) {
      setErr(errorText(e))
    } finally {
      setBusy(false)
    }
  }
  if (plan.preview)
    return (
      <ConfirmPlan
        preview={plan.preview}
        title={plan.title}
        onClose={() => {
          plan.clear()
          onClose()
        }}
        onDone={onDone}
      />
    )
  return (
    <Modal
      open
      onClose={onClose}
      closeDisabled={busy || plan.busy}
      title={t(`${app.name} entfernen?`, `Remove ${app.name}?`)}
      footer={
        <>
          <Button disabled={busy || plan.busy} onClick={onClose}>{t('Abbrechen', 'Cancel')}</Button>
          <Button variant="danger" busy={busy || plan.busy} onClick={() => void run()}>
            {deleteData ? t('Weiter', 'Next') : t('Entfernen', 'Remove')}
          </Button>
        </>
      }
    >
      <p>{t('Die App wird gestoppt und entfernt.', 'The app is stopped and removed.')}</p>
      <Toggle
        checked={deleteData}
        onChange={setDeleteData}
        label={t('Auch alle Daten der App löschen', 'Also delete all app data')}
        hint={deleteData ? t('Achtung: Das kann nicht rückgängig gemacht werden. Im nächsten Schritt musst du es bestätigen.', 'Warning: this cannot be undone. You must confirm it in the next step.') : t('Ohne Haken bleiben die Daten erhalten – bei einer Neuinstallation ist alles wieder da.', 'Unchecked, the data is kept – everything is back if you reinstall.')}
      />
      <ErrorText error={err || plan.error} />
    </Modal>
  )
}
