import { useState } from 'react'
import { Alert, Button, Card, Loading, Select } from '../components/ui'
import { useApi, useInterval } from '../lib/useApi'
import { cpuUsage, ramUsage, rate, dateTime } from '../lib/format'
import { usePrefs } from '../lib/prefs'
import type { S } from '../api/client'
import { UsageCompareView } from './apps/UsageCompare'

type Series = S['UsageSeries']
type Metric = 'cpu' | 'ram' | 'rx' | 'tx'
const kind = (id: string) => (id.startsWith('app:') ? 'App' : id.startsWith('lxc:') ? 'LXC' : 'VM')

/** Mit source beginnt der Verlauf bei dieser App; name steht dort, bis die Quellen geladen sind. */
export default function UsageHistory({ active, source = 'host', name }: { active: boolean; source?: string; name?: string }) {
  const { t, lang } = usePrefs()
  const [days, setDays] = useState(1)
  const [src, setSrc] = useState(source)
  const [cursor, setCursor] = useState<number>()
  const {
    data: v,
    error,
    loading,
    reload,
  } = useApi<Series>(active ? '/system/history?days=' + days + '&source=' + encodeURIComponent(src) : null)
  useInterval(() => {
    if (active) void reload()
  }, 300000)
  function stamp(at: number) {
    return dateTime(new Date(1000 * at).toISOString(), lang)
  }
  const start = v ? Math.floor(v.from / v.interval) * v.interval : 0
  const bins = v ? Math.floor((v.until - start) / v.interval) + 1 : 0
  const at = cursor === undefined || !v || cursor < start ? v?.points.at(-1)?.at : cursor
  const point = v?.points.find((p) => p.at === at)
  const metrics: Metric[] = src === 'host' ? ['cpu', 'ram', 'rx', 'tx'] : ['cpu', 'ram']
  const labels = { cpu: 'CPU', ram: 'RAM', rx: t('Empfangen', 'Received'), tx: t('Gesendet', 'Sent') }
  function fmt(m: Metric, n?: number) {
    if (n == null) return '–'
    return m === 'cpu' ? cpuUsage(n, lang) : m === 'ram' ? ramUsage(n, lang) : rate(n, lang)
  }
  return (
    <div className="space-y-4">
      <div className="flex flex-wrap items-end gap-3 text-sm">
        <label className="min-w-0 flex-auto">
          {t('Zeitraum', 'Range')}
          <Select
            value={days}
            onChange={(e) => {
              setDays(Number(e.target.value))
              setCursor(undefined)
            }}
          >
            {[1, 7, 30].map((n) => (
              <option key={n} value={n}>
                {n === 1
                  ? t('Tag · 24 Stunden', 'Day · 24 hours')
                  : n === 7
                    ? t('Woche · 7 Tage', 'Week · 7 days')
                    : t('Monat · 30 Tage', 'Month · 30 days')}
              </option>
            ))}
          </Select>
        </label>
        <label className="min-w-0 flex-1 basis-52">
          {t('Quelle', 'Source')}
          <Select
            value={src}
            onChange={(e) => {
              setSrc(e.target.value)
              setCursor(undefined)
            }}
          >
            <option value="host">{t('Gesamtes Gerät', 'Entire device')}</option>
            {src !== 'host' && !v?.sources.some((s) => s.id === src) && <option value={src}>{src === source && name ? kind(src) + ' · ' + name : src}</option>}
            {v?.sources
              .filter((s) => s.id !== 'host')
              .map((s) => (
                <option key={s.id} value={s.id}>
                  {kind(s.id)} · {s.name}
                </option>
              ))}
          </Select>
        </label>
        <Button onClick={reload} disabled={loading}>
          {t('Aktualisieren', 'Refresh')}
        </Button>
      </div>
      {loading && <Loading />}
      {error && <Alert tone="warn">{error}</Alert>}
      {v &&
        (!v.points.length ? (
          <Alert>
            {t(
              'Für diese Auswahl gibt es noch keine Messungen. oraOS erfasst alle fünf Minuten einen Wert.',
              'No samples yet for this selection. oraOS records every five minutes.',
            )}
          </Alert>
        ) : (
          <>
            <p className="text-sm">
              {t('Stichprobe alle 5 Minuten. Mittelwerte je ', 'Sampled every 5 minutes. Averages per ')}
              {v.interval / 60} min. {src !== 'host' && t('100 % CPU pro Kern. ', '100% CPU per core. ')}
              {t('Lücken bedeuten fehlende Messwerte.', 'Gaps indicate missing samples.')}
            </p>
            <div className="grid gap-3 @2xl:grid-cols-2">
              {metrics.map((m) => {
                const max = Math.max(0, ...v.points.map((p) => p[m] ?? 0))
                const width = 1000 / bins
                const scale = m === 'cpu' && src === 'host' ? 100 : max || 1
                return (
                  <Card key={m} title={labels[m]} actions={<strong className="tabular-nums">{fmt(m, point?.[m])}</strong>}>
                    <svg
                      viewBox="0 0 1000 135"
                      preserveAspectRatio="none"
                      className="h-28 w-full touch-pan-y text-brand-600 dark:text-brand-400"
                      aria-hidden="true"
                      onPointerDown={(e) => {
                        const box = e.currentTarget.getBoundingClientRect()
                        setCursor(
                          start + Math.min(bins - 1, Math.floor(((e.clientX - box.left) / box.width) * bins)) * v.interval,
                        )
                      }}
                    >
                      {[10, 70, 130].map((y) => (
                        <path key={y} d={'M0 ' + y + 'H1000'} stroke="currentColor" opacity=".18" />
                      ))}
                      {v.points.map((p) => {
                        const value = p[m]
                        if (value == null) return null
                        const h = Math.max(2, Math.min(120, (value / scale) * 120))
                        return (
                          <rect
                            key={p.at}
                            x={((p.at - start) / v.interval) * width}
                            y={130 - h}
                            width={width * 0.86}
                            height={h}
                            fill="currentColor"
                            opacity={p.at === at ? 1 : 0.6}
                          >
                            <title>{stamp(p.at) + ' · ' + fmt(m, value)}</title>
                          </rect>
                        )
                      })}
                      {at !== undefined && (
                        <path
                          d={'M' + ((at - start) / v.interval + 0.43) * width + ' 0v135'}
                          stroke="currentColor"
                          strokeWidth="2"
                        />
                      )}
                    </svg>
                    <div className="flex justify-between gap-2 text-xs">
                      <span>{t('Höchster Mittelwert', 'Highest average')}</span>
                      <span>{fmt(m, v.points.some((p) => p[m] != null) ? max : undefined)}</span>
                    </div>
                  </Card>
                )
              })}
            </div>
            {at !== undefined && (
              <label className="block text-center text-sm">
                {t('Intervall ab ', 'Interval from ')}
                {stamp(at)}
                <input
                  type="range"
                  className="block h-11 w-full accent-brand-600"
                  min={start}
                  max={start + (bins - 1) * v.interval}
                  step={v.interval}
                  value={at}
                  aria-valuetext={stamp(at) + ' ' + metrics.map((m) => labels[m] + ' ' + fmt(m, point?.[m])).join(', ')}
                  onChange={(e) => setCursor(Number(e.target.value))}
                />
              </label>
            )}
            <div className="flex justify-between text-xs">
              <span>{stamp(v.from)}</span>
              <span>{stamp(v.until)}</span>
            </div>
          </>
        ))}
      {active && <UsageCompareView key={src} source={src} />}
    </div>
  )
}
