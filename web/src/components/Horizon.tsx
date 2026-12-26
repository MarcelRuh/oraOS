import { memo, useId } from 'react'

// Die Bänder zeichnen sich nur beim Öffnen, unabhängig vom Takt der Messwerte.
export const Horizon = memo(function Horizon({ className }: { className: string }) {
  const gradient = useId()
  return (
    <svg aria-hidden="true" focusable="false" className={className} viewBox="0 0 900 190" preserveAspectRatio="none" fill="none">
      <defs>
        <linearGradient id={gradient} x1="0" x2="1" y1="0" y2="0">
          <stop stopColor="#eb4196" stopOpacity="0" />
          <stop offset=".28" stopColor="#f458a6" />
          <stop offset=".52" stopColor="#a782ff" />
          <stop offset=".76" stopColor="#5897ff" />
          <stop offset="1" stopColor="#47dfea" />
        </linearGradient>
      </defs>
      <g stroke={`url(#${gradient})`}>
        {Array.from({ length: 32 }, (_, i) => (
          <path
            key={i}
            vectorEffect="non-scaling-stroke"
            strokeOpacity={0.78 - i * 0.018}
            style={{ animationDelay: `${i * 12}ms` }}
            d={`M-8 ${72 + i * 4} C180 ${246 - i * 6} 298 ${-100 + i * 7} 473 ${64 + i * 2} S759 ${205 - i * 6} 916 ${10 + i * 4}`}
          />
        ))}
      </g>
    </svg>
  )
})
