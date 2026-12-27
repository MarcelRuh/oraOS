// Messwerte einer App, die nur im Verbrauchsfenster interessieren.
import type { S } from '../api/client'
import { enc } from '../api/client'
import { bytes, cpuUsage, ramUsage, rate } from '../lib/format'
import { usePrefs } from '../lib/prefs'
import { useApi, useInterval } from '../lib/useApi'
import { Alert, Details } from './ui'

export function AppMetrics({ id, estimated }: { id: string; estimated?: boolean }) {
  const { t, lang } = usePrefs()
  const metrics = useApi<S['AppMetrics']>(`/apps/${enc(id)}/metrics`)
  useInterval(() => void metrics.reload(), 10_000)
  const m = metrics.data
  const none = metrics.loading ? '…' : t('nicht verfügbar', 'not available')
  const show = (v: number | undefined, text: (v: number) => string) => (v == null ? none : text(v))
  const cpu = (v: number) => cpuUsage(v, lang)
  const ram = (v: number) => ramUsage(v, lang, estimated)
  const groups: { title: string; rows: [string, string][] }[] = [
    {
      title: t('Jetzt', 'Now'),
      rows: [
        [t('Belegter Speicherplatz', 'Storage used'), show(m?.diskBytes, (v) => bytes(v, lang))],
        [t('Netzwerk empfangen', 'Network received'), show(m?.rxBps, (v) => rate(v, lang))],
        [t('Netzwerk gesendet', 'Network sent'), show(m?.txBps, (v) => rate(v, lang))],
      ],
    },
    {
      title: t('Letzte 24 Stunden', 'Last 24 hours'),
      rows: [
        [t('CPU im Mittel', 'Average CPU'), show(m?.cpuAvg, cpu)],
        [t('CPU-Spitze', 'Peak CPU'), show(m?.cpuPeak, cpu)],
        [t('RAM im Mittel', 'Average RAM'), show(m?.ramAvg, ram)],
        [t('RAM-Spitze', 'Peak RAM'), show(m?.ramPeak, ram)],
      ],
    },
  ]
  return (
    <section className="space-y-3" data-metrics="">
      <h3 className="font-semibold">{t('Messwerte', 'Measurements')}</h3>
      {metrics.error && (
        <Alert tone="warn" title={m ? t('Die Messwerte sind gerade nicht aktuell', 'The measurements are not up to date') : t('Die Messwerte lassen sich gerade nicht laden', 'The measurements cannot be loaded right now')}>
          {metrics.error}
        </Alert>
      )}
      {(m || metrics.loading) && (
        <div className="grid gap-3 @md:grid-cols-2">
          {groups.map((g) => (
            <div key={g.title} className="min-w-0 rounded-xl bg-stone-100/80 px-3 py-2.5 dark:bg-white/[0.05]">
              <h4 className="text-xs text-stone-600 dark:text-stone-400">{g.title}</h4>
              <dl className="mt-1 space-y-1 text-sm">
                {g.rows.map(([label, text]) => (
                  <div key={label} className="flex flex-wrap items-baseline justify-between gap-x-3">
                    <dt>{label}</dt>
                    <dd className="font-medium tabular-nums">{text}</dd>
                  </div>
                ))}
              </dl>
            </div>
          ))}
        </div>
      )}
      {m && (
        <p className="text-xs text-stone-600 dark:text-stone-400">
          {m.samples === 0
            ? t('Für die letzten 24 Stunden gibt es noch keine Messungen.', 'There are no measurements for the last 24 hours yet.')
            : m.samples === 1
              ? t('Mittel und Spitze stammen aus einer Messung.', 'Average and peak are based on one measurement.')
              : t(`Mittel und Spitze stammen aus ${m.samples} Messungen.`, `Average and peak are based on ${m.samples} measurements.`)}
        </p>
      )}
      <Details summary={t('Wie wird das gemessen?', 'How is this measured?')}>
        <ul className="list-disc space-y-1.5 pl-4 text-sm">
          <li>{t('CPU: 100 % ist ein voller Kern, 200 % sind zwei.', 'CPU: 100% is one full core, 200% is two.')}</li>
          <li>
            {t(
              'RAM mit ≈ ist eine Schätzung: Dieses Gerät misst den Speicher nicht je Container. oraOS zählt deshalb den Speicher der einzelnen Prozesse zusammen. Teilen sich mehrere Prozesse einen Bereich, zählt bei jedem nur sein Anteil.',
              'RAM marked ≈ is an estimate: this device does not measure memory per container. oraOS therefore adds up the memory of the individual processes. If several processes share an area, each one only counts its share.',
            )}
          </li>
          <li>
            {t(
              'Speicherplatz: Das sind die eigenen Daten der App. Eingebundene Ordner von außerhalb und das App-Image zählen nicht mit.',
              'Storage: these are the app’s own data. Folders included from elsewhere and the app image are not counted.',
            )}
          </li>
        </ul>
      </Details>
    </section>
  )
}
