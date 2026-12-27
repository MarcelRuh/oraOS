// Winzige Verbrauchskurve neben einem Messwert. Der Wert steht daneben, die Linie ist nur Beiwerk.
import { trendPoints } from '../lib/usageTrend'
import { cx } from './ui'

export function Sparkline({ values, floor, className }: { values: readonly number[] | undefined; floor: number; className?: string }) {
  const points = trendPoints(values ?? [], floor)
  return (
    <svg viewBox="0 0 100 24" preserveAspectRatio="none" aria-hidden="true" className={cx('block', className)}>
      {points && <polyline points={points} fill="none" stroke="currentColor" strokeWidth="1.5" strokeLinejoin="round" strokeLinecap="round" vectorEffect="non-scaling-stroke" />}
    </svg>
  )
}
