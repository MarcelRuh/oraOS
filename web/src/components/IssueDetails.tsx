// Grund, Abhilfe und Fakten eines Befunds. Titel und Symbol setzt die jeweilige Umgebung.
import type { S } from '../api/client'
import { usePrefs } from '../lib/prefs'

export function IssueDetails({ issue }: { issue: S['AppIssue'] }) {
  const { t } = usePrefs()
  const hint = t(issue.hint, issue.hintEn)
  const facts: [string, string | undefined][] = [
    [t('Container', 'Container'), issue.container],
    [t('Exit-Code', 'Exit code'), issue.exitCode?.toString()],
  ]
  const shown = facts.filter(([, value]) => value)
  return (
    <div className="space-y-4 text-sm leading-relaxed wrap-anywhere">
      <p>{t(issue.detail, issue.detailEn)}</p>
      {hint && (
        <div className="space-y-1">
          <h3 className="font-semibold">{t('Das hilft', 'What to do')}</h3>
          <p>{hint}</p>
        </div>
      )}
      {shown.length > 0 && (
        <dl className="flex flex-wrap gap-x-6 gap-y-1 text-xs">
          {shown.map(([name, value]) => (
            <div key={name} className="flex gap-1.5">
              <dt className="shrink-0">{name}:</dt>
              <dd className="font-mono">{value}</dd>
            </div>
          ))}
        </dl>
      )}
    </div>
  )
}
