// Ergebnis der automatischen Prüfung nach einem Update, gezeigt unter System → Update.
import { useId } from 'react'
import type { S } from '../api/client'
import { dateTime } from '../lib/format'
import { usePrefs } from '../lib/prefs'
import { navigate } from '../lib/router'
import { Badge, Button } from './ui'

type PostCheckData = NonNullable<S['UpdateStatus']['postCheck']>

/** Ergebnis der automatischen Prüfung nach dem letzten Update. */
export function PostCheck({ check, current }: { check: PostCheckData; current: string }) {
  const { t, lang } = usePrefs()
  const label: Record<PostCheckData['items'][number]['id'], string> = {
    database: t('Datenbank', 'Database'),
    storage: t('Speicher', 'Storage'),
    docker: 'Docker',
    pi: 'Raspberry Pi',
    web: t('Weboberfläche', 'Web interface'),
  }
  const state = {
    ok: { tone: 'ok', text: t('In Ordnung', 'OK') },
    warning: { tone: 'warn', text: t('Auffällig', 'Attention') },
    unknown: { tone: 'neutral', text: t('Nicht geprüft', 'Not checked') },
  } as const
  const id = useId()
  return (
    <section aria-labelledby={id} className="rounded-lg border border-stone-400/30 p-3 text-sm">
      <h3 id={id} className="font-semibold">{t('Prüfung nach dem Update', 'Check after the update')}</h3>
      <p className="text-xs text-stone-600 dark:text-stone-400">
        {t('Version', 'Version')} {check.version} · {dateTime(new Date(check.at * 1000).toISOString(), lang)}
        {check.version !== current && ` · ${t('gehört zu einer anderen Version als der installierten', 'belongs to a different version than the installed one')}`}
      </p>
      <ul className="mt-2 divide-y divide-stone-400/30">
        {check.items.map((item) => (
          <li key={item.id} className="flex flex-wrap items-center justify-between gap-2 py-1.5">
            <span>{label[item.id] ?? item.id}</span>
            <Badge tone={(state[item.state] ?? state.unknown).tone}>{(state[item.state] ?? state.unknown).text}</Badge>
          </li>
        ))}
      </ul>
      {check.items.some((item) => item.state === 'warning') && (
        <div className="mt-2 space-y-2">
          <p>{t('Der Stand gilt für den Zeitpunkt der Prüfung. Die Diagnose zeigt die aktuellen Werte.', 'This shows the state at the time of the check. Diagnostics shows current readings.')}</p>
          <Button size="sm" onClick={() => navigate('/system?tab=diagnostics')}>{t('Diagnose öffnen', 'Open diagnostics')}</Button>
        </div>
      )}
    </section>
  )
}
