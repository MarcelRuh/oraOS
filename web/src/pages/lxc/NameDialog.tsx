// Ein Name und los: Klon, eigene Vorlage und Wiederherstellung. Dauert es länger, darf der Dialog zu.
import { type ReactNode, useEffect, useId, useRef, useState } from 'react'
import { Button, ErrorText, Modal, Spinner, TextField } from '../../components/ui'
import { usePrefs } from '../../lib/prefs'
import { type Body, nameError, progressText } from './types'
import type { Lxc } from './useLxc'

export function NameDialog({ title, label, hint, action, initial, taken, build, lxc, onClose, children }: {
  title: string
  label: string
  hint: string
  action: string
  initial: string
  taken: string[]
  build: (target: string) => Body
  lxc: Lxc
  onClose: () => void
  children?: ReactNode
}) {
  const { t } = usePrefs()
  const [name, setName] = useState(initial)
  const [checked, setChecked] = useState(false)
  const [running, setRunning] = useState<Body | null>(null)
  const [error, setError] = useState('')
  const id = useId()
  const alive = useRef(true)
  useEffect(() => {
    alive.current = true
    return () => {
      alive.current = false
    }
  }, [])
  const problem = checked && !running ? nameError(name.trim(), taken, t) : ''

  const submit = async () => {
    setChecked(true)
    if (running || lxc.busy) return
    if (nameError(name.trim(), taken, t)) return document.getElementById(`${id}-name`)?.focus()
    const body = build(name.trim())
    setRunning(body)
    setError('')
    const failure = await lxc.run(body)
    // Im Hintergrund fertig: inzwischen kann ein anderer Dialog offen sein.
    if (!alive.current) return
    setRunning(null)
    if (failure === null) onClose()
    else setError(failure)
  }
  const close = () => {
    if (error) lxc.dismiss()
    onClose()
  }

  return (
    <Modal
      open
      onClose={close}
      title={title}
      footer={
        <>
          <Button onClick={close} className="grow sm:grow-0">
            {running ? t('Im Hintergrund weiter', 'Continue in background') : t('Abbrechen', 'Cancel')}
          </Button>
          <Button type="submit" form={`${id}-form`} variant="primary" busy={running !== null} disabled={lxc.busy} className="grow sm:grow-0">
            {action}
          </Button>
        </>
      }
    >
      <form
        id={`${id}-form`}
        noValidate
        className="space-y-4"
        onSubmit={(e) => {
          e.preventDefault()
          void submit()
        }}
      >
        <TextField id={`${id}-name`} label={label} hint={hint} error={problem} value={name} onChange={(e) => setName(e.target.value)} readOnly={running !== null} maxLength={40} autoComplete="off" autoCapitalize="off" spellCheck={false} data-autofocus />
        {children}
        <p role="status" className="flex items-center gap-2 text-sm empty:hidden">
          {running ? (
            <>
              <Spinner className="size-4 shrink-0" />
              {progressText(running, t)} {t('Das kann einige Minuten dauern.', 'This can take a few minutes.')}
            </>
          ) : null}
        </p>
        <ErrorText error={error} />
      </form>
    </Modal>
  )
}
