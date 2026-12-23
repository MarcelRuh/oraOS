import type { ReactNode } from 'react'

// Überschrift eines Reiters, eine Stufe unter der Seite.
export function PanelHead({ title, subtitle, actions }: { title: string; subtitle?: string; actions?: ReactNode }) {
  return (
    <div className="mb-4 flex flex-wrap items-start justify-between gap-3">
      <div className="min-w-0 flex-1 basis-64">
        <h2 className="text-lg font-semibold tracking-tight">{title}</h2>
        {subtitle && <p className="mt-0.5 max-w-prose text-sm text-stone-600 dark:text-stone-400">{subtitle}</p>}
      </div>
      {actions}
    </div>
  )
}
