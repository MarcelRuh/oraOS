// Zweispaltige App-Ansicht wie bei Dateien und App-Store: Seitenleiste links
// (auf kleinen Bildschirmen als ausklappbare Schublade), Inhalt rechts.
import { useEffect, useId, useRef, type ReactNode } from 'react'
import { useT } from '../lib/prefs'
import { Link } from '../lib/router'
import { Icon, type IconName } from './icons'
import { cx } from './ui'

// side(close) liefert die Seitenleiste; close ist nur in der Schublade gesetzt.
export function SplitLayout({ side, drawer, onDrawerClose, children, compact }: { compact?: boolean; side: (close?: () => void) => ReactNode; drawer: boolean; onDrawerClose: () => void; children: ReactNode }) {
  const t = useT()
  const box = useRef<HTMLDivElement>(null)
  const closeRef = useRef(onDrawerClose)
  useEffect(() => {
    closeRef.current = onDrawerClose
  })
  useEffect(() => {
    if (!drawer) return
    // Wie ein Dialog: Fokus hinein, Tab bleibt darin, danach zurück zum Menüknopf.
    const opener = document.activeElement
    const items = () => [...(box.current?.querySelectorAll<HTMLElement>('aside a[href], aside button:enabled') ?? [])]
    const first = items()
    ;(first.find((el) => el.ariaCurrent === 'page') ?? first[0])?.focus()
    const on = (e: KeyboardEvent) => {
      if (e.key === 'Escape') closeRef.current()
      if (e.key !== 'Tab' || !box.current?.contains(document.activeElement)) return
      const all = items()
      const edge = e.shiftKey ? all[0] : all.at(-1)
      if (document.activeElement !== edge) return
      e.preventDefault()
      ;(e.shiftKey ? all.at(-1) : all[0])?.focus()
    }
    window.addEventListener('keydown', on)
    return () => {
      window.removeEventListener('keydown', on)
      const lost = !document.activeElement || document.activeElement === document.body
      if (lost && opener instanceof HTMLElement) opener.focus({ preventScroll: true })
    }
  }, [drawer])

  return (
    <div className="relative flex min-h-0 flex-1">
      {!compact && <aside className="hidden w-60 shrink-0 border-r border-stone-200/80 bg-white/55 lg:block dark:border-ora-purple/15 dark:bg-black/25">{side()}</aside>}
      {drawer && (
        <div ref={box} role="dialog" aria-modal="true" aria-label={t('Bereiche', 'Sections')} className={cx('absolute inset-0 z-30 flex', !compact && 'lg:hidden')}>
          <button type="button" tabIndex={-1} aria-label={t('Schließen', 'Close')} className="absolute inset-0 animate-fade-in bg-black/40 backdrop-blur-[2px]" onClick={onDrawerClose} />
          <aside className="relative w-72 max-w-[85%] animate-fade-in border-r border-stone-200 bg-stone-50 shadow-2xl dark:border-ora-purple/25 dark:bg-[#0f0c1c]">{side(onDrawerClose)}</aside>
        </div>
      )}
      {children}
    </div>
  )
}

export function NavGroup({ title, action, children }: { title: string; action?: ReactNode; children: ReactNode }) {
  const id = useId()
  return (
    <section aria-labelledby={id}>
      <div className="mb-1 flex min-h-7 items-center justify-between gap-2 pl-2.5">
        <h3 id={id} className="text-xs font-semibold tracking-wide text-stone-600 dark:text-stone-400">
          {title}
        </h3>
        {action}
      </div>
      <ul className="space-y-0.5">{children}</ul>
    </section>
  )
}

const itemClass = (active?: boolean) =>
  cx(
    'ora-press flex min-h-10 w-full items-center gap-3 rounded-lg px-2.5 py-1 text-left text-sm pointer-coarse:min-h-11',
    active ? 'ora-active font-semibold text-stone-900 dark:text-white' : 'text-stone-700 hover:bg-stone-200/60 dark:text-stone-300 dark:hover:bg-white/[0.05] dark:hover:text-white',
  )

function ItemBody({ icon, tone, label, sub, badge }: { icon: IconName; tone: string; label: string; sub?: string; badge?: string }) {
  return (
    <>
      <Icon name={icon} className={cx('size-5 shrink-0', tone)} />
      <span className="min-w-0 flex-1">
        <span className="block truncate">{label}</span>
        {sub && <span className="block truncate text-xs font-normal text-stone-600 dark:text-stone-400">{sub}</span>}
      </span>
      {badge && <span className="shrink-0 rounded-full bg-stone-200/80 px-2 py-0.5 text-xs font-medium text-stone-600 tabular-nums dark:bg-white/[0.08] dark:text-stone-300">{badge}</span>}
    </>
  )
}

export function NavItem({
  to,
  icon,
  tone,
  label,
  sub,
  badge,
  active,
  onNav,
  className,
}: {
  to: string
  icon: IconName
  tone: string
  label: string
  sub?: string
  badge?: string
  active?: boolean
  onNav?: () => void
  className?: string
}) {
  return (
    <Link to={to} onClick={onNav} aria-current={active ? 'page' : undefined} className={cx(itemClass(active), className)}>
      <ItemBody icon={icon} tone={tone} label={label} sub={sub} badge={badge} />
    </Link>
  )
}

export function NavButton({ icon, tone, label, sub, onClick, disabled }: { icon: IconName; tone: string; label: string; sub?: string; onClick: () => void; disabled?: boolean }) {
  return (
    <button type="button" onClick={onClick} disabled={disabled} className={cx(itemClass(), 'disabled:opacity-50')}>
      <ItemBody icon={icon} tone={tone} label={label} sub={sub} />
    </button>
  )
}

export function CountChip({ children }: { children: ReactNode }) {
  return <span className="hidden shrink-0 rounded-full bg-stone-200/80 px-2.5 py-1 text-xs font-medium text-stone-600 tabular-nums sm:inline dark:bg-white/[0.07] dark:text-stone-300">{children}</span>
}
