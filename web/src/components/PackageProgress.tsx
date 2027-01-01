import { packageProgress } from '../lib/packageProgress'
import type { PackageStatus } from '../lib/packageUpdates'

const MUTED = 'text-stone-600 dark:text-stone-400'

/**
 * Zeigt, was ein Paketlauf gerade tut. Vorgelesen wird nur der Wechsel des
 * Schritts, deshalb gehört die Anzeige neben und nicht in ein role="status".
 */
export function PackageProgress({ data, t, offline }: {
  data: PackageStatus
  t: (de: string, en: string) => string
  offline: boolean
}) {
  const p = packageProgress(data, offline, t)
  if (!p) return null
  const live = p.mode === 'live'
  const change = p.package?.change

  return (
    <div
      role="group"
      aria-label={t('Fortschritt der Paketupdates', 'Package update progress')}
      className={`max-w-xl space-y-2 text-sm ${p.mode === 'failed' ? '' : 'sm:pl-8'}`}
    >
      <div className="flex items-baseline justify-between gap-3">
        <p className="min-w-0 font-medium [overflow-wrap:anywhere]" aria-live={live ? 'polite' : undefined}>
          {p.context && <span className={`font-normal ${MUTED}`}>{p.context}: </span>}
          {p.title}
        </p>
        {p.percentText && (
          <span className="shrink-0 tabular-nums" aria-hidden={live || undefined}>{p.percentText}</span>
        )}
      </div>

      {live && p.percent !== undefined && (
        // Neuer Schritt, neuer Balken: sonst liefe er sichtbar rückwärts.
        <progress key={p.stage} className="bar block" value={p.percent} max={100} aria-label={p.title} />
      )}

      {p.package && (
        <p className="[overflow-wrap:anywhere]">
          <span className={MUTED}>{p.package.label}: </span>
          <span className="font-medium">{p.package.name}</span>
          {change && (
            <span className={`block font-mono text-xs ${MUTED}`}>
              {change.current ? (
                <>
                  <span className="sr-only">{t('von', 'from')} </span>{change.current}
                  <span aria-hidden="true"> → </span><span className="sr-only"> {t('auf', 'to')} </span>{change.version}
                </>
              ) : <>{t('neu:', 'new:')} {change.version}</>}
            </span>
          )}
        </p>
      )}

      {p.kernel && (
        <p className="[overflow-wrap:anywhere]">
          <span className={MUTED}>Kernel: </span>
          <span className="font-mono text-xs">{p.kernel}</span>
        </p>
      )}

      {p.time && (
        <p className={`text-xs ${MUTED}`}>
          {t('Letzter Stand', 'Last report')}: <time dateTime={data.progress?.updatedAt} className="tabular-nums">{p.time}</time>
        </p>
      )}
    </div>
  )
}
