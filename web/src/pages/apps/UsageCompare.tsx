// Verbrauch der letzten 24 Stunden, 7 und 30 Tage nebeneinander.
import { useState } from 'react'
import { usePrefs } from '../../lib/prefs'
import { cpuUsage, dateTime, percentSign, ramUsage } from '../../lib/format'
import { usageTrend, type UsageCompare, type UsageCompareItem } from '../../lib/resources'
import { useApi } from '../../lib/useApi'
import { Alert, Button, ErrorText, Loading } from '../../components/ui'

const DAYS = [1, 7, 30]

/** Beim ganzen Gerät stehen alle Apps und VMs mit in der Tabelle, sonst nur die gewählte Quelle. */
export function UsageCompareView({ source }: { source: string }) {
  const { t, lang } = usePrefs()
  const [open, setOpen] = useState(false)
  const { data, error, loading } = useApi<UsageCompare>(open ? '/resources/compare' : null)
  const items = data?.items.filter((i) => source === 'host' || i.id === source) ?? []
  return (
    <section className="space-y-3 border-t border-stone-200 pt-4 dark:border-white/10">
      <div className="flex flex-wrap items-center gap-3">
        <div className="min-w-0 grow basis-56">
          <h3 className="text-sm font-semibold">{t('24 Stunden, 7 und 30 Tage im Vergleich', '24 hours, 7 and 30 days compared')}</h3>
          <p className="text-sm text-stone-600 dark:text-stone-400">{t('Zeigt, ob der Verbrauch steigt oder fällt.', 'Shows whether usage is rising or falling.')}</p>
        </div>
        {!open && <Button size="sm" onClick={() => setOpen(true)}>{t('Vergleich anzeigen', 'Show comparison')}</Button>}
      </div>
      {open && loading && !data && <Loading />}
      {open && <ErrorText error={error} />}
      {data && items.length === 0 && <Alert>{t('Dafür gibt es noch keine Messungen.', 'There are no samples for this yet.')}</Alert>}
      {data && items.length > 0 && (
        <>
          <CompareTable items={items} metric="cpu" title="CPU" />
          <CompareTable items={items} metric="ram" title="RAM" />
          <p className="text-xs text-stone-600 dark:text-stone-400">
            {t('Mittelwert, darunter der höchste Messwert. Der Trend vergleicht die letzten 24 Stunden mit dem Mittel der 30 Tage und erscheint ab zwei Tagen Verlauf. ', 'Average, with the highest sample below. The trend compares the last 24 hours with the 30-day average and appears after two days of history. ')}
            {items.some((i) => i.id !== 'host') && t('Bei Apps und VMs sind 100 % CPU ein ganzer Kern. ', 'For apps and VMs, 100% CPU is one full core. ')}
            {data.limited && t('Es werden nicht alle Quellen gezeigt. ', 'Not all sources are shown. ')}
            {t('Stand: ', 'As of: ')}{dateTime(new Date(data.at * 1000).toISOString(), lang)}
          </p>
        </>
      )}
    </section>
  )
}

export function CompareTable({ items, metric, title }: { items: UsageCompareItem[]; metric: 'cpu' | 'ram'; title: string }) {
  const { t, lang } = usePrefs()
  const fmt = (n: number | null | undefined) => (n == null ? '–' : metric === 'cpu' ? cpuUsage(n, lang) : ramUsage(n, lang))
  const heads = [t('24 Stunden', '24 hours'), t('7 Tage', '7 days'), t('30 Tage', '30 days')]
  return (
    <div className="overflow-x-auto rounded-xl ring-1 ring-stone-200/90 dark:ring-white/[0.07]">
      <table className="w-full text-left text-sm">
        <caption className="px-3 pt-2 text-left text-sm font-semibold">{title}</caption>
        <thead>
          <tr className="border-b border-stone-200 dark:border-white/10">
            <th scope="col" className="px-3 py-2">{t('Quelle', 'Source')}</th>
            {heads.map((x) => <th key={x} scope="col" className="px-3 py-2 text-right whitespace-nowrap">{x}</th>)}
            <th scope="col" className="px-3 py-2 text-right">{t('Trend', 'Trend')}</th>
          </tr>
        </thead>
        <tbody className="divide-y divide-stone-200 dark:divide-white/[0.07]">
          {items.map((i) => {
            const trend = usageTrend(i.windows, metric === 'cpu' ? 'cpuAvg' : 'ramAvg')
            return (
              <tr key={i.id}>
                <th scope="row" className="min-w-28 px-3 py-2 font-medium [overflow-wrap:anywhere]">{i.id === 'host' ? t('Gesamtes Gerät', 'Entire device') : i.name}</th>
                {DAYS.map((d) => {
                  const w = i.windows.find((x) => x.days === d)
                  return (
                    <td key={d} className="px-3 py-2 text-right whitespace-nowrap tabular-nums">
                      {fmt(metric === 'cpu' ? w?.cpuAvg : w?.ramAvg)}
                      <span className="block text-xs text-stone-600 dark:text-stone-400">{fmt(metric === 'cpu' ? w?.cpuPeak : w?.ramPeak)}</span>
                    </td>
                  )
                })}
                <td className="px-3 py-2 text-right whitespace-nowrap tabular-nums">{trend === null ? '–' : (trend > 0 ? '+' : '') + trend.toLocaleString(lang) + percentSign(lang)}</td>
              </tr>
            )
          })}
        </tbody>
      </table>
    </div>
  )
}
