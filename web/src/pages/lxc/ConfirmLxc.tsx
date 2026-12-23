// Gefährliche Aktionen: Erst holt der Dialog eine Vorschau vom Dienst, dann tippt die Person den Namen ein.
// Der Bestätigungswert aus der Vorschau ist nur für den Server; er gilt einmal und kurze Zeit.
import { useEffect, useId, useState } from 'react'
import { api, errorText } from '../../api/client'
import type { IconName } from '../../components/icons'
import { Alert, Button, ErrorText, Input, Loading, Modal } from '../../components/ui'
import { usePrefs } from '../../lib/prefs'
import { type Body, type Preview, progressText, type T } from './types'
import type { Lxc } from './useLxc'

function texts(body: Body, label: string, t: T): { title: string; button: string; icon: IconName; en: string } {
  switch (body.action) {
    case 'force': return { title: t(`„${label}“ sofort ausschalten?`, `Turn off “${label}” immediately?`), button: t('Sofort ausschalten', 'Turn off now'), icon: 'power', en: 'This is like pulling the power plug. Unsaved data in the container is lost.' }
    case 'rollback': return { title: t(`Auf „${label}“ zurücksetzen?`, `Roll back to “${label}”?`), button: t('Zurücksetzen', 'Roll back'), icon: 'undo', en: 'Everything changed in the container since this snapshot is lost.' }
    case 'delete-snapshot': return { title: t(`Snapshot „${label}“ löschen?`, `Delete snapshot “${label}”?`), button: t('Snapshot löschen', 'Delete snapshot'), icon: 'trash', en: 'This snapshot is deleted permanently.' }
    case 'delete-template': return { title: t(`Vorlage „${label}“ löschen?`, `Delete template “${label}”?`), button: t('Vorlage löschen', 'Delete template'), icon: 'trash', en: 'This template is deleted permanently. Containers created from it are kept.' }
    case 'delete-backup': return { title: t(`Sicherung von „${label}“ löschen?`, `Delete the backup of “${label}”?`), button: t('Sicherung löschen', 'Delete backup'), icon: 'trash', en: 'This backup is deleted permanently.' }
    default: return { title: t(`„${label}“ löschen?`, `Delete “${label}”?`), button: t('Endgültig löschen', 'Delete permanently'), icon: 'trash', en: 'The container is deleted permanently, including all its data and snapshots.' }
  }
}

// label = was eingetippt wird, detail = zusätzliche Angabe wie das Datum einer Sicherung.
export function ConfirmLxc({ body, label, detail, lxc, onClose }: { body: Body; label: string; detail?: string; lxc: Lxc; onClose: () => void }) {
  const { t, lang } = usePrefs()
  const [request] = useState(body)
  const [preview, setPreview] = useState<Preview | null>(null)
  const [attempt, setAttempt] = useState(0)
  const [failed, setFailed] = useState(false)
  const [error, setError] = useState('')
  const [running, setRunning] = useState(false)
  const [typed, setTyped] = useState('')
  const id = useId()
  const text = texts(request, label, t)

  useEffect(() => {
    let gone = false
    api.post<Preview>('/lxc', { ...request, preview: true }).then(
      (next) => {
        if (!gone) setPreview(next)
      },
      (e: unknown) => {
        if (gone) return
        setError(errorText(e))
        setFailed(true)
      },
    )
    return () => {
      gone = true
    }
  }, [request, attempt])

  const again = () => {
    setPreview(null)
    setFailed(false)
    setAttempt((n) => n + 1)
  }
  const submit = async () => {
    if (!preview || running || typed.trim() !== label) return
    setRunning(true)
    setError('')
    const problem = await lxc.run(request, { confirm: preview.confirm })
    setRunning(false)
    if (problem === null) return onClose()
    // Die Bestätigung ist verbraucht: Fehler stehen lassen und eine neue holen.
    setError(problem)
    again()
  }
  const close = () => {
    if (error) lxc.dismiss() // stand schon hier im Dialog
    onClose()
  }

  return (
    <Modal
      open
      onClose={close}
      closeDisabled={running}
      title={text.title}
      footer={
        <>
          <Button onClick={close} disabled={running} className="grow sm:grow-0">
            {t('Abbrechen', 'Cancel')}
          </Button>
          {failed ? (
            <Button
              icon="refresh"
              className="grow sm:grow-0"
              onClick={() => {
                setError('')
                again()
              }}
            >
              {t('Erneut versuchen', 'Try again')}
            </Button>
          ) : (
            <Button type="submit" form={`${id}-form`} variant="danger" icon={text.icon} busy={running} disabled={!preview || typed.trim() !== label} className="grow sm:grow-0">
              {text.button}
            </Button>
          )}
        </>
      }
    >
      <form
        id={`${id}-form`}
        className="space-y-4"
        onSubmit={(e) => {
          e.preventDefault()
          void submit()
        }}
      >
        {detail && <p className="text-sm break-words text-stone-600 dark:text-stone-400">{detail}</p>}
        {preview ? (
          <>
            <Alert tone="warn">{lang === 'de' && preview.warning ? preview.warning : text.en}</Alert>
            <div className="space-y-1.5">
              <label htmlFor={`${id}-name`} className="block text-sm">
                {t('Zum Bestätigen bitte den Namen eintippen:', 'To confirm, please type the name:')}{' '}
                <span className="rounded bg-stone-200 px-1.5 py-0.5 font-mono break-words dark:bg-stone-800">{label}</span>
              </label>
              <Input id={`${id}-name`} value={typed} onChange={(e) => setTyped(e.target.value)} readOnly={running} autoComplete="off" autoCapitalize="off" spellCheck={false} data-autofocus />
            </div>
          </>
        ) : failed ? null : (
          <Loading label={t('Vorschau wird geladen …', 'Loading preview …')} />
        )}
        <p role="status" className="text-sm empty:hidden">
          {running ? progressText(request, t) : ''}
        </p>
        <ErrorText error={error} />
      </form>
    </Modal>
  )
}
