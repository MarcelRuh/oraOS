// Was einer App fehlt und was hilft – frisch geprüft und ohne Blick ins Protokoll.
import { useEffect, useEffectEvent, useState } from 'react'
import { enc, type S } from '../../api/client'
import { Icon } from '../../components/icons'
import { IssueDetails } from '../../components/IssueDetails'
import { Alert, Button, cx, Loading, Modal, Spinner } from '../../components/ui'
import { usePrefs } from '../../lib/prefs'
import { useApi } from '../../lib/useApi'
import { isProblem, withoutLogHint } from './attention'

type Issue = S['AppIssue']

export function IssueModal({ app, onClose, onChanged }: { app: S['App']; onClose: () => void; onChanged: () => void }) {
  const { t } = usePrefs()
  const check = useApi<Issue>(`/apps/${enc(app.id)}/diagnosis`)
  const [again, setAgain] = useState<'' | 'busy' | 'done'>('')
  const checking = check.loading || again === 'busy'
  // Bis zur Antwort – oder ohne sie – gilt der Befund aus der App-Liste.
  const found = check.data ?? app.issue
  const issue = isProblem(found) ? found : undefined

  // Weicht der frische Befund von der Liste ab, ist sie veraltet.
  const code = check.data?.code
  const compare = useEffectEvent(() => {
    if (code && code !== (app.issue?.code ?? 'ok')) onChanged()
  })
  useEffect(() => compare(), [code])

  const retry = async () => {
    if (checking) return
    setAgain('busy')
    await check.reload()
    setAgain('done')
  }

  return (
    <Modal
      open
      onClose={onClose}
      title={t(`Fehler: ${app.name}`, `Error: ${app.name}`)}
      footer={
        <>
          {/* Nicht wirklich gesperrt, sonst verliert der Knopf beim Prüfen den Fokus. */}
          <Button icon="refresh" aria-disabled={checking} className="aria-disabled:cursor-progress aria-disabled:opacity-60" onClick={() => void retry()}>
            {t('Erneut prüfen', 'Check again')}
          </Button>
          <Button onClick={onClose}>{t('Schließen', 'Close')}</Button>
        </>
      }
    >
      {checking && !issue && !check.data ? (
        <Loading />
      ) : (
        <p role="status" className="flex items-center gap-2 text-sm text-stone-600 empty:hidden dark:text-stone-400">
          {checking ? (
            <>
              <Spinner className="size-4" /> {t('Wird geprüft …', 'Checking …')}
            </>
          ) : again === 'done' && !check.error ? (
            t('Gerade erneut geprüft.', 'Checked again just now.')
          ) : null}
        </p>
      )}
      {check.error && !checking && (
        <Alert tone="crit" title={t('Die Prüfung ist fehlgeschlagen', 'The check failed')}>
          {withoutLogHint(check.error)}
          {issue && <p>{t('Unten steht der zuletzt bekannte Fehler.', 'The last known error is shown below.')}</p>}
        </Alert>
      )}
      {issue ? (
        <IssueText issue={issue} severe={app.state === 'error'} />
      ) : (
        check.data &&
        !check.error && (
          <Alert tone="ok" title={t(check.data.title, check.data.titleEn)}>
            {t(check.data.detail, check.data.detailEn)}
          </Alert>
        )
      )}
    </Modal>
  )
}

function IssueText({ issue, severe }: { issue: Issue; severe: boolean }) {
  const { t } = usePrefs()
  return (
    <div className="flex gap-3 wrap-anywhere">
      <Icon name="alert" className={cx('mt-0.5 size-5 shrink-0', severe ? 'text-red-700 dark:text-red-400' : 'text-amber-600 dark:text-amber-400')} />
      <div className="min-w-0 space-y-1 text-stone-700 dark:text-stone-300">
        <h3 className="font-semibold text-stone-900 dark:text-stone-100">{t(issue.title, issue.titleEn)}</h3>
        <IssueDetails issue={issue} />
      </div>
    </div>
  )
}
