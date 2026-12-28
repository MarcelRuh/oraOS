// Verbrauch einer App: aktuelle Werte, Verlauf und der kurze Weg zu ihren Grenzen.
import { lazy, Suspense, useState } from 'react'
import type { S } from '../api/client'
import { careAdvice } from '../lib/appCare'
import { cpuUsage, ramUsage } from '../lib/format'
import { usePrefs } from '../lib/prefs'
import { useSession } from '../lib/session'
import { navigate } from '../lib/router'
import { useAppUsage } from '../lib/useAppUsage'
import { useTrends } from '../lib/usageTrend'
import { limitsLine } from '../pages/apps/limitFields'
import { AppLimitsModal } from '../pages/apps/Limits'
import { AppSpace } from '../pages/apps/Storage'
import { AppMetrics } from './AppMetrics'
import { JobProgress } from './JobProgress'
import { Sparkline } from './Sparkline'
import { Alert, Button, Loading, Modal } from './ui'

const UsageHistory = lazy(() => import('../pages/UsageHistory'))

/** Eine Kurve bis zu dieser Höhe gilt als ruhig (CPU in Prozent eines Kerns, RAM in Byte). */
export const CPU_FLOOR = 10
export const RAM_FLOOR = 64 * 1024 * 1024

export function AppUsageModal({ app, onClose, onChanged }: { app: S['App']; onClose: () => void; onChanged: () => void }) {
  const { t, lang } = usePrefs()
  const { isAdmin } = useSession()
  const [limits, setLimits] = useState<{ suggest?: number } | null>(null)
  const [job, setJob] = useState('')
  const usage = useAppUsage(!limits && !job)
  const now = usage.items?.find((x) => x.id === app.id)
  const trend = useTrends().get(app.id)
  const running = app.state === 'running' || app.state === 'partial'
  const advice = careAdvice({ care: app.care, limits: app.limits, usage: now, containers: app.containers.length }).filter((x) => x.id !== 'pi')
  const line = limitsLine(app.limits, t)
  const values = [
    { label: 'CPU', text: cpuUsage(now?.cpuPercent, lang), points: trend?.cpu, floor: CPU_FLOOR },
    { label: 'RAM', text: ramUsage(now?.memoryBytes, lang, now?.memoryEstimated), points: trend?.ram, floor: RAM_FLOOR },
  ]
  if (limits)
    return (
      <AppLimitsModal
        app={app}
        limits={app.limits}
        suggest={limits.suggest}
        running={running}
        onClose={() => setLimits(null)}
        onJob={(id) => {
          setLimits(null)
          setJob(id)
        }}
      />
    )
  return (
    <Modal
      open
      wide
      onClose={onClose}
      title={job ? t(`Grenzen für ${app.name} werden gesetzt`, `Setting limits for ${app.name}`) : t(`Verbrauch: ${app.name}`, `Usage: ${app.name}`)}
      footer={
        job ? (
          <Button onClick={() => setJob('')}>{t('Zurück zum Verbrauch', 'Back to usage')}</Button>
        ) : (
          <>
            <Button icon="edit" onClick={() => navigate('/apps?view=installed&app=' + encodeURIComponent(app.id) + '&open=settings')}>
              {t('Einstellungen', 'Settings')}
            </Button>
            <Button variant="primary" icon="cpu" disabled={app.busy || app.state === 'installing'} onClick={() => setLimits({})}>
              {t('Grenzen ändern', 'Change limits')}
            </Button>
          </>
        )
      }
    >
      {job ? (
        <JobProgress jobId={job} onDone={onChanged} />
      ) : (
        <div className="@container space-y-4">
          <dl className="grid grid-cols-2 gap-3">
            {values.map((v) => (
              <div key={v.label} className="min-w-0 rounded-xl bg-stone-100/80 px-3 py-2.5 dark:bg-white/[0.05]">
                <dt className="text-xs text-stone-600 dark:text-stone-400">{t(`${v.label} jetzt`, `${v.label} now`)}</dt>
                <dd className="text-lg font-semibold tabular-nums">{v.text}</dd>
                <Sparkline values={v.points} floor={v.floor} className="mt-1 h-8 w-full text-brand-600 dark:text-brand-400" />
              </div>
            ))}
          </dl>
          {usage.error && <Alert tone="warn">{usage.error}</Alert>}
          <p className="text-sm">
            <span className="text-stone-600 dark:text-stone-400">{t('Grenzen je Container: ', 'Limits per container: ')}</span>
            {line || t('keine', 'none')}
          </p>
          {advice.map((a) => (
            <Alert key={a.id} tone={a.tone}>
              <p>{t(a.de, a.en)}</p>
              {a.memoryMiB && (
                <Button size="sm" className="mt-2" onClick={() => setLimits({ suggest: a.memoryMiB })}>
                  {t(`${a.memoryMiB} MiB übernehmen …`, `Use ${a.memoryMiB} MiB…`)}
                </Button>
              )}
            </Alert>
          ))}
          <AppMetrics id={app.id} estimated={now?.memoryEstimated} />
          {isAdmin && <AppSpace id={app.id} />}
          <section className="space-y-3">
            <h3 className="font-semibold">{t('Verlauf', 'History')}</h3>
            <Suspense fallback={<Loading />}>
              <UsageHistory active source={'app:' + app.id} name={app.name} />
            </Suspense>
          </section>
        </div>
      )}
    </Modal>
  )
}
