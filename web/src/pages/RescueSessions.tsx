// Begonnene und abgeschlossene Rettungen: fortsetzen, Fehlendes nachholen, Protokoll herunterladen.
import type { S } from '../api/client'
import { Badge, Button } from '../components/ui'
import { usePrefs } from '../lib/prefs'
import { rescueLog, sessionState, type Session } from '../lib/rescue'
import { DownloadLink } from './files/DownloadLink'

const detail = 'text-xs text-stone-600 dark:text-stone-400'

export function RescueSessions({ inventory, resume }: { inventory: S['SyncInventory']; resume: (session: Session) => void }) {
  const { t, lang } = usePrefs()
  const sessions = [...inventory.sessions ?? []].sort((a, b) => b.created - a.created)
  if (!sessions.length) return null
  return <section aria-label={t('Bisherige Rettungen', 'Previous recoveries')} className="mt-5 text-sm wrap-anywhere">
    <h3 className="font-semibold">{t('Bisherige Rettungen', 'Previous recoveries')}</h3>
    <p className={detail + ' mt-1'}>{t('Das Protokoll enthält alle Dateinamen und Prüfsummen. Vertraulich aufbewahren.', 'The log contains all file names and checksums. Keep it confidential.')}</p>
    <ul className="mt-2 divide-y divide-stone-400/30">{sessions.map(s => {
      const state = sessionState(s, inventory)
      const date = new Date(s.created * 1000).toLocaleString(lang)
      return <li key={s.id} className="space-y-2 py-3">
        <div className="flex flex-wrap items-center gap-2"><strong>{date}</strong><Badge tone={s.complete ? 'ok' : 'warn'}>{s.complete ? t('Abgeschlossen', 'Finished') : t('Unvollständig', 'Incomplete')}</Badge></div>
        <p>{t('Rettungsordner', 'Recovery folder')}: {s.recovered}</p>
        {state === 'plan' && <p className={detail}>{t('Fortsetzen geht nicht: Der Plan dieser Rettung wurde geändert oder entfernt.', 'Cannot continue: the plan of this recovery was changed or removed.')}</p>}
        {state === 'offline' && <p className={detail}>{t('Zum Fortsetzen eine Sicherungsplatte anschließen und aktualisieren.', 'To continue, connect a backup drive and refresh.')}</p>}
        <div className="flex flex-wrap gap-2">
          {state === 'ready' && <Button onClick={() => resume(s)} aria-label={`${t('Fortsetzen oder Fehlendes nachholen', 'Continue or fetch missing files')}: ${date}`}>{t('Fortsetzen oder Fehlendes nachholen', 'Continue or fetch missing files')}</Button>}
          <DownloadLink href={rescueLog(s.id)} name={`${t('oraOS-Rettungsprotokoll', 'oraOS-recovery-log')}-${new Date(s.created * 1000).toISOString().slice(0, 10)}-${s.id.slice(0, 8)}.jsonl`} label={`${t('Protokoll herunterladen', 'Download log')}: ${date}`}>{t('Protokoll herunterladen', 'Download log')}</DownloadLink>
        </div>
      </li>
    })}</ul>
  </section>
}
