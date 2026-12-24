import { ApiError, errorText } from '../api/client'
import { Alert, Button, ErrorText } from '../components/ui'
import { usePrefs } from '../lib/prefs'

// Den Entwurf erst auf Wunsch verwerfen. Ein erneuter Versuch mit dem alten
// Stand darf die Änderungen eines anderen Geräts nicht überschreiben.
export function BackupPlanError({ error, reload }: { error: unknown; reload: () => void }) {
  const { t } = usePrefs()
  if (!error) return null
  if (!(error instanceof ApiError && error.code === 'backup_plan_changed')) {
    return <ErrorText error={typeof error === 'string' ? error : errorText(error)} />
  }
  return (
    <Alert tone="crit">
      <p>{t('Der Sicherungsplan wurde inzwischen geändert. Beim Laden wird dein Entwurf verworfen.', 'The backup schedule has changed. Loading it will discard your draft.')}</p>
      <Button type="button" icon="refresh" onClick={reload}>
        {t('Aktuellen Plan laden', 'Load current schedule')}
      </Button>
    </Alert>
  )
}
